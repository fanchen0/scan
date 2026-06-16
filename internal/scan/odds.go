package scan

import "math"

const (
	minDecimalOdds = 1.01
	maxDecimalOdds = 100.0
)

func isValidDecimalOdds(odds float64) bool {
	return !math.IsNaN(odds) && !math.IsInf(odds, 0) && odds >= minDecimalOdds && odds <= maxDecimalOdds
}

func invalidOddsReason(odds float64) string {
	switch {
	case math.IsNaN(odds), math.IsInf(odds, 0):
		return "decimal_odds_invalid"
	case odds < minDecimalOdds:
		return "decimal_odds<1.01"
	case odds > maxDecimalOdds:
		return "decimal_odds>100"
	default:
		return ""
	}
}
