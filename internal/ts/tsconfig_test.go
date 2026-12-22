package ts

import "testing"

func TestPathAliasCandidates(t *testing.T) {
	p := PathAliases{Entries: []PathAlias{
		{Pattern: "~/*", Targets: []string{"src/*"}},
		{Pattern: "@lib/*", Targets: []string{"packages/lib/src/*", "vendor/lib/*"}},
		{Pattern: "@lib/special", Targets: []string{"src/special.ts"}},
	}}
	if got := p.Candidates("~/util/strings"); len(got) != 1 || got[0] != "src/util/strings" {
		t.Fatalf("got=%v", got)
	}
	if got := p.Candidates("@lib/special"); len(got) != 1 || got[0] != "src/special.ts" {
		t.Fatalf("got=%v", got)
	}
	if got := p.Candidates("@lib/a"); len(got) != 2 || got[0] != "packages/lib/src/a" || got[1] != "vendor/lib/a" {
		t.Fatalf("got=%v", got)
	}
	if got := p.Candidates("lodash"); len(got) != 0 {
		t.Fatalf("got=%v", got)
	}
}
