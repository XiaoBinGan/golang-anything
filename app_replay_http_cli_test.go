package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/app"
)

// TestAppReplayHTTPHelperProcess is the local server launched by app replay
// --build in the CLI tests below.
func TestAppReplayHTTPHelperProcess(t *testing.T) {
	if os.Getenv("GA_APP_REPLAY_CLI_HELPER") != "1" {
		return
	}
	port := os.Getenv("PORT")
	if port == "" {
		fmt.Fprintln(os.Stderr, "PORT was not injected")
		os.Exit(2)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})
	mux.HandleFunc("/wrong", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "wrong")
	})
	server := &http.Server{Addr: net.JoinHostPort("127.0.0.1", port), Handler: mux}
	if err := server.ListenAndServe(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func appReplayHTTPTestBuild(t *testing.T) string {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	quoted := executable
	if strings.ContainsAny(executable, " \t'\"\\#|&;<>`") {
		quoted = strconv.Quote(executable)
	}
	return "env GA_APP_REPLAY_CLI_HELPER=1 " + quoted + " -test.run=^TestAppReplayHTTPHelperProcess$"
}

func writeAppReplayHTTPTestFixture(t *testing.T, repo, name, path string, status int, body string) {
	t.Helper()
	dir := filepath.Join(repo, app.Dir, app.HTTPDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	doc := fmt.Sprintf("[request]\nmethod = %q\npath = %q\n\n[response]\nstatus = %d\noptional_headers = []\n\n[response.headers]\n%q = %q\n",
		http.MethodGet, path, status, "content-type", "text/plain; charset=utf-8")
	if err := os.WriteFile(filepath.Join(dir, name+".toml"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".body"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeAppReplayHTTPTestManifest(t *testing.T, repo string, fixtures ...string) {
	t.Helper()
	dir := filepath.Join(repo, app.Dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{"http": map[string]any{"fixtures": fixtures}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAppReplayHTTPCaseSelectionAndJSON(t *testing.T) {
	repo := t.TempDir()
	writeAppReplayHTTPTestManifest(t, repo,
		"http/capture-0000000001.toml",
		"http/capture-0000000002.toml",
	)
	writeAppReplayHTTPTestFixture(t, repo, "capture-0000000001", "/ok", http.StatusOK, "ok")
	// This case would fail if it were replayed: the helper answers 200 "wrong".
	writeAppReplayHTTPTestFixture(t, repo, "capture-0000000002", "/wrong", http.StatusInternalServerError, "expected")

	out, _, err := runAppCaptured(t, "replay", "--build", appReplayHTTPTestBuild(t),
		"--case", "capture-0000000001", "--json", repo)
	if err != nil {
		t.Fatalf("app replay --case: %v (output %q)", err, out)
	}
	var outcome app.Outcome
	if err := json.Unmarshal([]byte(out), &outcome); err != nil {
		t.Fatalf("replay --json output %q: %v", out, err)
	}
	if outcome.Cases != 1 || outcome.Passed != 1 || len(outcome.Failed) != 0 {
		t.Fatalf("outcome: %+v", outcome)
	}
	report, err := os.ReadFile(filepath.Join(repo, app.Dir, app.ReportFile))
	if err != nil {
		t.Fatal(err)
	}
	if string(report) != "# App replay\n\nPassed: 1/1\n\nEvery case matches.\n" {
		t.Fatalf("HTTP replay report:\n%q", report)
	}
}

func TestAppReplayHTTPFixedPortIsChecked(t *testing.T) {
	repo := t.TempDir()
	writeAppReplayHTTPTestManifest(t, repo, "http/capture-0000000001.toml")
	writeAppReplayHTTPTestFixture(t, repo, "capture-0000000001", "/ok", http.StatusOK, "ok")
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	_, _, err = runAppCaptured(t, "replay", "--build", appReplayHTTPTestBuild(t),
		"--port", strconv.Itoa(port), repo)
	if err == nil || !strings.Contains(err.Error(), "already in use") {
		t.Fatalf("app replay --port busy = %v, want fixed port rejection", err)
	}
}

func TestAppReplayRejectsFlagsFromTheOtherMode(t *testing.T) {
	empty := t.TempDir()
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"build on CLI cases", []string{"replay", "--build", "true", empty}, "--build applies to recorded HTTP server cases"},
		{"port on CLI cases", []string{"replay", "--port", "9", empty}, "--port applies only to recorded HTTP server cases"},
		{"invalid port", []string{"replay", "--port", "70000", empty}, "--port must be between 1 and 65535"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := runApp(test.args)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("runApp(%q) = %v, want %q", test.args, err, test.want)
			}
		})
	}

	repo := t.TempDir()
	writeAppReplayHTTPTestManifest(t, repo, "http/capture-0000000001.toml")
	_, _, err := runAppCaptured(t, "replay", "--build", appReplayHTTPTestBuild(t),
		"--args", "x", repo)
	if err == nil || !strings.Contains(err.Error(), "--args applies to recorded CLI cases, not HTTP captures") {
		t.Fatalf("app replay HTTP --args = %v, want mode mismatch", err)
	}
}
