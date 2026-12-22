package frontdoor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	originalHelperFlag      = "FRONTDOOR_ORIGINAL_PROCESS_HELPER"
	originalHelperTestMatch = "^TestOriginalProcessHelper$"
)

type originalHelperReport struct {
	PID             int      `json:"pid"`
	Args            []string `json:"args"`
	Port            string   `json:"port"`
	FallbackLog     string   `json:"fallback_log"`
	FallbackJournal string   `json:"fallback_journal"`
	Dir             string   `json:"dir"`
}

// TestOriginalProcessHelper is entered only by processes the tests launch. It
// stands in for an original server, an exiting child, or a port holder.
func TestOriginalProcessHelper(t *testing.T) {
	if os.Getenv(originalHelperFlag) != "1" {
		return
	}
	runOriginalProcessHelper()
}

func runOriginalProcessHelper() {
	mode := os.Getenv("HELPER_MODE")
	if mode != "sleep" && mode != "hold-port" {
		if path := os.Getenv("HELPER_COUNT_FILE"); path != "" {
			if file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
				_, _ = fmt.Fprintln(file, mode)
				_ = file.Close()
			}
		}
	}
	switch mode {
	case "server":
		helperServer()
	case "retry":
		helperRetry()
	case "hold-port":
		helperHoldPort()
	case "sleep":
		helperSleep()
	case "exit":
		code := 7
		if raw := os.Getenv("HELPER_EXIT_STATUS"); raw != "" {
			if parsed, err := strconv.Atoi(raw); err == nil {
				code = parsed
			}
		}
		os.Exit(code)
	default:
		fmt.Fprintln(os.Stderr, "unknown helper mode:", mode)
		os.Exit(64)
	}
}

func helperServer() {
	port := os.Getenv("PORT")
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		fmt.Fprintln(os.Stderr, "helper server listen:", err)
		os.Exit(70)
	}

	if pidFile := os.Getenv("HELPER_CHILD_PID_FILE"); pidFile != "" {
		child := exec.Command(os.Args[0], "-test.run="+originalHelperTestMatch)
		child.Env = helperEnvironment(os.Environ(),
			originalHelperFlag+"=1",
			"HELPER_MODE=sleep",
		)
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, "helper child start:", err)
			os.Exit(71)
		}
		if err := os.WriteFile(pidFile, []byte(strconv.Itoa(child.Process.Pid)), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, "helper child pid file:", err)
			os.Exit(72)
		}
	}

	report := originalHelperReport{
		PID:             os.Getpid(),
		Args:            os.Args[1:],
		Port:            os.Getenv("PORT"),
		FallbackLog:     os.Getenv(FallbackLogEnv),
		FallbackJournal: os.Getenv(FallbackJournalEnv),
	}
	if dir, err := os.Getwd(); err == nil {
		report.Dir = dir
	}
	if path := os.Getenv("HELPER_REPORT"); path != "" {
		data, err := json.Marshal(report)
		if err != nil {
			os.Exit(73)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			fmt.Fprintln(os.Stderr, "helper report:", err)
			os.Exit(74)
		}
	}

	status := http.StatusOK
	if raw := os.Getenv("HELPER_READY_STATUS"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			os.Exit(75)
		}
		status = parsed
	}
	releasePath := os.Getenv("HELPER_READY_RELEASE_FILE")
	handler := http.NewServeMux()
	handler.HandleFunc("/ready", func(w http.ResponseWriter, r *http.Request) {
		if releasePath != "" {
			for {
				if _, err := os.Stat(releasePath); err == nil {
					break
				}
				select {
				case <-r.Context().Done():
					return
				case <-time.After(10 * time.Millisecond):
				}
			}
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, "ready")
	})

	server := &http.Server{Handler: handler}
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(os.Stderr, "helper server serve:", err)
		os.Exit(76)
	}
	os.Exit(0)
}

