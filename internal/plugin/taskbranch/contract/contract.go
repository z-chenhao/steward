package contract

const (
	PluginID     = "steward.task-branch"
	Service      = "steward.task-branch/1"
	MaxSeedBytes = 8192
)

type Facts struct {
	TextBytes int `json:"text_bytes"`
}

type Plan struct {
	Title     string `json:"title"`
	SeedBytes int    `json:"seed_bytes"`
}
