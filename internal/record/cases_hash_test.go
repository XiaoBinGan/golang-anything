package record

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestUpdateCasesHashRefreshesRecordedFrom(t *testing.T) {
	dir := t.TempDir()
	casesPath := filepath.Join(dir, "cases.jsonl")
	if err := os.WriteFile(casesPath, []byte("{\"fn\":\"f\",\"args\":[],\"ok\":1}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	metaPath := filepath.Join(dir, "recorded-from.json")
	if err := os.WriteFile(metaPath, []byte(`{"unit":"u.ts","sha256":"abc","throws":2}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := UpdateCasesHash(dir); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	var meta struct {
		Unit        string `json:"unit"`
		SHA256      string `json:"sha256"`
		Throws      int    `json:"throws"`
		CasesSHA256 string `json:"cases_sha256"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	want, err := FingerprintOf(casesPath)
	if err != nil {
		t.Fatal(err)
	}
	if meta.CasesSHA256 != want || meta.SHA256 != "abc" || meta.Throws != 2 || meta.Unit != "u.ts" {
		t.Errorf("meta = %+v, want cases_sha256 %q and preserved fields", meta, want)
	}
}
