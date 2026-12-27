package mcp

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/app"
	"github.com/XiaoBinGan/golang-anything/internal/frontdoor"
)

func TestAppRecordHTTPFlagsMapServerOptions(t *testing.T) {
	flags, present, err := appRecordHTTPFlags(t.TempDir(), map[string]any{
		"http": true, "port": float64(8123), "args": []any{"--db", "x"},
		"fresh": []any{"data"}, "pace": float64(7), "ready_timeout": float64(9),
		"ready": "GET /health", "traps": false,
	})
	if err != nil || !present || flags == nil {
		t.Fatalf("flags=%+v present=%v err=%v", flags, present, err)
	}
	if !flags.HTTP || flags.NoHTTP || flags.Port == nil || *flags.Port != 8123 {
		t.Errorf("HTTP/port flags = %+v", flags)
	}
	if strings.Join(flags.Args, ",") != "--db,x" || strings.Join(flags.Fresh, ",") != "data" {
		t.Errorf("args/fresh flags = %+v", flags)
	}
	if flags.PaceMS == nil || *flags.PaceMS != 7 || flags.ReadySecs == nil || *flags.ReadySecs != 9 ||
		flags.Ready == nil || *flags.Ready != "GET /health" || !flags.NoTraps {
		t.Errorf("pace/readiness/traps flags = %+v", flags)
	}
	// A plain CLI recording keeps using args as its command prefix.
	if flags, present, err := appRecordHTTPFlags(t.TempDir(), map[string]any{"args": []any{"--flag"}}); err != nil || present || flags != nil {
		t.Errorf("CLI args selected server mode: flags=%+v present=%v err=%v", flags, present, err)
	}
	if _, _, err := appRecordHTTPFlags(t.TempDir(), map[string]any{"pace": float64(-1)}); err == nil {
		t.Error("negative pace was accepted")
	}
}

