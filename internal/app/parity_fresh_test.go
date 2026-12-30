package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writeParityFile(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func parityInputs(t *testing.T, root, body string) string {
	t.Helper()
	path := filepath.Join(root, "inputs.jsonl")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

const freshTool = `#!/bin/sh
cat config.txt || exit 3
rm -rf stale
echo built > out.txt
cp keep.txt keep.tmp && mv keep.tmp keep.txt
`

const freshBuggy = `#!/bin/sh
cat config.txt || exit 3
echo built > out.txt
cp keep.txt keep.tmp && mv keep.tmp keep.txt
`

func freshRepo(t *testing.T) (string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fresh fixture uses a POSIX shell")
	}
	repo := t.TempDir()
	writeParityFile(t, repo, "fixtures/project/config.txt", "name = demo\n")
	writeParityFile(t, repo, "fixtures/project/keep.txt", "same\n")
	writeParityFile(t, repo, "fixtures/project/stale/old.txt", "old\n")
	writeParityFile(t, repo, "tool.sh", freshTool)
	writeParityFile(t, repo, "buggy.sh", freshBuggy)
	inputs := parityInputs(t, repo,
		`{"name":"build","argv":[]}`+"\n"+
			`{"name":"no-config","argv":["x"],"remove":["config.txt"],"files":{"extra.txt":"x\n"}}`+"\n")
	return repo, inputs
}

func readParityCases(t *testing.T, repo string) map[string]Case {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(CasesDir(repo), "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []Case
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	out := map[string]Case{}
	for _, c := range cases {
		out[c.Name] = c
	}
	return out
}

func TestCLIFreshCasesStartFromSnapshotAndRecordFiles(t *testing.T) {
	repo, inputs := freshRepo(t)
	out, err := Record(Options{
		Repo: repo, Command: "sh", Args: []string{"tool.sh"}, Inputs: inputs,
		Fresh: []string{"fixtures/project/"}, Timeout: defaultTestTimeout,
	})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	if out.Cases != len(Default)+2 {
		t.Fatalf("cases=%d, want %d", out.Cases, len(Default)+2)
	}
	cases := readParityCases(t, repo)
	build := cases["build"]
	if build.Exit != 0 || build.Stdout != "name = demo\n" {
		t.Fatalf("build case = %+v", build)
	}
	if got := build.Written["out.txt"]; got != "built\n" {
		t.Fatalf("build out.txt = %q, want built; written=%v", got, build.Written)
	}
	if _, ok := build.Written["keep.txt"]; ok {
		t.Fatalf("a file rewritten with the same bytes was recorded as written: %v", build.Written)
	}
	if _, ok := build.Written["config.txt"]; ok {
		t.Fatalf("an untouched snapshot file was recorded as written: %v", build.Written)
	}
	if len(build.Removed) != 1 || build.Removed[0] != "stale/old.txt" {
		t.Fatalf("build removed = %v, want stale/old.txt", build.Removed)
	}
	noConfig := cases["no-config"]
	if noConfig.Exit != 3 || len(noConfig.Remove) != 1 || noConfig.Remove[0] != "config.txt" ||
		noConfig.Files["extra.txt"] != "x\n" || len(noConfig.Removed) != 0 {
		t.Fatalf("no-config case = %+v", noConfig)
	}
	snapshot, err := os.ReadFile(filepath.Join(CasesDir(repo), FreshDir, "config.txt"))
	if err != nil || string(snapshot) != "name = demo\n" {
		t.Fatalf("fresh snapshot = %q, %v", snapshot, err)
	}
	config, err := LoadConfig(repo)
	if err != nil || config == nil || len(config.Fresh) != 1 || config.Fresh[0] != "fixtures/project/" {
		t.Fatalf("saved config = %+v, %v", config, err)
	}
	again, err := Replay(Options{Repo: repo, Command: "sh", Args: []string{"tool.sh"}, Timeout: defaultTestTimeout})
	if err != nil || again.Passed != again.Cases || again.Cases != out.Cases {
		t.Fatalf("Replay = %+v, %v", again, err)
	}
	bad, err := Replay(Options{Repo: repo, Command: "sh", Args: []string{"buggy.sh"}, Timeout: defaultTestTimeout})
	if err != nil {
		t.Fatalf("Replay buggy: %v", err)
	}
	foundRemoved := false
	for _, failure := range bad.Failed {
		if strings.Contains(failure, "removed files differ") && strings.Contains(failure, "stale/old.txt") {
			foundRemoved = true
		}
	}
	if !foundRemoved {
		t.Fatalf("buggy replay failures = %v", bad.Failed)
	}
	report, err := os.ReadFile(filepath.Join(CasesDir(repo), ReportFile))
	if err != nil || !strings.Contains(string(report), "removed files") || !strings.Contains(string(report), "stale/old.txt") {
		t.Fatalf("replay report = %q, %v", report, err)
	}
}

const defaultTestTimeout = 0

func TestCLIReplayNeedsTheFreshSnapshot(t *testing.T) {
	repo, inputs := freshRepo(t)
	if _, err := Record(Options{Repo: repo, Command: "sh", Args: []string{"tool.sh"}, Inputs: inputs, Fresh: []string{"fixtures/project/"}}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	if err := os.RemoveAll(filepath.Join(CasesDir(repo), FreshDir)); err != nil {
		t.Fatal(err)
	}
	_, err := Replay(Options{Repo: repo, Command: "sh", Args: []string{"tool.sh"}})
	if err == nil || !strings.Contains(err.Error(), "record again") {
		t.Fatalf("Replay without snapshot = %v, want record again", err)
	}
}

func TestCLIRerecordDropsStaleCasesAndKeepsManualOnes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture uses a POSIX shell")
	}
	repo := t.TempDir()
	writeParityFile(t, repo, "cli.sh", "#!/bin/sh\nprintf '%s\\n' \"$*\"\n")
	inputs := parityInputs(t, repo,
		`{"name":"one","argv":["a"]}`+"\n"+`{"name":"two","argv":["b"]}`+"\n")
	run := func() Outcome {
		t.Helper()
		out, err := Record(Options{Repo: repo, Command: "sh", Args: []string{"cli.sh"}, Inputs: inputs})
		if err != nil {
			t.Fatalf("Record: %v", err)
		}
		return out
	}
	out := run()
	if out.Cases != len(Default)+2 {
		t.Fatalf("first cases = %+v", out)
	}
	// A case no recording wrote: a person put it in cases.json.
	raw, err := os.ReadFile(filepath.Join(CasesDir(repo), "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []Case
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	cases = append(cases, Case{Name: "mine", Argv: []string{"mine"}, Exit: 0, Stdout: "mine\n"})
	raw, err = json.MarshalIndent(cases, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(CasesDir(repo), "cases.json"), append(raw, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	inputs = parityInputs(t, repo, `{"name":"one","argv":["a"]}`+"\n")
	second := run()
	if len(second.Stale) != 1 || second.Stale[0] != "two" {
		t.Fatalf("stale = %v, want [two]", second.Stale)
	}
	if len(second.Kept) != 1 || second.Kept[0] != "mine" {
		t.Fatalf("kept = %v, want [mine]", second.Kept)
	}
	left := readParityCases(t, repo)
	if _, ok := left["two"]; ok {
		t.Fatal("stale case two is still in cases.json")
	}
	if _, ok := left["mine"]; !ok {
		t.Fatal("hand-written case mine was removed")
	}
	again, err := Replay(Options{Repo: repo, Command: "sh", Args: []string{"cli.sh"}})
	if err != nil || again.Passed != again.Cases || again.Cases != len(Default)+2 {
		t.Fatalf("Replay after stale drop = %+v, %v", again, err)
	}
	config, err := LoadConfig(repo)
	if err != nil || config == nil || len(config.Recorded) != len(Default)+1 {
		t.Fatalf("recorded metadata = %+v, %v", config, err)
	}
}

func TestReplayNamesErrorTextOnlyCLIFailure(t *testing.T) {
	repo := t.TempDir()
	first := stderrScript(t, "boom A")
	inputs := parityInputs(t, repo, `{"name":"fail","argv":["fail"]}`+"\n")
	if _, err := Record(Options{Repo: repo, Command: first, Inputs: inputs}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	out, err := Replay(Options{Repo: repo, Command: stderrScript(t, "boom B")})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if len(out.Failed) != 1 || !strings.Contains(out.Failed[0], "stderr differs (text, error message; exit code 4 matches)") {
		t.Fatalf("failures = %v", out.Failed)
	}
	markdown := out.Markdown()
	if !strings.Contains(markdown, "1 case fails only on its error text: the exit code, standard output and files match.") ||
		!strings.Contains(markdown, "record with --stderr status-only") {
		t.Fatalf("summary = %q", markdown)
	}
	report, err := os.ReadFile(filepath.Join(CasesDir(repo), ReportFile))
	if err != nil || !strings.Contains(string(report), "The exit code (4) and standard output match; only standard error differs.") {
		t.Fatalf("report = %q, %v", report, err)
	}
}

func TestReplayNamesFormattingAndLineEndings(t *testing.T) {
	repo := t.TempDir()
	if _, err := Record(Options{Repo: repo, Command: scriptOutput(t, `{"id": 2, "ok": true}`+"\n")}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	out, err := Replay(Options{Repo: repo, Command: scriptOutput(t, `{"ok":true,"id":2}`+"\n")})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	found := false
	for _, failure := range out.Failed {
		if strings.HasSuffix(failure, ": stdout differs (formatting)") {
			found = true
		}
	}
	if !found {
		t.Fatalf("formatting failure not named: %v", out.Failed)
	}
	report, err := os.ReadFile(filepath.Join(CasesDir(repo), ReportFile))
	if err != nil || !strings.Contains(string(report), sameJSONAdvice) {
		t.Fatalf("report = %q, %v", report, err)
	}

	crlfRepo := t.TempDir()
	if _, err := Record(Options{Repo: crlfRepo, Command: scriptOutput(t, "total: 3\r\nitems: a b c\r\n")}); err != nil {
		t.Fatalf("Record crlf: %v", err)
	}
	crlf, err := Replay(Options{Repo: crlfRepo, Command: scriptOutput(t, "total: 3\nitems: a b c\n")})
	if err != nil {
		t.Fatalf("Replay crlf: %v", err)
	}
	found = false
	for _, failure := range crlf.Failed {
		if strings.HasSuffix(failure, ": stdout differs (line endings: expected CRLF, got LF)") {
			found = true
		}
	}
	if !found {
		t.Fatalf("line ending failure not named: %v", crlf.Failed)
	}
}

func TestJSONNormalizationDoesNotHideDuplicateKeys(t *testing.T) {
	config := NewConfig("json")
	config.Normalize = []string{"json"}
	normalizer, err := NewOutputNormalizer(&config)
	if err != nil {
		t.Fatal(err)
	}
	original := `{"ok":true,"id":1,"id":2}`
	if got := normalizer.Apply(original); got != original {
		t.Fatalf("duplicate-key JSON was normalized to %q", got)
	}
}

func TestHTTPErrorBodyOnlyFailureNamesStatus(t *testing.T) {
	fixture := &httpReplayFixture{status: 400, responseBody: []byte(`{"error":"invalid id"}`)}
	why := compareHTTPReplayResponse(fixture, 400, map[string][]string{}, []byte(`{"error":"id is not a number"}`), ErrorTextExact)
	if !strings.Contains(why, "error message; status 400 matches") {
		t.Fatalf("comparison = %q", why)
	}
	out := Outcome{Failed: []string{"bad: body differs ... (text, error message; status 400 matches)"}}
	if markdown := out.Markdown(); !strings.Contains(markdown, "1 case fails only on its error body") ||
		!strings.Contains(markdown, "--error-bodies status-only") {
		t.Fatalf("summary = %q", markdown)
	}
}

func TestCLIFailedPublishKeepsPreviousRecordingAndSnapshot(t *testing.T) {
	repo, inputs := freshRepo(t)
	first, err := Record(Options{
		Repo: repo, Command: "sh", Args: []string{"tool.sh"}, Inputs: inputs,
		Fresh: []string{"fixtures/project/"},
	})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	oldCases, err := os.ReadFile(filepath.Join(CasesDir(repo), "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	oldConfig, err := os.ReadFile(filepath.Join(CasesDir(repo), ConfigFile))
	if err != nil {
		t.Fatal(err)
	}
	oldSnapshot, err := os.ReadFile(filepath.Join(CasesDir(repo), FreshDir, "config.txt"))
	if err != nil {
		t.Fatal(err)
	}
	// A directory where meta.json belongs makes the publish fail, as a failed
	// metadata write does upstream.
	meta := filepath.Join(CasesDir(repo), "meta.json")
	if err := os.Remove(meta); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(meta, 0o755); err != nil {
		t.Fatal(err)
	}
	inputs = parityInputs(t, repo, `{"name":"build","argv":["changed"]}`+"\n")
	if _, err := Record(Options{
		Repo: repo, Command: "sh", Args: []string{"tool.sh"}, Inputs: inputs,
		Fresh: []string{"fixtures/project/"},
	}); err == nil || !strings.Contains(err.Error(), "meta.json") {
		t.Fatalf("failed publish error = %v", err)
	}
	newCases, err := os.ReadFile(filepath.Join(CasesDir(repo), "cases.json"))
	if err != nil || string(newCases) != string(oldCases) {
		t.Fatalf("failed publish changed cases.json: %q, %v", newCases, err)
	}
	newConfig, err := os.ReadFile(filepath.Join(CasesDir(repo), ConfigFile))
	if err != nil || string(newConfig) != string(oldConfig) {
		t.Fatalf("failed publish changed config: %q, %v", newConfig, err)
	}
	newSnapshot, err := os.ReadFile(filepath.Join(CasesDir(repo), FreshDir, "config.txt"))
	if err != nil || string(newSnapshot) != string(oldSnapshot) {
		t.Fatalf("failed publish changed snapshot: %q, %v", newSnapshot, err)
	}
	entries, err := os.ReadDir(CasesDir(repo))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.Contains(name, ".record-stage-") || strings.Contains(name, ".record-backup-") ||
			strings.Contains(name, ".pending") || strings.Contains(name, ".old") {
			t.Fatalf("failed publish left %s", name)
		}
	}
	if first.Cases == 0 {
		t.Fatal("first recording recorded no cases")
	}
}

func TestRecordSavesErrorTextOnlyForItsAppKind(t *testing.T) {
	repo := t.TempDir()
	inputs := parityInputs(t, repo, `{"name":"fail","argv":["fail"]}`+"\n")
	run := func(options Options) Outcome {
		t.Helper()
		options.Repo, options.Command, options.Inputs = repo, stderrScript(t, "boom"), inputs
		out, err := Record(options)
		if err != nil {
			t.Fatalf("Record: %v", err)
		}
		return out
	}
	out := run(Options{Stderr: "status-only"})
	if len(out.ErrorText) != 1 || !strings.Contains(out.ErrorText[0], "Saved: when a case fails with the original's exit code") {
		t.Fatalf("stderr save lines = %v", out.ErrorText)
	}
	config, err := LoadConfig(repo)
	if err != nil || config == nil || config.Stderr != ErrorTextStatusOnly {
		t.Fatalf("config after --stderr status-only = %+v, %v", config, err)
	}
	// Recording again without the flag keeps the saved comparison.
	if out = run(Options{}); len(out.ErrorText) != 0 {
		t.Fatalf("unexpected save lines without a flag: %v", out.ErrorText)
	}
	config, _ = LoadConfig(repo)
	if config.Stderr != ErrorTextStatusOnly {
		t.Fatalf("a later record cleared stderr comparison: %+v", config)
	}
	// A server-only setting on a CLI is named and left out.
	out = run(Options{ErrorBodies: "status-only"})
	if len(out.ErrorText) != 1 || !strings.Contains(out.ErrorText[0], "--error-bodies applies to a server, and this recording is a CLI's, so it was not saved") {
		t.Fatalf("CLI error-bodies line = %v", out.ErrorText)
	}
	config, _ = LoadConfig(repo)
	if config.ErrorBodies == ErrorTextStatusOnly {
		t.Fatalf("a server setting was saved for a CLI: %+v", config)
	}
	out = run(Options{Stderr: "exact"})
	if len(out.ErrorText) != 1 || !strings.Contains(out.ErrorText[0], "Saved: standard error is compared byte for byte.") {
		t.Fatalf("stderr exact line = %v", out.ErrorText)
	}
	raw, _ := os.ReadFile(filepath.Join(CasesDir(repo), ConfigFile))
	if strings.Contains(string(raw), `"stderr"`) {
		t.Fatalf("exact stderr was still serialized: %s", raw)
	}
}

func TestHTTPRecordSavesErrorBodiesAndNamesStderrAsWrongKind(t *testing.T) {
	exe := httpRecordTestServer(t, "")
	repo := t.TempDir()
	inputs := writeHTTPRecordInputs(t, `{"method":"GET","path":"/item"}`)
	out, err := Record(Options{
		Repo: repo, Command: exe, Args: []string{"-test.run=^TestHTTPRecordHelperProcess$"},
		Inputs: inputs, Timeout: 5 * time.Second,
		HTTP:   &HTTPRecordFlags{HTTP: true, NoTraps: true},
		Stderr: "status-only", ErrorBodies: "status-only",
	})
	if err != nil {
		t.Fatalf("Record HTTP: %v", err)
	}
	if len(out.ErrorText) != 2 ||
		!strings.Contains(out.ErrorText[0], "--stderr applies to a CLI, and this recording is a server's, so it was not saved") ||
		!strings.Contains(out.ErrorText[1], "Saved: when an answer has the original's status, 400 or above") {
		t.Fatalf("HTTP error-text lines = %v", out.ErrorText)
	}
	config, err := LoadConfig(repo)
	if err != nil || config == nil || config.ErrorBodies != ErrorTextStatusOnly || config.Stderr == ErrorTextStatusOnly {
		t.Fatalf("HTTP config = %+v, %v", config, err)
	}
}

func TestRecordStoresJSONNormalizeAsKeyOrder(t *testing.T) {
	repo := t.TempDir()
	if _, err := Record(Options{
		Repo: repo, Command: scriptOutput(t, `{"b":1,"a":[2,3]}`+"\n"), Normalize: []string{"json"},
	}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	config, err := LoadConfig(repo)
	if err != nil || config == nil || len(config.Normalize) != 1 || config.Normalize[0] != "key-order" {
		t.Fatalf("normalize metadata = %+v, %v", config, err)
	}
}
