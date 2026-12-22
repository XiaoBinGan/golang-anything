package ts

import "testing"

func TestPathAliasCandidates(t *testing.T) {
	p := PathAliases{Entries: []PathAlias{{"@/*", []string{"src/*"}}, {"~/*", []string{"src/*"}}, {"@lib/special", []string{"src/special.ts"}}, {"@lib/*", []string{"lib/*"}}}}
	if got := p.Candidates("~/util/strings"); len(got) != 1 || got[0] != "src/util/strings" {
		t.Fatalf("got=%v", got)
	}
	if got := p.Candidates("@lib/special"); len(got) != 1 || got[0] != "src/special.ts" {
		t.Fatalf("got=%v", got)
	}
	if got := p.Candidates("@lib/a"); len(got) != 1 || got[0] != "lib/a" {
		t.Fatalf("got=%v", got)
	}
	if got := p.Candidates("lodash"); len(got) != 0 {
		t.Fatalf("got=%v", got)
	}
}
