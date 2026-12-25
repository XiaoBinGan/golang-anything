package profile

import (
	"fmt"
	"math"
	"strings"
)

// profileCeiling is Amdahl's upper bound for the whole run if a function took no time at all.
// Waits (child processes, sleeps, locks and blocked reads) stay in place because porting the
// caller cannot remove them. The value is rounded to two decimals and capped at 100, matching
// upstream's ceiling calculation.
func profileCeiling(totalPct float64, childPct *float64) *float64 {
	waitPct := 0.0
	if childPct != nil {
		waitPct = *childPct
	}
	p := (totalPct / 100) * (1 - waitPct/100)
	if math.IsNaN(p) || math.IsInf(p, 0) || p <= 0 {
		return nil
	}
	p = math.Min(p, 0.99)
	x := 1 / (1 - p)
	ceiling := math.Round(x*100) / 100
	if ceiling > 100 {
		ceiling = 100
	}
	return &ceiling
}

// profileCeilingLine renders the measured ceilings as one additive report line. Rows without a
// measurable inclusive share keep an empty ceiling and are left out.
func profileCeilingLine(hot []Hot) string {
	parts := make([]string, 0, len(hot))
	for _, h := range hot {
		if h.Ceiling == nil {
			continue
		}
		value := fmt.Sprintf("%.2fx", *h.Ceiling)
		if *h.Ceiling >= 100 {
			value = "100x+"
		}
		parts = append(parts, fmt.Sprintf("`%s` %s", h.Function, value))
	}
	if len(parts) == 0 {
		return ""
	}
	return "Ceiling: " + strings.Join(parts, ", ") +
		" (Amdahl's law, child-process waits excluded). A port lands below it, never above."
}
