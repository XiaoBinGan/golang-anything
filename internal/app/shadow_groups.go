package app

import "sort"

// ShadowGroup is one distinct difference shape shared by one or more mismatching requests.
// Indices and concrete values are deliberately absent: a group keeps only one already-redacted
// case name, the field, optional function, path and inferred cause, and the affected-case count,
// matching the upstream shadow outcome.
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

// shadowGroupID is the first 8 hex digits of the upstream FNV-1a group key for the path-free,
// cause-free, function-free case. Structured mismatches use shadowGroupIDFor.
func shadowGroupID(channel, kind string) string {
	return shadowHash("\x00" + channel + "\x00\x00" + kind)[:8]
}

// shadowGroupIDFor is the upstream group identity: function, channel, normalized path, kind and,
// only when present, the inferred cause. Empty optional fields therefore keep the old id.
func shadowGroupIDFor(function, channel, path, kind, cause string) string {
	key := function + "\x00" + channel + "\x00" + path + "\x00" + kind
	if cause != "" {
		key += "\x00" + cause
	}
	return shadowHash(key)[:8]
}

// groupShadowMismatches counts distinct requests per difference shape. A failure that repeats a
// shape counts once, equal-count groups keep the order in which they first appeared, and array
// indices do not split one bug across positions.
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
			if path != "" && !problem.pathRedacted {
				path = shadowRedactPath(path)
			}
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
