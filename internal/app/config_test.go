package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestConfigSaveAndLoadRoundTrip(t *testing.T) {
	repo := t.TempDir()
	dir := filepath.Join(repo, Dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	tolerance := 0.25
	config := NewConfig("my <cli>")
	config.Run = []string{"python3", "cli.py", "--tag=<x>"}
	config.Normalize = []string{"timestamps", "json"}
	config.Normalizers = map[string]string{"ids": `\bID-\d+\b`}
	config.TimeoutSecs = 7
	config.HTTP = json.RawMessage(`{"build":"go run .","fixtures":["capture-0000000001"]}`)
	config.FloatTolerance = &tolerance
	config.FloatFiles = map[string]string{"out.bin": "f64le"}
	config.Unordered = map[string][]string{"changing": {"stdout", "file out.txt"}}
	config.AcrossLines = map[string][]string{"wrapped": {"stdout"}}
	config.Effects = json.RawMessage(`{"serial":true}`)
	config.Fresh = []string{"inputs/"}
	config.Recorded = []string{"help", "version"}
	config.Stderr = ErrorTextStatusOnly
	config.ErrorBodies = ErrorTextExact

	if err := config.Save(dir); err != nil {
		t.Fatalf("Save: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, ConfigFile))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.HasSuffix(text, "\n") {
		t.Fatalf("config has no final newline: %q", text)
	}
	if !strings.Contains(text, `"name": "my <cli>"`) || !strings.Contains(text, `--tag=<x>`) {
		t.Fatalf("Save HTML-escaped string values:\n%s", text)
	}
	if !strings.Contains(text, `"stderr": "status-only"`) {
		t.Fatalf("status-only stderr was not saved:\n%s", text)
	}
	if strings.Contains(text, `"error_bodies"`) {
		t.Fatalf("exact error_bodies was not omitted:\n%s", text)
	}
	if !strings.Contains(text, `"http": {`) {
		t.Fatalf("HTTP settings were not kept as JSON:\n%s", text)
	}

	loaded, err := LoadConfig(repo)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded == nil {
		t.Fatal("LoadConfig returned nil for an existing config")
	}
	if !reflect.DeepEqual(*loaded, config) {
		t.Fatalf("round trip changed config:\n got %#v\nwant %#v", *loaded, config)
	}
}

func TestConfigDefaultsAndRequiredFields(t *testing.T) {
	repo := t.TempDir()
	dir := filepath.Join(repo, Dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ConfigFile)
	if err := os.WriteFile(path, []byte(`{"schema":"golang-anything/app-cases@1","name":"cli","run":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig(repo)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got == nil || got.TimeoutSecs != DefaultTimeoutSecs || got.Stderr != ErrorTextExact || got.ErrorBodies != ErrorTextExact {
		t.Fatalf("defaults: %#v", got)
	}
	if got.Run == nil || len(got.Run) != 0 {
		t.Fatalf("run must be a non-nil empty list: %#v", got.Run)
	}

	for _, tc := range []struct {
		name string
		body string
	}{
		{"schema missing", `{"name":"cli","run":[]}`},
		{"name missing", `{"schema":"s","run":[]}`},
		{"run missing", `{"schema":"s","name":"cli"}`},
		{"run null", `{"schema":"s","name":"cli","run":null}`},
		{"timeout null", `{"schema":"s","name":"cli","run":[],"timeout_secs":null}`},
		{"invalid stderr", `{"schema":"s","name":"cli","run":[],"stderr":"sometimes"}`},
		{"wrong run type", `{"schema":"s","name":"cli","run":"echo hi"}`},
		{"trailing data", `{"schema":"s","name":"cli","run":[]} trailing`},
		{"not an object", `[]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.body), 0o644); err != nil {
				t.Fatal(err)
			}
			if got, err := LoadConfig(repo); err == nil || got != nil {
				t.Fatalf("LoadConfig accepted %s: config=%#v err=%v", tc.body, got, err)
			}
		})
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	missing, err := LoadConfig(repo)
	if err != nil || missing != nil {
		t.Fatalf("absent config: config=%#v err=%v", missing, err)
	}
}

