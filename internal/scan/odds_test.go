package scan

import (
	"math"
	"testing"
)

func TestDecimalOddsValidationRejectsUnsafeValues(t *testing.T) {
	for _, odds := range []float64{1.0, 1.009, 100.001, math.Inf(1), math.NaN()} {
		if isValidDecimalOdds(odds) {
			t.Fatalf("odds=%v should be invalid", odds)
		}
		if invalidOddsReason(odds) == "" {
			t.Fatalf("odds=%v should have invalid reason", odds)
		}
	}
	for _, odds := range []float64{1.01, 1.88, 100} {
		if !isValidDecimalOdds(odds) {
			t.Fatalf("odds=%v should be valid: %s", odds, invalidOddsReason(odds))
		}
	}
}
