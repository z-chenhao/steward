package webcontent

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func TestPublicDNSPinsNamedOriginAfterCheckingBothAddressFamilies(t *testing.T) {
	for _, address := range []string{"public", "reserved", "wrong question", "redirect"} {
		t.Run(address, func(t *testing.T) {
			client := cloudflareDNS()
			var requests []dnsmessage.Type
			client.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != cloudflareDNSURL || r.Method != http.MethodPost || r.Header.Get("Content-Type") != dnsWireMediaType || r.Header.Get("Accept") != dnsWireMediaType || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
					t.Fatal("unexpected DNS request")
				}
				queryBytes, err := io.ReadAll(r.Body)
				var query dnsmessage.Message
				if err != nil || query.Unpack(queryBytes) != nil || len(query.Questions) != 1 {
					t.Fatal("malformed DNS question", err)
				}
				question := query.Questions[0]
				if question.Name.String() != "docs.example.com." || question.Class != dnsmessage.ClassINET {
					t.Fatal(question)
				}
				requests = append(requests, question.Type)
				if address == "redirect" {
					redirect := response(r, http.StatusFound, "text/plain", "")
					redirect.Header.Set("Location", "https://other.example/dns-query")
					return redirect, nil
				}
				answer := dnsmessage.Message{Header: dnsmessage.Header{Response: true}, Questions: query.Questions}
				canonical := dnsmessage.MustNewName("canonical.example.net.")
				alias := dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: question.Name, Class: dnsmessage.ClassINET}, Body: &dnsmessage.CNAMEResource{CNAME: canonical}}
				if question.Type == dnsmessage.TypeA {
					record := dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: canonical, Class: dnsmessage.ClassINET}, Body: &dnsmessage.AResource{A: [4]byte{93, 184, 216, 34}}}
					answer.Answers = []dnsmessage.Resource{record, alias}
				} else if address == "reserved" {
					answer.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: question.Name, Class: dnsmessage.ClassINET}, Body: &dnsmessage.AAAAResource{AAAA: [16]byte{0xfd, 1}}}}
				}
				if address == "wrong question" {
					answer.Questions[0].Name = canonical
				}
				body, err := answer.Pack()
				if err != nil {
					t.Fatal(err)
				}
				return response(r, http.StatusOK, dnsWireMediaType, string(body)), nil
			})
			var pinned []string
			dial := publicDialContext(client.lookup, func(_ context.Context, _, target string) (net.Conn, error) {
				pinned = append(pinned, target)
				return nil, errors.New("fixture dial")
			})
			_, err := dial(t.Context(), "tcp", "docs.example.com:443")
			if address == "public" {
				if len(requests) != 2 || requests[0] != dnsmessage.TypeA || requests[1] != dnsmessage.TypeAAAA || strings.Join(pinned, ",") != "93.184.216.34:443" {
					t.Fatal(requests, pinned)
				}
				return
			}
			if len(pinned) != 0 || !errors.Is(err, errBlocked) {
				t.Fatal("unsafe DNS answer reached outbound dial", pinned, err)
			}
		})
	}
}
