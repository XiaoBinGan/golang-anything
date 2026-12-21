package knownfailures

import "testing"

func TestParseAndProgress(t *testing.T) {
	text := "# h\nf 0123456789abcdef # comment\n\n"
	es, err := Parse(text)
	if err != nil || len(es) != 1 || es[0].ID() != "f 0123456789abcdef" {
		t.Fatalf("es=%+v err=%v", es, err)
	}
	if _, err := Parse("f 123"); err == nil {
		t.Fatal("bad hash accepted")
	}
	if _, err := Parse("f 0123456789abcdef\nf 0123456789abcdef"); err == nil {
		t.Fatal("duplicate accepted")
	}
	p := Progress{Passing: 2, KnownFailing: 1, Failing: 3, Total: 6, Fixed: []Fixed{{Entry: "f abc # note"}}}
	p.Redact()
	if p.Line() != "passing 2, known-failing 1, failing 3 of 6 cases" || p.Fixed[0].Entry != "f abc" || len(p.FixedLines()) != 1 {
		t.Fatalf("p=%+v", p)
	}
}
