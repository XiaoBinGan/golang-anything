package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/app"
)

func TestAppRecordHTTPCLIHelper(t *testing.T) {
	if os.Getenv("GA_HTTP_RECORD_CLI_HELPER") != "1" {
		return
	}
	port, err := strconv.Atoi(os.Getenv("PORT"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "bad PORT")
		os.Exit(2)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("/item", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"id":"abc123"}`)) })
	mux.HandleFunc("/items/abc123", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"ok":true}`)) })
	mux.HandleFunc("/arg", func(w http.ResponseWriter, r *http.Request) {
		for _, arg := range os.Args {
			if arg == "mode-a" {
				_, _ = w.Write([]byte("yes"))
				return
			}
		}
		_, _ = w.Write([]byte("no"))
	})
	mux.HandleFunc("/fresh", func(w http.ResponseWriter, r *http.Request) {
		raw, err := os.ReadFile(filepath.Join("data", "msg.txt"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_ = os.WriteFile(filepath.Join("data", "msg.txt"), append(raw, 'x'), 0o644)
		_, _ = w.Write(raw)
	})
	if err := (&http.Server{Addr: "127.0.0.1:" + strconv.Itoa(port), Handler: mux}).ListenAndServe(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Exit(0)
}

func TestAppRecordHTTPCLIFlagsLaunchServerAndPersistConfig(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the process-group stop fixture is Unix-specific")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GA_HTTP_RECORD_CLI_HELPER", "1")
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "data", "msg.txt"), []byte("base"), 0o644); err != nil {
		t.Fatal(err)
	}
	inputs := filepath.Join(repo, "inputs.jsonl")
	if err := os.WriteFile(inputs, []byte(strings.Join([]string{
		`{"method":"GET","path":"/item"}`,
		`{"method":"GET","path":"/items/abc123"}`,
		`{"method":"GET","path":"/arg"}`,
		`{"method":"GET","path":"/fresh"}`,
	}, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err = runAppRecord([]string{
		"--http", repo, "--command", exe, "--args", "-test.run=^TestAppRecordHTTPCLIHelper$",
		"--arg", "mode-a", "--fresh", "data", "--ready", "GET /health", "--ready-timeout", "8",
		"--no-traps", "--inputs", inputs, "--timeout", "5",
	})
	if err != nil {
		t.Fatalf("runAppRecord: %v", err)
	}
	config, err := app.LoadConfig(repo)
	if err != nil || config == nil || len(config.HTTP) == 0 {
		t.Fatalf("config: %+v, %v", config, err)
	}
	var httpConfig struct {
		Args         []string `json:"args"`
		Fresh        []string `json:"fresh"`
		ReadySecs    *uint64  `json:"ready_secs"`
		ReadyRequest *string  `json:"ready_request"`
	}
	if err := json.Unmarshal(config.HTTP, &httpConfig); err != nil {
		t.Fatal(err)
	}
	if len(httpConfig.Args) != 1 || httpConfig.Args[0] != "mode-a" ||
		len(httpConfig.Fresh) != 1 || httpConfig.Fresh[0] != "data" ||
		httpConfig.ReadySecs == nil || *httpConfig.ReadySecs != 8 ||
		httpConfig.ReadyRequest == nil || *httpConfig.ReadyRequest != "GET /health" {
		t.Fatalf("HTTP config: %+v", httpConfig)
	}
	dir := filepath.Join(app.CasesDir(repo), app.HTTPDir)
	if _, err := os.Stat(filepath.Join(dir, "capture-0000000001.toml")); err != nil {
		t.Fatalf("no recorded HTTP fixture: %v", err)
	}
	body, err := os.ReadFile(filepath.Join(dir, "capture-0000000004.body"))
	if err != nil || string(body) != "base" {
		t.Fatalf("fresh response = %q, %v", body, err)
	}
	if err := runAppReplay([]string{repo}); err != nil {
		t.Fatalf("app replay using the recorded server config: %v", err)
	}
}