func helperRetry() {
	marker := os.Getenv("HELPER_RETRY_MARKER")
	if _, err := os.Stat(marker); err == nil {
		helperServer()
		return
	}
	if err := os.WriteFile(marker, []byte("first attempt\n"), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "helper retry marker:", err)
		os.Exit(77)
	}
	port := os.Getenv("PORT")
	if path := os.Getenv("HELPER_FIRST_PORT_FILE"); path != "" {
		if err := os.WriteFile(path, []byte(port), 0o600); err != nil {
			os.Exit(78)
		}
	}
	readyPath := os.Getenv("HELPER_HOLD_READY")
	child := exec.Command(os.Args[0], "-test.run="+originalHelperTestMatch)
	child.Env = helperEnvironment(os.Environ(),
		originalHelperFlag+"=1",
		"HELPER_MODE=hold-port",
		"HELPER_HOLD_PORT="+port,
		"HELPER_HOLD_READY="+readyPath,
	)
	if err := child.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "helper hold start:", err)
		os.Exit(79)
	}
	if path := os.Getenv("HELPER_HOLD_PID_FILE"); path != "" {
		if err := os.WriteFile(path, []byte(strconv.Itoa(child.Process.Pid)), 0o600); err != nil {
			os.Exit(80)
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(readyPath); err == nil {
			break
		}
		if time.Now().After(deadline) {
			fmt.Fprintln(os.Stderr, "helper hold did not bind")
			os.Exit(81)
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Leave the descendant holding the first port while this process exits.
	os.Exit(0)
}

func helperHoldPort() {
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", os.Getenv("HELPER_HOLD_PORT")))
	if err != nil {
		fmt.Fprintln(os.Stderr, "helper hold listen:", err)
		os.Exit(82)
	}
	if path := os.Getenv("HELPER_HOLD_READY"); path != "" {
		if err := os.WriteFile(path, []byte("ready"), 0o600); err != nil {
			os.Exit(83)
		}
	}
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		_ = conn.Close()
	}
}

func helperSleep() {
	if path := os.Getenv("HELPER_PID_FILE"); path != "" {
		if err := os.WriteFile(path, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
			os.Exit(84)
		}
	}
	time.Sleep(30 * time.Second)
	os.Exit(0)
}

func helperEnvironment(base []string, overrides ...string) []string {
	names := make(map[string]bool, len(overrides))
	for _, entry := range overrides {
		name, _, _ := strings.Cut(entry, "=")
		names[name] = true
	}
	env := make([]string, 0, len(base)+len(overrides))
	for _, entry := range base {
		name, _, _ := strings.Cut(entry, "=")
		if names[name] {
			continue
		}
		env = append(env, entry)
	}
	return append(env, overrides...)
}

func originalHelperCommand(fixed string) []string {
	return []string{os.Args[0], "-test.run=" + originalHelperTestMatch, fixed}
}

func waitForReadableFile(t *testing.T, path string, timeout time.Duration) []byte {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		data, err := os.ReadFile(path)
		if err == nil && len(data) > 0 {
			return data
		}
		if time.Now().After(deadline) {
			t.Fatalf("file %s did not appear: %v", path, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func readOriginalHelperReport(t *testing.T, path string) originalHelperReport {
	t.Helper()
	data := waitForReadableFile(t, path, 3*time.Second)
	var report originalHelperReport
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatalf("parsing helper report: %v", err)
	}
	return report
}

func waitForPortClosed(t *testing.T, port int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		conn, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 50*time.Millisecond)
		if err != nil {
			return
		}
		_ = conn.Close()
		if time.Now().After(deadline) {
			t.Fatalf("port %d still accepts connections", port)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStartOriginalProcessStartsReadyServerAndStripsFallbackEnv(t *testing.T) {
	dir := t.TempDir()
	reportPath := filepath.Join(dir, "report.json")
	childPIDPath := filepath.Join(dir, "child.pid")
	t.Setenv(originalHelperFlag, "1")
	t.Setenv("HELPER_MODE", "server")
	t.Setenv("HELPER_REPORT", reportPath)
	t.Setenv("HELPER_CHILD_PID_FILE", childPIDPath)
	t.Setenv("PORT", "1")
	t.Setenv(FallbackLogEnv, filepath.Join(dir, "must-not-reach-original.log"))
	t.Setenv(FallbackJournalEnv, filepath.Join(dir, "must-not-reach-original.jsonl"))

	process, err := StartOriginalProcess(context.Background(), OriginalProcessOptions{
		Command:      originalHelperCommand("fixed-{port}"),
		Args:         []string{"runtime-arg"},
		Dir:          dir,
		ReadyRequest: "GET /ready",
		ReadyTimeout: 5 * time.Second,
		ProbeTimeout: 500 * time.Millisecond,
		PollInterval: 10 * time.Millisecond,
		Stdout:       io.Discard,
		Stderr:       io.Discard,
	})
	if err != nil {
		t.Fatalf("StartOriginalProcess: %v", err)
	}
	defer process.Stop()

	report := readOriginalHelperReport(t, reportPath)
	if report.Port != strconv.Itoa(process.Port()) {
		t.Fatalf("helper PORT = %q, process port = %d", report.Port, process.Port())
	}
	if report.Port == "1" {
		t.Fatal("original inherited the parent's stale PORT instead of getting its own")
	}
	wantPort := strconv.Itoa(process.Port())
	if !containsString(report.Args, "fixed-"+wantPort) {
		t.Fatalf("fixed argv did not get the selected port: %q", report.Args)
	}
	if !containsString(report.Args, "runtime-arg") {
		t.Fatalf("runtime arg was not appended: %q", report.Args)
	}
	if report.FallbackLog != "" || report.FallbackJournal != "" {
		t.Fatalf("original inherited fallback variables: log=%q journal=%q", report.FallbackLog, report.FallbackJournal)
	}
	wantDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	gotDir, err := filepath.EvalSymlinks(report.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if gotDir != wantDir {
		t.Fatalf("original dir = %q, want %q", gotDir, wantDir)
	}
	if want := "http://127.0.0.1:" + wantPort; process.BaseURL() != want {
		t.Fatalf("BaseURL = %q, want %q", process.BaseURL(), want)
	}
	if process.URL() == nil || process.URL().String() != process.BaseURL() {
		t.Fatalf("URL = %v, want %q", process.URL(), process.BaseURL())
	}

	client := proxyTestClient()
	defer client.CloseIdleConnections()
	response, err := client.Get(process.BaseURL() + "/ready")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || string(body) != "ready" {
		t.Fatalf("original readiness response = %d %q", response.StatusCode, body)
	}

	pid, err := strconv.Atoi(strings.TrimSpace(string(waitForReadableFile(t, childPIDPath, time.Second))))
	if err != nil || pid <= 0 {
		t.Fatalf("helper child pid: %d, %v", pid, err)
	}

	process.Stop()
	process.Stop() // idempotent
	waitForTestProcessGone(t, pid, 2*time.Second)
	waitForPortClosed(t, process.Port(), 2*time.Second)
}

func TestStartOriginalProcessWaitsForReadyRequest(t *testing.T) {
	dir := t.TempDir()
	reportPath := filepath.Join(dir, "report.json")
	releasePath := filepath.Join(dir, "release")
	t.Setenv(originalHelperFlag, "1")
	t.Setenv("HELPER_MODE", "server")
	t.Setenv("HELPER_REPORT", reportPath)
	t.Setenv("HELPER_READY_RELEASE_FILE", releasePath)

	type result struct {
		process *OriginalProcess
		err     error
	}
	started := make(chan result, 1)
	go func() {
		process, err := StartOriginalProcess(context.Background(), OriginalProcessOptions{
			Command:      originalHelperCommand("fixed-{port}"),
			Dir:          dir,
			ReadyRequest: "GET /ready",
			ReadyTimeout: 5 * time.Second,
			ProbeTimeout: 500 * time.Millisecond,
			PollInterval: 10 * time.Millisecond,
			Stdout:       io.Discard,
			Stderr:       io.Discard,
		})
		started <- result{process: process, err: err}
	}()

	_ = readOriginalHelperReport(t, reportPath)
	select {
	case got := <-started:
		if got.process != nil {
			got.process.Stop()
		}
		t.Fatalf("StartOriginalProcess accepted an open port that did not answer its ready request: %v", got.err)
	case <-time.After(150 * time.Millisecond):
	}
	if err := os.WriteFile(releasePath, []byte("answer\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-started:
		if got.err != nil {
			t.Fatalf("StartOriginalProcess after ready response: %v", got.err)
		}
		defer got.process.Stop()
	case <-time.After(3 * time.Second):
		t.Fatal("StartOriginalProcess did not observe the ready response")
	}
}

func TestStartOriginalProcessUsesTCPWhenNoReadyRequestIsSet(t *testing.T) {
	dir := t.TempDir()
	reportPath := filepath.Join(dir, "report.json")
	t.Setenv(originalHelperFlag, "1")
	t.Setenv("HELPER_MODE", "server")
	t.Setenv("HELPER_REPORT", reportPath)
	// The HTTP endpoint stays unavailable; TCP readiness must not depend on it.
	t.Setenv("HELPER_READY_STATUS", strconv.Itoa(http.StatusServiceUnavailable))

	process, err := StartOriginalProcess(context.Background(), OriginalProcessOptions{
		Command:      originalHelperCommand("fixed-{port}"),
		Dir:          dir,
		ReadyTimeout: 3 * time.Second,
		ProbeTimeout: 100 * time.Millisecond,
		PollInterval: 10 * time.Millisecond,
		Stdout:       io.Discard,
		Stderr:       io.Discard,
	})
	if err != nil {
		t.Fatalf("StartOriginalProcess with TCP readiness: %v", err)
	}
	defer process.Stop()

	report := readOriginalHelperReport(t, reportPath)
	if report.Port != strconv.Itoa(process.Port()) {
		t.Fatalf("helper PORT = %q, process port = %d", report.Port, process.Port())
	}
	client := proxyTestClient()
	defer client.CloseIdleConnections()
	response, err := client.Get(process.BaseURL() + "/ready")
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 from the helper server", response.StatusCode)
	}
}

func TestStartOriginalProcessBoundsNeverReadyOriginal(t *testing.T) {
	dir := t.TempDir()
	reportPath := filepath.Join(dir, "report.json")
	t.Setenv(originalHelperFlag, "1")
	t.Setenv("HELPER_MODE", "server")
	t.Setenv("HELPER_REPORT", reportPath)
	t.Setenv("HELPER_READY_STATUS", strconv.Itoa(http.StatusServiceUnavailable))

	type result struct {
		process *OriginalProcess
		err     error
	}
	started := make(chan result, 1)
	began := time.Now()
	go func() {
		process, err := StartOriginalProcess(context.Background(), OriginalProcessOptions{
			Command:      originalHelperCommand("fixed-{port}"),
			Dir:          dir,
			ReadyRequest: "GET /ready",
			ReadyTimeout: 250 * time.Millisecond,
			ProbeTimeout: 50 * time.Millisecond,
			PollInterval: 10 * time.Millisecond,
			Stdout:       io.Discard,
			Stderr:       io.Discard,
		})
		started <- result{process: process, err: err}
	}()

	report := readOriginalHelperReport(t, reportPath)
	var got result
	select {
	case got = <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("StartOriginalProcess exceeded its readiness bound")
	}
	if got.process != nil {
		got.process.Stop()
		t.Fatal("a never-ready original was returned")
	}
	if !errors.Is(got.err, ErrOriginalReadyTimeout) {
		t.Fatalf("error = %v, want ErrOriginalReadyTimeout", got.err)
	}
	if elapsed := time.Since(began); elapsed > 2*time.Second {
		t.Fatalf("readiness bound took %v", elapsed)
	}
	waitForTestProcessGone(t, report.PID, 2*time.Second)
	port, err := strconv.Atoi(report.Port)
	if err != nil {
		t.Fatal(err)
	}
	waitForPortClosed(t, port, 2*time.Second)
}

func TestStartOriginalProcessReportsExitWithoutRetry(t *testing.T) {
	dir := t.TempDir()
	countPath := filepath.Join(dir, "attempts")
	t.Setenv(originalHelperFlag, "1")
	t.Setenv("HELPER_MODE", "exit")
	t.Setenv("HELPER_EXIT_STATUS", "7")
	t.Setenv("HELPER_COUNT_FILE", countPath)

	_, err := StartOriginalProcess(context.Background(), OriginalProcessOptions{
		Command:      originalHelperCommand("fixed-{port}"),
		Dir:          dir,
		ReadyTimeout: 3 * time.Second,
		ProbeTimeout: 100 * time.Millisecond,
		PollInterval: 10 * time.Millisecond,
		Stdout:       io.Discard,
		Stderr:       io.Discard,
	})
	if !errors.Is(err, ErrOriginalExited) {
		t.Fatalf("error = %v, want ErrOriginalExited", err)
	}
	if !strings.Contains(err.Error(), "exit status 7") {
		t.Fatalf("error lost the original exit status: %v", err)
	}
	attempts := strings.Fields(string(waitForReadableFile(t, countPath, time.Second)))
	if len(attempts) != 1 {
		t.Fatalf("attempts = %q, want one attempt when the exited process's port was free", attempts)
	}
}

func TestStartOriginalProcessRetriesWhenExitedPortIsTaken(t *testing.T) {
	dir := t.TempDir()
	reportPath := filepath.Join(dir, "report.json")
	markerPath := filepath.Join(dir, "retry-marker")
	firstPortPath := filepath.Join(dir, "first-port")
	holdReadyPath := filepath.Join(dir, "hold-ready")
	holdPIDPath := filepath.Join(dir, "hold.pid")
	countPath := filepath.Join(dir, "attempts")
	t.Setenv(originalHelperFlag, "1")
	t.Setenv("HELPER_MODE", "retry")
	t.Setenv("HELPER_REPORT", reportPath)
	t.Setenv("HELPER_RETRY_MARKER", markerPath)
	t.Setenv("HELPER_FIRST_PORT_FILE", firstPortPath)
	t.Setenv("HELPER_HOLD_READY", holdReadyPath)
	t.Setenv("HELPER_HOLD_PID_FILE", holdPIDPath)
	t.Setenv("HELPER_COUNT_FILE", countPath)

	process, err := StartOriginalProcess(context.Background(), OriginalProcessOptions{
		Command:      originalHelperCommand("fixed-{port}"),
		Dir:          dir,
		ReadyRequest: "GET /ready",
		ReadyTimeout: 5 * time.Second,
		ProbeTimeout: 50 * time.Millisecond,
		PollInterval: 10 * time.Millisecond,
		Stdout:       io.Discard,
		Stderr:       io.Discard,
	})
	if err != nil {
		t.Fatalf("StartOriginalProcess after retry: %v", err)
	}
	defer process.Stop()

	firstPort, err := strconv.Atoi(strings.TrimSpace(string(waitForReadableFile(t, firstPortPath, time.Second))))
	if err != nil {
		t.Fatal(err)
	}
	if firstPort == process.Port() {
		t.Fatalf("retry reused the taken port %d", firstPort)
	}
	report := readOriginalHelperReport(t, reportPath)
	if report.Port != strconv.Itoa(process.Port()) {
		t.Fatalf("second attempt PORT = %q, process port = %d", report.Port, process.Port())
	}
	attempts := strings.Fields(string(waitForReadableFile(t, countPath, time.Second)))
	if len(attempts) != 2 {
		t.Fatalf("attempts = %q, want one exited attempt and one serving attempt", attempts)
	}

	holdPID, err := strconv.Atoi(strings.TrimSpace(string(waitForReadableFile(t, holdPIDPath, time.Second))))
	if err != nil {
		t.Fatal(err)
	}
	waitForTestProcessGone(t, holdPID, 2*time.Second)
	waitForPortClosed(t, firstPort, 2*time.Second)
}

func TestStartOriginalProcessStopsOnContextCancel(t *testing.T) {
	dir := t.TempDir()
	pidPath := filepath.Join(dir, "sleep.pid")
	t.Setenv(originalHelperFlag, "1")
	t.Setenv("HELPER_MODE", "sleep")
	t.Setenv("HELPER_PID_FILE", pidPath)

	ctx, cancel := context.WithCancel(context.Background())
	type result struct {
		process *OriginalProcess
		err     error
	}
	started := make(chan result, 1)
	go func() {
		process, err := StartOriginalProcess(ctx, OriginalProcessOptions{
			Command:      originalHelperCommand("fixed-{port}"),
			Dir:          dir,
			ReadyTimeout: 5 * time.Second,
			ProbeTimeout: 100 * time.Millisecond,
			PollInterval: 10 * time.Millisecond,
			Stdout:       io.Discard,
			Stderr:       io.Discard,
		})
		started <- result{process: process, err: err}
	}()

	pid, err := strconv.Atoi(strings.TrimSpace(string(waitForReadableFile(t, pidPath, 2*time.Second))))
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	var got result
	select {
	case got = <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("StartOriginalProcess did not stop on context cancellation")
	}
	if got.process != nil {
		got.process.Stop()
		t.Fatal("a cancelled start returned a running process")
	}
	if !errors.Is(got.err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", got.err)
	}
	waitForTestProcessGone(t, pid, 2*time.Second)
}

func TestParseOriginalReadyRequest(t *testing.T) {
	tests := []struct {
		raw        string
		wantMethod string
		wantTarget string
		wantOK     bool
		wantErr    bool
	}{
		{raw: "", wantOK: false},
		{raw: "/health", wantMethod: http.MethodGet, wantTarget: "/health", wantOK: true},
		{raw: "POST /ready?full=1", wantMethod: http.MethodPost, wantTarget: "/ready?full=1", wantOK: true},
		{raw: "GE(T /health", wantMethod: http.MethodGet, wantTarget: "/health", wantOK: true},
		{raw: "GET relative", wantErr: true},
		{raw: "GET /bad path", wantErr: true},
	}
	for _, test := range tests {
		method, target, ok, err := parseOriginalReadyRequest(test.raw)
		if test.wantErr {
			if err == nil {
				t.Errorf("parseOriginalReadyRequest(%q) error = nil", test.raw)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseOriginalReadyRequest(%q): %v", test.raw, err)
			continue
		}
		if method != test.wantMethod || target != test.wantTarget || ok != test.wantOK {
			t.Errorf("parseOriginalReadyRequest(%q) = %q, %q, %v; want %q, %q, %v",
				test.raw, method, target, ok, test.wantMethod, test.wantTarget, test.wantOK)
		}
	}
}

func TestFreeLoopbackPortIsFreeOnBothFamilies(t *testing.T) {
	port, err := FreeLoopbackPort()
	if err != nil {
		t.Fatal(err)
	}
	if port <= 0 || port > 65535 {
		t.Fatalf("port = %d", port)
	}
	ipv4, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatalf("selected port is not free on IPv4: %v", err)
	}
	defer ipv4.Close()
	ipv6, err := net.Listen("tcp6", net.JoinHostPort("::1", strconv.Itoa(port)))
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "address already in use") {
			t.Fatalf("selected port is not free on IPv6: %v", err)
		}
		return // IPv6 loopback is unavailable on this host.
	}
	_ = ipv6.Close()
}
