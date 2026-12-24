package errorpaths

import (
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

func TestRecordedErrorsCountsErrorsAndPanics(t *testing.T) {
	got := RecordedErrors([]cases.Case{
		{Fn: "ok", Ok: 1},
		{Fn: "err", Err: "ValueError: bad"},
		{Fn: "panicked", Panic: "panic: nil map"},
		{Fn: "skipped", Skip: "too large"},
	})
	for _, name := range []string{"err", "panicked"} {
		if !got[name] {
			t.Errorf("%s is not counted as a recorded failure: %v", name, got)
		}
	}
	if got["ok"] || got["skipped"] {
		t.Errorf("non-failing cases counted: %v", got)
	}
}

func sites() []RaiseSite {
	return []RaiseSite{
		{Export: "parse", File: "a.ts", Line: 3, Text: "throw new Error('a')"},
		{Export: "parse", File: "a.ts", Line: 6, Text: "throw new Error('b')"},
		{Export: "second", File: "a.ts", Line: 10, Text: "throw new Error('c')"},
	}
}

func TestFirstSitesKeepsOneRaisePerExport(t *testing.T) {
	first := FirstSites(sites())
	if len(first) != 2 || first[0].Export != "parse" || first[0].Line != 3 || first[1].Export != "second" {
		t.Fatalf("first = %+v", first)
	}
	if missed := Unreached(first, map[string]bool{"parse": false, "second": true}); len(missed) != 1 || missed[0].Export != "parse" {
		t.Fatalf("unreached = %+v", missed)
	}
}

func TestVerdictNamesEachRaisingFunctionAndItsSite(t *testing.T) {
	if passed, detail := Verdict(nil, nil); !passed || detail != "the original fails on purpose nowhere" {
		t.Fatalf("empty = (%v, %q)", passed, detail)
	}
	passed, detail := Verdict(sites(), map[string]bool{"parse": true})
	if passed || !strings.Contains(detail, "no recorded case reaches these error paths") ||
		!strings.Contains(detail, "second fails at a.ts:10") || strings.Contains(detail, "parse fails") {
		t.Fatalf("missed = (%v, %q)", passed, detail)
	}
	passed, detail = Verdict(sites(), map[string]bool{"parse": true, "second": true})
	if !passed || detail != "each of the 2 functions that raise an error on purpose (`parse` and `second`) has a recorded failing case" {
		t.Fatalf("reached = (%v, %q)", passed, detail)
	}
	ok, d := Verdict(sites()[:1], map[string]bool{"parse": true})
	if !ok || d != "the 1 function that raises an error on purpose (`parse`) has a recorded failing case" {
		t.Fatalf("one = (%v, %q)", ok, d)
	}
	four := sites()
	four = append(four, RaiseSite{Export: "third", File: "a.ts", Line: 12}, RaiseSite{Export: "fourth", File: "a.ts", Line: 14})
	passed, detail = Verdict(four, map[string]bool{"parse": true, "second": true, "third": true, "fourth": true})
	if !passed || !strings.Contains(detail, "(`parse`, `second`, `third` and 1 more)") {
		t.Fatalf("four = (%v, %q)", passed, detail)
	}
}

func TestPortPanicsFindsDirectAndReachedPanics(t *testing.T) {
	files := []SourceFile{
		{Name: "parse.go", Src: []byte(`package port

func Parse(s string) (int, error) {
	if s == "" {
		return 0, nil
	}
	return helper(s)
}
`)},
		{Name: "helper.go", Src: []byte(`package port

func helper(s string) (int, error) {
	panic("boom " + s)
}

func untouched(x int) int {
	panic("not reached")
}
`)},
	}
	bad := PortPanics(files, map[string]bool{"Parse": true})
	if len(bad) != 1 || bad[0].File != "helper.go" || bad[0].Line != 4 || bad[0].Function != "helper" || bad[0].From != "Parse" {
		t.Fatalf("bad = %+v", bad)
	}

	direct := PortPanics([]SourceFile{{Name: "port.go", Src: []byte(`package port

func Parse() error {
	panic("direct")
}
`)}}, map[string]bool{"Parse": true})
	if len(direct) != 1 || direct[0].Function != "Parse" || direct[0].From != "Parse" {
		t.Fatalf("direct = %+v", direct)
	}
}

func TestPortPanicsExcusesOnlyReasonedMarkers(t *testing.T) {
	src := `package port

func Parse(x bool) error {
	if x {
		panic("checked by caller") // INFALLIBLE: the caller checked the value
	}
	panic("bare marker")
	// INFALLIBLE: the next line is impossible
	panic("above marker")
}
`
	bad := PortPanics([]SourceFile{{Name: "port.go", Src: []byte(src)}}, map[string]bool{"Parse": true})
	if len(bad) != 1 || bad[0].Line != 7 {
		t.Fatalf("bad = %+v\n%s", bad, src)
	}

	bareSrc := "package port\n\nfunc Parse() error {\n\tpanic(\"x\") // INFALLIBLE:\n}\n"
	bad = PortPanics([]SourceFile{{Name: "port.go", Src: []byte(bareSrc)}}, map[string]bool{"Parse": true})
	if len(bad) != 1 {
		t.Fatalf("a bare marker excused a panic: %+v", bad)
	}
}

func TestPortPanicsIgnoresStringsCommentsTestsAndHealthyFunctions(t *testing.T) {
	src := `package port

// panic("in a comment")
const msg = "panic(\"in a string\")"

func Parse() error {
	_ = msg
	return nil
}

func other() int {
	panic("a function no failing export reaches")
}
`
	if bad := PortPanics([]SourceFile{{Name: "port.go", Src: []byte(src)}}, map[string]bool{"Parse": true}); len(bad) != 0 {
		t.Fatalf("bad = %+v", bad)
	}
}

func TestPortPanicsFollowsMethodsByReceiverName(t *testing.T) {
	src := `package port

type Box struct{}

func (b *Box) Parse(s string) error {
	panic("method")
}
`
	bad := PortPanics([]SourceFile{{Name: "port.go", Src: []byte(src)}}, map[string]bool{"Box.Parse": true})
	if len(bad) != 1 || bad[0].Function != "Parse" || bad[0].From != "Box.Parse" {
		t.Fatalf("bad = %+v", bad)
	}
}

func TestPortPanicsFollowsCallbacksAndLocalFunctionValues(t *testing.T) {
	callback := `package port

func Parse() error {
	return run(helper)
}

func run(f func() error) error {
	return f()
}

func helper() error {
	panic("callback")
}
`
	bad := PortPanics([]SourceFile{{Name: "port.go", Src: []byte(callback)}}, map[string]bool{"Parse": true})
	if len(bad) != 1 || bad[0].Function != "helper" || bad[0].Line != 12 || bad[0].From != "Parse" {
		t.Fatalf("callback panic = %+v", bad)
	}

	alias := `package port

func Parse() error {
	f := helper
	return f()
}

func helper() error {
	panic("alias")
}
`
	bad = PortPanics([]SourceFile{{Name: "port.go", Src: []byte(alias)}}, map[string]bool{"Parse": true})
	if len(bad) != 1 || bad[0].Function != "helper" || bad[0].Line != 9 || bad[0].From != "Parse" {
		t.Fatalf("alias panic = %+v", bad)
	}

	unused := `package port

func Parse() error {
	f := helper
	_ = f
	return nil
}

func helper() error {
	panic("never called")
}
`
	if bad := PortPanics([]SourceFile{{Name: "port.go", Src: []byte(unused)}}, map[string]bool{"Parse": true}); len(bad) != 0 {
		t.Fatalf("an uncalled function value reached a panic: %+v", bad)
	}
}
