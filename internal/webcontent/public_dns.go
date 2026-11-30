package webcontent

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const CloudflarePublicDNS = "cloudflare_https"

const cloudflareDNSURL = "https://1.1.1.1/dns-query"
const dnsWireMediaType = "application/dns-message"
const maxDNSMessage = 65535

type publicDNSClient struct {
	client *http.Client
}

func cloudflareDNS() publicDNSClient {
	return publicDNSClient{client: &http.Client{
		Transport: &http.Transport{TLSHandshakeTimeout: 5 * time.Second, MaxResponseHeaderBytes: 16 << 10, DisableKeepAlives: true},
		Timeout:   5 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

func (d publicDNSClient) lookup(ctx context.Context, _ string, host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip}, nil
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if !strings.Contains(host, ".") {
		return nil, errBlocked
	}
	name, err := dnsmessage.NewName(host + ".")
	if err != nil {
		return nil, errBlocked
	}
	var addresses []netip.Addr
	for _, typ := range []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA} {
		question := dnsmessage.Question{Name: name, Type: typ, Class: dnsmessage.ClassINET}
		resolved, err := d.query(ctx, question)
		if err != nil {
			return nil, err
		}
		addresses = append(addresses, resolved...)
	}
	return addresses, nil
}

func (d publicDNSClient) query(ctx context.Context, question dnsmessage.Question) ([]netip.Addr, error) {
	query := dnsmessage.Message{
		Header:    dnsmessage.Header{RecursionDesired: true},
		Questions: []dnsmessage.Question{question},
	}
	data, err := query.Pack()
	if err != nil {
		return nil, errBlocked
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, cloudflareDNSURL, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", dnsWireMediaType)
	request.Header.Set("Content-Type", dnsWireMediaType)
	response, err := d.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != dnsWireMediaType {
		return nil, errBlocked
	}
	var reply dnsmessage.Message
	data, err = io.ReadAll(io.LimitReader(response.Body, maxDNSMessage+1))
	if err != nil || len(data) > maxDNSMessage || reply.Unpack(data) != nil || !reply.Response || reply.Truncated || reply.ID != query.ID || reply.OpCode != query.OpCode || reply.RCode != dnsmessage.RCodeSuccess || len(reply.Questions) != 1 {
		return nil, errBlocked
	}
	actual := reply.Questions[0]
	if actual.Type != question.Type || actual.Class != question.Class || !strings.EqualFold(actual.Name.String(), question.Name.String()) {
		return nil, errBlocked
	}
	return dnsAnswerAddresses(reply.Answers, question)
}

func dnsAnswerAddresses(answers []dnsmessage.Resource, question dnsmessage.Question) ([]netip.Addr, error) {
	aliases := map[string]string{}
	addresses := map[string][]netip.Addr{}
	for _, record := range answers {
		if record.Header.Class != question.Class {
			continue
		}
		name := strings.ToLower(record.Header.Name.String())
		switch body := record.Body.(type) {
		case *dnsmessage.CNAMEResource:
			target := strings.ToLower(body.CNAME.String())
			if previous, exists := aliases[name]; exists && previous != target {
				return nil, errBlocked
			}
			aliases[name] = target
		case *dnsmessage.AResource:
			if question.Type == dnsmessage.TypeA {
				addresses[name] = append(addresses[name], netip.AddrFrom4(body.A))
			}
		case *dnsmessage.AAAAResource:
			if question.Type == dnsmessage.TypeAAAA {
				addresses[name] = append(addresses[name], netip.AddrFrom16(body.AAAA))
			}
		}
	}
	name := strings.ToLower(question.Name.String())
	for range 16 {
		target, exists := aliases[name]
		if !exists {
			return addresses[name], nil
		}
		if len(addresses[name]) != 0 {
			return nil, errBlocked
		}
		name = target
	}
	return nil, errBlocked
}
