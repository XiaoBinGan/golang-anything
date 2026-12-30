package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/state"
	"github.com/XiaoBinGan/golang-anything/internal/version"
)

// runCLIProcessWithEnv is the process-level counterpart of runWith for tests that need their own
// HOME or cache directory. The child runs main() so exit status and the two streams are real.
func runCLIProcessWithEnv(t *testing.T, env []string, args ...string) processResult {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCLIProcessHelper$")
	cmd.Env = append(append(os.Environ(), "GA_CLI_PROCESS=1", "GA_CLI_ARGS="+strings.Join(args, "\x1f")), env...)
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

func decodeJSONObject(t *testing.T, label, text string) map[string]any {
	t.Helper()
	var value map[string]any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		t.Fatalf("%s is not exactly one JSON object: %q (%v)", label, text, err)
	}
	return value
}

// The error envelope has a fixed field set, is compact on stdout, and repeats the same message as
// the first stderr line. Runtime and usage failures share the shape; only code and exit status
// differ. result always writes JSON, even with no --json flag.
func TestJSONErrorEnvelopeShapeStreamsAndCodes(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-folder")
	cache := t.TempDir()
	cacheEnv := []string{"HOME=" + cache, "XDG_CACHE_HOME=" + cache, "LOCALAPPDATA=" + cache, "USERPROFILE=" + cache}
	keptID := strings.Repeat("c", 64)
	cases := []struct {
		name      string
		args      []string
		env       []string
		plainArgs []string
		wantCode  string
	}{
		{
			name:      "invalid language",
			args:      []string{"analyze", "--json", "--lang", "klingon", "."},
			plainArgs: []string{"analyze", "--lang", "klingon", "."},
			wantCode:  "usage",
		},
		{
			name:      "bad numeric flag",
			args:      []string{"gate", "--json", "--held-out-cases", "many"},
			plainArgs: []string{"gate", "--held-out-cases", "many"},
			wantCode:  "usage",
		},
		{
			name:      "unknown flag",
			args:      []string{"analyze", "--json", "--bogus"},
			plainArgs: []string{"analyze", "--bogus"},
			wantCode:  "usage",
		},
		{
			name:      "unknown front door flag",
			args:      []string{"front-door", "build", "--json", "--bogus", "."},
			plainArgs: []string{"front-door", "build", "--bogus", "."},
			wantCode:  "usage",
		},
		{
			name:      "unknown subcommand",
			args:      []string{"nonsense", "--json"},
			plainArgs: []string{"nonsense"},
			wantCode:  "usage",
		},
		{
			name:      "surplus argument",
			args:      []string{"clean", "--json", "one", "two"},
			plainArgs: []string{"clean", "one", "two"},
			wantCode:  "usage",
		},
		{
			name:     "missing result id",
			args:     []string{"result"},
			wantCode: "usage",
		},
		{
			name:      "missing folder",
			args:      []string{"analyze", missing, "--json"},
			plainArgs: []string{"analyze", missing},
			wantCode:  "not_found",
		},
		{
			name:      "gate missing crate",
			args:      []string{"gate", "--json", missing},
			plainArgs: []string{"gate", missing},
			wantCode:  "not_bridged",
		},
		{
			name:      "diff missing crate",
			args:      []string{"diff", "--json", missing},
			plainArgs: []string{"diff", missing},
			wantCode:  "not_bridged",
		},
		{
			name:      "cases missing crate",
			args:      []string{"cases", "--json", missing},
			plainArgs: []string{"cases", missing},
			wantCode:  "not_bridged",
		},
		{
			name:     "kept result expired",
			args:     []string{"result", keptID},
			env:      cacheEnv,
			wantCode: "result_not_kept",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := runCLIProcessWithEnv(t, tc.env, tc.args...)
			if got.code != 2 {
				t.Fatalf("exit code = %d, want 2; stdout=%q stderr=%q", got.code, got.stdout, got.stderr)
			}
			// The envelope is one compact line: no indentation, no trailing second document.
			if !strings.HasSuffix(got.stdout, "\n") || strings.Count(got.stdout, "\n") != 1 {
				t.Errorf("stdout is not one compact line: %q", got.stdout)
			}
			if strings.HasPrefix(got.stdout, "{\n") || strings.Contains(got.stdout, "\n  ") {
				t.Errorf("error envelope is pretty-printed: %q", got.stdout)
			}
			env := decodeJSONObject(t, "stdout", got.stdout)
			if len(env) != 2 {
				t.Errorf("envelope fields = %v, want exactly schema and error", env)
			}
			if env["schema"] != state.Schema("error") {
				t.Errorf("schema = %v, want %s", env["schema"], state.Schema("error"))
			}
			errorValue, ok := env["error"].(map[string]any)
			if !ok {
				t.Fatalf("error is not an object: %#v", env["error"])
			}
			if len(errorValue) != 2 {
				t.Errorf("error fields = %v, want exactly code and message", errorValue)
			}
			if errorValue["code"] != tc.wantCode {
				t.Errorf("code = %v, want %q; message=%v", errorValue["code"], tc.wantCode, errorValue["message"])
			}
			message, _ := errorValue["message"].(string)
			if message == "" {
				t.Error("error message is empty")
			}
			firstLine, _, _ := strings.Cut(got.stderr, "\n")
			if !strings.HasPrefix(firstLine, "error: ") {
				t.Fatalf("stderr first line = %q, want error: prefix", firstLine)
			}
			if !strings.HasPrefix(got.stderr, "error: "+message) {
				t.Errorf("stderr %q does not repeat the envelope message %q", firstLine, message)
			}
			if strings.Contains(got.stderr, `"schema"`) {
				t.Errorf("stderr carries a JSON envelope: %q", got.stderr)
			}
			if strings.Contains(firstLine, "golang-anything:") {
				t.Errorf("stderr has the old command prefix: %q", firstLine)
			}

			if tc.plainArgs != nil {
				plain := runCLIProcessWithEnv(t, tc.env, tc.plainArgs...)
				if plain.code != 2 {
					t.Errorf("plain exit code = %d, want 2", plain.code)
				}
				if plain.stdout != "" {
					t.Errorf("plain stdout = %q, want empty without --json", plain.stdout)
				}
				if !strings.HasPrefix(plain.stderr, "error: ") {
					t.Errorf("plain stderr = %q, want an error: line", plain.stderr)
				}
			}
		})
	}
}

