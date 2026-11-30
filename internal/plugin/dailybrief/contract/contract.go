// Package contract defines the private daily brief policy service.
package contract

const (
	PluginID = "steward.daily-brief"
	Compose  = "steward.daily-brief/1"
	Question = "question"
	Request  = "request"
)

// Source is a verified item. Its position, rather than its upstream identity,
// is sufficient for the policy to refer to it.
type Source struct {
	Title string `json:"title"`
	Time  int64  `json:"time"`
}

type Input struct {
	Meetings []Source `json:"meetings"`
	Mail     []Source `json:"mail"`
}

type Decision struct {
	Mail    int    `json:"mail"`
	Reason  string `json:"reason"`
	Meeting int    `json:"meeting"`
}

type Brief struct {
	Meetings  []int      `json:"meetings"`
	Decisions []Decision `json:"decisions"`
}
