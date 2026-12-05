package analyze

import "sort"

// planned maps the extensions of languages whose grammar already ships inside the parser dependency to the name a
// reader knows them by. Wired languages are not here: they are in ReadableExtensions, and `LangOf` returns a language
// for them.
//
// This list is the roadmap in ROADMAP.md §6 and nothing else keeps the two in step. That is deliberate: wiring one of
// these means deleting its line here in the same commit, and the analyze output stops calling it "on the roadmap".
var planned = map[string]string{
	".swift": "Swift",
	".scala": "Scala",
	".sc":    "Scala",
	".lua":   "Lua",
	".sh":    "Bash",
	".bash":  "Bash",
	".ex":    "Elixir",
	".exs":   "Elixir",
}

// Planned names the languages behind these extensions that are on the roadmap rather than out of reach, in a stable
// order so the same repository prints the same sentence twice.
func Planned(exts []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(exts))
	for _, ext := range exts {
		name, ok := planned[ext]
		if !ok || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
