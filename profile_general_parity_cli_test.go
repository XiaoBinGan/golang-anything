package main

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The upstream pprof option conflicts exit 2 with a "cannot be used" message and never execute
// the workload or the hotpath replay.
func TestProfileOptionConflictsExitTwoBeforeRunningAnything(t *testing.T) {
	root := t.TempDir()
	cases := [][]string{
		{"profile", root, "--pprof", "-", "--", "not-a-workload"},
		{"profile", root, "--pprof", "-", "--hotpath"},
		{"profile", root, "--strip-prefix", "/app", "--hotpath"},
		{"profile", root, "--strip-prefix", "/app", "--", "not-a-workload"},
		{"profile", root, "--lang", "python", "--hotpath"},
	}
	for _, args := range cases {
		got := runCLIProcess(t, args...)
		if got.code != 2 {
			t.Errorf("%v: exit code = %d, want 2; stderr: %s", args, got.code, got.stderr)
		}
		if !strings.Contains(got.stderr, "cannot be used") {
			t.Errorf("%v: stderr = %q, want a `cannot be used` conflict", args, got.stderr)
		}
	}
}

// Mirrors upstream's pprof import test: the same fixture read from a gzip file exits 0 and
// reports upstream's field names and totals.
func TestProfilePprofImportJSONUsesUpstreamHotFields(t *testing.T) {
	temp := t.TempDir()
	if err := os.WriteFile(filepath.Join(temp, "calc.py"), []byte("def run(): return 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw := []byte{
		// One cpu/nanoseconds sample, 1,000,000 ns at location 1, function 1.
		0x0a, 0x04, 0x08, 0x01, 0x10, 0x02,
		0x12, 0x08, 0x0a, 0x01, 0x01, 0x12, 0x03, 0xc0, 0x84, 0x3d,
		0x22, 0x08, 0x08, 0x01, 0x22, 0x04, 0x08, 0x01, 0x10, 0x01,
		0x2a, 0x08, 0x08, 0x01, 0x10, 0x03, 0x20, 0x04, 0x28, 0x01,
		0x32, 0x00, 0x32, 0x03, 0x63, 0x70, 0x75, 0x32, 0x0b, 0x6e, 0x61, 0x6e, 0x6f, 0x73, 0x65, 0x63, 0x6f, 0x6e, 0x64, 0x73,
		0x32, 0x03, 0x72, 0x75, 0x6e, 0x32, 0x0c, 0x2f, 0x61, 0x70, 0x70, 0x2f, 0x63, 0x61, 0x6c, 0x63, 0x2e, 0x70, 0x79,
	}
	path := filepath.Join(temp, "capture.pb.gz")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	if _, err := gz.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	out, errOut := runWith(t, "profile", temp, "--lang", "python", "--json", "--strip-prefix", "/app", "--pprof", path)
	if errOut != "" {
		t.Fatalf("stderr: %s", errOut)
	}
	var report struct {
		TotalMS float64 `json:"total_ms"`
		RepoPct float64 `json:"repo_pct"`
		Hot     []struct {
			Name     string `json:"name"`
			File     string `json:"file"`
			Portable bool   `json:"portable"`
		} `json:"hot"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("JSON: %v\n%s", err, out)
	}
	if len(report.Hot) != 1 || report.Hot[0].Name != "run" || report.Hot[0].File != "calc.py" {
		t.Fatalf("hot = %+v, want run in calc.py", report.Hot)
	}
	if !report.Hot[0].Portable {
		t.Errorf("imported repository row portable = false, want true")
	}
	if report.TotalMS != 1.0 || report.RepoPct != 100.0 {
		t.Errorf("total_ms/repo_pct = %v/%v, want 1/100", report.TotalMS, report.RepoPct)
	}
}
