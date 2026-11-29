// Package timingv1 computes the original trace display metrics.
package timingv1

type Mark struct {
	Attempt, Phase string
	At             int64
	FirstOutput    bool
}

// OutputRate uses the latest completed stream after its first meaningful output.
func OutputRate[T any](timings []T, outputTokens int64, project func(T) Mark) *float64 {
	starts := map[string]int64{}
	first := map[string]int64{}
	terminal := map[string]int64{}
	for _, timing := range timings {
		m := project(timing)
		if m.Phase == "started" {
			starts[m.Attempt] = m.At
		}
	}
	for _, timing := range timings {
		m := project(timing)
		at, ok := starts[m.Attempt]
		if !ok || m.At < at {
			continue
		}
		if m.FirstOutput {
			if first[m.Attempt] == 0 || m.At < first[m.Attempt] {
				first[m.Attempt] = m.At
			}
		}
		if m.Phase == "stream_terminal" {
			terminal[m.Attempt] = m.At
		}
	}
	var last int64
	var rate *float64
	for attempt, end := range terminal {
		begin := first[attempt]
		if begin > 0 && end > begin && end > last {
			v := float64(outputTokens) * 1e6 / float64(end-begin)
			rate = &v
			last = end
		}
	}
	return rate
}
