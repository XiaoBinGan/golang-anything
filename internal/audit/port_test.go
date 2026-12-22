package audit

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const gateEntryVersion = "1.0.0"

func testGateEntry() Entry {
	return Entry{Command: "gate", Change: "gate", Version: gateEntryVersion}
}

func TestTornLineIsClosedBeforeTheNextEntryAndReadSkipsIt(t *testing.T) {
	dir := t.TempDir()
	entry := testGateEntry()
	if err := AppendEntry(dir, entry); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, File)
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text = append(text, []byte(`{"time":`)...)
	if err := os.WriteFile(path, text, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := AppendEntry(dir, entry); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(after, text) {
		t.Fatalf("append changed bytes already in the file:\n%s", after)
	}
	log, err := ReadLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(log.Entries, []Entry{entry, entry}) {
		t.Fatalf("entries = %#v", log.Entries)
	}
	if log.Unreadable != 1 {
		t.Fatalf("unreadable = %d, want 1", log.Unreadable)
	}
}

func TestLineCutInsideACharacterIsOneUnreadableLineNotADeadLog(t *testing.T) {
	dir := t.TempDir()
	entry := testGateEntry()
	if err := AppendEntry(dir, entry); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, File)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// What a write cut short by a crash leaves: the last line stops inside é (0xc3 0xa9).
	data = append(data, []byte(`{"time":"2026-12-06T10:00:01Z","command":"enable","change":"on","crate_dir":"rust/caf`)...)
	data = append(data, 0xc3)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	log, err := ReadLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(log.Entries) != 1 || log.Unreadable != 1 {
		t.Fatalf("entries=%d unreadable=%d", len(log.Entries), log.Unreadable)
	}
	if err := AppendEntry(dir, entry); err != nil {
		t.Fatal(err)
	}
	after, err := ReadLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after.Entries, []Entry{entry, entry}) {
		t.Fatalf("entries after append = %#v", after.Entries)
	}
	if after.Unreadable != 1 {
		t.Fatalf("unreadable after append = %d, want 1", after.Unreadable)
	}
}

func TestAuditLogWithAUTF8BOMKeepsItsFirstEntry(t *testing.T) {
	dir := t.TempDir()
	entry := testGateEntry()
	if err := AppendEntry(dir, entry); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, File)
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	withBOM := append([]byte{0xef, 0xbb, 0xbf}, body...)
	if err := os.WriteFile(path, withBOM, 0o644); err != nil {
		t.Fatal(err)
	}
	log, err := ReadLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(log.Entries, []Entry{entry}) || log.Unreadable != 0 {
		t.Fatalf("entries=%#v unreadable=%d", log.Entries, log.Unreadable)
	}
}

func TestCommitThatIsNotASCIIIsShownWithoutAPanic(t *testing.T) {
	log := Log{
		File: File,
		Entries: []Entry{{
			Change: "gate",
			Commit: "aaaaaaaaaaa€bbb",
		}},
	}
	if got := Text(log); !strings.Contains(got, "commit aaaaaaaaaaa€\n") {
		t.Fatalf("Text = %q", got)
	}
}

func TestGateEntriesNameFailedChecksAndCountCases(t *testing.T) {
	failed := Entry{
		Change: "gate",
		Cases:  &Count{Matched: 880, Total: 900},
		Gate: &GateResult{
			Passed:       false,
			ChecksPassed: 12,
			Checks:       14,
			Failed:       []string{"behavior", "literals"},
		},
	}
	const want = "gate FAILED (behavior, literals), 12/14 checks, 880/900 cases"
	if got := Summary(failed); got != want {
		t.Fatalf("Summary = %q, want %q", got, want)
	}
	raw, err := json.Marshal(failed)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	gate, ok := decoded["gate"].(map[string]any)
	if !ok {
		t.Fatalf("gate missing in %s", raw)
	}
	if !reflect.DeepEqual(gate["failed"], []any{"behavior", "literals"}) {
		t.Fatalf("gate.failed = %#v", gate["failed"])
	}
	cases, ok := decoded["cases"].(map[string]any)
	if !ok {
		t.Fatalf("cases missing in %s", raw)
	}
	if cases["matched"] != float64(880) || cases["total"] != float64(900) {
		t.Fatalf("cases = %#v", cases)
	}
	if _, ok := decoded["forced"]; ok {
		t.Fatalf("forced should be omitted when false: %s", raw)
	}
}

func TestCountOfOneReadsCheckAndCaseInTheSingular(t *testing.T) {
	cases := &Count{Matched: 1, Total: 1}
	passed := Entry{
		Time:    "2026-01-01T00:00:00Z",
		Command: "gate",
		Change:  "gate",
		Cases:   cases,
		Gate: &GateResult{
			Passed:       true,
			ChecksPassed: 1,
			Checks:       1,
		},
	}
	if got, want := Summary(passed), "gate passed, 1/1 check, 1/1 case"; got != want {
		t.Fatalf("Summary = %q, want %q", got, want)
	}
	log := Log{File: File, Entries: []Entry{passed}}
	if got, want := strings.SplitN(Text(log), "\n", 2)[0],
		"2026-01-01T00:00:00Z  gate  rust/app  gate passed, 1/1 check, 1/1 case"; got != want {
		t.Fatalf("Text first line = %q, want %q", got, want)
	}

	failed := passed
	failed.Gate = &GateResult{
		Passed:       false,
		ChecksPassed: 0,
		Checks:       1,
		Failed:       []string{"behavior"},
	}
	if got, want := Summary(failed), "gate FAILED (behavior), 0/1 check, 1/1 case"; got != want {
		t.Fatalf("Summary = %q, want %q", got, want)
	}

	on := Entry{Change: "on", Files: []string{"a.py"}, Cases: cases}
	if got, want := Summary(on), "switched on, 1/1 case matches"; got != want {
		t.Fatalf("Summary = %q, want %q", got, want)
	}
	some := on
	some.Cases = &Count{Matched: 1, Total: 2}
	if got, want := Summary(some), "switched on, 1/2 cases match"; got != want {
		t.Fatalf("Summary = %q, want %q", got, want)
	}
}

