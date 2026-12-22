package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestFrontDoorServeHelper is entered only by the original server the serve CLI test launches.
func TestFrontDoorServeHelper(t *testing.T) {
	if os.Getenv("FRONTDOOR_SERVE_HELPER") != "1" {
		return
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", os.Getenv("PORT")))
	if err != nil {
		fmt.Fprintln(os.Stderr, "serve helper listen:", err)
		os.Exit(70)
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ready" {
			_, _ = io.WriteString(w, "ready")
			return
		}
		w.Header().Set("Connection", "X-Response-Hop")
		w.Header().Set("X-Response-Hop", "must-not-reach-the-client")
		fmt.Fprintf(w, "%s %s|hop=%s|front=%s", r.Method, r.URL.RequestURI(), r.Header.Get("X-Hop"), r.Header.Get("X-Front-Door"))
	})
	if err := http.Serve(listener, handler); err != nil && err != http.ErrServerClosed {
		fmt.Fprintln(os.Stderr, "serve helper serve:", err)
		os.Exit(71)
	}
	os.Exit(0)
}

func TestFrontDoorServeCLIProxiesAndShutsDown(t *testing.T) {
	t.Setenv("FRONTDOOR_SERVE_HELPER", "1")
	opts, help, err := parseFrontDoorServe("front-door serve", []string{
		t.TempDir(), "--command", os.Args[0],
		"--listen", "127.0.0.1:0",
		"--ready-request", "GET /ready",
		"--ready-timeout", "5s",
		"--drain", "2s",
		"--", "-test.run=^TestFrontDoorServeHelper$",
	})
	if err != nil || help {
		t.Fatalf("parseFrontDoorServe: help=%v err=%v", help, err)
	}

	oldStdout := os.Stdout
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = outW
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serveFrontDoor(ctx, "front-door serve", opts) }()

	type lineResult struct {
		line string
		err  error
	}
	lineCh := make(chan lineResult, 1)
	go func() {
		line, readErr := bufio.NewReader(outR).ReadString('\n')
		lineCh <- lineResult{line: line, err: readErr}
	}()
	var line string
	select {
	case got := <-lineCh:
		if got.err != nil {
			cancel()
			os.Stdout = oldStdout
			_ = outW.Close()
			_ = outR.Close()
			t.Fatalf("reading serve output: %v", got.err)
		}
		line = got.line
	case <-time.After(10 * time.Second):
		cancel()
		os.Stdout = oldStdout
		_ = outW.Close()
		_ = outR.Close()
		t.Fatal("serve CLI did not announce its listener")
	}

	match := regexp.MustCompile(`http://(127\.0\.0\.1:\d+)`).FindStringSubmatch(line)
	if len(match) != 2 {
		cancel()
		os.Stdout = oldStdout
		_ = outW.Close()
		_ = outR.Close()
		t.Fatalf("serve CLI output = %q, want a loopback http URL", line)
	}

	request, err := http.NewRequest(http.MethodGet, "http://"+match[1]+"/echo?x=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("X-Front-Door", "yes")
	request.Header.Set("Connection", "X-Hop")
	request.Header.Set("X-Hop", "must-not-reach-the-original")
	client := &http.Client{Timeout: 5 * time.Second}
	answer, requestErr := client.Do(request)
	var body []byte
	responseHop := ""
	if requestErr == nil {
		body, requestErr = io.ReadAll(answer.Body)
		responseHop = answer.Header.Get("X-Response-Hop")
		_ = answer.Body.Close()
	}

	cancel()
	waitErr := <-done
	os.Stdout = oldStdout
	_ = outW.Close()
	_ = outR.Close()

	if requestErr != nil {
		t.Fatalf("request through front-door serve: %v", requestErr)
	}
	if want := "GET /echo?x=1|hop=|front=yes"; string(body) != want {
		t.Fatalf("proxied body = %q, want %q", body, want)
	}
	if responseHop != "" {
		t.Fatalf("connection-nominated response header reached the client: %q", responseHop)
	}
	if waitErr != nil {
		t.Fatalf("serveFrontDoor after cancel: %v", waitErr)
	}
	if !strings.Contains(line, "front door serving") {
		t.Fatalf("serve CLI did not announce startup: %q", line)
	}
}

func TestFrontDoorServeCLIHelpAndRefusals(t *testing.T) {
	out, errOut, err := runFrontDoorCaptured(t, "serve", "--help")
	if err != nil {
		t.Fatalf("front-door serve --help: %v", err)
	}
	for _, want := range []string{"front-door serve <dir> --command CMD", "-listen", "-ready-request", "-drain", "-max-body-bytes"} {
		if !strings.Contains(out, want) {
			t.Errorf("serve help = %q, want %q", out, want)
		}
	}
	if strings.TrimSpace(errOut) != "" {
		t.Errorf("serve help wrote stderr: %q", errOut)
	}

	dir := t.TempDir()
	if err := runFrontDoor([]string{"serve", dir}); err == nil || !strings.Contains(err.Error(), "needs one front door folder and --command CMD") {
		t.Errorf("serve without --command = %v", err)
	}
	if err := runFrontDoor([]string{"serve", dir, "--command", "original", "--listen", "0.0.0.0:0"}); err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Errorf("serve on wildcard address = %v", err)
	}
	if err := runFrontDoor([]string{"serve", dir, "--command", "original", "--binary", "x"}); err == nil || !strings.Contains(err.Error(), "belongs to front-door drift") {
		t.Errorf("serve with wire-only flag = %v", err)
	}
	if err := runFrontDoor([]string{"serve", dir, "--command", "original", "--drain", "-1s"}); err == nil || !strings.Contains(err.Error(), "drain") {
		t.Errorf("serve with negative drain = %v", err)
	}
}
