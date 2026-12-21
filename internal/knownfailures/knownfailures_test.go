package knownfailures

import (
	"strings"
	"testing"
)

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

func TestListingAndPrune(t *testing.T) {
	text, n := Listing([]Mismatch{{Fn: "f", Args: []any{"x"}}, {Fn: "f", Args: []any{"x"}}, {Fn: "g", Args: 1}})
	if n != 2 || !strings.Contains(text, "f ") || !strings.Contains(text, "# f([") {
		t.Fatalf("n=%d text=%q", n, text)
	}
	dir := t.TempDir()
	if _, err := Write(dir, []Mismatch{{Fn: "f", Args: 1}}); err != nil {
		t.Fatal(err)
	}
	if n, err := Prune(dir, []Fixed{{Line: 5}}); err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	got, _ := Read(dir)
	if len(got) != 0 {
		t.Fatalf("left entries: %+v", got)
	}
}

func TestHistoryAppendAndSameTail(t *testing.T) {
	dir := t.TempDir()
	if err := Append(dir, Run{At: "a", Passing: 1, Total: 1, Passed: true}); err != nil {
		t.Fatal(err)
	}
	if err := Append(dir, Run{At: "b", Passing: 1, Total: 1, Passed: true}); err != nil {
		t.Fatal(err)
	}
	runs := ReadHistory(dir)
	if len(runs) != 1 || runs[0].At != "b" {
		t.Fatalf("runs=%+v", runs)
	}
	if err := Append(dir, Run{At: "c", Passing: 2, Total: 2, Passed: true}); err != nil {
		t.Fatal(err)
	}
	if len(ReadHistory(dir)) != 2 {
		t.Fatal("new run not appended")
	}
}
