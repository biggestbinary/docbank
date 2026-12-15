//go:build docbank_eval

package evalkit

import (
	"math"
	"slices"
)

// Percentile returns the nearest-rank percentile of samples for a fraction in
// (0, 1]. It returns 0 for no samples and leaves the input order unchanged.
func Percentile(samples []float64, fraction float64) float64 {
	if len(samples) == 0 {
		return 0
	}
	sorted := slices.Sorted(slices.Values(samples))
	rank := int(math.Ceil(fraction*float64(len(sorted)))) - 1
	return sorted[min(max(rank, 0), len(sorted)-1)]
}

// Round rounds to three decimals, the precision eval summaries report.
func Round(value float64) float64 { return math.Round(value*1000) / 1000 }

// Bool is 1 for true and 0 for false, for storing flags in a Group.
func Bool(value bool) float64 {
	if value {
		return 1
	}
	return 0
}
