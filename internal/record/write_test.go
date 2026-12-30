package record

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLimitGeneratedCasesReplacesTheRecordingWhole(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cases.jsonl")
	before := "{\"fn\":\"f\",\"args\":[1],\"ok\":2}\n{\"fn\":\"f\",\"args\":[2],\"ok\":3}\n"
	if err := os.WriteFile(path, []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	opened := filepath.Join(dir, "opened.jsonl")
	if err := os.Link(path, opened); err != nil {
		t.Fatal(err)
	}
	list, err := limitGeneratedCases(path, 1)
	if err != nil {
		t.Fatalf("limitGeneratedCases: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("kept %d cases, want 1", len(list))
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "{\"fn\":\"f\",\"args\":[1],\"ok\":2}\n"
	if string(got) != want {
		t.Fatalf("limited cases.jsonl = %q, want %q", got, want)
	}
	got, err = os.ReadFile(opened)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != before {
		t.Fatalf("reader's file = %q, want the recording before the limit %q; the limit rewrote it in place", got, before)
	}
}