func TestAppRecordToolPersistsHTTPServerOptions(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "data.txt"), []byte("fresh data\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "server.py")
	const source = `import os
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        body = b"ok" if self.path in ("/hello", "/health") else b"missing"
        self.send_response(200 if self.path in ("/hello", "/health") else 404)
        self.send_header("Content-Type", "text/plain")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)
    def log_message(self, *args):
        pass
ThreadingHTTPServer(("127.0.0.1", int(os.environ["PORT"])), Handler).serve_forever()
`
	if err := os.WriteFile(script, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	inputs := filepath.Join(t.TempDir(), "inputs.jsonl")
	if err := os.WriteFile(inputs, []byte("{\"name\":\"hello\",\"method\":\"GET\",\"path\":\"/hello\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	args := map[string]any{
		"repo": repo, "run": []any{python, script}, "inputs": inputs,
		"http": true, "args": []any{"--alpha"}, "fresh": []any{"data.txt"},
		"pace": float64(1), "ready_timeout": float64(5), "ready": "GET /health", "traps": false,
	}
	text, err := appRecordTool(args)
	if err != nil {
		t.Fatalf("appRecordTool: %v\n%s", err, text)
	}
	var recorded app.Outcome
	if err := json.Unmarshal([]byte(text), &recorded); err != nil {
		t.Fatalf("record result is not JSON: %v\n%s", err, text)
	}
	if recorded.Cases != 1 {
		t.Fatalf("recorded cases = %+v, want the one input without traps", recorded)
	}
	config, err := app.LoadConfig(repo)
	if err != nil || config == nil {
		t.Fatalf("config = %v, err = %v", config, err)
	}
	var httpConfig struct {
		Args         []string `json:"args"`
		Fresh        []string `json:"fresh"`
		PaceMS       *uint64  `json:"pace_ms"`
		ReadySecs    *uint64  `json:"ready_secs"`
		ReadyRequest *string  `json:"ready_request"`
	}
	if err := json.Unmarshal(config.HTTP, &httpConfig); err != nil {
		t.Fatalf("http config = %s: %v", config.HTTP, err)
	}
	if strings.Join(httpConfig.Args, ",") != "--alpha" || strings.Join(httpConfig.Fresh, ",") != "data.txt" {
		t.Errorf("server args/fresh = %+v", httpConfig)
	}
	if httpConfig.PaceMS == nil || *httpConfig.PaceMS != 1 || httpConfig.ReadySecs == nil || *httpConfig.ReadySecs != 5 ||
		httpConfig.ReadyRequest == nil || *httpConfig.ReadyRequest != "GET /health" {
		t.Errorf("server pace/readiness = %+v", httpConfig)
	}
	if raw, err := os.ReadFile(filepath.Join(app.CasesDir(repo), app.HTTPDir, "files", "data.txt")); err != nil || string(raw) != "fresh data\n" {
		t.Errorf("saved fresh snapshot = %q, %v", raw, err)
	}
}

func TestAppReplayToolHonoursRedact(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture is a shell script")
	}
	repo := t.TempDir()
	bin := filepath.Join(t.TempDir(), "prog")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nprintf '%s' 'first\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	inputs := filepath.Join(t.TempDir(), "inputs.jsonl")
	if err := os.WriteFile(inputs, []byte("{\"name\":\"token=SECRET\",\"argv\":[]}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := appRecordTool(map[string]any{"repo": repo, "run": []any{bin}, "inputs": inputs}); err != nil {
		t.Fatalf("appRecordTool: %v", err)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nprintf '%s' 'second SECRET\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	text, err := appReplayTool(map[string]any{"repo": repo, "redact": true})
	if err != nil {
		t.Fatalf("appReplayTool: %v\n%s", err, text)
	}
	var result struct {
		Failures []string `json:"failures"`
	}
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		t.Fatalf("replay result is not JSON: %v\n%s", err, text)
	}
	if len(result.Failures) == 0 {
		t.Fatalf("changed output was not reported: %s", text)
	}
	if strings.Contains(text, "SECRET") {
		t.Fatalf("redacted replay leaked a case name or value: %s", text)
	}
	report, err := os.ReadFile(filepath.Join(app.CasesDir(repo), app.ReportFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(report), "SECRET") {
		t.Fatalf("redacted replay report leaked a case name or value:\n%s", report)
	}
}

func TestShadowToolPassesMirrorOptions(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "math.ts"), []byte("export function twice(x: number): number { return x * 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(root, "go-ports", "math-go")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "index.cjs"), []byte("module.exports = {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), []byte(`{"unit":"src/math.ts","exports":[{"name":"twice","blocked":""}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	text, err := shadowTool(map[string]any{
		"crate": crate, "sample": float64(0.5), "until": "2030-01-01",
		"side_effects": []any{"twice"},
	})
	if err != nil {
		t.Fatalf("shadowTool: %v", err)
	}
	var result struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(result.Path)
	if err != nil {
		t.Fatal(err)
	}
	module := string(raw)
	until := strconv.FormatInt(time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC).Unix(), 10)
	for _, want := range []string{"const SAMPLE = 0.5", "const UNTIL = " + until, `const SIDE_EFFECTS = new Set(["twice"])`} {
		if !strings.Contains(module, want) {
			t.Errorf("shadow module is missing %q:\n%s", want, module)
		}
	}
}

func TestFrontDoorToolsApplyExplicitCommandsAndWireAll(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture is a shell script")
	}
	repo := t.TempDir()
	bin := filepath.Join(t.TempDir(), "prog")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nprintf 'prog %s\\n' \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := appRecordTool(map[string]any{"repo": repo, "run": []any{bin}}); err != nil {
		t.Fatalf("appRecordTool: %v", err)
	}
	text, err := appFrontDoorTool(map[string]any{
		"repo": repo, "check": false, "commands": []any{"--help", "--version"},
	})
	if err != nil {
		t.Fatalf("appFrontDoorTool: %v\n%s", err, text)
	}
	var scaffold struct {
		Commands []frontdoor.Command `json:"commands"`
	}
	if err := json.Unmarshal([]byte(text), &scaffold); err != nil {
		t.Fatalf("front door result is not JSON: %v\n%s", err, text)
	}
	if len(scaffold.Commands) != 2 || scaffold.Commands[0].Key != "--help" || scaffold.Commands[1].Key != "--version" {
		t.Fatalf("explicit commands = %+v", scaffold.Commands)
	}
	text, err = appWireTool(map[string]any{
		"repo": repo, "unit": "unit", "commands": []any{"--help", "--version"}, "check": false,
	})
	if err != nil {
		t.Fatalf("appWireTool: %v\n%s", err, text)
	}
	var wired struct {
		Commands []string `json:"commands"`
		Replay   any      `json:"replay"`
	}
	if err := json.Unmarshal([]byte(text), &wired); err != nil {
		t.Fatalf("wire result is not JSON: %v\n%s", err, text)
	}
	if strings.Join(wired.Commands, ",") != "--help,--version" || wired.Replay != nil {
		t.Errorf("wire result = %+v", wired)
	}
	state, err := frontdoor.LoadState(repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Units) != 1 || strings.Join(state.Units[0].Commands, ",") != "--help,--version" {
		t.Errorf("wired state = %+v", state.Units)
	}
	hooks, err := os.ReadFile(filepath.Join(repo, frontdoor.Dir, "hooks_wired.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"--help", "--version"} {
		if !strings.Contains(string(hooks), `wired["`+command+`"]`) {
			t.Errorf("wired handler %q missing:\n%s", command, hooks)
		}
	}
}

func TestFrontDoorCheckOutcomesCarryFailedVerdict(t *testing.T) {
	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"app_wire", map[string]any{"replay": map[string]any{"cases": float64(2), "passed": float64(1), "failed": []any{"case differs"}}}},
		{"app_front_door", map[string]any{"check": map[string]any{"cases": float64(1), "passed": float64(0), "failed": []any{"case differs"}}}},
	} {
		result := toolResult(tc.name, mustJSON(t, tc.body))
		if result["isError"] != true {
			t.Errorf("%s failed check isError = %v, want true", tc.name, result["isError"])
		}
	}
	clean := toolResult("app_wire", mustJSON(t, map[string]any{"replay": map[string]any{"cases": float64(2), "passed": float64(2), "failed": []any{}}}))
	if clean["isError"] != false {
		t.Errorf("passing check isError = %v, want false", clean["isError"])
	}
}

func TestAppWireToolResolvesUnitCrateModuleAndExport(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture is a shell script")
	}
	repo := t.TempDir()
	bin := filepath.Join(t.TempDir(), "prog")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nprintf 'prog %s\\n' \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := appRecordTool(map[string]any{"repo": repo, "run": []any{bin}}); err != nil {
		t.Fatalf("appRecordTool: %v", err)
	}
	if _, err := appFrontDoorTool(map[string]any{"repo": repo, "check": false, "commands": []any{"--help"}}); err != nil {
		t.Fatalf("appFrontDoorTool: %v", err)
	}
	crate := filepath.Join(repo, "go-ports", "math-go")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "go.mod"), []byte("module example.com/math-go\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), []byte(`{"exports":[{"name":"twice","blocked":""},{"name":"blocked","blocked":"state"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := appWireTool(map[string]any{"repo": repo, "unit": "math-go", "commands": []any{"--help"}, "check": false}); err != nil {
		t.Fatalf("appWireTool: %v", err)
	}
	state, err := frontdoor.LoadState(repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Units) != 1 || state.Units[0].Path != "example.com/math-go" {
		t.Fatalf("wired unit did not resolve the crate module: %+v", state.Units)
	}
	hooks, err := os.ReadFile(filepath.Join(repo, frontdoor.Dir, "hooks_wired.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(hooks), `portstore "example.com/math-go"`) || !strings.Contains(string(hooks), `portstore.Call("twice", args)`) {
		t.Fatalf("generated hook does not call the crate module and export:\n%s", hooks)
	}
}
