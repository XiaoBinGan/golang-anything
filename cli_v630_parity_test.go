package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type processResult struct {
	stdout string
	stderr string
	code   int
}

// runCLIProcess runs main() in a child process so the tests see the same streams and exit status
// a shell sees. It reuses TestCLIProcessHelper from cli_parity_test.go.
func runCLIProcess(t *testing.T, args ...string) processResult {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCLIProcessHelper$")
	cmd.Env = append(os.Environ(), "GA_CLI_PROCESS=1", "GA_CLI_ARGS="+strings.Join(args, "\x1f"))
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if exitErr, ok := err.(*exec.ExitError); ok {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("run helper: %v", err)
	}
	return processResult{stdout: stdout.String(), stderr: stderr.String(), code: code}
}

// Upstream prints an error@1 JSON envelope on stdout for any failure under --json, and for
// result (which always prints JSON), while stderr keeps one error: line with the same message.
func TestV630JSONErrorEnvelopesAndExitCodes(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-folder")
	cases := []struct {
		name     string
		args     []string
		wantCode int
		wantErr  string
	}{
		{"invalid language", []string{"analyze", "--json", "--lang", "klingon", "."}, 2, "usage"},
		{"flag after path", []string{"analyze", ".", "--json", "--lang", "klingon"}, 2, "usage"},
		{"unknown flag", []string{"analyze", "--json", "--bogus"}, 2, "usage"},
		{"bad numeric flag", []string{"gate", "--json", "--held-out-cases", "many"}, 2, "usage"},
		{"missing folder", []string{"analyze", missing, "--json"}, 2, "not_found"},
		{"missing crate diff", []string{"diff", "--json", missing}, 2, "not_bridged"},
		{"result always json", []string{"result"}, 2, "usage"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := runCLIProcess(t, tc.args...)
			if got.code != tc.wantCode {
				t.Fatalf("exit code = %d, want %d; stdout=%q stderr=%q", got.code, tc.wantCode, got.stdout, got.stderr)
			}
			var env struct {
				Schema string `json:"schema"`
				Error  struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(got.stdout), &env); err != nil {
				t.Fatalf("stdout is not one JSON envelope: %q (%v)", got.stdout, err)
			}
			if env.Schema != "golang-anything/error@1" || env.Error.Code != tc.wantErr {
				t.Fatalf("envelope = %+v, want schema error@1 code %q", env, tc.wantErr)
			}
			firstLine, _, _ := strings.Cut(got.stderr, "\n")
			if !strings.HasPrefix(firstLine, "error: ") {
				t.Fatalf("stderr first line = %q, want error: prefix", firstLine)
			}
			if message := strings.TrimPrefix(firstLine, "error: "); env.Error.Message != message {
				t.Errorf("stdout message %q != stderr message %q", env.Error.Message, message)
			}
			if strings.Contains(got.stderr, "golang-anything:") {
				t.Errorf("stderr kept the old golang-anything: prefix: %q", got.stderr)
			}
		})
	}
}

func TestV630PlainFailureKeepsStdoutEmpty(t *testing.T) {
	got := runCLIProcess(t, "analyze", "--lang", "klingon", ".")
	if got.code != 2 {
		t.Fatalf("exit code = %d, want 2", got.code)
	}
	if got.stdout != "" {
		t.Errorf("stdout without --json = %q, want empty", got.stdout)
	}
	if !strings.HasPrefix(got.stderr, "error: ") {
		t.Errorf("stderr = %q, want error: prefix", got.stderr)
	}
}

// Gate prints its own complete failed JSON outcome and exits 1 without a second error line or an
// error envelope on stdout.
func TestV630GateVerdictIsSilentExitOne(t *testing.T) {
	_, crate, _ := writeModernVerifyFixture(t,
		`{"fn":"f","args":[1],"ok":2}`,
		`{"fn":"f","args":[2],"ok":3}`,
	)
	got := runCLIProcess(t, "gate", "--json", crate)
	if got.code != 1 {
		t.Fatalf("exit code = %d, want 1; stdout=%q stderr=%q", got.code, got.stdout, got.stderr)
	}
	if got.stderr != "" {
		t.Errorf("gate verdict wrote stderr = %q, want silent", got.stderr)
	}
	var outcome map[string]any
	if err := json.Unmarshal([]byte(got.stdout), &outcome); err != nil {
		t.Fatalf("gate stdout is not JSON: %q (%v)", got.stdout, err)
	}
	if outcome["schema"] == "golang-anything/error@1" {
		t.Fatalf("gate verdict printed an error envelope: %q", got.stdout)
	}
	if existing, _ := outcome["schema"].(string); existing != "golang-anything/gate@1" {
		t.Errorf("gate schema = %v, want golang-anything/gate@1", outcome["schema"])
	}
}

