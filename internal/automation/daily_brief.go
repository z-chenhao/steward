package automation

type BriefSourceStatus string

const (
	BriefUnselected  BriefSourceStatus = "unselected"
	BriefUnavailable BriefSourceStatus = "unavailable"
	BriefEmpty       BriefSourceStatus = "empty"
	BriefReady       BriefSourceStatus = "ready"
)

type BriefAccount struct{ ID, Label string }

type BriefItem struct {
	Title, Link, Time, DateTime string
}

type BriefDecision struct {
	BriefItem
	Reason  string
	Meeting *BriefItem
}

type DailyBriefReport struct {
	Generated                    string
	Calendar, Mail               BriefSourceStatus
	CalendarLimited, MailLimited bool
	Meetings                     []BriefItem
	Decisions                    []BriefDecision
}

type DailyBriefView struct {
	Revision                     int64
	Grant, Calendar, Mail, Zone  string
	Date                         string
	CalendarMissing, MailMissing bool
	Available, Revoked           bool
	Calendars, Mailboxes         []BriefAccount
	Report                       *DailyBriefReport
}
