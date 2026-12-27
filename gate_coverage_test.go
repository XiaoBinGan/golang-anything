package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/recording"
)

func TestGateCoverageDetailCarriesSavedCoverageLine(t *testing.T) {
	dir := t.TempDir()
	const coverage = `{"coverage":{"lines":4,"reached":3}}`
	if err := os.WriteFile(filepath.Join(dir, recording.RecordedFromFile), []byte(coverage), 0o644); err != nil {
		t.Fatal(err)
	}
	got := gateCoverageDetail(dir, "every export has a recorded case")
	want := "the recorded cases ran 3 of the original's 4 lines (75%); every export has a recorded case"
	if got != want {
		t.Fatalf("gateCoverageDetail = %q, want %q", got, want)
	}

	// A missing or malformed coverage object keeps the plain detail and adds no false line.
	empty := t.TempDir()
	if got := gateCoverageDetail(empty, "no recorded case for f: nothing proved it"); got != "no recorded case for f: nothing proved it" {
		t.Fatalf("missing coverage detail = %q", got)
	}
	if err := os.WriteFile(filepath.Join(empty, recording.RecordedFromFile), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := gateCoverageDetail(empty, "every export has a recorded case"); got != "every export has a recorded case" {
		t.Fatalf("malformed coverage detail = %q", got)
	}
}
