package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/effects"
)

func TestHTTPRecordHelperProcess(t *testing.T) {
	if os.Getenv("GA_HTTP_RECORD_HELPER") != "1" {
		return
	}
	port, err := strconv.Atoi(os.Getenv("PORT"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "bad PORT")
		os.Exit(2)
	}
	var health atomic.Int64
	late := os.Getenv("GA_HTTP_RECORD_MODE") == "late"
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if late && health.Add(1) <= 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("warming"))
			return
		}
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/item", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"abc123","name":"sample"}`))
	})
	mux.HandleFunc("/items/abc123", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_, _ = w.Write(body)
	})
	mux.HandleFunc("/fresh", func(w http.ResponseWriter, r *http.Request) {
		raw, err := os.ReadFile(filepath.Join("data", "msg.txt"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if err := os.WriteFile(filepath.Join("data", "msg.txt"), append(raw, 'x'), 0o644); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_, _ = w.Write(raw)
	})
	mux.HandleFunc("/effect", func(w http.ResponseWriter, r *http.Request) {
		resp, err := http.Get("http://effect.test/record")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		_ = resp.Body.Close()
		_, _ = w.Write([]byte("done"))
	})
	mux.HandleFunc("/arg", func(w http.ResponseWriter, r *http.Request) {
		for _, arg := range os.Args {
			if arg == "mode-a" {
				_, _ = w.Write([]byte("yes"))
				return
			}
		}
		_, _ = w.Write([]byte("no"))
	})
	mux.HandleFunc("/leak", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(os.Getenv("GA_HTTP_RECORD_LEAK")))
	})
	server := &http.Server{Addr: "127.0.0.1:" + strconv.Itoa(port), Handler: mux}
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Exit(0)
}

func writeHTTPRecordInputs(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "inputs.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func httpRecordTestServer(t *testing.T, mode string) (exe string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the process-group stop fixture is Unix-specific")
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GA_HTTP_RECORD_HELPER", "1")
	t.Setenv("GA_HTTP_RECORD_MODE", mode)
	return executable
}

func TestHTTPRecordLaunchFreshReadyArgsEffectsAndReplay(t *testing.T) {
	exe := httpRecordTestServer(t, "late")
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "data", "msg.txt"), []byte("base"), 0o644); err != nil {
		t.Fatal(err)
	}
	inputs := writeHTTPRecordInputs(t,
		`{"method":"GET","path":"/item"}`,
		`{"method":"GET","path":"/items/abc123"}`,
		`{"method":"POST","path":"/echo","headers":{"X-Test":"yes"},"body":"hello"}`,
		`{"method":"GET","path":"/fresh"}`,
		`{"method":"GET","path":"/effect"}`,
		`{"method":"GET","path":"/arg"}`,
	)
	ready := "GET /health"
	readySecs := uint64(10)
	effectConfig := &effects.EffectsConfig{HTTP: true}
	out, err := Record(Options{
		Repo: repo, Command: exe, Args: []string{"-test.run=^TestHTTPRecordHelperProcess$"},
		Inputs: inputs, Timeout: 5 * time.Second, Effects: effectConfig,
		HTTP: &HTTPRecordFlags{
			HTTP: true, Args: []string{"mode-a"}, Fresh: []string{"data"},
			Ready: &ready, ReadySecs: &readySecs, NoTraps: true,
		},
	})
	if err != nil {
		t.Fatalf("Record HTTP: %v", err)
	}
	if out.Cases != 6 || len(out.Notes) == 0 || !strings.Contains(strings.Join(out.Notes, "\n"), "HTTP:") {
		t.Fatalf("outcome: %+v", out)
	}
	config, err := LoadConfig(repo)
	if err != nil || config == nil {
		t.Fatalf("LoadConfig: %v, %v", config, err)
	}
	httpConfig, err := decodeHTTPConfig(config.HTTP)
	if err != nil || httpConfig == nil {
		t.Fatalf("http config: %v, %v", httpConfig, err)
	}
	if len(httpConfig.Args) != 1 || httpConfig.Args[0] != "mode-a" ||
		len(httpConfig.Fresh) != 1 || httpConfig.Fresh[0] != "data" ||
		httpConfig.ReadyRequest == nil || *httpConfig.ReadyRequest != ready ||
		httpConfig.ReadyTimeout() != 10 || len(config.Run) != 2 {
		t.Fatalf("saved http config: %+v run=%v", httpConfig, config.Run)
	}
	snapshot, err := os.ReadFile(filepath.Join(out.Dir, "files", "data", "msg.txt"))
	if err != nil || string(snapshot) != "base" {
		t.Fatalf("fresh snapshot = %q, %v", snapshot, err)
	}
	firstToml, err := os.ReadFile(filepath.Join(out.Dir, "capture-0000000001.toml"))
	if err != nil || !strings.Contains(string(firstToml), "recorded_path") {
		t.Fatalf("producer flow fixture:\n%s\n%v", firstToml, err)
	}
	firstBody, err := os.ReadFile(filepath.Join(out.Dir, "capture-0000000001.body"))
	if err != nil || !strings.Contains(string(firstBody), `"$flow_binding":"id"`) {
		t.Fatalf("producer flow body = %q, %v", firstBody, err)
	}
	secondToml, err := os.ReadFile(filepath.Join(out.Dir, "capture-0000000002.toml"))
	if err != nil || !strings.Contains(string(secondToml), "{{id}}") {
		t.Fatalf("consumer flow fixture:\n%s\n%v", secondToml, err)
	}
	effectsRaw, err := os.ReadFile(filepath.Join(out.Dir, "capture-0000000005.effects"))
	if err != nil || !strings.Contains(string(effectsRaw), "effect.test") {
		t.Fatalf("effects fixture = %q, %v", effectsRaw, err)
	}
	argBody, err := os.ReadFile(filepath.Join(out.Dir, "capture-0000000006.body"))
	if err != nil || string(argBody) != "yes" {
		t.Fatalf("server args body = %q, %v", argBody, err)
	}

	replay, err := ReplayHTTP(repo, HTTPReplayOptions{
		Timeout: 5 * time.Second, ReadyTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ReplayHTTP: %v", err)
	}
	if replay.Cases != 6 || replay.Passed != 6 || len(replay.Failed) != 0 {
		t.Fatalf("replay outcome: %+v", replay)
	}
}