// --version --json is compact and answers the four flag orders the same way. The schema map names
// every registry entry, and analyze's own output carries the advertised schema.
func TestVersionJSONListsSchemas(t *testing.T) {
	var first string
	for i, args := range [][]string{
		{"--version", "--json"},
		{"-V", "--json"},
		{"--json", "-V"},
		{"--json", "--version"},
	} {
		got := runCLIProcess(t, args...)
		if got.code != 0 || got.stderr != "" {
			t.Fatalf("%v: code=%d stderr=%q", args, got.code, got.stderr)
		}
		if i == 0 {
			first = got.stdout
		} else if got.stdout != first {
			t.Errorf("%v stdout differs from --version --json:\n%s\n%s", args, got.stdout, first)
		}
	}
	if !strings.HasSuffix(first, "\n") || strings.Count(first, "\n") != 1 {
		t.Errorf("version JSON is not one compact line: %q", first)
	}
	got := decodeJSONObject(t, "version JSON", first)
	if len(got) != 3 {
		t.Errorf("version JSON fields = %v, want name, version and schemas", got)
	}
	if got["name"] != "golang-anything" {
		t.Errorf("name = %v, want golang-anything", got["name"])
	}
	if got["version"] != version.Package() {
		t.Errorf("version = %v, want %s", got["version"], version.Package())
	}
	schemas, ok := got["schemas"].(map[string]any)
	if !ok {
		t.Fatalf("schemas is not an object: %#v", got["schemas"])
	}
	names := state.SchemaNames()
	if len(schemas) != len(names) {
		t.Errorf("schemas has %d entries, want %d", len(schemas), len(names))
	}
	for _, command := range names {
		if schemas[command] != state.Schema(command) {
			t.Errorf("schemas[%q] = %v, want %s", command, schemas[command], state.Schema(command))
		}
	}

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "sum.ts"), []byte("export function sum(a: number, b: number): number { return a + b }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	analysis := runCLIProcess(t, "analyze", "--json", root)
	if analysis.code != 0 || analysis.stderr != "" {
		t.Fatalf("analyze: code=%d stderr=%q", analysis.code, analysis.stderr)
	}
	report := decodeJSONObject(t, "analyze JSON", analysis.stdout)
	if report["schema"] != schemas["analyze"] {
		t.Errorf("analyze schema = %v, want the advertised %v", report["schema"], schemas["analyze"])
	}

	for _, flag := range []string{"--version", "-V"} {
		plain := runCLIProcess(t, flag)
		if plain.code != 0 || !strings.HasPrefix(plain.stdout, "golang-anything ") || strings.HasPrefix(plain.stdout, "{") {
			t.Errorf("%s plain = code %d stdout %q", flag, plain.code, plain.stdout)
		}
	}
}

