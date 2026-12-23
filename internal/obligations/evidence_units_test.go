package obligations

import (
	"reflect"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

func evidenceUnitCasesFromLines(t *testing.T, lines ...string) []evidenceUnitCase {
	t.Helper()
	text := strings.Join(lines, "\n")
	cases := parseEvidenceUnitCases(text)
	if len(cases) != len(lines) {
		t.Fatalf("parsed %d cases from %d JSON object lines", len(cases), len(lines))
	}
	for i, unitCase := range cases {
		if unitCase.Line != i+1 {
			t.Fatalf("case %d has line %d", i, unitCase.Line)
		}
	}
	return cases
}

func TestEvidenceUnitFunctionCasesNeedAValidOutcome(t *testing.T) {
	cases := evidenceUnitCasesFromLines(t,
		`{"fn":"f","args":[],"ok":1}`,
		`{"fn":"f","args":[]}`,
		`{"fn":"g","args":[],"ok":1}`,
		`{"fn":"f","args":[],"error":"x"}`,
		`{"fn":"f","args":[],"ok":1,"error":"x"}`,
	)
	if got, want := evidenceUnitFnCaseLines(cases, "f"), []int{1, 4}; !reflect.DeepEqual(got, want) {
		t.Fatalf("f case lines = %v, want %v", got, want)
	}
	if got, want := evidenceUnitFnCaseLines(cases, "missing"), []int{}; !reflect.DeepEqual(got, want) {
		t.Fatalf("missing function case lines = %v, want %v", got, want)
	}
}

func TestEvidenceUnitClassCasesIncludeAThrowingConstructor(t *testing.T) {
	cases := evidenceUnitCasesFromLines(t,
		`{"class":"C","ctor":[],"calls":[],"results":[{"ok":true}]}`,
		`{"class":"C","ctor":[],"calls":[]}`,
		`{"class":"D","ctor":[],"calls":[],"results":[{"ok":true}]}`,
		`{"class":"C","ctor":[],"calls":[{"method":"a","args":[]}],"results":[{"error":"ctor failed"}]}`,
		`{"class":"C","ctor":[],"calls":[{"method":"a","args":[]}],"results":[{"ok":true}]}`,
	)
	if got, want := evidenceUnitClassCaseLines(cases, "C"), []int{1, 4}; !reflect.DeepEqual(got, want) {
		t.Fatalf("C case lines = %v, want %v", got, want)
	}
}

func TestEvidenceUnitMethodCasesSplitAlignedAndOff(t *testing.T) {
	cases := evidenceUnitCasesFromLines(t,
		`{"class":"C","ctor":[],"calls":[{"method":"a","args":[]}],"results":[{"ok":true},{"ok":1}]}`,
		`{"class":"C","ctor":[],"calls":[{"method":"a","args":[]}],"results":[{"error":"ctor failed"}]}`,
		`{"class":"C","ctor":[],"calls":[{"method":"b","args":[]}],"results":[{"ok":true},{"ok":1}]}`,
		`{"class":"C","ctor":[],"calls":[{"method":"C.a","args":[]}],"results":[{"ok":true},{"ok":1}]}`,
		`{"class":"C","ctor":[],"calls":[{"method":"a","args":[]}],"results":[{"ok":true},{}]}`,
		`{"class":"D","ctor":[],"calls":[{"method":"a","args":[]}],"results":[{"ok":true},{"ok":1}]}`,
	)
	aligned, off := evidenceUnitMethodCaseLines(cases, "C", "a", "C.a")
	if want := []int{1, 4}; !reflect.DeepEqual(aligned, want) {
		t.Fatalf("aligned lines = %v, want %v", aligned, want)
	}
	if want := []int{2}; !reflect.DeepEqual(off, want) {
		t.Fatalf("off lines = %v, want %v", off, want)
	}
	aligned, off = evidenceUnitMethodCaseLines(cases, "C", "missing", "C.missing")
	if len(aligned) != 0 || len(off) != 0 {
		t.Fatalf("missing method = %v, %v", aligned, off)
	}
}

func TestEvidenceUnitExportsWithoutCase(t *testing.T) {
	manifest := evidenceUnitManifest{
		Exports: []ts.ExportedFn{
			{Name: "f", File: `src\a.ts`},
			{Name: "covered", File: "src/a.ts"},
		},
		Classes: []ts.ExportedClass{
			{
				Name: "C",
				File: "src/a.ts",
				Methods: []ts.ExportedFn{
					{Name: "m"},
					{Name: "n"},
					{Name: "C.o"},
				},
			},
			{
				Name: "D",
				File: "src/b.ts",
				Methods: []ts.ExportedFn{
					{Name: "D.k"},
				},
			},
		},
	}
	cases := evidenceUnitCasesFromLines(t,
		`{"fn":"covered","args":[],"ok":1}`,
		`{"class":"C","ctor":[],"calls":[{"method":"m","args":[]}],"results":[{"ok":true},{"ok":1}]}`,
		`{"class":"C","ctor":[],"calls":[{"method":"o","args":[]}],"results":[{"error":"ctor failed"}]}`,
	)
	got := evidenceUnitExportsWithoutCase(manifest, cases)
	want := []evidenceUnitUncased{
		{ID: "export:src/a.ts#f", Name: "f"},
		{ID: "export:src/a.ts#C.n", Name: "C.n"},
		{ID: "export:src/a.ts#C.o", Name: "C.o"},
		{ID: "export:src/b.ts#D", Name: "D"},
		{ID: "export:src/b.ts#D.k", Name: "D.k"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("uncased exports = %#v, want %#v", got, want)
	}
}

func TestEvidenceUnitCallsAndAlignmentAreIndependent(t *testing.T) {
	caseValue := map[string]any{
		"class": "C", "ctor": []any{},
		"calls":   []any{map[string]any{"method": "C.a", "args": []any{}}},
		"results": []any{map[string]any{"error": "ctor failed"}},
	}
	if !evidenceUnitCalls(caseValue, "a", "C.a") {
		t.Fatal("full method name was not found")
	}
	if evidenceUnitCalls(caseValue, "b", "C.b") {
		t.Fatal("different method name matched")
	}
	if evidenceUnitAligned(caseValue) {
		t.Fatal("a throwing constructor was aligned")
	}
	if !evidenceUnitIsCall(caseValue, "class", "C") {
		t.Fatal("valid class case with a throwing constructor was not a case")
	}
	notCall := map[string]any{"class": "C", "calls": []any{}, "results": []any{}}
	if evidenceUnitAligned(notCall) || evidenceUnitIsCall(notCall, "class", "C") {
		t.Fatal("empty class results counted as a case")
	}
}
