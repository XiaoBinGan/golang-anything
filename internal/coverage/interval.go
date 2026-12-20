package coverage

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

// Interval is one input-domain check: FUNCTION:INDEX:LOWER:UPPER.
type Interval struct {
	Function string  `json:"function"`
	Index    int     `json:"index"`
	Lower    float64 `json:"lower"`
	Upper    float64 `json:"upper"`
	Hits     int     `json:"hits"`
	Total    int     `json:"total"`
}

// ParseInterval parses FUNCTION:INDEX:LOWER:UPPER.
func ParseInterval(spec string) (Interval, error) {
	parts := strings.Split(spec, ":")
	if len(parts) != 4 {
		return Interval{}, fmt.Errorf("coverage --interval wants FUNCTION:INDEX:LOWER:UPPER, got %q", spec)
	}
	idx, err := strconv.Atoi(parts[1])
	if err != nil || idx < 0 {
		return Interval{}, fmt.Errorf("coverage --interval: bad index %q", parts[1])
	}
	lo, err := strconv.ParseFloat(parts[2], 64)
	if err != nil {
		return Interval{}, fmt.Errorf("coverage --interval: bad lower %q", parts[2])
	}
	hi, err := strconv.ParseFloat(parts[3], 64)
	if err != nil {
		return Interval{}, fmt.Errorf("coverage --interval: bad upper %q", parts[3])
	}
	return Interval{Function: parts[0], Index: idx, Lower: lo, Upper: hi}, nil
}

// AuditIntervals counts recorded calls whose numeric argument at Index lies in [Lower, Upper].
func AuditIntervals(crateDir string, specs []string) ([]Interval, error) {
	list, err := cases.Read(crateDir + "/cases.jsonl")
	if err != nil {
		return nil, err
	}
	out := make([]Interval, 0, len(specs))
	for _, spec := range specs {
		iv, err := ParseInterval(spec)
		if err != nil {
			return nil, err
		}
		for _, c := range list {
			if c.Fn != iv.Function {
				continue
			}
			iv.Total++
			if iv.Index >= len(c.Args) {
				continue
			}
			if n, ok := number(c.Args[iv.Index]); ok && n >= iv.Lower && n <= iv.Upper {
				iv.Hits++
			}
		}
		out = append(out, iv)
	}
	return out, nil
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case interface{ Float64() (float64, error) }:
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}