func TestHTTPRecordGeneratesTrapsWithoutFlowMarkers(t *testing.T) {
	exe := httpRecordTestServer(t, "")
	repo := t.TempDir()
	inputs := writeHTTPRecordInputs(t,
		`{"method":"GET","path":"/item"}`,
		`{"method":"GET","path":"/items/abc123"}`,
	)
	out, err := Record(Options{
		Repo: repo, Command: exe, Args: []string{"-test.run=^TestHTTPRecordHelperProcess$"},
		Inputs: inputs, Timeout: 5 * time.Second,
		HTTP: &HTTPRecordFlags{HTTP: true},
	})
	if err != nil {
		t.Fatalf("Record HTTP traps: %v", err)
	}
	if out.Cases <= 2 {
		t.Fatalf("expected generated trap cases, got %d: %+v", out.Cases, out)
	}
	entries, err := os.ReadDir(out.Dir)
	if err != nil {
		t.Fatal(err)
	}
	traps := 0
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".toml") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(out.Dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "rust-anything-missing") || strings.Contains(string(raw), "h\\u00e9llo") ||
			strings.Contains(string(raw), "héllo") {
			if strings.Contains(string(raw), "recorded_path") {
				t.Fatalf("a generated trap became a flow: %s", raw)
			}
			traps++
		}
	}
	if traps == 0 {
		t.Fatalf("no generated trap fixtures in %s", out.Dir)
	}
	if !strings.Contains(strings.Join(out.Notes, "\n"), "trap fixture(s)") {
		t.Fatalf("outcome does not report traps: %+v", out.Notes)
	}
}

