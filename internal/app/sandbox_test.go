package app

import (
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/process"
)

const sandboxProbe = `import os
import socket
import sys

args = sys.argv[1:]
if not args:
    print("probe")
    raise SystemExit(0)
mode = args[0]
if mode == "ping":
    try:
        socket.create_connection(("127.0.0.1", int(args[1])), timeout=5).close()
    except OSError:
        print("blocked")
    else:
        print("connected")
elif mode == "touch":
    try:
        with open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "marker.txt"), "w") as f:
            f.write("x")
    except OSError:
        print("blocked")
    else:
        print("wrote")
elif mode == "fail":
    print("out")
    print("err", file=sys.stderr)
    raise SystemExit(7)
else:
    print("probe")
`

func TestSandboxedAppRecordBlocksNetworkAndRepositoryWrites(t *testing.T) {
	if _, err := process.SandboxReady(); err != nil {
		t.Skipf("no sandbox here: %v", err)
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is needed for the probe")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port

	root := t.TempDir()
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	if err := os.WriteFile(filepath.Join(root, "probe.py"), []byte(sandboxProbe), 0o644); err != nil {
		t.Fatal(err)
	}
	inputs := filepath.Join(root, "inputs.jsonl")
	lines := []string{
		`{"name": "ping", "argv": ["ping", "` + jsonNumber(port) + `"]}`,
		`{"name": "touch", "argv": ["touch"]}`,
		`{"name": "fail", "argv": ["fail"]}`,
	}
	if err := os.WriteFile(inputs, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	record := func(sandbox bool) map[string]Case {
		t.Helper()
		if _, err := Record(Options{
			Repo: root, Command: "python3", Args: []string{filepath.Join(root, "probe.py")},
			Inputs: inputs, Runs: 2, Sandbox: sandbox,
		}); err != nil {
			t.Fatalf("Record(sandbox=%v): %v", sandbox, err)
		}
		raw, err := os.ReadFile(filepath.Join(root, Dir, "cases.json"))
		if err != nil {
			t.Fatal(err)
		}
		var cases []Case
		if err := json.Unmarshal(raw, &cases); err != nil {
			t.Fatal(err)
		}
		byName := map[string]Case{}
		for _, c := range cases {
			byName[c.Name] = c
		}
		return byName
	}

	// Control: outside the sandbox the probe reaches the listener and writes
	// the repository. The recording still keeps stdout, stderr and the exit code.
	plain := record(false)
	assertProbeCase(t, plain, "ping", "connected")
	assertProbeCase(t, plain, "touch", "wrote")
	assertProbeCase(t, plain, "fail", "out")
	if plain["fail"].Exit != 7 || plain["fail"].Stderr != "err\n" {
		t.Errorf("unsandboxed fail case = %+v", plain["fail"])
	}
	marker := filepath.Join(root, "marker.txt")
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("unsandboxed control did not write the repository: %v", err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}

	// Sandboxed: loopback and writes into the repository are both refused,
	// while stdout/stderr/exit still come through.
	sandboxed := record(true)
	assertProbeCase(t, sandboxed, "ping", "blocked")
	assertProbeCase(t, sandboxed, "touch", "blocked")
	assertProbeCase(t, sandboxed, "fail", "out")
	if sandboxed["fail"].Exit != 7 || sandboxed["fail"].Stderr != "err\n" {
		t.Errorf("sandboxed fail case = %+v", sandboxed["fail"])
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("the sandboxed original wrote into the repository (stat: %v)", err)
	}
}

func assertProbeCase(t *testing.T, cases map[string]Case, name, stdout string) {
	t.Helper()
	c, ok := cases[name]
	if !ok {
		t.Fatalf("no %q case in %v", name, cases)
	}
	if c.Stdout != stdout+"\n" {
		t.Errorf("%s stdout = %q, want %q", name, c.Stdout, stdout+"\n")
	}
}

func jsonNumber(n int) string {
	raw, _ := json.Marshal(n)
	return string(raw)
}
