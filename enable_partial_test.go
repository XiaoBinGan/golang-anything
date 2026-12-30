package main

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/audit"
)

func TestEnableRefusesUnverifiedRecordingAndForceOverridesIt(t *testing.T) {
	dir := newSwitchAuditCrate(t)
	source := filepath.Join(dir, "src", "u.rb")
	before, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := runEnable([]string{dir}); err == nil {
		t.Fatal("enable without cases succeeded; the evidence gate was not applied")
	}
	after, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("a refused enable modified the original source")
	}
	forced := runCLIProcess(t, "enable", "--force", dir)
	if forced.code != 0 {
		t.Fatalf("enable --force exited %d:\n%s\n%s", forced.code, forced.stdout, forced.stderr)
	}
	if !strings.Contains(forced.stdout, "note: forced: the recorded cases were not diffed first") {
		t.Fatalf("enable --force output does not record the overridden gate:\n%s", forced.stdout)
	}
	after, err = os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) == string(before) || !strings.Contains(string(after), "golang-anything") {
		t.Fatalf("enable --force did not write the switch block:\n%s", after)
	}
	log, err := audit.ReadLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(log.Entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(log.Entries))
	}
	entry := log.Entries[0]
	if !entry.Forced || entry.Selection != "" {
		t.Fatalf("force entry = %#v", entry)
	}
	if len(entry.Notes) == 0 || !strings.Contains(entry.Notes[0], "forced: the recorded cases were not diffed first") {
		t.Fatalf("force notes = %#v", entry.Notes)
	}
}

func TestEnablePartialAndOnlyConflictsLeaveSourceAlone(t *testing.T) {
	dir := newSwitchAuditCrate(t)
	source := filepath.Join(dir, "src", "u.rb")
	before, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"--partial", "--only", "f", dir},
		{"--partial", "--force", dir},
	} {
		err := runEnable(args)
		if err == nil {
			t.Fatalf("%v succeeded, want a conflicting flag error", args)
		}
		if !strings.Contains(err.Error(), "cannot be combined") {
			t.Fatalf("%v error = %v, want the conflict named", args, err)
		}
		after, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		if string(after) != string(before) {
			t.Fatalf("%v modified the original source on refusal", args)
		}
	}
}

func copyEnableFixture(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(to, 0o755)
		}
		if d.IsDir() {
			if d.Name() == "work" || d.Name() == "__pycache__" {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(to, rel), 0o755)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), raw, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestEnablePartialSelectsOnlyMatchingExports(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("partial selection's diff needs the Go driver")
	}
	root := t.TempDir()
	copyEnableFixture(t, filepath.Join("testdata", "sample"), root)
	crate := filepath.Join(root, "port-rs")
	if err := os.WriteFile(filepath.Join(crate, "go.mod"),
		[]byte("module github.com/XiaoBinGan/golang-anything/testdata/sample/port-rs\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "addon.node"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	portGo := filepath.Join(crate, "port.go")
	raw, err := os.ReadFile(portGo)
	if err != nil {
		t.Fatal(err)
	}
	broken := strings.Replace(string(raw), "return float64(n), nil", "return float64(n+1), nil", 1)
	if broken == string(raw) {
		t.Fatal("fixture port has no count implementation to make fail")
	}
	if err := os.WriteFile(portGo, []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(root, "src", "text.ts")
	before, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}

	refused := runCLIProcess(t, "enable", crate)
	if refused.code == 0 {
		t.Fatalf("enable succeeded on a failing case:\n%s", refused.stdout)
	}
	if !strings.Contains(refused.stderr, "recorded cases match") {
		t.Fatalf("refusal did not name the diff evidence:\n%s", refused.stderr)
	}
	afterRefusal, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterRefusal) != string(before) {
		t.Fatal("refused full enable modified the original source")
	}

	got := runCLIProcess(t, "enable", "--partial", crate)
	if got.code != 0 {
		t.Fatalf("enable --partial exited %d:\nstdout: %s\nstderr: %s", got.code, got.stdout, got.stderr)
	}
	enabled, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(enabled), `callSync("rangeOf"`) {
		t.Fatalf("partial enable did not switch a matching export:\n%s", enabled)
	}
	if strings.Contains(string(enabled), `callSync("count"`) {
		t.Fatalf("partial enable switched a failing export:\n%s", enabled)
	}
	if !strings.Contains(got.stdout, "count: ") || !strings.Contains(got.stdout, "kept in the original") {
		t.Fatalf("partial output does not report the skipped export:\n%s", got.stdout)
	}

	log, err := audit.ReadLog(crate)
	if err != nil {
		t.Fatal(err)
	}
	if len(log.Entries) != 1 {
		t.Fatalf("entries = %d, want only the successful switch: %#v", len(log.Entries), log.Entries)
	}
	entry := log.Entries[0]
	if entry.Selection != "partial" || entry.Forced {
		t.Fatalf("partial audit selection = %#v", entry)
	}
	if entry.Cases == nil || entry.Cases.Total == 0 || entry.Cases.Matched == 0 || entry.Cases.Matched >= entry.Cases.Total {
		t.Fatalf("partial audit diff = %#v, want the failing full diff recorded", entry.Cases)
	}
	for _, name := range entry.Functions {
		if name == "count" {
			t.Fatalf("partial audit functions include the failing export: %#v", entry.Functions)
		}
	}
}
