package app

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func saveTestConfig(t *testing.T, repo string, config Config) {
	t.Helper()
	dir := filepath.Join(repo, filepath.FromSlash(NewAppDir))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(dir); err != nil {
		t.Fatal(err)
	}
}

func stderrScript(t *testing.T, text string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fixture is a shell script")
	}
	path := filepath.Join(t.TempDir(), "prog")
	body := "#!/bin/sh\nif [ \"$1\" = fail ]; then echo '" + text + "' >&2; exit 4; fi\necho ok\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRecordUsesConfigRunWhenNoCommandIsGiven(t *testing.T) {
	repo := t.TempDir()
	bin := script(t, "")
	config := NewConfig("configured")
	config.Run = []string{bin, "--version"}
	saveTestConfig(t, repo, config)

	out, err := Record(Options{Repo: repo})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	if out.Dir != filepath.Join(repo, "spec", "cases") || out.Cases != len(Default) {
		t.Fatalf("Record outcome=%+v", out)
	}
	raw, err := os.ReadFile(filepath.Join(out.Dir, "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"--version",`) {
		t.Fatalf("configured run arguments were not used:\n%s", raw)
	}
	again, err := Replay(Options{Repo: repo})
	if err != nil || again.Passed != again.Cases || len(again.Failed) != 0 {
		t.Fatalf("Replay with configured run: outcome=%+v err=%v", again, err)
	}
}

