package main

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/fuzz"
	"github.com/XiaoBinGan/golang-anything/internal/process"
)

const sandboxProbePython = `import os
import socket


def ping(port: int) -> str:
    socket.create_connection(("127.0.0.1", port), timeout=2).close()
    return "connected"


def touch(name: str) -> str:
    with open(os.path.join(os.path.dirname(__file__), "marker.txt"), "w") as f:
        f.write("x")
    return "wrote"
`

// record --sandbox gives the original no network and makes its repository
// read-only, while the recording work folder remains writable. The same inputs
// record normally first, so the negative result is the sandbox and not a broken
// fixture.
func TestRecordSandboxBlocksNetworkAndRepositoryWrites(t *testing.T) {
	if _, err := process.SandboxReady(); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 unavailable")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "pyproject.toml"),
		[]byte("[project]\nname = \"sandbox-probe\"\nversion = \"0.1.0\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "probe.py"), []byte(sandboxProbePython), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(root, "port")
	if err := runScaffold([]string{"--unit", "probe.py", "--crate", "example.com/sandbox-probe", crate}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	inputs := filepath.Join(root, "inputs.jsonl")
	if err := os.WriteFile(inputs, []byte(
		`{"fn":"ping","args":[`+strconv.Itoa(port)+`]}`+"\n"+
			`{"fn":"touch","args":["marker.txt"]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "marker.txt")
	record := func(extra ...string) []cases.Case {
		t.Helper()
		args := append([]string{"--inputs", inputs}, extra...)
		args = append(args, crate)
		if err := runRecord(args); err != nil {
			t.Fatalf("record %v: %v", extra, err)
		}
		list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	has := func(list []cases.Case, fn, ok string) bool {
		for _, c := range list {
			if c.Fn == fn && c.Ok == ok {
				return true
			}
		}
		return false
	}
	plain := record()
	if !has(plain, "ping", "connected") || !has(plain, "touch", "wrote") {
		t.Fatalf("unsandboxed recording lacks the fixtures' successful calls: %+v", plain)
	}
	if raw, err := os.ReadFile(marker); err != nil || string(raw) != "x" {
		t.Fatalf("unsandboxed original did not write its repository marker: %q, %v", raw, err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	sandboxed := record("--sandbox")
	if has(sandboxed, "ping", "connected") || has(sandboxed, "touch", "wrote") {
		t.Fatalf("sandboxed recording kept a successful network or repository write: %+v", sandboxed)
	}
	errors := 0
	for _, c := range sandboxed {
		if (c.Fn == "ping" || c.Fn == "touch") && c.Err != "" {
			errors++
		}
	}
	if errors == 0 {
		t.Fatalf("sandboxed recording has no refused fixture calls: %+v", sandboxed)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("sandboxed original wrote into its repository: %v", err)
	}
}

// fuzz --sandbox applies the same boundary to every observation of the
// original. The original touches its repository on an ordinary run, so its
// absence after the sandboxed run comes from the runner and not from an input
// that never reached the code.
func TestFuzzSandboxBlocksRepositoryWrites(t *testing.T) {
	if _, err := process.SandboxReady(); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 unavailable")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "pyproject.toml"),
		[]byte("[project]\nname = \"sandbox-probe\"\nversion = \"0.1.0\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "probe.py"), []byte(sandboxProbePython), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(root, "port")
	if err := runScaffold([]string{"--unit", "probe.py", "--crate", "example.com/sandbox-probe", crate}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	if err := os.WriteFile(filepath.Join(crate, "go.mod"), []byte("module example.com/sandbox-probe\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runBridge([]string{crate}); err != nil {
		t.Fatalf("bridge: %v", err)
	}
	marker := filepath.Join(root, "marker.txt")
	run := func(sandbox bool) {
		t.Helper()
		res, err := fuzz.Run(fuzz.Options{CrateDir: crate, Count: 2, Seed: 1, Tolerance: 1e-9, Sandbox: sandbox})
		if err != nil {
			t.Fatalf("fuzz sandbox=%v: %v", sandbox, err)
		}
		if res.Calls == 0 {
			t.Fatalf("fuzz sandbox=%v generated no calls", sandbox)
		}
	}
	run(false)
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("unsandboxed fuzz did not run the original's touch: %v", err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	run(true)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("sandboxed fuzz wrote into the original's repository: %v", err)
	}
}

// A recorder runs the original in its own scratch folder, not in the folder
// the person invoked the command from. Otherwise a relative write in the
// original lands in an unrelated caller directory.
func TestRecordLeavesTheCallersWorkingDirectoryUntouched(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 unavailable")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "pyproject.toml"),
		[]byte("[project]\nname = \"record-cwd\"\nversion = \"0.1.0\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	source := `import os


def save(path: str, text: str) -> int:
    os.makedirs(path, exist_ok=True)
    with open(os.path.join(path, "note.txt"), "w") as f:
        return f.write(text)
`
	if err := os.WriteFile(filepath.Join(root, "notes.py"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(root, "port")
	if err := runScaffold([]string{"--unit", "notes.py", "--crate", "example.com/record-cwd", crate}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	inputs := filepath.Join(root, "inputs.jsonl")
	if err := os.WriteFile(inputs, []byte(`{"fn":"save","args":["relative-note","hello"]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	elsewhere := t.TempDir()
	t.Chdir(elsewhere)
	if err := runRecord([]string{"--inputs", inputs, crate}); err != nil {
		t.Fatalf("record: %v", err)
	}
	entries, err := os.ReadDir(elsewhere)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		t.Fatalf("record wrote into the caller's folder: %v", names)
	}
	if _, err := os.Stat(filepath.Join(crate, "cases.jsonl")); err != nil {
		t.Fatalf("record did not write its recording: %v", err)
	}
}

func TestRecordSandboxRejectsAndroidProfile(t *testing.T) {
	err := runRecord([]string{"--profile", "android", "--sandbox", t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "does not apply to --profile android") {
		t.Fatalf("record --profile android --sandbox error = %v", err)
	}
}
