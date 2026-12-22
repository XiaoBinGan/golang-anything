package ts

import "strings"

// PathAlias is one compilerOptions.paths entry.
type PathAlias struct {
	Pattern string
	Targets []string
}

// PathAliases holds compilerOptions.paths entries in config order.
type PathAliases struct{ Entries []PathAlias }

// Candidates returns root-relative base paths a specifier may point at, choosing the longest prefix.
func (p PathAliases) Candidates(specifier string) []string {
	bestWeight := -1
	var best []string
	for _, e := range p.Entries {
		weight, star := -1, ""
		if pre, suf, ok := strings.Cut(e.Pattern, "*"); ok {
			if rest, ok := strings.CutPrefix(specifier, pre); ok {
				if starVal, ok := strings.CutSuffix(rest, suf); ok {
					weight, star = len(pre), starVal
				}
			}
		} else if e.Pattern == specifier {
			weight = int(^uint(0) >> 1)
		}
		if weight > bestWeight {
			bestWeight, best = weight, nil
			for _, t := range e.Targets {
				best = append(best, strings.Replace(t, "*", star, 1))
			}
		}
	}
	return best
}
