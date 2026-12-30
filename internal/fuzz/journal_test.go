package fuzz

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

func TestJournalCallsClassifiesCallsAndSkipsAlreadySeen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "shadow.jsonl")
	lines := []string{
		"\uFEFF" + `{"fn":"count","args":["fresh"],"want":0,"got":1,"why":"differs"}`,
		"",
		`{"fn":"count","args":["recorded"]}`,
		`{"fn":"count","args":["fresh"]}`,
		`{"fn":"count","args":["also fresh",{"nested":true}]}`,
		`{"fn":"gone","args":[]}`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{
		"count|[\"recorded\"]": true,
	}
	got, counts, err := journalCalls(path, map[string]bool{"count": true}, seen)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Fn != "count" || got[0].Args[0] != "fresh" || got[1].Args[0] != "also fresh" {
		t.Fatalf("new journal calls = %+v, want fresh and also fresh", got)
	}
	if counts.Lines != 5 || counts.New != 2 || counts.NotPorted != 1 || counts.Repeated != 2 {
		t.Fatalf("counts = %+v, want 5 lines, 2 new, 1 not ported and 2 repeated", counts)
	}
	if counts.Path != path {
		t.Fatalf("counts.Path = %q, want %q", counts.Path, path)
	}
	if !seen[`count|["fresh"]`] || !seen[`count|["also fresh",{"nested":true}]`] {
		t.Fatalf("new calls were not marked seen: %v", seen)
	}
}

func TestJournalCallsRejectsBadLinesWithTheirLocation(t *testing.T) {
	for _, tc := range []struct {
		name string
		line string
		want string
	}{
		{"not json", `{"fn":`, "not a JSON line"},
		{"missing fn", `{"args":[]}`, `"fn" is missing`},
		{"missing args", `{"fn":"count"}`, `"args" must be an array`},
		{"args object", `{"fn":"count","args":{"a":1}}`, `"args" must be an array`},
		{"args null", `{"fn":"count","args":null}`, `"args" must be an array`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "shadow.jsonl")
			if err := os.WriteFile(path, []byte("\n"+tc.line+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			_, _, err := journalCalls(path, map[string]bool{"count": true}, map[string]bool{})
			if err == nil {
				t.Fatal("malformed journal line was accepted")
			}
			if !strings.Contains(err.Error(), path+":2:") || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want location %s:2 and %q", err, path, tc.want)
			}
		})
	}
}

// A shadow journal is replayed as a fixed input list: existing and duplicate calls are counted but
// not sent to either side, calls of unported functions are skipped, and the original still has to
// reproduce its answer before the port is compared.
func TestRunReplaysAJournalAndReportsWhatBecameOfEachCall(t *testing.T) {
	for _, tool := range []string{"node", "sh", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is needed for the sample fixture: %v", tool, err)
		}
	}
	root := copySampleFixture(t)
	crate := filepath.Join(root, "testdata", "sample", "port-rs")
	recording := filepath.Join(crate, "cases.jsonl")
	before, err := os.ReadFile(recording)
	if err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(crate, "shadow.jsonl")
	body := strings.Join([]string{
		`{"at":"2026-01-01T00:00:00Z","fn":"count","args":[""],"want":0,"got":0,"why":"already recorded"}`,
		`{"fn":"not-ported","args":[]}`,
		`{"fn":"count","args":["a journal only input"]}`,
		`{"fn":"count","args":["a journal only input"]}`,
	}, "\n") + "\n"
	if err := os.WriteFile(journal, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Run(Options{CrateDir: crate, Journal: journal})
	if err != nil {
		t.Fatal(err)
	}
	if res.Seed != 0 || res.Rounds != 0 || res.Calls != 1 || res.Matched != 1 || res.Kept != 0 || len(res.Mismatch) != 0 {
		t.Fatalf("result = %+v, want one matching journal replay with no seed or generated round", res)
	}
	j := res.Journal
	if j == nil || j.Path != journal || j.Lines != 4 || j.New != 1 || j.NotPorted != 1 || j.Repeated != 2 ||
		j.NotRecorded != 0 || j.Nondeterministic != 0 {
		t.Fatalf("journal counts = %+v", j)
	}
	after, err := os.ReadFile(recording)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("a journal replay without --keep changed the recording")
	}
	text := strings.Join(JournalLines(res), "\n")
	for _, want := range []string{
		"4 lines, 1 call new to the recording (2 already recorded or repeated, 1 of functions not ported)",
		"1/1 reproducible calls match the port",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("journal summary lacks %q:\n%s", want, text)
		}
	}
	if JournalLines(Result{}) != nil {
		t.Error("a generated run must not produce a journal summary")
	}
}

