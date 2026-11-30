package artifact

// TaskRevisionTarget selects one immutable Artifact in its original Task.
type TaskRevisionTarget struct {
	TaskRef string
	Ref     string
}

// TaskRevisionGuard binds an edit form to the authorization and active policy
// observed when it opened. The Host checks it again in the commit transaction.
type TaskRevisionGuard struct {
	Graph          string
	PolicyEpoch    int64
	PrivacyEpoch   int64
	BindingVersion int64
}

type TaskRevision struct {
	Artifact             Descriptor
	Source, Parent, Head string
	Number               int64
	Text                 string
	Guard                *TaskRevisionGuard
}

type TaskRevisionSave struct {
	Target TaskRevisionTarget
	Guard  TaskRevisionGuard
	Text   string
}

type TaskRevisionReceipt struct {
	Ref      string
	Reused   bool // An identical save from this parent was already accepted.
	NoChange bool
}