func TestSaveConfigUsesResolvedCasesDir(t *testing.T) {
	repo := t.TempDir()
	specDir := filepath.Join(repo, "spec", "cases")
	if err := os.MkdirAll(specDir, 0o755); err != nil {
		t.Fatal(err)
	}
	config := NewConfig("newapp")
	// A new app's folder has the config before CasesDir can select it.
	if err := config.Save(specDir); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if got := CasesDir(repo); got != specDir {
		t.Fatalf("CasesDir=%q want %q", got, specDir)
	}
	if got := ConfigPath(repo); got != filepath.Join(specDir, ConfigFile) {
		t.Fatalf("ConfigPath=%q", got)
	}
	loaded, err := LoadConfig(repo)
	if err != nil || loaded == nil || loaded.Name != "newapp" {
		t.Fatalf("LoadConfig=%#v err=%v", loaded, err)
	}

	loaded.Name = "renamed"
	if err := SaveConfig(repo, *loaded); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, Dir, ConfigFile)); !os.IsNotExist(err) {
		t.Fatalf("SaveConfig wrote the legacy folder: %v", err)
	}
	if got, err := LoadConfig(repo); err != nil || got == nil || got.Name != "renamed" {
		t.Fatalf("reloaded config=%#v err=%v", got, err)
	}
}

func TestCasesDirPrefersNewAppLayoutAndKeepsLegacyPrecedence(t *testing.T) {
	t.Run("legacy without config", func(t *testing.T) {
		repo := t.TempDir()
		if got, want := CasesDir(repo), filepath.Join(repo, Dir); got != want {
			t.Fatalf("CasesDir=%q want %q", got, want)
		}
	})
	t.Run("new config selects spec/cases", func(t *testing.T) {
		repo := t.TempDir()
		specDir := filepath.Join(repo, "spec", "cases")
		if err := os.MkdirAll(specDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(specDir, ConfigFile), []byte(`{}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := CasesDir(repo); got != specDir {
			t.Fatalf("CasesDir=%q want %q", got, specDir)
		}
	})
	t.Run("legacy folder keeps precedence", func(t *testing.T) {
		repo := t.TempDir()
		specDir := filepath.Join(repo, "spec", "cases")
		legacy := filepath.Join(repo, Dir)
		for _, dir := range []string{specDir, legacy} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, ConfigFile), []byte(`{}`), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if got := CasesDir(repo); got != legacy {
			t.Fatalf("CasesDir=%q want legacy %q", got, legacy)
		}
	})
	t.Run("config must be a file", func(t *testing.T) {
		repo := t.TempDir()
		specDir := filepath.Join(repo, "spec", "cases")
		if err := os.MkdirAll(filepath.Join(specDir, ConfigFile), 0o755); err != nil {
			t.Fatal(err)
		}
		if got, want := CasesDir(repo), filepath.Join(repo, Dir); got != want {
			t.Fatalf("CasesDir=%q want %q", got, want)
		}
	})
}

func TestRecordUsesNewAppCasesDir(t *testing.T) {
	repo := t.TempDir()
	specDir := filepath.Join(repo, "spec", "cases")
	if err := os.MkdirAll(specDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := NewConfig("newapp").Save(specDir); err != nil {
		t.Fatalf("save new-app config: %v", err)
	}
	bin := script(t, "")
	out, err := Record(Options{Repo: repo, Command: bin})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	if out.Dir != specDir {
		t.Fatalf("recording dir=%q want %q", out.Dir, specDir)
	}
	if _, err := os.Stat(filepath.Join(specDir, "cases.json")); err != nil {
		t.Fatalf("cases.json was not written in the new layout: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, Dir)); !os.IsNotExist(err) {
		t.Fatalf("record created the legacy folder: %v", err)
	}
	again, err := Replay(Options{Repo: repo, Command: bin})
	if err != nil || again.Passed != again.Cases {
		t.Fatalf("Replay from new layout: outcome=%+v err=%v", again, err)
	}
	cases, err := Inspect(repo, InspectOptions{})
	if err != nil || len(cases) != out.Cases {
		t.Fatalf("Inspect from new layout: cases=%d err=%v", len(cases), err)
	}
}
