package nodeflags

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The flag has to be one node knows: a build that passes --experimental-transform-types to a node that
// predates it fails every recording with an unknown-option error.
func TestTheFlagIsOneNodeKnows(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on PATH")
	}
	out, err := exec.Command("node", "--help").Output()
	if err != nil {
		t.Skip("node --help failed")
	}
	flag := TypeScript()
	if flag == "" {
		t.Skip("this node cannot load TypeScript at all")
	}
	if !strings.Contains(string(out), strings.TrimPrefix(flag, "--")) {
		t.Errorf("node does not list %s in --help", flag)
	}
	for _, arg := range Args() {
		if strings.HasPrefix(arg, "--experimental-") && !strings.Contains(string(out), strings.TrimPrefix(arg, "--")) {
			t.Errorf("node does not know %s", arg)
		}
	}
}

// A remembered node probe is used only while the same node executable answers. A changed node
// binary must be probed again instead of keeping a flag it may no longer support.
func TestArgsCachedUsesTheProbeForThisNode(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	cache := filepath.Join(dir, "work")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	count := filepath.Join(dir, "probes")
	node := filepath.Join(bin, "node")
	script := func(help string) string {
		return "#!/bin/sh\necho probe >> " + count + "\necho '" + help + "'\n"
	}
	if err := os.WriteFile(node, []byte(script("--experimental-transform-types")), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("NODE_OPTIONS", "")
	probes := func() int {
		raw, err := os.ReadFile(count)
		if err != nil {
			return 0
		}
		return len(strings.Fields(string(raw)))
	}
	first := ArgsCached(cache)
	if len(first) == 0 || first[0] != "--experimental-transform-types" {
		t.Fatalf("ArgsCached = %v, want the transform flag", first)
	}
	if got := probes(); got != 1 {
		t.Fatalf("first call ran %d probes, want 1", got)
	}
	second := ArgsCached(cache)
	if strings.Join(second, " ") != strings.Join(first, " ") {
		t.Fatalf("cached args = %v, want %v", second, first)
	}
	if got := probes(); got != 1 {
		t.Fatalf("cache hit ran %d probes, want 1", got)
	}
	// A node that no longer offers the transform flag has a different file identity and is probed.
	if err := os.WriteFile(node, []byte(script("--experimental-strip-types")), 0o755); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(node, future, future); err != nil {
		t.Fatal(err)
	}
	third := ArgsCached(cache)
	if len(third) == 0 || third[0] != "--experimental-strip-types" {
		t.Fatalf("ArgsCached after a node change = %v, want the strip flag", third)
	}
	if got := probes(); got != 2 {
		t.Fatalf("changed node ran %d probes, want 2", got)
	}
}