func TestDisableWithMissingExportsDoesNotClaimAnAlreadyDisabledUnit(t *testing.T) {
	entry := Entry{Change: "off", Notes: []string{"export file is missing"}}
	if got, want := Summary(entry), "disable incomplete (no files changed)"; got != want {
		t.Fatalf("Summary = %q, want %q", got, want)
	}
	entry.Files = []string{"kept.py"}
	if got := Summary(entry); !strings.HasPrefix(got, "disable changed files") {
		t.Fatalf("Summary = %q", got)
	}
	entry.Notes = nil
	if got, want := Summary(entry), "switched off"; got != want {
		t.Fatalf("Summary = %q, want %q", got, want)
	}
}

func TestForcedSwitchSaysSo(t *testing.T) {
	on := Entry{
		Change:   "on",
		CrateDir: "rust/a-rs",
		// A switch that wrote nothing is "already on"; this one wrote the unit's file.
		Files:  []string{"a.py"},
		Forced: true,
		Cases:  &Count{Matched: 7, Total: 10},
	}
	if got, want := Summary(on), "switched on, FORCED, last diff 7/10"; got != want {
		t.Fatalf("Summary = %q, want %q", got, want)
	}
	again := on
	again.Files = nil
	if got, want := Summary(again), "switched on (it was already on)"; got != want {
		t.Fatalf("Summary = %q, want %q", got, want)
	}
}

func TestLiftSummaryUsesSingularForOneUnit(t *testing.T) {
	one := Entry{
		Change: "lift",
		Units:  []string{"src/a.ts"},
		Cases:  &Count{Matched: 1, Total: 1},
	}
	if got, want := Summary(one), "lifted to pure Rust (1 unit), replay 1/1"; got != want {
		t.Fatalf("Summary = %q, want %q", got, want)
	}
	two := Entry{Change: "lift", Units: []string{"src/a.ts", "src/b.ts"}}
	if got, want := Summary(two), "lifted to pure Rust (2 units)"; got != want {
		t.Fatalf("Summary = %q, want %q", got, want)
	}
}

func TestTextDistinguishesEmptyLogFromOnlyUnreadableLines(t *testing.T) {
	empty := Log{File: File, Entries: []Entry{}}
	if got, want := Text(empty), "No changes logged yet in work/audit.jsonl.\n"; got != want {
		t.Fatalf("Text = %q, want %q", got, want)
	}

	oneBad := Log{File: File, Unreadable: 1}
	if got, want := Text(oneBad), "No entry in work/audit.jsonl could be read: 1 line was skipped.\n"; got != want {
		t.Fatalf("Text = %q, want %q", got, want)
	}
	twoBad := Log{File: File, Unreadable: 2}
	if got, want := Text(twoBad), "No entry in work/audit.jsonl could be read: 2 lines were skipped.\n"; got != want {
		t.Fatalf("Text = %q, want %q", got, want)
	}

	mixed := Log{
		File: File,
		Entries: []Entry{{
			Time:    "2026-01-01T00:00:00Z",
			Command: "gate",
			Change:  "gate",
			Version: gateEntryVersion,
		}},
		Unreadable: 1,
	}
	if got := Text(mixed); !strings.HasSuffix(got,
		"1 line in work/audit.jsonl could not be read and was skipped.\n") {
		t.Fatalf("Text = %q", got)
	}
}

func TestReadLogMissingFileIsEmptyAndMissingRootIsAnError(t *testing.T) {
	dir := t.TempDir()
	log, err := ReadLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(log.Entries) != 0 || log.Unreadable != 0 {
		t.Fatalf("log = %#v", log)
	}
	canonical, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(canonical, File); log.File != want {
		t.Fatalf("file = %q, want %q", log.File, want)
	}
	missing := filepath.Join(dir, "missing")
	if _, err := ReadLog(missing); err == nil || !strings.Contains(err.Error(), "no folder") {
		t.Fatalf("missing root error = %v", err)
	}
}

func TestReadLogCountsLinesThatAreNotEntries(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	valid := `{"time":"2026-01-01T00:00:00Z","command":"gate","change":"gate","version":"1.0.0","cases":{"matched":1,"total":2}}`
	contents := strings.Join([]string{
		valid,
		`null`,
		`{}`,
		`{"time":"2026-01-01T00:00:00Z","command":"gate","change":"gate","version":null}`,
		`{"time":"2026-01-01T00:00:00Z","command":"gate","change":"gate","version":"1.0.0","cases":{"matched":1}}`,
		`{"time":"2026-01-01T00:00:00Z","command":"gate","change":"gate","version":"1.0.0","gate":{"passed":true}}`,
		`{"at":"2026-01-01T00:00:00Z","command":"enable","crate":"c","result":"ok"}`,
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(dir, File), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
	log, err := ReadLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(log.Entries) != 1 || log.Entries[0].Cases == nil ||
		log.Entries[0].Cases.Matched != 1 || log.Entries[0].Cases.Total != 2 {
		t.Fatalf("entries = %#v", log.Entries)
	}
	if log.Unreadable != 6 {
		t.Fatalf("unreadable = %d, want 6", log.Unreadable)
	}
}
