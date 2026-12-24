//go:build cgo

package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/process"
)

// useCommand replaces one delegated tool for a test and restores the original map.
func useCommand(t *testing.T, name string, run func(map[string]any) (string, error)) {
	t.Helper()
	previous := commands
	replaced := map[string]func(map[string]any) (string, error){}
	for key, value := range previous {
		replaced[key] = value
	}
	replaced[name] = run
	SetCommands(replaced)
	t.Cleanup(func() { SetCommands(previous) })
}

func messageLines(t *testing.T, output string) []map[string]any {
	t.Helper()
	var messages []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		if line == "" {
			continue
		}
		var message map[string]any
		if err := json.Unmarshal([]byte(line), &message); err != nil {
			t.Fatalf("server wrote a non-JSON line: %q", line)
		}
		messages = append(messages, message)
	}
	return messages
}

func messageIndex(messages []map[string]any, id float64) int {
	for i, message := range messages {
		if got, ok := message["id"].(float64); ok && got == id {
			return i
		}
	}
	return -1
}

func progressMessages(messages []map[string]any) []map[string]any {
	var progress []map[string]any
	for _, message := range messages {
		if message["method"] == "notifications/progress" {
			progress = append(progress, message)
		}
	}
	return progress
}

// A long tool call gets an initial and final progress notification, while ping is answered
// before the call has finished.
func TestProgressRunsAndPingOvertakesASlowCall(t *testing.T) {
	useCommand(t, "doctor", func(map[string]any) (string, error) {
		time.Sleep(120 * time.Millisecond)
		return `{"checked":true}`, nil
	})
	replies := run(t,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"doctor","arguments":{},"_meta":{"progressToken":"p1"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping","params":{}}`,
	)
	ping, call := messageIndex(replies, 2), messageIndex(replies, 1)
	if ping < 0 || call < 0 || ping > call {
		t.Fatalf("ping answered at %d and the slow call at %d: %+v", ping, call, replies)
	}
	progress := progressMessages(replies)
	if len(progress) != 2 {
		t.Fatalf("want running and final progress messages, got %+v", progress)
	}
	for i, want := range []float64{0, 1} {
		params := progress[i]["params"].(map[string]any)
		if params["progressToken"] != "p1" || params["progress"] != want || params["total"] != float64(1) {
			t.Errorf("progress %d = %+v", i, params)
		}
		if message, _ := params["message"].(string); message == "" {
			t.Errorf("progress %d has no message: %+v", i, params)
		}
	}
	if progress[1]["params"].(map[string]any)["message"] != "doctor finished" {
		t.Errorf("final progress message = %v", progress[1]["params"])
	}
	result := resultAt(t, replies, call)
	if result["isError"] == true {
		t.Errorf("the slow doctor failed: %+v", result)
	}
}

// Cancelling an in-flight call suppresses its reply and final progress, wakes later calls
// and leaves ping working. A null progress token never produces progress notifications.
func TestCancelledCallHasNoReplyOrFinalProgress(t *testing.T) {
	useCommand(t, "doctor", func(map[string]any) (string, error) {
		time.Sleep(250 * time.Millisecond)
		return `{"checked":true}`, nil
	})
	replies := run(t,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"doctor","arguments":{},"_meta":{"progressToken":"p1"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"doctor","arguments":{},"_meta":{"progressToken":null}}}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":2}}`,
		`{"jsonrpc":"2.0","id":3,"method":"ping","params":{}}`,
	)
	if messageIndex(replies, 1) < 0 || messageIndex(replies, 2) >= 0 {
		t.Fatalf("call 1 should finish and call 2 should be cancelled: %+v", replies)
	}
	progress := progressMessages(replies)
	if len(progress) != 2 {
		t.Fatalf("want only call 1's running and final progress, got %+v", progress)
	}
	for _, entry := range progress {
		if entry["params"].(map[string]any)["progressToken"] != "p1" {
			t.Errorf("cancelled call emitted progress: %+v", entry)
		}
	}
}

