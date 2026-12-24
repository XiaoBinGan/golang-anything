package recording

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadLooseningCountsRecordedErrorsAndReportsThePolicy(t *testing.T) {
	dir := t.TempDir()
	cases := "\ufeff{\"fn\":\"f\",\"args\":[2],\"error\":\"bad\",\"error_type\":\"RangeError\"}\n" +
		"{\"fn\":\"f\",\"args\":[1],\"ok\":1}\n" +
		"{\"class\":\"C\",\"ctor\":[],\"calls\":[],\"results\":[{\"ok\":true},{\"error\":\"x\"}]}\n" +
		"{\"fn\":\"f\",\"args\":[],\"error\":\"trap\",\"error_type\":\"trap\"}\n"
	writeTestFile(t, filepath.Join(dir, CasesFile), cases)
	writeManifestSettings(t, dir, map[string]any{"language": "ts"})

	read := ReadLoosening(dir)
	if read.Messages || read.UncheckedMessages != 2 || read.TextCompared != 0 {
		t.Fatalf("ReadLoosening = %#v, want two errors matched by class only", read)
	}
	if read.Line() != "comparison: exact" {
		t.Fatalf("Line() = %q", read.Line())
	}
	line, ok := read.MessagesLine()
	if !ok || !strings.Contains(line, "2 recorded errors") || !strings.HasPrefix(line, "error messages not compared") {
		t.Fatalf("MessagesLine() = %q, %v", line, ok)
	}

	writeManifestSettings(t, dir, map[string]any{"language": "ts", "messages": true})
	read = ReadLoosening(dir)
	if !read.Messages || read.UncheckedMessages != 0 {
		t.Fatalf("ReadLoosening with messages = %#v", read)
	}
	if line, ok := read.MessagesLine(); ok {
		t.Fatalf("MessagesLine() = %q when every message is compared", line)
	}
}

func TestReadLooseningSplitsGoErrorTextByNoMessages(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, CasesFile),
		"{\"fn\":\"f\",\"args\":[2],\"error\":\"bad\"}\n"+
			"{\"fn\":\"f\",\"args\":[1],\"error\":\"worse\"}\n")
	writeManifestSettings(t, dir, map[string]any{"language": "go"})
	read := ReadLoosening(dir)
	if read.UncheckedMessages != 0 || read.TextCompared != 2 {
		t.Fatalf("Go without --no-messages = %#v, want both errors text-compared", read)
	}
	line, ok := read.MessagesLine()
	if !ok || !strings.HasPrefix(line, "error text compared: Go errors have no class") ||
		!strings.Contains(line, "2 recorded errors") {
		t.Fatalf("MessagesLine() = %q, %v", line, ok)
	}

	writeManifestSettings(t, dir, map[string]any{"language": "go", "no_messages": true})
	read = ReadLoosening(dir)
	if !read.ErrorsByOutcome || read.TextCompared != 0 || read.UncheckedMessages != 2 {
		t.Fatalf("Go with --no-messages = %#v, want two errors matched by outcome", read)
	}
	line, ok = read.MessagesLine()
	if !ok || !strings.Contains(line, "only have to fail in the port too") {
		t.Fatalf("MessagesLine() = %q, %v", line, ok)
	}
}

func TestLooseningLineNamesEveryLoosenedPolicy(t *testing.T) {
	tolerance := 0.5
	loosening := Loosening{
		FloatTolerance: &tolerance,
		IgnoreKeyOrder: true,
		KnownDiffs:     2,
		KnownFailures:  1,
		Dropped:        3,
	}
	got := loosening.Line()
	want := "comparison loosened: float tolerance 0.5, key order ignored, 2 known differences in " +
		"known-diffs.jsonl, 1 known failure in known-failures.txt, 3 inputs left out of the recording"
	if got != want {
		t.Fatalf("Line() = %q, want %q", got, want)
	}
	if (Loosening{}).Line() != "comparison: exact" || !(Loosening{}).IsExact() {
		t.Fatalf("zero Loosening is not exact: %q", (Loosening{}).Line())
	}
	if (Loosening{KnownDiffs: 1}).IsExact() {
		t.Fatal("known differences reported themselves exact")
	}
}

func TestReadLooseningCountsKnownFilesAndDroppedInputs(t *testing.T) {
	dir := t.TempDir()
	cases := "{\"fn\":\"f\",\"args\":[],\"ok\":1}\n"
	writeTestFile(t, filepath.Join(dir, CasesFile), cases)
	writeManifestSettings(t, dir, map[string]any{
		"language": "ts", "float_tolerance": 0.25, "ignore_key_order": true,
	})
	writeTestFile(t, filepath.Join(dir, KnownDiffsFile),
		"{\"fn\":\"f\",\"args\":[1],\"actual\":2,\"reason\":\"differs\"}\n\n"+
			"{\"fn\":\"g\",\"args\":[2],\"actual\":3,\"reason\":\"differs\"}\n")
	writeTestFile(t, filepath.Join(dir, "known-failures.txt"), "f 0123456789abcdef\n")
	saved, _ := json.Marshal(map[string]any{"dropped": 4})
	writeTestFile(t, filepath.Join(dir, RecordedFromFile), string(saved))

	read := ReadLoosening(dir)
	if read.FloatTolerance == nil || *read.FloatTolerance != 0.25 || !read.IgnoreKeyOrder {
		t.Fatalf("settings not read: %#v", read)
	}
	if read.KnownDiffs != 2 || read.KnownFailures != 1 || read.Dropped != 4 {
		t.Fatalf("counts = diffs %d failures %d dropped %d; want 2, 1, 4",
			read.KnownDiffs, read.KnownFailures, read.Dropped)
	}
	if !strings.Contains(read.Line(), "comparison loosened: float tolerance 0.25, key order ignored") {
		t.Fatalf("Line() = %q", read.Line())
	}
}

func writeManifestSettings(t *testing.T, dir string, fields map[string]any) {
	t.Helper()
	data, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	writeTestFile(t, filepath.Join(dir, ManifestFile), string(data))
}

func TestLooseningSerializesWithUpstreamFieldNames(t *testing.T) {
	tolerance := 0.25
	raw, err := json.Marshal(Loosening{
		FloatTolerance: &tolerance, IgnoreKeyOrder: true, Messages: true,
		UncheckedMessages: 2, ErrorsByOutcome: true, TextCompared: 3,
		KnownDiffs: 4, KnownFailures: 5, Dropped: 6,
	})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		"float_tolerance", "ignore_key_order", "messages", "unchecked_messages",
		"errors_by_outcome", "text_compared", "known_diffs", "known_failures", "dropped",
	} {
		if _, ok := got[key]; !ok {
			t.Errorf("Loosening JSON has no %q: %s", key, raw)
		}
	}
	if _, ok := got["Language"]; ok {
		t.Errorf("Loosening JSON leaked the internal language field: %s", raw)
	}
}
