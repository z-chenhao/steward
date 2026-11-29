package catalogv1

import (
	"math"
	"testing"
)

func TestMicroRatePreservesDecimalPrices(t *testing.T) {
	for _, tt := range []struct {
		value float64
		want  int64
		valid bool
	}{
		{0, 0, true}, {.125, 125000, true}, {.000001, 1, true},
		{.0000001, 0, false}, {-1, 0, false}, {math.Inf(1), 0, false}, {math.NaN(), 0, false}, {1e20, 0, false},
	} {
		if got, valid := MicroRate(tt.value); got != tt.want || valid != tt.valid {
			t.Fatal(tt, got, valid)
		}
	}
}
