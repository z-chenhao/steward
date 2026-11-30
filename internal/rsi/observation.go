package rsi

const TrialObservationOperation = "trial-observe"

type TrialObservation struct {
	Activation   Receipt `json:"activation"`
	PlanDigest   string  `json:"plan_digest"`
	RunID        string  `json:"run_id,omitempty"`
	Instance     string  `json:"instance"`
	Outcome      string  `json:"outcome"`
	ResultDigest string  `json:"result_digest,omitempty"`
}