// --lang, --include and --exclude scope the plan without changing the unscoped default.
func TestAnalyzeScopeFlags(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"src/a.ts":                "export function a(x: number) { return x + 1 }\n",
		"src/skip.ts":             "export function skip(x: number) { return x * 2 }\n",
		"src/b.js":                "export function b(x) { return x }\n",
		"docs/example.py":         "def c(x):\n    return x\n",
		"packages/p/package.json": `{"name":"mylib"}`,
		"packages/p/index.ts":     "export function p(x: number) { return x - 1 }\n",
	}
	for name, body := range files {
		writeTestSource(t, filepath.Join(root, name), body)
	}
	analyzeUnits := func(args ...string) []string {
		t.Helper()
		out, errOut := runWith(t, append([]string{"analyze", "--json"}, append(args, root)...)...)
		if strings.TrimSpace(errOut) != "" {
			t.Fatalf("analyze stderr = %q", errOut)
		}
		var report struct {
			Language string `json:"language"`
			Units    []struct {
				ID string `json:"id"`
			} `json:"units"`
		}
		if err := json.Unmarshal([]byte(out), &report); err != nil {
			t.Fatalf("analyze JSON = %q: %v", out, err)
		}
		var ids []string
		for _, unit := range report.Units {
			ids = append(ids, unit.ID)
		}
		return ids
	}
	if ids := analyzeUnits("--lang", "python"); len(ids) != 1 || ids[0] != "docs/example.py" {
		t.Fatalf("--lang python units = %v", ids)
	}
	if ids := analyzeUnits("--include", "src/**"); len(ids) != 3 {
		t.Fatalf("--include src/** units = %v, want a, b, skip", ids)
	}
	if ids := analyzeUnits("--include", "src/**", "--exclude", "**/skip.ts"); len(ids) != 2 {
		t.Fatalf("--exclude skip.ts units = %v, want a and b", ids)
	}
	if ids := analyzeUnits("--package", "mylib"); len(ids) != 1 || ids[0] != "packages/p/index.ts" {
		t.Fatalf("--package mylib units = %v", ids)
	}
	if ids := analyzeUnits(); len(ids) != 5 {
		t.Fatalf("unscoped units = %v, want all five", ids)
	}
}

func TestV630FlagDefaultsAndConflicts(t *testing.T) {
	for _, tc := range []struct {
		name      string
		run       func() error
		want      string
		wantUsage bool
	}{
		{"bench batch sizes need sweep", func() error { return runBench([]string{"--batch-sizes", "1,2", t.TempDir()}) }, "--batch-sizes requires --batch-sweep", true},
		{"fuzz negative cases", func() error { return runFuzz([]string{"--cases", "-1", t.TempDir()}) }, "--cases must be 0 or more", true},
		{"explore negative states", func() error { return runExplore([]string{"--states", "-1", t.TempDir()}) }, "--states must not be negative", true},
		{"record count zero", func() error { return runRecord([]string{"--count", "0", t.TempDir()}) }, "--count 0", false},
		{"diff show needs group", func() error { return runDiff([]string{"--show", "2", t.TempDir()}, false) }, "--show requires --group", true},
		{"diff tolerance too large", func() error { return runDiff([]string{"--float-tolerance", "0.5", t.TempDir()}, false) }, "--allow-large-tolerance", false},
		{"fuzz time negative", func() error { return runFuzz([]string{"--time", "-1", t.TempDir()}) }, "seconds of 0 or more", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			var usage usageError
			gotUsage := errors.As(err, &usage)
			if tc.wantUsage && !gotUsage {
				t.Errorf("error type = %T, want usageError exit 2", err)
			}
			if !tc.wantUsage && gotUsage {
				t.Errorf("error type = %T, want runtime failure (failed) exit 2", err)
			}
		})
	}
}

func TestV630HelpListsUpstreamFlags(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"analyze", "--help"}, []string{"--lang", "--package", "--include", "--exclude"}},
		{[]string{"bridge", "--help"}, []string{"--kind", "--allocator", "--end-state", "--keep"}},
		{[]string{"record", "--help"}, []string{"--count", "--module", "--ignore-key-order", "--sandbox", "--again"}},
		{[]string{"diff", "--help"}, []string{"--fn", "--group", "--show", "--redact", "--float-tolerance"}},
		{[]string{"gate", "--help"}, []string{"--held-out-cases", "--json-events", "--accept-missing-baseline", "--junit-from"}},
		{[]string{"fuzz", "--help"}, []string{"--cases", "--keep=all", "--explore-states", "--journal", "--node-arg"}},
		{[]string{"bench", "--help"}, []string{"--batch-sweep", "--batch-sizes", "--baseline", "--node-arg"}},
		{[]string{"package", "--help"}, []string{"--fallback", "--bin", "--original", "--dry-run"}},
		{[]string{"explore", "--help"}, []string{"--class", "--depth", "--resolve-from", "--sandbox"}},
		{[]string{"shadow", "--help"}, []string{"--sample", "--until", "--side-effects", "--out FILE|-o FILE"}},
	} {
		out, errOut := runWith(t, tc.args...)
		if errOut != "" {
			t.Errorf("%v wrote stderr %q", tc.args, errOut)
		}
		for _, flag := range tc.want {
			if !strings.Contains(out, flag) {
				t.Errorf("%v help lacks %s:\n%s", tc.args, flag, out)
			}
		}
	}
}