// Cancelling an active call stops a child process group; input arriving after a marker proves
// the cancellation did not race ahead of the shell that writes it.
func TestCancelledCallKillsItsChildProcess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell process group")
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "started")
	useCommand(t, "doctor", func(map[string]any) (string, error) {
		cmd := exec.Command("sh", "-c", `touch "$1"; sleep 30`, "sh", marker)
		out, err := process.RunOutput(cmd, 0)
		if err != nil {
			return "", err
		}
		if out.Status == nil || out.Status.Success() {
			return "", fmt.Errorf("sleep should have been stopped")
		}
		return `{"checked":true}`, nil
	})
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"doctor","arguments":{}}}`
	cancel := `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1}}`
	input := &gatedLines{lines: []string{call, cancel}, before: map[int]func(){
		1: func() {
			deadline := time.Now().Add(5 * time.Second)
			for {
				if _, err := os.Stat(marker); err == nil {
					return
				}
				if time.Now().After(deadline) {
					return
				}
				time.Sleep(time.Millisecond)
			}
		},
	}}
	var out, log bytes.Buffer
	start := time.Now()
	if err := Serve(input, &out, &log); err != nil {
		t.Fatalf("serve: %v (log: %s)", err, log.String())
	}
	if elapsed := time.Since(start); elapsed > cancelledGrace {
		t.Fatalf("server took %s to stop a cancelled child, grace is %s", elapsed, cancelledGrace)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the child never started before cancellation: %v", err)
	}
	messages := messageLines(t, out.String())
	if messageIndex(messages, 1) >= 0 {
		t.Fatalf("the cancelled call received a response: %+v", messages)
	}
	for _, message := range messages {
		if message["method"] == "notifications/progress" {
			t.Fatalf("the cancelled call emitted progress: %+v", messages)
		}
	}
}

// gatedLines returns one line per Read and can wait for an external marker before a line is
// handed to the server. That makes cancellation deterministic without sleeping in the test.
type gatedLines struct {
	lines  []string
	before map[int]func()
	mu     sync.Mutex
	next   int
}

func (g *gatedLines) Read(p []byte) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.next >= len(g.lines) {
		return 0, io.EOF
	}
	if wait := g.before[g.next]; wait != nil {
		wait()
	}
	line := g.lines[g.next] + "\n"
	g.next++
	if len(p) < len(line) {
		return copy(p, line[:len(p)]), nil
	}
	return copy(p, line), nil
}

// A tool panic becomes an internal tool error on that request only; the server stays usable.
func TestToolPanicIsReportedAndTheServerContinues(t *testing.T) {
	useCommand(t, "doctor", func(map[string]any) (string, error) {
		panic("boom")
	})
	replies := run(t,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"doctor","arguments":{},"_meta":{"progressToken":7}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping","params":{}}`,
	)
	call := messageIndex(replies, 1)
	if call < 0 {
		t.Fatalf("panicking call has no reply: %+v", replies)
	}
	protocolError, ok := replies[call]["error"].(map[string]any)
	if !ok || protocolError["code"] != float64(-32603) || protocolError["message"] != "tool `doctor` panicked" {
		t.Fatalf("panic reply = %+v", replies[call])
	}
	if messageIndex(replies, 2) < 0 {
		t.Fatalf("the server did not answer ping after a panic: %+v", replies)
	}
	progress := progressMessages(replies)
	if len(progress) != 2 {
		t.Fatalf("panic should have running and failed progress, got %+v", progress)
	}
	if progress[1]["params"].(map[string]any)["progress"] != float64(1) ||
		progress[1]["params"].(map[string]any)["progressToken"] != float64(7) ||
		progress[1]["params"].(map[string]any)["message"] != "doctor failed" {
		t.Errorf("failed progress = %+v", progress[1]["params"])
	}
}

// Only strings and JSON integers are progress tokens, and cancellation keys distinguish
// numeric 1 from string "1", as the upstream running map does.
func TestProgressTokensAndCancellationKeysAreTyped(t *testing.T) {
	useCommand(t, "doctor", func(map[string]any) (string, error) {
		time.Sleep(80 * time.Millisecond)
		return `{"checked":true}`, nil
	})
	replies := run(t,
		`{"jsonrpc":"2.0","id":"1","method":"tools/call","params":{"name":"doctor","arguments":{},"_meta":{"progressToken":1.5}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"doctor","arguments":{},"_meta":{"progressToken":false}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"doctor","arguments":{},"_meta":{"progressToken":"p"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1}}`,
	)
	progress := progressMessages(replies)
	if len(progress) != 2 {
		t.Fatalf("only the string token should emit running and final progress: %+v", replies)
	}
	for _, entry := range progress {
		if entry["params"].(map[string]any)["progressToken"] != "p" {
			t.Fatalf("fractional and boolean tokens must not emit progress: %+v", entry)
		}
	}
	if messageIndex(replies, 2) < 0 || messageIndex(replies, 3) < 0 {
		t.Fatalf("numeric id 1 cancellation hit a different call: %+v", replies)
	}
	var stringCallAnswered bool
	for _, message := range replies {
		if message["id"] == "1" {
			stringCallAnswered = true
		}
	}
	if !stringCallAnswered {
		t.Fatalf("cancelling numeric 1 should not cancel string \"1\": %+v", replies)
	}
}
