package recording

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCoverageLineCountsOneLineInTheSingular(t *testing.T) {
	cases := []struct{ text, want string }{
		{`{"lines":1,"reached":1}`, "the recorded cases ran 1 of the original's 1 line (100%)"},
		{`{"lines":4,"reached":3}`, "the recorded cases ran 3 of the original's 4 lines (75%)"},
	}
	for _, c := range cases {
		got, ok := CoverageLine(object(t, c.text))
		if !ok || got != c.want {
			t.Errorf("CoverageLine(%s) = %q, %v; want %q, true", c.text, got, ok, c.want)
		}
	}
}

func TestCoverageLineCountsOneMoreFileInTheSingular(t *testing.T) {
	line := func(n int) string {
		files := make([]any, 0, n)
		for i := 1; i <= n; i++ {
			files = append(files, map[string]any{
				"file": "src/f" + string(rune('0'+i)) + ".ts", "lines": 10, "reached": 9, "missed": "3",
			})
		}
		got, ok := CoverageLine(map[string]any{"lines": 10 * n, "reached": 9 * n, "files": files})
		if !ok {
			t.Fatalf("CoverageLine(%d files) reported no line", n)
		}
		return got
	}
	if five := line(5); !strings.Contains(five, "; 1 more file, listed in recorded-from.json") {
		t.Errorf("5 files line = %q, want singular '1 more file'", five)
	}
	if six := line(6); !strings.Contains(six, "; 2 more files, listed in recorded-from.json") {
		t.Errorf("6 files line = %q, want plural '2 more files'", six)
	}
}

func TestAShareJustUnderFullNeverReadsAs100Percent(t *testing.T) {
	cases := []struct {
		reached, lines uint64
		want           string
	}{
		{1000, 1000, "100%"},
		{999, 1000, "99%"},
		{1999, 2000, "99%"},
		{1, 3, "33%"},
		{0, 10, "0%"},
		{5, 0, "100%"},
		{math.MaxUint64 - 1, math.MaxUint64, "99%"},
	}
	for _, c := range cases {
		if got := percent(c.reached, c.lines); got != c.want {
			t.Errorf("percent(%d, %d) = %q, want %q", c.reached, c.lines, got, c.want)
		}
	}
}

func TestCoverageLineOrdersByMissingLinesAndCapsTheList(t *testing.T) {
	coverage := object(t, `{
		"lines": 40, "reached": 20,
		"files": [
			{"file":"src/a.ts","lines":10,"reached":7,"missed":"3-4"},
			{"file":"src/b.ts","lines":10,"reached":9,"missed":"7"},
			{"file":"src/c.ts","lines":10,"reached":6,"missed":"1"},
			{"file":"src/d.ts","lines":10,"reached":9,"missed":"8"},
			{"missed":"9"},
			{"file":"src/e.ts","lines":10,"reached":10,"missed":""},
			{"file":"src/f.ts","missed":"5"}
		]
	}`)
	got, ok := CoverageLine(coverage)
	if !ok {
		t.Fatal("CoverageLine reported no line")
	}
	want := "the recorded cases ran 20 of the original's 40 lines (50%); never ran: " +
		"src/c.ts: 1; src/a.ts: 3-4; src/b.ts: 7; src/d.ts: 8; " +
		"2 more files, listed in recorded-from.json " +
		"(add inputs that reach them, e.g. `record --from-tests`)"
	if got != want {
		t.Errorf("CoverageLine =\n%q\nwant\n%q", got, want)
	}
}

func TestCoverageLineRejectsMissingOrNonIntegerCounts(t *testing.T) {
	for _, text := range []string{
		`{}`,
		`{"lines":0,"reached":0}`,
		`{"lines":5}`,
		`{"reached":5}`,
		`{"lines":5.0,"reached":5}`,
		`{"lines":-1,"reached":0}`,
		`{"lines":5,"reached":"0"}`,
	} {
		if got, ok := CoverageLine(object(t, text)); ok {
			t.Errorf("CoverageLine(%s) = %q, true; want false", text, got)
		}
	}
	if got, ok := CoverageLine(nil); ok {
		t.Errorf("CoverageLine(nil) = %q, true; want false", got)
	}
	// A missing files list is fine; counts are what the line is built from.
	got, ok := CoverageLine(object(t, `{"lines":2,"reached":2,"files":"not a list"}`))
	if !ok || got != "the recorded cases ran 2 of the original's 2 lines (100%)" {
		t.Errorf("CoverageLine without files = %q, %v", got, ok)
	}
}

func TestSavedCoverageReadsTheRecordedFromObject(t *testing.T) {
	dir := t.TempDir()
	body := `{"unit":"mod","coverage":{"lines":3,"reached":2,` +
		`"files":[{"file":"mod.js","lines":3,"reached":2,"missed":"3"}]}}`
	if err := os.WriteFile(filepath.Join(dir, RecordedFromFile), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	coverage, ok := SavedCoverage(dir)
	if !ok {
		t.Fatal("SavedCoverage found no coverage object")
	}
	if _, ok := coverage["lines"].(json.Number); !ok {
		t.Errorf("coverage lines is %T, want json.Number to keep integer precision", coverage["lines"])
	}
	got, ok := CoverageLine(coverage)
	want := "the recorded cases ran 2 of the original's 3 lines (66%); never ran: mod.js: 3 " +
		"(add inputs that reach them, e.g. `record --from-tests`)"
	if !ok || got != want {
		t.Errorf("CoverageLine(saved) = %q, %v; want %q, true", got, ok, want)
	}
}

func TestSavedCoverageKeepsFullU64Precision(t *testing.T) {
	dir := t.TempDir()
	body := `{"coverage":{"lines":18446744073709551615,"reached":18446744073709551614}}`
	if err := os.WriteFile(filepath.Join(dir, RecordedFromFile), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	coverage, ok := SavedCoverage(dir)
	if !ok {
		t.Fatal("SavedCoverage found no coverage object")
	}
	got, ok := CoverageLine(coverage)
	want := "the recorded cases ran 18446744073709551614 of the original's 18446744073709551615 lines (99%)"
	if !ok || got != want {
		t.Errorf("CoverageLine(saved) = %q, %v; want %q, true", got, ok, want)
	}
}

func TestSavedCoverageRejectsWhatIsNotACoverageObject(t *testing.T) {
	dir := t.TempDir()
	if _, ok := SavedCoverage(dir); ok {
		t.Error("SavedCoverage found coverage in an empty directory")
	}
	for _, body := range []string{
		``,
		`{`,
		`{}`,
		`{"coverage":null}`,
		`{"coverage":[]}`,
		`{"coverage":"lines"}`,
		`{"coverage":3}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, RecordedFromFile), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if got, ok := SavedCoverage(dir); ok {
			t.Errorf("SavedCoverage(%q) = %v, true; want false", body, got)
		}
	}
}
