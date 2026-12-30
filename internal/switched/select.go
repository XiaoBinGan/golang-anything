package switched

import (
	"fmt"
	"strings"
)

// SelectMatching picks the exports whose recorded cases all match. With no only list
// (--partial), every matching export is selected and the rest get a reason. With only
// (--only), every requested export must match and the others are reported as not selected.
// MatchOutcome is the subset of a diff outcome selection needs. Keeping it here avoids
// switched -> diff -> recording -> switched import cycles for recording tests.
type MatchOutcome struct {
	Cases       int
	Matched     int
	Fixed       int
	Missing     []string
	PerFn       map[string]int
	MatchedByFn map[string]int
}

func SelectMatching(crate string, exports []string, out MatchOutcome, only []string) (selected, skipped []string, err error) {
	missing := make(map[string]bool, len(out.Missing))
	for _, name := range out.Missing {
		missing[name] = true
	}
	status := func(name string) (bool, string) {
		if missing[name] {
			return false, fmt.Sprintf("%s: missing from the Go port, kept in the original", name)
		}
		total := out.PerFn[name]
		passed := out.MatchedByFn[name]
		if total > 0 && passed == total {
			return true, ""
		}
		if total > 0 {
			return false, fmt.Sprintf("%s: %d/%d match, kept in the original", name, passed, total)
		}
		return false, fmt.Sprintf("%s: no recorded cases, kept in the original", name)
	}

	if len(only) > 0 {
		available := make(map[string]bool, len(exports))
		for _, name := range exports {
			available[name] = true
		}
		var unknown, failures []string
		chosen := make(map[string]bool)
		for _, name := range only {
			if !available[name] {
				unknown = append(unknown, name)
				continue
			}
			if chosen[name] {
				continue
			}
			chosen[name] = true
			ok, reason := status(name)
			if ok {
				selected = append(selected, name)
			} else {
				failures = append(failures, reason)
			}
		}
		if len(unknown) > 0 {
			noun := "exports"
			if len(unknown) == 1 {
				noun = "export"
			}
			return nil, nil, fmt.Errorf("unknown %s in %s: %s (exports: %s)", noun, crate,
				strings.Join(unknown, ", "), strings.Join(exports, ", "))
		}
		if len(failures) > 0 {
			noun, verb := "functions", "do"
			if len(failures) == 1 {
				noun, verb = "function", "does"
			}
			return nil, nil, fmt.Errorf("requested %s %s not match all recorded cases (%s); pass --force to switch them on anyway",
				noun, verb, strings.Join(failures, "; "))
		}
		for _, name := range exports {
			if !chosen[name] {
				skipped = append(skipped, fmt.Sprintf("%s: not selected (--only), kept in the original", name))
			}
		}
		return selected, skipped, nil
	}

	for _, name := range exports {
		ok, reason := status(name)
		if ok {
			selected = append(selected, name)
		} else {
			skipped = append(skipped, reason)
		}
	}
	if len(selected) == 0 {
		return nil, nil, fmt.Errorf("no functions in %s have all recorded cases matching (%s)",
			crate, strings.Join(skipped, "; "))
	}
	return selected, skipped, nil
}

// SelectOnly validates and deduplicates a --only list without consulting the diff. It is
// used when --force skips the recorded cases.
func SelectOnly(crate string, exports, only []string) (selected, skipped []string, err error) {
	available := make(map[string]bool, len(exports))
	for _, name := range exports {
		available[name] = true
	}
	var unknown []string
	chosen := make(map[string]bool)
	for _, name := range only {
		if !available[name] {
			unknown = append(unknown, name)
			continue
		}
		if !chosen[name] {
			chosen[name] = true
			selected = append(selected, name)
		}
	}
	if len(unknown) > 0 {
		noun := "exports"
		if len(unknown) == 1 {
			noun = "export"
		}
		return nil, nil, fmt.Errorf("unknown %s in %s: %s (exports: %s)", noun, crate,
			strings.Join(unknown, ", "), strings.Join(exports, ", "))
	}
	for _, name := range exports {
		if !chosen[name] {
			skipped = append(skipped, fmt.Sprintf("%s: not selected (--only), kept in the original", name))
		}
	}
	return selected, skipped, nil
}

// AllMatching reports whether every export has recorded cases and all of them match.
func AllMatching(exports []string, out MatchOutcome) bool {
	if len(exports) == 0 || out.Cases == 0 || len(out.Missing) > 0 || out.Fixed > 0 {
		return false
	}
	if out.Matched != out.Cases {
		return false
	}
	for _, name := range exports {
		total := out.PerFn[name]
		if total == 0 || out.MatchedByFn[name] != total {
			return false
		}
	}
	return true
}
