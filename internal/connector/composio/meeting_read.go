package composio

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"time"
)

var threadID = regexp.MustCompile("^[a-fA-F0-9]{1,64}$")

func ValidThreadID(id string) bool { return threadID.MatchString(id) }

type CalendarEvent struct {
	ID     string `json:"id"`
	Title  string `json:"summary"`
	Link   string `json:"htmlLink"`
	Status string `json:"status"`
	Start  struct {
		DateTime time.Time `json:"dateTime"`
	} `json:"start"`
}
type MailThread struct {
	ID string `json:"id"`
}
type ThreadMetadata struct {
	ID       string `json:"id"`
	Messages []struct {
		Payload struct {
			Headers []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"headers"`
		} `json:"payload"`
	} `json:"messages"`
}

// Only the fixed product reads below can choose the upstream URL. The
// broker uses POST for transport; the actual provider operation is always GET.
func (c Client) googleRead(ctx context.Context, user, account, endpoint string, query url.Values, out any) error {
	if user == "" || !ValidID(account) {
		return &Error{Status: 400}
	}
	var reply struct {
		Status int             `json:"status"`
		Data   json.RawMessage `json:"data"`
	}
	body := struct {
		User     string `json:"user_id"`
		Account  string `json:"connected_account_id"`
		Method   string `json:"method"`
		Endpoint string `json:"endpoint"`
	}{user, account, "GET", endpoint + "?" + query.Encode()}
	if err := c.request(ctx, "POST", "/tools/execute/proxy", nil, body, &reply); err != nil {
		return err
	}
	if reply.Status != 200 {
		return &Error{Status: reply.Status}
	}
	if !bytes.HasPrefix(bytes.TrimSpace(reply.Data), []byte{'{'}) || json.Unmarshal(reply.Data, out) != nil {
		return &Error{Status: 502}
	}
	return nil
}
func (c Client) TomorrowEvents(ctx context.Context, user, account string, start, end time.Time) ([]CalendarEvent, error) {
	items, _, err := c.calendarWindow(ctx, user, account, start, end, false)
	return items, err
}

func (c Client) BriefEvents(ctx context.Context, user, account string, start, end time.Time) ([]CalendarEvent, bool, error) {
	return c.calendarWindow(ctx, user, account, start, end, true)
}

func (c Client) calendarWindow(ctx context.Context, user, account string, start, end time.Time, brief bool) ([]CalendarEvent, bool, error) {
	var result struct {
		Items []CalendarEvent `json:"items"`
		Next  string          `json:"nextPageToken"`
	}
	query := url.Values{"timeMin": {start.Format(time.RFC3339)}, "timeMax": {end.Format(time.RFC3339)}, "orderBy": {"startTime"}, "singleEvents": {"true"}, "maxResults": {"20"}, "fields": {"items(id,summary,htmlLink,start/dateTime)"}}
	if brief {
		query.Set("fields", "nextPageToken,items(id,summary,htmlLink,status,start/dateTime)")
		query.Set("eventTypes", "default")
	}
	err := c.googleRead(ctx, user, account, "https://www.googleapis.com/calendar/v3/calendars/primary/events", query, &result)
	return result.Items, result.Next != "", err
}
func (c Client) RecentThreads(ctx context.Context, user, account string) ([]MailThread, error) {
	var result struct {
		Threads []MailThread `json:"threads"`
	}
	err := c.googleRead(ctx, user, account, "https://gmail.googleapis.com/gmail/v1/users/me/threads", url.Values{"q": {"newer_than:7d -in:spam -in:trash"}, "maxResults": {"10"}, "fields": {"threads(id)"}}, &result)
	return result.Threads, err
}
func (c Client) ThreadSubject(ctx context.Context, user, account, id string) (string, error) {
	if !ValidThreadID(id) {
		return "", &Error{Status: 400}
	}
	var result ThreadMetadata
	err := c.googleRead(ctx, user, account, "https://gmail.googleapis.com/gmail/v1/users/me/threads/"+id, url.Values{"format": {"metadata"}, "metadataHeaders": {"Subject"}, "fields": {"id,messages(payload/headers)"}}, &result)
	if err != nil {
		return "", err
	}
	if result.ID != id {
		return "", &Error{Status: 502}
	}
	for i := len(result.Messages) - 1; i >= 0; i-- {
		for _, h := range result.Messages[i].Payload.Headers {
			if h.Name == "Subject" || h.Name == "subject" {
				return h.Value, nil
			}
		}
	}
	return "", nil
}

// Gmail's account-specific browser link uses the authorized account's identity.
func (c Client) MailboxAddress(ctx context.Context, user, account string) (string, error) {
	var result struct {
		Address string `json:"emailAddress"`
	}
	err := c.googleRead(ctx, user, account, "https://gmail.googleapis.com/gmail/v1/users/me/profile", url.Values{"fields": {"emailAddress"}}, &result)
	return result.Address, err
}

type BriefMailRef struct {
	ID     string `json:"id"`
	Thread string `json:"threadId"`
}

type BriefMail struct {
	BriefMailRef
	Received int64    `json:"internalDate,string"`
	Labels   []string `json:"labelIds"`
	Payload  struct {
		Headers []struct{ Name, Value string } `json:"headers"`
	} `json:"payload"`
}

const gmailMessagesURL = "https://gmail.googleapis.com/gmail/v1/users/me/messages"

func (c Client) BriefMailRefs(ctx context.Context, user, account string, start, end time.Time) ([]BriefMailRef, bool, error) {
	var result struct {
		Messages []BriefMailRef `json:"messages"`
		Next     string         `json:"nextPageToken"`
	}
	// Search starts a second early. The exact start is included by the
	// millisecond check on message metadata, including at DST boundaries.
	q := "after:" + strconv.FormatInt(start.Unix()-1, 10) + " before:" + strconv.FormatInt(end.Unix(), 10) + " -in:sent -in:drafts -in:spam -in:trash -in:chats"
	err := c.googleRead(ctx, user, account, gmailMessagesURL, url.Values{"q": {q}, "maxResults": {"10"}, "fields": {"nextPageToken,messages(id,threadId)"}}, &result)
	return result.Messages, result.Next != "", err
}

func (c Client) BriefMailMetadata(ctx context.Context, user, account string, ref BriefMailRef) (BriefMail, error) {
	var row BriefMail
	if !ValidThreadID(ref.ID) || !ValidThreadID(ref.Thread) {
		return row, &Error{Status: 400}
	}
	params := url.Values{"format": {"metadata"}, "metadataHeaders": {"Subject"}, "fields": {"id,threadId,internalDate,labelIds,payload/headers"}}
	err := c.googleRead(ctx, user, account, gmailMessagesURL+"/"+ref.ID, params, &row)
	if err == nil && (row.BriefMailRef != ref || row.Received <= 0) {
		return BriefMail{}, &Error{Status: 502}
	}
	return row, err
}