func TestRunJournalNeverKeepsNondeterministicOriginalAnswers(t *testing.T) {
	for _, tool := range []string{"node", "sh", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is needed for the sample fixture: %v", tool, err)
		}
	}
	root := copySampleFixture(t)
	crate := filepath.Join(root, "testdata", "sample", "port-rs")
	recording := filepath.Join(crate, "cases.jsonl")
	before, err := os.ReadFile(recording)
	if err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(root, "testdata", "sample", "src", "text.ts")
	counter := filepath.Join(root, "journal-calls.txt")
	source, err := os.ReadFile(unit)
	if err != nil {
		t.Fatal(err)
	}
	oldCount := "export function count(text: string): number {\n" +
		"  let n = 0\n" +
		"  for (let i = 0; i < text.length; i++) {\n" +
		"    if (text[i] === ' ') n++\n" +
		"  }\n" +
		"  return n\n" +
		"}"
	quotedCounter, err := json.Marshal(counter)
	if err != nil {
		t.Fatal(err)
	}
	newCount := "import { existsSync, readFileSync, writeFileSync } from 'node:fs'\n\n" +
		"export function count(text: string): number {\n" +
		"  const path = " + string(quotedCounter) + "\n" +
		"  const n = existsSync(path) ? Number(readFileSync(path, 'utf8')) : 0\n" +
		"  writeFileSync(path, String(n + 1))\n" +
		"  return n\n" +
		"}"
	if !strings.Contains(string(source), oldCount) {
		t.Fatal("sample unit no longer contains the count function")
	}
	if err := os.WriteFile(unit, []byte(strings.Replace(string(source), oldCount, newCount, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(crate, "shadow.jsonl")
	if err := os.WriteFile(journal, []byte(`{"fn":"count","args":["__journal_nondeterministic__"]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Run(Options{CrateDir: crate, Journal: journal, Keep: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Calls != 0 || res.Matched != 0 || res.Nondeterministic != 1 || res.Dropped != 0 || res.Kept != 0 || len(res.Mismatch) != 0 {
		t.Fatalf("result = %+v, want one nondeterministic journal call, no comparison and nothing kept", res)
	}
	if res.Journal == nil || res.Journal.New != 1 || res.Journal.Nondeterministic != 1 || res.Journal.NotRecorded != 0 {
		t.Fatalf("journal counts = %+v", res.Journal)
	}
	after, err := os.ReadFile(recording)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("a nondeterministic journal call was written to the recording")
	}
	rawCounter, err := os.ReadFile(counter)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(rawCounter)); got != "2" {
		t.Fatalf("the original answered %s calls, want two observations", got)
	}
}

func TestRunJournalKeepsOnlyFailingCalls(t *testing.T) {
	for _, tool := range []string{"node", "sh", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is needed for the sample fixture: %v", tool, err)
		}
	}
	root := copySampleFixture(t)
	crate := filepath.Join(root, "testdata", "sample", "port-rs")
	port := filepath.Join(crate, "port.go")
	source, err := os.ReadFile(port)
	if err != nil {
		t.Fatal(err)
	}
	const right = "return float64(n), nil"
	if strings.Count(string(source), right) != 1 {
		t.Fatal("sample port no longer has one count return to change")
	}
	if err := os.WriteFile(port, []byte(strings.Replace(string(source), right, "return float64(n + 1000), nil", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(crate, "shadow.jsonl")
	if err := os.WriteFile(journal, []byte(`{"fn":"count","args":["__journal_mismatch__"]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Run(Options{CrateDir: crate, Journal: journal, Keep: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Calls != 1 || res.Matched != 0 || res.Kept != 1 || len(res.Mismatch) != 1 {
		t.Fatalf("result = %+v, want one compared mismatch that was kept", res)
	}
	if res.Journal == nil || res.Journal.New != 1 || res.Journal.NotRecorded != 0 || res.Journal.Nondeterministic != 0 {
		t.Fatalf("journal counts = %+v", res.Journal)
	}
	recording, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range recording {
		if c.Fn == "count" && len(c.Args) == 1 && c.Args[0] == "__journal_mismatch__" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("the failing journal call was not appended to cases.jsonl")
	}
}

func TestJournalConflictsWithGeneratedRunOptions(t *testing.T) {
	for _, opts := range []Options{
		{Journal: "shadow.jsonl", Seed: 7},
		{Journal: "shadow.jsonl", Generator: []string{"sh", "-c", "true"}},
		{Journal: "shadow.jsonl", TimeBudget: 1},
	} {
		opts.CrateDir = t.TempDir()
		if _, err := Run(opts); err == nil || !strings.Contains(err.Error(), "takes no `--generator`, `--seed` or `--time`") {
			t.Errorf("Run(%+v) error = %v, want the journal option conflict", opts, err)
		}
	}
}

func TestRunJournalWithNoNewCallsNeedsNoRunner(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"),
		[]byte(`{"unit":"src/a.ts","exports":[{"name":"count","params":["string"]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"),
		[]byte(`{"fn":"count","args":["old"],"ok":1}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(dir, "shadow.jsonl")
	body := `{"fn":"count","args":["old"]}` + "\n" + `{"fn":"gone","args":[]}` + "\n"
	if err := os.WriteFile(journal, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Run(Options{CrateDir: dir, Journal: journal})
	if err != nil {
		t.Fatal(err)
	}
	if res.Seed != 0 || res.Rounds != 0 || res.Calls != 0 {
		t.Fatalf("result = %+v, want a fixed replay with nothing to run", res)
	}
	if res.Journal == nil || res.Journal.New != 0 || res.Journal.Repeated != 1 || res.Journal.NotPorted != 1 || res.Journal.Lines != 2 {
		t.Fatalf("journal counts = %+v, want 1 recorded repeat and 1 unported call", res.Journal)
	}
}

func TestJournalCallsCarriesKeywordArgumentsAndOrigin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shadow.jsonl")
	body := "{\"fn\":\"pick\",\"args\":[true],\"kwargs\":{\"a\":1},\"want\":0,\"got\":1}\n" +
		"{\"fn\":\"pick\",\"args\":[true],\"kwargs\":{}}\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	calls, counts, err := journalCalls(path, map[string]bool{"pick": true}, map[string]bool{})
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || counts.Lines != 2 || counts.New != 2 {
		t.Fatalf("calls=%+v counts=%+v, want two new calls", calls, counts)
	}
	if got := calls[0].Kwargs["a"]; got != float64(1) {
		t.Fatalf("kwargs = %v, want a=1", calls[0].Kwargs)
	}
	if len(calls[1].Kwargs) != 0 {
		t.Fatalf("empty kwargs should stay omitted, got %v", calls[1].Kwargs)
	}
	var from struct {
		Source string `json:"source"`
		File   string `json:"file"`
		Line   int    `json:"line"`
	}
	if err := json.Unmarshal(calls[0].From, &from); err != nil {
		t.Fatal(err)
	}
	if from.Source != "shadow" || from.File != path || from.Line != 1 {
		t.Fatalf("from = %+v, want shadow at %s:1", from, path)
	}
}
