package restore

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPutBackReplacesTheRecordingWhole(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cases.jsonl")
	old := []byte("{\"fn\":\"f\",\"args\":[1],\"ok\":2}\n")
	fresh := []byte("{\"fn\":\"f\",\"args\":[2],\"ok\":3}\n")
	if err := os.WriteFile(path, old, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := SavePoint(dir); err != nil {
		t.Fatalf("SavePoint: %v", err)
	}
	if err := os.WriteFile(path, fresh, 0o644); err != nil {
		t.Fatal(err)
	}
	// A reader that opened the fuzz round's recording before recovery keeps
	// reading that file. Recovery must replace the path, not cut the old file
	// down in place under the reader.
	opened := filepath.Join(dir, "opened.jsonl")
	if err := os.Link(path, opened); err != nil {
		t.Fatal(err)
	}
	if _, err := PutBackLocked(dir); err != nil {
		t.Fatalf("PutBackLocked: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(old) {
		t.Fatalf("recovered cases.jsonl = %q, want %q", got, old)
	}
	got, err = os.ReadFile(opened)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(fresh) {
		t.Fatalf("reader's file = %q, want the fuzz recording %q; recovery modified it in place", got, fresh)
	}
}

func TestRecoverInterruptedCleansAStaleFinishedMarker(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, fuzzStateDir)
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := restoreFinished(dir)
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	msg, err := RecoverInterrupted(dir)
	if err != nil || msg != "" {
		t.Fatalf("RecoverInterrupted = %q, %v; want nothing to restore", msg, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("stale finished marker survived recovery: %v", err)
	}
}