func TestHTTPRecordConfigMergeValidationAndReset(t *testing.T) {
	port := 8080
	readySecs := uint64(9)
	ready := "GET /health"
	pace := uint64(12)
	oldHTTP, _ := json.Marshal(map[string]any{
		"port": port, "args": []string{"a"}, "fresh": []string{"data"},
		"pace_ms": pace, "ready_secs": readySecs, "ready_request": ready,
	})
	saved := &Config{HTTP: oldHTTP}
	kept, err := mergeHTTPRecordConfig(saved, &HTTPRecordFlags{NoArgs: true})
	if err != nil || kept == nil || kept.Port == nil || *kept.Port != 8080 || len(kept.Args) != 0 ||
		len(kept.Fresh) != 1 || kept.ReadyTimeout() != 9 || kept.PaceMS == nil || *kept.PaceMS != 12 {
		t.Fatalf("keep/reset config = %+v, %v", kept, err)
	}
	zero, ten, clear := 0, uint64(10), uint64(0)
	cleared, err := mergeHTTPRecordConfig(saved, &HTTPRecordFlags{
		Port: &zero, NoFresh: true, PaceMS: &clear, ReadySecs: &ten,
	})
	if err != nil || cleared.Port != nil || cleared.PaceMS != nil || len(cleared.Fresh) != 0 ||
		cleared.ReadySecs == nil || *cleared.ReadySecs != 10 || cleared.ReadyRequest == nil {
		t.Fatalf("clear config = %+v, %v", cleared, err)
	}
	if got, err := mergeHTTPRecordConfig(saved, &HTTPRecordFlags{NoHTTP: true}); err != nil || got != nil {
		t.Fatalf("no-http = %+v, %v", got, err)
	}
	for _, bad := range []string{"health", "get /health", "GET health", "GET  /health", " /health", "GET /health ", "GET /health extra"} {
		if err := CheckReadyRequest(bad); err == nil {
			t.Fatalf("ready %q accepted", bad)
		}
	}
	for _, good := range []string{"/health", "GET /health", "HEAD /", "POST /api/ready?x=1"} {
		if err := CheckReadyRequest(good); err != nil {
			t.Fatalf("ready %q: %v", good, err)
		}
	}
	if _, err := mergeHTTPRecordConfig(nil, &HTTPRecordFlags{NoHTTP: true, Ready: &ready}); err == nil {
		t.Fatal("--no-http with --ready accepted")
	}
	if _, err := mergeHTTPRecordConfig(nil, &HTTPRecordFlags{NoArgs: true}); err != nil {
		t.Fatalf("no-args must not imply server mode: %v", err)
	}
}

func TestHTTPRecordScansLocalCurlExamples(t *testing.T) {
	repo := t.TempDir()
	readme := "# API\n\n```sh\n$ curl -s -X POST \\\n  -H 'X-Test: yes' \\\n  -d '{\"name\":\"sample\"}' \\\n  'http://127.0.0.1:3000/items?x=1'\n```\n\n```sh\ncurl http://example.test/not-local\ncurl http://localhost:3001/health | jq .\n```\n"
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte(readme), 0o644); err != nil {
		t.Fatal(err)
	}
	requests := scanHTTPRecordExamples(repo)
	if len(requests) != 1 {
		t.Fatalf("requests = %+v, want one local curl example", requests)
	}
	req := requests[0]
	if req.Method != "POST" || req.Target != "/items?x=1" || string(req.Body) != `{"name":"sample"}` || !req.HasBody {
		t.Fatalf("parsed curl: %+v body=%q", req, req.Body)
	}
	headers := map[string]string{}
	for _, header := range req.Headers {
		headers[strings.ToLower(header.Name)] = header.Value
	}
	if headers["x-test"] != "yes" || headers["content-type"] != "application/x-www-form-urlencoded" {
		t.Fatalf("parsed headers: %+v", req.Headers)
	}
	plans, err := planHTTPRecord(repo, "", true)
	if err != nil || len(plans) != 1 || plans[0].req.Target != "/items?x=1" {
		t.Fatalf("plans = %+v, %v", plans, err)
	}
}

func TestHTTPRecordBinaryCurlBodyRoundTripsThroughBase64(t *testing.T) {
	repo := t.TempDir()
	raw := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0xff}
	if err := os.WriteFile(filepath.Join(repo, "photo.bin"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	req, ok := parseHTTPRecordCurl("curl --data-binary @photo.bin -H 'Content-Type: image/png' http://localhost:8080/upload", repo, repo)
	if !ok || req.Method != "POST" || req.Target != "/upload" || string(req.Body) != string(raw) {
		t.Fatalf("binary curl = %+v, ok=%v body=%v", req, ok, req.Body)
	}
	record := newCaptureRecord(&req, &wireResponse{Code: 200, Headers: []httpHeader{{Name: "Content-Type", Value: "text/plain"}}, Body: []byte("ok")})
	fixture := record.fixture()
	if !fixture.hasBodyBase64 || fixture.bodyBase64 != "iVBORw0KGgoA/w==" {
		t.Fatalf("fixture binary fields = base64=%q has=%v", fixture.bodyBase64, fixture.hasBodyBase64)
	}
	doc, err := formatHTTPReplayFixture(fixture)
	if err != nil || !strings.Contains(doc, `body_base64 = "iVBORw0KGgoA/w=="`) {
		t.Fatalf("fixture doc:\n%s\n%v", doc, err)
	}
}

func TestHTTPRecordRefusesEnvironmentSecretAndPreservesLastRecording(t *testing.T) {
	exe := httpRecordTestServer(t, "")
	repo := t.TempDir()
	firstInputs := writeHTTPRecordInputs(t, `{"method":"GET","path":"/item"}`)
	out, err := Record(Options{
		Repo: repo, Command: exe, Args: []string{"-test.run=^TestHTTPRecordHelperProcess$"},
		Inputs: firstInputs, Timeout: 5 * time.Second,
		HTTP: &HTTPRecordFlags{HTTP: true, NoTraps: true},
	})
	if err != nil {
		t.Fatalf("first Record: %v", err)
	}
	bodyPath := filepath.Join(out.Dir, "capture-0000000001.body")
	before, err := os.ReadFile(bodyPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MY_GA_RECORD_TOKEN", "supersecret123")
	t.Setenv("GA_HTTP_RECORD_LEAK", "supersecret123")
	secondInputs := writeHTTPRecordInputs(t, `{"method":"GET","path":"/leak"}`)
	_, err = Record(Options{
		Repo: repo, Command: exe, Args: []string{"-test.run=^TestHTTPRecordHelperProcess$"},
		Inputs: secondInputs, Timeout: 5 * time.Second,
		HTTP: &HTTPRecordFlags{HTTP: true, NoTraps: true},
	})
	if err == nil || !strings.Contains(err.Error(), "MY_GA_RECORD_TOKEN") || strings.Contains(err.Error(), "supersecret123") {
		t.Fatalf("secret refusal error = %v", err)
	}
	after, err := os.ReadFile(bodyPath)
	if err != nil || string(after) != string(before) {
		t.Fatalf("last recording changed on refusal: %q, %v", after, err)
	}
	if config, err := LoadConfig(repo); err != nil || config == nil || len(config.Recorded) != 1 || config.Recorded[0] != "capture-0000000001" {
		t.Fatalf("config after refusal = %+v, %v", config, err)
	}
	entries, err := os.ReadDir(filepath.Join(repo, Dir))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".record-") {
			t.Fatalf("staging directory left behind: %s", entry.Name())
		}
	}
}

