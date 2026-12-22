package frontdoor

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestServerProxiesToOriginalAndStopsItOnClose(t *testing.T) {
	dir := t.TempDir()
	reportPath := filepath.Join(dir, "original.json")
	journalPath := filepath.Join(dir, "journal.jsonl")
	fallbackLogPath := filepath.Join(dir, "fallback.log")
	env := helperEnvironment(os.Environ(),
		originalHelperFlag+"=1",
		"HELPER_MODE=server",
		"HELPER_REPORT="+reportPath,
		FallbackJournalEnv+"="+journalPath,
		FallbackLogEnv+"="+fallbackLogPath,
	)

	server, err := StartServer(context.Background(), ServerOptions{
		Command:         originalHelperCommand(""),
		Env:             env,
		Listen:          "127.0.0.1:0",
		ReadyRequest:    "GET /ready",
		ReadyTimeout:    5 * time.Second,
		ProbeTimeout:    time.Second,
		Drain:           2 * time.Second,
		JournalPath:     journalPath,
		FallbackLogPath: fallbackLogPath,
	})
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = server.Close()
		}
	}()

	report := readOriginalHelperReport(t, reportPath)
	if report.FallbackJournal != "" || report.FallbackLog != "" {
		t.Fatalf("original inherited the front door's fallback paths: %+v", report)
	}
	if report.Port == "" {
		t.Fatalf("original did not receive PORT: %+v", report)
	}

	client := &http.Client{Timeout: 5 * time.Second}
	answer, err := client.Get("http://" + server.Addr() + "/ready?from=front-door")
	if err != nil {
		t.Fatalf("GET through front door: %v", err)
	}
	body, readErr := io.ReadAll(answer.Body)
	_ = answer.Body.Close()
	if readErr != nil {
		t.Fatalf("reading response: %v", readErr)
	}
	if answer.StatusCode != http.StatusOK || string(body) != "ready" {
		t.Fatalf("front door response = %d %q, want 200 ready", answer.StatusCode, body)
	}

	journal, err := os.ReadFile(journalPath)
	if err != nil {
		t.Fatalf("reading journal: %v", err)
	}
	if !strings.Contains(string(journal), `"path":"/ready?from=front-door"`) {
		t.Fatalf("journal did not record the proxied request: %q", journal)
	}
	log, err := os.ReadFile(fallbackLogPath)
	if err != nil {
		t.Fatalf("reading fallback log: %v", err)
	}
	if strings.TrimSpace(string(log)) != "GET /ready?from=front-door" {
		t.Fatalf("fallback log = %q", log)
	}

	if err := server.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	closed = true
	if err := server.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	port, err := strconv.Atoi(report.Port)
	if err != nil {
		t.Fatalf("original report port = %q: %v", report.Port, err)
	}
	waitForPortClosed(t, port, 3*time.Second)
}

func TestServerRefusesLiftedWiredAndNonLoopback(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state *State
	}{
		{name: "lifted", state: &State{Schema: StateSchema, Name: "srv", Commands: []string{}, Units: []WiredUnit{}, Lifted: true, Kind: AppHTTP}},
		{name: "wired units", state: &State{
			Schema: StateSchema, Name: "srv", Commands: []string{}, Kind: AppHTTP,
			Units: []WiredUnit{{Name: "api", Crate: "api", Path: "example.com/api", Commands: []string{}, Routes: []string{"GET /ready"}, Switch: KillSwitch("api")}},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := saveStateDir(dir, *tc.state); err != nil {
				t.Fatal(err)
			}
			_, err := StartServer(context.Background(), ServerOptions{
				FrontDoor: dir,
				Command:   []string{"original-must-not-start"},
			})
			if err == nil {
				t.Fatal("StartServer accepted a state it cannot serve")
			}
			want := "lifted"
			if len(tc.state.Units) > 0 {
				want = "wired units"
			}
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("StartServer error = %q, want %q", err, want)
			}
		})
	}

	for _, listen := range []string{"0.0.0.0:0", ":0", "example.com:8080", "not-a-host-port"} {
		t.Run("listen "+listen, func(t *testing.T) {
			_, err := StartServer(context.Background(), ServerOptions{
				Command: []string{"original-must-not-start"},
				Listen:  listen,
			})
			if err == nil || !strings.Contains(err.Error(), "loopback") && !strings.Contains(err.Error(), "listen address") {
				t.Fatalf("StartServer listen %q error = %v, want loopback/address error", listen, err)
			}
		})
	}

	if _, err := StartServer(context.Background(), ServerOptions{}); err == nil || !strings.Contains(err.Error(), "original command") {
		t.Fatalf("StartServer without a command = %v", err)
	}
	if _, err := StartServer(context.Background(), ServerOptions{Command: []string{"x"}, Drain: -time.Second}); err == nil || !strings.Contains(err.Error(), "drain") {
		t.Fatalf("StartServer with negative drain = %v", err)
	}
}
