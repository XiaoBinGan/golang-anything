package coverage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadReportsLinesAndFunctions(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "coverage.json"), []byte(`{"covered":2,"total":3,"percent":66.7,"measured":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte(`{"fn":"f","args":[1],"ok":2}`+"\n"+`{"fn":"f","args":[2],"ok":4}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Lines.Measured || len(r.Functions) != 1 || r.Functions[0].Cases != 2 {
		t.Fatalf("report = %+v", r)
	}
}

func TestLoadRejectsInconsistentCoverage(t *testing.T) {
	bad := []string{
		`{"covered":4,"total":3,"percent":100,"measured":true}`,
		`{"covered":-1,"total":3,"percent":0,"measured":true}`,
		`{"covered":1,"total":3,"percent":150,"measured":true}`,
		`{"covered":1,"total":3,"percent":50,"measured":true}`,
		`{"covered":0,"total":0,"percent":12,"measured":true}`,
	}
	for _, raw := range bad {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "coverage.json"), []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(dir); err == nil {
			t.Errorf("Load accepted inconsistent coverage %s", raw)
		}
	}
}

func TestValidateAcceptsRoundedPercent(t *testing.T) {
	for _, l := range []Line{
		{Covered: 2, Total: 3, Percent: 66.7, Measured: true},
		{Covered: 21, Total: 21, Percent: 100, Measured: true},
		{Covered: 0, Total: 0, Percent: 0},
	} {
		if err := Validate(l); err != nil {
			t.Errorf("Validate(%+v) = %v", l, err)
		}
	}
}