func TestHTTPRecordDumpFailureKeepsOldCasesAndFreshSnapshot(t *testing.T) {
	exe := httpRecordTestServer(t, "")
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "data", "msg.txt"), []byte("base"), 0o644); err != nil {
		t.Fatal(err)
	}
	firstInputs := writeHTTPRecordInputs(t, `{"method":"GET","path":"/item"}`)
	out, err := Record(Options{
		Repo: repo, Command: exe, Args: []string{"-test.run=^TestHTTPRecordHelperProcess$"},
		Inputs: firstInputs, Timeout: 5 * time.Second,
		HTTP: &HTTPRecordFlags{HTTP: true, Fresh: []string{"data"}, NoTraps: true},
	})
	if err != nil {
		t.Fatalf("first Record: %v", err)
	}
	oldBody, err := os.ReadFile(filepath.Join(out.Dir, "capture-0000000001.body"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "data", "msg.txt"), []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	counter := filepath.Join(t.TempDir(), "count")
	dump := fmt.Sprintf("n=$(cat '%s' 2>/dev/null || echo 0); n=$((n+1)); echo $n > '%s'; if [ $n -eq 2 ] || [ $n -eq 4 ]; then echo broken >&2; exit 1; fi; echo ok", counter, counter)
	secondInputs := writeHTTPRecordInputs(t,
		`{"method":"GET","path":"/item"}`,
		`{"method":"POST","path":"/echo","body":"second"}`,
	)
	_, err = Record(Options{
		Repo: repo, Command: exe, Args: []string{"-test.run=^TestHTTPRecordHelperProcess$"},
		Inputs: secondInputs, Timeout: 5 * time.Second, Effects: &effects.EffectsConfig{DBDump: &dump},
		HTTP: &HTTPRecordFlags{HTTP: true, Fresh: []string{"data"}, NoTraps: true},
	})
	if err == nil || !strings.Contains(err.Error(), "--db-dump failed") {
		t.Fatalf("dump failure error = %v", err)
	}
	afterBody, err := os.ReadFile(filepath.Join(out.Dir, "capture-0000000001.body"))
	if err != nil || string(afterBody) != string(oldBody) {
		t.Fatalf("old case changed by failed record: %q, %v", afterBody, err)
	}
	snapshot, err := os.ReadFile(filepath.Join(out.Dir, "files", "data", "msg.txt"))
	if err != nil || string(snapshot) != "base" {
		t.Fatalf("snapshot after failed record = %q, %v", snapshot, err)
	}
	config, err := LoadConfig(repo)
	if err != nil || config == nil || len(config.Recorded) != 1 || config.Effects != nil {
		t.Fatalf("config after failed record = %+v, %v", config, err)
	}
	entries, err := os.ReadDir(filepath.Join(repo, Dir))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".record-") {
			t.Fatalf("staging directory left behind: %s", entry.Name())
		}
	}
}