// Success documents are pretty-printed, one JSON value, and silent on stderr. The result command's
// stored document is not an error, so it follows the pretty result convention too.
func TestJSONSuccessIsPrettyAndCarriesNoExtraOutput(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "sum.ts"), []byte("export function sum(a: number, b: number): number { return a + b }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := runCLIProcess(t, "analyze", "--json", root)
	if got.code != 0 || got.stderr != "" {
		t.Fatalf("analyze: code=%d stdout=%q stderr=%q", got.code, got.stdout, got.stderr)
	}
	if !strings.HasPrefix(got.stdout, "{\n") || !strings.Contains(got.stdout, "\n  \"schema\": ") {
		t.Errorf("analyze output is not pretty-printed JSON: %q", got.stdout)
	}
	_ = decodeJSONObject(t, "analyze stdout", got.stdout)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "saved.json"), []byte(`{"items":[{"n":1},{"n":2}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got = runCLIProcess(t, "result", "--dir", dir, "saved")
	if got.code != 0 || got.stderr != "" {
		t.Fatalf("result: code=%d stdout=%q stderr=%q", got.code, got.stdout, got.stderr)
	}
	if !strings.HasPrefix(got.stdout, "{\n") || !strings.Contains(got.stdout, "\n  \"items\": ") {
		t.Errorf("result output is not pretty-printed JSON: %q", got.stdout)
	}
	_ = decodeJSONObject(t, "result stdout", got.stdout)
}

// The encoder must not HTML-escape messages: a reader sees the path or comparison the tool printed
// on stderr, not \u003c / \u0026 escapes. One trailing newline keeps the envelope compact.
func TestErrorJSONDoesNotHTMLEscapeAndHasOneNewline(t *testing.T) {
	var buf bytes.Buffer
	message := `compare a < b & c > d`
	if err := writeErrorJSON(&buf, "usage", message); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	if strings.Count(got, "\n") != 1 || !strings.HasSuffix(got, "\n") {
		t.Errorf("envelope is not one line: %q", got)
	}
	if strings.Contains(got, `\u003c`) || strings.Contains(got, `\u0026`) || !strings.Contains(got, message) {
		t.Errorf("message was escaped or changed: %q", got)
	}
	env := decodeJSONObject(t, "envelope", got)
	if env["error"].(map[string]any)["message"] != message {
		t.Errorf("round trip message = %v, want %q", env["error"].(map[string]any)["message"], message)
	}
}

// A closed pipe makes the write fail. The helper reports that failure instead of panicking, so the
// caller can still put the error: line on stderr, and no partial JSON is followed by a second value.
func TestErrorJSONReportsABrokenPipe(t *testing.T) {
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := read.Close(); err != nil {
		t.Fatal(err)
	}
	err = writeErrorJSON(write, "usage", "stdout went away")
	_ = write.Close()
	if err == nil {
		t.Fatal("writeErrorJSON to a closed pipe succeeded")
	}
	if runtime.GOOS == "windows" && !strings.Contains(strings.ToLower(err.Error()), "pipe") {
		t.Logf("closed pipe error: %v", err)
	}
}

// Windows reports a missing file with a locale-dependent sentence. The envelope code must follow
// the error chain to os.ErrNotExist rather than depend on the English text.
func TestErrorCodeRecognizesErrNotExist(t *testing.T) {
	err := &wrappedNotExist{message: "the system could not find the path"}
	if got := errorCode(err); got != "not_found" {
		t.Fatalf("errorCode(%v) = %q, want not_found", err, got)
	}
}

type wrappedNotExist struct{ message string }

func (e *wrappedNotExist) Error() string { return e.message }
func (e *wrappedNotExist) Unwrap() error { return os.ErrNotExist }
