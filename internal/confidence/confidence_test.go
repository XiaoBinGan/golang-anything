package confidence

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckSummarizesEvidence(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"exports":[{"name":"f","blocked":""},{"name":"g","blocked":"state"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte(`{"fn":"f","args":[1],"ok":2}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Check(dir)
	if err != nil || r.Exports != 1 || r.ExportsWithCases != 1 || r.Cases != 1 {
		t.Fatalf("report=%+v err=%v", r, err)
	}
}

func TestCheckRejectsInconsistentCoverage(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"exports":[{"name":"f","blocked":""}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte(`{"fn":"f","args":[1],"ok":2}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "coverage.json"), []byte(`{"covered":2,"total":3,"percent":99.9,"measured":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Check(dir); err == nil {
		t.Fatal("Check accepted a coverage percent that disagrees with covered/total")
	}
	if err := os.WriteFile(filepath.Join(dir, "coverage.json"), []byte(`{"covered":2`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Check(dir); err == nil {
		t.Fatal("Check accepted malformed coverage.json")
	}
}
