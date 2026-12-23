package app

import (
	"sort"
	"strings"
)

// ShadowGroup is one distinct difference shape shared by one or more mismatching requests.
// Indices and concrete values are deliberately absent: a group keeps only the function when
// known, the field, the index-free path, the shape, the inferred cause, the affected-case count
// and one already-redacted case name, matching the upstream shadow outcome.
type ShadowGroup struct {
	ID       string `json:"id"`
	Function string `json:"fn,omitempty"`
	Channel  string `json:"channel"`
	Path     string `json:"path,omitempty"`
	Kind     string `json:"kind"`
	Cause    string `json:"cause,omitempty"`
	Cases    int    `json:"cases"`
	Example  string `json:"example"`
}

// shadowGroupIDFor is the first 8 hex digits of the upstream FNV-1a group key, which includes
// the optional function, channel, index-free path and kind, plus the cause only when present.
func shadowGroupIDFor(function, channel, path, kind, cause string) string {
	key := function + "\x00" + channel + "\x00" + path + "\x00" + kind
	if cause != "" {
		key += "\x00" + cause
	}
	return shadowHash(key)[:8]
}

// shadowGroupID keeps the pre-path helper signature: without function, path or cause its key is
// byte-for-byte the upstream key used before those dimensions were attributed.
func shadowGroupID(channel, kind string) string {
	return shadowGroupIDFor("", channel, "", kind, "")
}

// shadowWithoutIndices is the upstream path normalizer: array indices are dropped while digits
// inside a quoted key stay part of that key. Paths are already redacted before grouping.
func shadowWithoutIndices(path string) string {
	var out strings.Builder
	quoted, escaped := false, false
	for i := 0; i < len(path); i++ {
		c := path[i]
		out.WriteByte(c)
		if quoted {
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				quoted = false
			}
			continue
		}
		if c == '"' {
			quoted = true
			continue
		}
		if c == '[' && i+1 < len(path) && path[i+1] >= '0' && path[i+1] <= '9' {
			for i+1 < len(path) && path[i+1] >= '0' && path[i+1] <= '9' {
				i++
			}
		}
	}
	return out.String()
}

// groupShadowMismatches counts distinct requests per attributed difference shape. A failure that
// repeats a shape counts once, and equal-count groups keep the order in which they first appeared.
func groupShadowMismatches(failures []ShadowFailure) []ShadowGroup {
	type countedGroup struct {
		group ShadowGroup
		cases map[int]struct{}
	}
	counted := make([]countedGroup, 0, len(failures))
	byID := make(map[string]int)
	for caseIndex, failure := range failures {
		for _, problem := range failure.Problems {
			path := shadowWithoutIndices(problem.Path)
			id := shadowGroupIDFor(failure.Function, problem.Field, path, problem.Shape, problem.Cause)
			index, ok := byID[id]
			if !ok {
				index = len(counted)
				byID[id] = index
				counted = append(counted, countedGroup{
					group: ShadowGroup{
						ID:       id,
						Function: failure.Function,
						Channel:  problem.Field,
						Path:     path,
						Kind:     problem.Shape,
						Cause:    problem.Cause,
						Example:  failure.Case,
					},
					cases: map[int]struct{}{},
				})
			}
			if _, seen := counted[index].cases[caseIndex]; !seen {
				counted[index].cases[caseIndex] = struct{}{}
				counted[index].group.Cases++
			}
		}
	}
	groups := make([]ShadowGroup, len(counted))
	for i, entry := range counted {
		groups[i] = entry.group
	}
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].Cases > groups[j].Cases })
	return groups
}
