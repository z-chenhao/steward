package contract

const Revision = "steward.artifact-revision/1"
const RevisionInput = "editor-text"

// RevisionMaxBytes is the largest editor body that the Host will release
// to a candidate or accept as new text from the Web form.
const RevisionMaxBytes = 1 << 20

type RevisionRequest struct {
	MediaType string `json:"media_type"`
	ByteSize  int64  `json:"byte_size"`
	Unchanged bool   `json:"unchanged"`
}

type RevisionDecision string

const (
	AcceptRevision      RevisionDecision = "accept"
	UnsupportedRevision RevisionDecision = "unsupported"
	UnchangedRevision   RevisionDecision = "unchanged"
)

type RevisionPlan struct {
	Decision RevisionDecision `json:"decision"`
}