func TestConfigStderrStatusOnlyAndExact(t *testing.T) {
	repo := t.TempDir()
	inputs := filepath.Join(t.TempDir(), "inputs.jsonl")
	if err := os.WriteFile(inputs, []byte("{\"name\":\"fail\",\"argv\":[\"fail\"]}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	config := NewConfig("stderr")
	config.Stderr = ErrorTextStatusOnly
	saveTestConfig(t, repo, config)

	if _, err := Record(Options{Repo: repo, Command: stderrScript(t, "boom A"), Inputs: inputs}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	changed := stderrScript(t, "boom B")
	out, err := Replay(Options{Repo: repo, Command: changed})
	if err != nil {
		t.Fatalf("Replay status-only: %v", err)
	}
	if out.Passed != out.Cases || len(out.Failed) != 0 {
		t.Fatalf("status-only stderr rejected different text: %+v", out)
	}

	config.Stderr = ErrorTextExact
	saveTestConfig(t, repo, config)
	out, err = Replay(Options{Repo: repo, Command: changed})
	if err != nil {
		t.Fatalf("Replay exact: %v", err)
	}
	if len(out.Failed) != 1 || !strings.Contains(out.Failed[0], "fail: stderr differs") {
		t.Fatalf("exact stderr did not report the changed text: %+v", out.Failed)
	}
}

func TestReplayAppliesConfiguredNormalizer(t *testing.T) {
	repo := t.TempDir()
	config := NewConfig("normalized")
	config.Normalize = []string{"ids"}
	config.Normalizers = map[string]string{"ids": `\bID-\d+\b`}
	saveTestConfig(t, repo, config)
	if _, err := Record(Options{Repo: repo, Command: scriptOutput(t, "ID-123\n")}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	out, err := Replay(Options{Repo: repo, Command: scriptOutput(t, "ID-456\n")})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if out.Passed != out.Cases || len(out.Failed) != 0 {
		t.Fatalf("normalizer did not make the ids equivalent: %+v", out)
	}

	config.Normalize = nil
	saveTestConfig(t, repo, config)
	out, err = Replay(Options{Repo: repo, Command: scriptOutput(t, "ID-456\n")})
	if err != nil {
		t.Fatalf("Replay without normalization: %v", err)
	}
	if len(out.Failed) != out.Cases {
		t.Fatalf("raw replay should see the id change: %+v", out)
	}
}

func scriptOutput(t *testing.T, output string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fixture is a shell script")
	}
	path := filepath.Join(t.TempDir(), "prog")
	body := "#!/bin/sh\nprintf '%s' '" + output + "'\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestConfigTimeoutResolutionAndReplay(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the timeout fixture uses sleep")
	}
	config := NewConfig("timeout")
	if got, want := config.Timeout(0), 30*time.Second; got != want {
		t.Fatalf("default timeout=%s want %s", got, want)
	}
	config.TimeoutSecs = 7
	if got := config.Timeout(0); got != 7*time.Second {
		t.Fatalf("configured timeout=%s", got)
	}
	if got := config.Timeout(2 * time.Second); got != 2*time.Second {
		t.Fatalf("override timeout=%s", got)
	}

	repo := t.TempDir()
	config.TimeoutSecs = 1
	config.Run = []string{"sleep", "2"}
	saveTestConfig(t, repo, config)
	dir := filepath.Join(repo, "spec", "cases")
	if err := os.WriteFile(filepath.Join(dir, "cases.json"), []byte(`[{"name":"slow","argv":[],"exit":0}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	out, err := Replay(Options{Repo: repo})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("configured timeout did not bound replay: %s", elapsed)
	}
	if len(out.Failed) != 1 || !strings.Contains(out.Failed[0], "exit -9, want 0") {
		t.Fatalf("timed out replay=%+v", out)
	}
}

func TestOutputNormalizerBuiltinsAndErrors(t *testing.T) {
	config := NewConfig("builtins")
	config.Normalize = []string{"timestamps", "uuids", "key-order"}
	normalizer, err := NewOutputNormalizer(&config)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := normalizer.Apply("at 2026-12-23T01:02:03.5Z done"), "at <timestamp> done"; got != want {
		t.Fatalf("timestamp normalization=%q want %q", got, want)
	}
	if got, want := normalizer.Apply(`{"b":1,"a":[2,3]}`), `{"a":[2,3],"b":1}`; got != want {
		t.Fatalf("key-order normalization=%q want %q", got, want)
	}
	if got, want := normalizer.Apply("id 550e8400-e29b-41d4-a716-446655440000 done"), "id <uuids> done"; got != want {
		t.Fatalf("uuid normalization=%q want %q", got, want)
	}
	if got, want := normalizer.Apply("Mon Jan 02 2006 15:04:05 GMT-0700 (MST)"), "<timestamp>"; got != want {
		t.Fatalf("legacy timestamp normalization=%q want %q", got, want)
	}
	if got := normalizer.Apply("not json"); got != "not json" {
		t.Fatalf("invalid json was changed: %q", got)
	}

	// "json" remains an alias of key-order, as it is upstream.
	alias := NewConfig("builtins")
	alias.Normalize = []string{"json"}
	jsonAlias, err := NewOutputNormalizer(&alias)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := jsonAlias.Apply(`{"z":0,"a":{"y":1,"x":2}}`), `{"a":{"x":2,"y":1},"z":0}`; got != want {
		t.Fatalf("json alias normalization=%q want %q", got, want)
	}

	config.Normalize = []string{"missing"}
	if _, err := NewOutputNormalizer(&config); err == nil {
		t.Fatal("unknown normalizer was accepted")
	}
	config.Normalize = []string{"bad"}
	config.Normalizers = map[string]string{"bad": "("}
	if _, err := NewOutputNormalizer(&config); err == nil {
		t.Fatal("invalid normalizer pattern was accepted")
	}
}

func TestHTTPReplayErrorBodiesStatusOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), ConfigFile)
	if err := os.WriteFile(path, []byte(`{"error_bodies":"status-only"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest, err := loadHTTPReplayManifest(path)
	if err != nil {
		t.Fatalf("loadHTTPReplayManifest: %v", err)
	}
	if manifest.errorBodies != ErrorTextStatusOnly {
		t.Fatalf("error_bodies=%q", manifest.errorBodies)
	}

	fixture := &httpReplayFixture{status: 500, responseBody: []byte("one")}
	if why := compareHTTPReplayResponse(fixture, 500, map[string][]string{}, []byte("two"), ErrorTextStatusOnly); why != "" {
		t.Fatalf("status-only error body differed: %s", why)
	}
	if why := compareHTTPReplayResponse(fixture, 500, map[string][]string{}, nil, ErrorTextStatusOnly); why == "" {
		t.Fatal("status-only error body accepted empty vs non-empty")
	}
	if why := compareHTTPReplayResponse(fixture, 500, map[string][]string{}, []byte("two")); why == "" {
		t.Fatal("exact comparison accepted a different error body")
	}
	fixture.status = 200
	if why := compareHTTPReplayResponse(fixture, 200, map[string][]string{}, []byte("two"), ErrorTextStatusOnly); why == "" {
		t.Fatal("status-only changed a successful body comparison")
	}
}

func TestErrorTextEqual(t *testing.T) {
	for _, tc := range []struct {
		mode       ErrorText
		want, got  string
		equivalent bool
	}{
		{ErrorTextExact, "a", "a", true},
		{ErrorTextExact, "a", "b", false},
		{ErrorTextExact, "", "", true},
		{ErrorTextStatusOnly, "a", "b", true},
		{ErrorTextStatusOnly, "", "b", false},
		{ErrorTextStatusOnly, "a", "", false},
		{ErrorTextStatusOnly, "", "", true},
	} {
		if got := tc.mode.Equal(tc.want, tc.got); got != tc.equivalent {
			t.Errorf("%q.Equal(%q, %q)=%v want %v", tc.mode, tc.want, tc.got, got, tc.equivalent)
		}
	}
	if reflect.ValueOf(ErrorTextExact).IsZero() {
		t.Fatal("unexpected zero value")
	}
}

func TestReplayAppliesUUIDAndKeyOrderNormalizers(t *testing.T) {
	repo := t.TempDir()
	config := NewConfig("normalized")
	config.Normalize = []string{"uuids", "key-order"}
	saveTestConfig(t, repo, config)
	first := `{"id":"550e8400-e29b-41d4-a716-446655440000","b":1,"a":{"y":2,"x":3}}`
	if _, err := Record(Options{Repo: repo, Command: scriptOutput(t, first)}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	second := `{"a":{"x":3,"y":2},"b":1,"id":"123e4567-e89b-12d3-a456-426614174000"}`
	out, err := Replay(Options{Repo: repo, Command: scriptOutput(t, second)})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if out.Passed != out.Cases || len(out.Failed) != 0 {
		t.Fatalf("uuid/key-order normalizers did not make the outputs equivalent: %+v", out)
	}
}
