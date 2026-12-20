package cases

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Summary is a per-function view of a recording: the cases, error share, top errors and optional
// argument/result/marker kinds. It is the data behind the cases command.
type Summary struct {
	Fn        string           `json:"fn"`
	Cases     int              `json:"cases"`
	Errors    int              `json:"errors"`
	ErrorRate float64          `json:"error_rate"`
	TopErrors []ErrorCount     `json:"top_errors,omitempty"`
	Args      []map[string]int `json:"arg_kinds,omitempty"`
	Results   map[string]int   `json:"result_kinds,omitempty"`
	Markers   map[string]int   `json:"markers,omitempty"`
}

// ErrorCount is one error message and how many cases answered it.
type ErrorCount struct {
	Message string `json:"message"`
	Count   int    `json:"count"`
}

// Summarize groups cases by function. With stats it also records argument kinds, result kinds, error
// classes/messages and wire markers.
func Summarize(list []Case, stats bool) []Summary {
	type acc struct {
		s      Summary
		errors map[string]int
		args   []map[string]int
		result map[string]int
		marker map[string]int
	}
	by := map[string]*acc{}
	for _, c := range list {
		a := by[c.Fn]
		if a == nil {
			a = &acc{s: Summary{Fn: c.Fn}, errors: map[string]int{}, result: map[string]int{}, marker: map[string]int{}}
			by[c.Fn] = a
		}
		a.s.Cases++
		if c.Err != "" {
			a.s.Errors++
			a.errors[errorClass(c.Err)]++
		} else if c.Panic != "" {
			a.s.Errors++
			a.errors["panic: "+firstLine(c.Panic)]++
		}
		for i, v := range c.Args {
			for len(a.args) <= i {
				a.args = append(a.args, map[string]int{})
			}
			a.args[i][kindOf(v)]++
			if stats {
				walkMarkers(v, a.marker)
			}
		}
		if stats {
			a.result[kindOf(c.Ok)]++
			if c.Err != "" {
				a.result["error"]++
			} else if c.Panic != "" {
				a.result["panic"]++
			}
		}
	}
	out := make([]Summary, 0, len(by))
	for _, a := range by {
		s := a.s
		if s.Cases > 0 {
			s.ErrorRate = float64(s.Errors) / float64(s.Cases) * 100
		}
		for msg, n := range a.errors {
			s.TopErrors = append(s.TopErrors, ErrorCount{Message: msg, Count: n})
		}
		sort.Slice(s.TopErrors, func(i, j int) bool {
			if s.TopErrors[i].Count != s.TopErrors[j].Count {
				return s.TopErrors[i].Count > s.TopErrors[j].Count
			}
			return s.TopErrors[i].Message < s.TopErrors[j].Message
		})
		if stats {
			s.Args = a.args
			s.Results = a.result
			s.Markers = a.marker
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Fn < out[j].Fn })
	return out
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// errorClass keeps the leading class/type of a recorded error, which is what the summary groups on.
func errorClass(s string) string {
	s = strings.TrimSpace(firstLine(s))
	if i := strings.IndexByte(s, ':'); i > 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}

func kindOf(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "bool"
	case float64, int, int64:
		return "number"
	case []any:
		return "array"
	case map[string]any:
		if _, ok := x["$number"]; ok {
			return "number-marker"
		}
		if _, ok := x["$utf16"]; ok {
			return "utf16-marker"
		}
		if _, ok := x["$undefined"]; ok {
			return "undefined-marker"
		}
		return "object"
	default:
		return fmt.Sprintf("%T", x)
	}
}

func walkMarkers(v any, out map[string]int) {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			walkMarkers(e, out)
		}
	case map[string]any:
		for k, e := range x {
			if k == "$number" || k == "$utf16" || k == "$undefined" {
				out[k]++
			}
			walkMarkers(e, out)
		}
	}
}

func caseKey(c Case) string {
	b, _ := json.Marshal(c)
	return string(b)
}

func shapeOf(c Case) string {
	var b strings.Builder
	b.WriteString(c.Fn)
	for _, a := range c.Args {
		b.WriteByte('|')
		b.WriteString(kindOf(a))
	}
	b.WriteByte('|')
	if c.Err != "" {
		b.WriteString("error:" + errorClass(c.Err))
	} else if c.Panic != "" {
		b.WriteString("panic")
	} else {
		b.WriteString("ok:" + kindOf(c.Ok))
	}
	return b.String()
}

// Minimize returns kept cases and the cases that do not add a new exact call or a new argument/outcome
// shape. It is deliberately conservative: the first exact duplicate and the first shape/outcome pair
// stay; later duplicates are dropped.
func Minimize(list []Case) (kept, dropped []Case) {
	seen := map[string]bool{}
	shapes := map[string]bool{}
	for _, c := range list {
		k := caseKey(c)
		if seen[k] {
			dropped = append(dropped, c)
			continue
		}
		seen[k] = true
		s := shapeOf(c)
		if shapes[s] {
			dropped = append(dropped, c)
			continue
		}
		shapes[s] = true
		kept = append(kept, c)
	}
	return kept, dropped
}

// ReportJSON encodes summaries as stable pretty JSON.
func ReportJSON(list []Summary) ([]byte, error) {
	return json.MarshalIndent(list, "", "  ")
}
