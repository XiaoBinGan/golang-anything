package app

import "sort"

// ShadowGroup is one distinct difference shape shared by one or more mismatching requests.
// Indices and concrete values are deliberately absent: a group keeps only the field, shape,
// affected-case count and one already-redacted case name, matching the upstream shadow outcome.
type ShadowGroup struct {
	ID      string `json:"id"`
	Channel string `json:"channel"`
	Path    string `json:"path,omitempty"`
	Kind    string `json:"kind"`
	Cause   string `json:"cause,omitempty"`
	Cases   int    `json:"cases"`
	Example string `json:"example"`
}

// shadowGroupID is the first 8 hex digits of the upstream FNV-1a group key. Shadow differences
// have no function, path or inferred cause here, so only the field and shape take part.
func shadowGroupID(channel, kind string) string {
	return shadowHash("\x00" + channel + "\x00\x00" + kind)[:8]
}

// groupShadowMismatches counts distinct requests per difference shape. A failure that repeats a
// shape counts once, and equal-count groups keep the order in which they first appeared.
func groupShadowMismatches(failures []ShadowFailure) []ShadowGroup {
	type countedGroup struct {
		group ShadowGroup
		cases map[int]struct{}
	}
	counted := make([]countedGroup, 0, len(failures))
	byID := make(map[string]int)
	for caseIndex, failure := range failures {
		for _, problem := range failure.Problems {
			id := shadowGroupID(problem.Field, problem.Shape)
			index, ok := byID[id]
			if !ok {
				index = len(counted)
				byID[id] = index
				counted = append(counted, countedGroup{
					group: ShadowGroup{
						ID:      id,
						Channel: problem.Field,
						Kind:    problem.Shape,
						Example: failure.Case,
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
