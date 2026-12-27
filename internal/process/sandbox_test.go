package process

import (
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The sandbox must refuse both ways an original can escape its declarations:
// reaching the host's network and writing into its own repository. A write to
// the recording work folder still works, because recorders need it.
func TestSandboxBlocksNetworkAndRepositoryWrites(t *testing.T) {
	if _, err := SandboxReady(); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 unavailable")
	}
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	work := filepath.Join(root, "work")
	scratch := filepath.Join(work, "scratch")
	for _, dir := range []string{repo, scratch} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	repoMarker := filepath.Join(repo, "marker.txt")
	workMarker := filepath.Join(work, "allowed.txt")
	script := `import json, os, socket, sys
port = int(sys.argv[1])
repo, work = sys.argv[2], sys.argv[3]
network = repo_write = work_write = False
try:
    socket.create_connection(("127.0.0.1", port), timeout=2).close()
    network = True
except OSError:
    pass
try:
    open(repo, "w").write("x")
    repo_write = True
except OSError:
    pass
try:
    open(work, "w").write("x")
    work_write = True
except OSError:
    pass
print(json.dumps({"network": network, "repo": repo_write, "work": work_write}))
`
	cmd := exec.Command(python, "-c", script, strconv.Itoa(port), repoMarker, workMarker)
	sandbox := &Sandbox{ReadOnly: repo, Scratch: scratch, Writable: []string{work}}
	if err := sandbox.Wrap(cmd, true); err != nil {
		t.Fatalf("Wrap: %v", err)
	}
	out, err := RunOutput(cmd, time.Minute)
	if err != nil {
		t.Fatalf("sandboxed python: %v", err)
	}
	if !out.Success() {
		t.Fatalf("sandboxed python failed: %s\n%s", out.StdoutText(), out.StderrText())
	}
	var got struct {
		Network bool `json:"network"`
		Repo    bool `json:"repo"`
		Work    bool `json:"work"`
	}
	if err := json.Unmarshal(out.Stdout, &got); err != nil {
		t.Fatalf("python output %q: %v", out.StdoutText(), err)
	}
	if got.Network {
		t.Error("the sandboxed original reached the host network")
	}
	if got.Repo {
		t.Error("the sandboxed original wrote into its repository")
	}
	if !got.Work {
		t.Error("the sandboxed original could not write the recording work folder")
	}
	if _, err := os.Stat(repoMarker); !os.IsNotExist(err) {
		t.Errorf("repository marker exists after the sandboxed run: %v", err)
	}
	if _, err := os.Stat(workMarker); err != nil {
		t.Errorf("work marker was not written: %v", err)
	}
}

func TestSandboxUnsupportedSystemsExplainThemselves(t *testing.T) {
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		t.Skip("supported sandbox platform")
	}
	_, err := SandboxReady()
	if err == nil || !strings.Contains(err.Error(), "--sandbox") {
		t.Fatalf("SandboxReady error = %v, want the platform explanation", err)
	}
}
