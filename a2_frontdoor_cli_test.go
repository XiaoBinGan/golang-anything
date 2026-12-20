package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/usage"
)

// recordedFrontDoorRepo makes a repository with an app recording, which is what front-door new
// builds from.
func recordedFrontDoorRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	cases := filepath.Join(dir, "golang-anything-cases")
	if err := os.MkdirAll(cases, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `[
  {"name":"--version","argv":["--version"],"exit":0,"stdout":"prog 1.0\n"},
  {"name":"count","argv":["--count","a b"],"exit":0,"stdout":"1\n"},
  {"name":"no arguments","argv":[],"exit":2,"stderr":"prog: nothing to do\n"}
]`
	if err := os.WriteFile(filepath.Join(cases, "cases.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cases, "meta.json"),
		[]byte(`{"command":"/usr/local/bin/prog","runs":2}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// runFrontDoorCaptured invokes runFrontDoor with stdout/stderr redirected, without going
// through main's os.Exit path.
func runFrontDoorCaptured(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		outR.Close()
		outW.Close()
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = outW, errW
	runErr := runFrontDoor(args)
	_ = outW.Close()
	_ = errW.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	out, _ := io.ReadAll(outR)
	errOut, _ := io.ReadAll(errR)
	_ = outR.Close()
	_ = errR.Close()
	return string(out), string(errOut), runErr
}

func TestAppFrontDoorAliasesShowHelp(t *testing.T) {
	for _, tc := range []struct {
		args     []string
		wantUse  string
		wantText string
	}{
		{[]string{"front-door", "--help"}, "usage: golang-anything app front-door", "--original"},
		{[]string{"wire", "-h"}, "usage: golang-anything app wire", "--call"},
		{[]string{"lift", "--help"}, "usage: golang-anything app lift <dir>", "<dir>"},
		{[]string{"drift", "--help"}, "usage: golang-anything app drift", "--binary"},
	} {
		out, errOut, err := runAppCaptured(t, tc.args...)
		if err != nil {
			t.Errorf("app %s help = %v, want nil", strings.Join(tc.args, " "), err)
			continue
		}
		if !strings.Contains(out, tc.wantUse) {
			t.Errorf("app %s help stdout = %q, want %q", strings.Join(tc.args, " "), out, tc.wantUse)
		}
		if !strings.Contains(out, tc.wantText) {
			t.Errorf("app %s help stdout = %q, want %q", strings.Join(tc.args, " "), out, tc.wantText)
		}
		if strings.TrimSpace(errOut) != "" {
			t.Errorf("app %s help wrote stderr: %q", strings.Join(tc.args, " "), errOut)
		}
	}
}

func TestFrontDoorSubcommandsShowHelp(t *testing.T) {
	for _, tc := range []struct {
		args     []string
		wantUse  string
		wantText string
	}{
		{[]string{"new", "--help"}, "usage: golang-anything front-door new", "--name"},
		{[]string{"wire", "-h"}, "usage: golang-anything front-door wire", "--command"},
		{[]string{"lift", "--help"}, "usage: golang-anything front-door lift <dir>", "<dir>"},
		{[]string{"drift", "--help"}, "usage: golang-anything front-door drift", "--binary"},
		{[]string{"--help"}, "golang-anything front-door new", "front-door drift"},
	} {
		out, errOut, err := runFrontDoorCaptured(t, tc.args...)
		if err != nil {
			t.Errorf("front-door %s help = %v, want nil", strings.Join(tc.args, " "), err)
			continue
		}
		if !strings.Contains(out, tc.wantUse) {
			t.Errorf("front-door %s help stdout = %q, want %q", strings.Join(tc.args, " "), out, tc.wantUse)
		}
		if !strings.Contains(out, tc.wantText) {
			t.Errorf("front-door %s help stdout = %q, want %q", strings.Join(tc.args, " "), out, tc.wantText)
		}
		if strings.TrimSpace(errOut) != "" {
			t.Errorf("front-door %s help wrote stderr: %q", strings.Join(tc.args, " "), errOut)
		}
	}
}

func TestAppFrontDoorAliasesCreateWireLiftAndDrift(t *testing.T) {
	repo := recordedFrontDoorRepo(t)
	out, errOut, err := runAppCaptured(t, "front-door", repo, "--name", "prog")
	if err != nil {
		t.Fatalf("app front-door failed: %v stderr=%q", err, errOut)
	}
	dir := filepath.Join(repo, "go-app")
	if !strings.Contains(out, "Front door for `/usr/local/bin/prog`") {
		t.Errorf("app front-door stdout = %q", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "main.go")); err != nil {
		t.Fatalf("app front-door did not write main.go: %v", err)
	}

	// Every recorded command has to be wired before lift: a partial lift is refused.
	if err := runApp([]string{"lift", dir}); err == nil || !strings.Contains(err.Error(), "0 of 3 commands are wired") {
		t.Errorf("app lift before wiring = %v, want 0 of 3 wired", err)
	}
	for i, key := range []string{"--version", "--count a b", ""} {
		out, errOut, err := runAppCaptured(t, "wire", dir, "--command="+key, "--call", "fn"+string(rune('a'+i)))
		if err != nil {
			t.Fatalf("app wire %q failed: %v stderr=%q", key, err, errOut)
		}
		if !strings.Contains(out, "Wired") {
			t.Errorf("app wire %q stdout = %q", key, out)
		}
	}
	out, errOut, err = runAppCaptured(t, "lift", dir)
	if err != nil {
		t.Fatalf("app lift failed: %v stderr=%q", err, errOut)
	}
	if !strings.Contains(out, "Lifted:") {
		t.Errorf("app lift stdout = %q", out)
	}
	main, err := os.ReadFile(filepath.Join(dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(main), "os/exec") {
		t.Errorf("app lift left the fallback import behind:\n%s", main)
	}

	// A binary newer than every source file is current; --binary picks the file to compare.
	binary := filepath.Join(dir, "built-door")
	if err := os.WriteFile(binary, []byte("built"), 0o755); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(binary, future, future); err != nil {
		t.Fatal(err)
	}
	out, errOut, err = runAppCaptured(t, "drift", dir, "--binary", binary)
	if err != nil {
		t.Fatalf("app drift failed: %v stderr=%q", err, errOut)
	}
	if !strings.Contains(out, "front door is current: binary is current") {
		t.Errorf("app drift stdout = %q", out)
	}
}

func TestTopLevelFrontDoorStillWorks(t *testing.T) {
	repo := recordedFrontDoorRepo(t)
	dir := filepath.Join(repo, "door2")
	out, errOut, err := runFrontDoorCaptured(t, "new", repo, "--name", "prog2", "--out", dir)
	if err != nil {
		t.Fatalf("front-door new failed: %v stderr=%q", err, errOut)
	}
	if !strings.Contains(out, "Front door for `/usr/local/bin/prog`") {
		t.Errorf("front-door new stdout = %q", out)
	}
	out, errOut, err = runFrontDoorCaptured(t, "wire", dir, "--command", "--version", "--call", "fnVersion")
	if err != nil {
		t.Fatalf("front-door wire failed: %v stderr=%q", err, errOut)
	}
	if !strings.Contains(out, `Wired "--version"`) {
		t.Errorf("front-door wire stdout = %q", out)
	}
	out, errOut, err = runFrontDoorCaptured(t, "drift", dir)
	if err != nil {
		t.Fatalf("front-door drift failed: %v stderr=%q", err, errOut)
	}
	if !strings.Contains(out, "front door is stale: binary is missing") {
		t.Errorf("front-door drift stdout = %q", out)
	}
	if err := runFrontDoor([]string{"lift", dir}); err == nil || !strings.Contains(err.Error(), "1 of 3 commands are wired") {
		t.Errorf("front-door lift with one of three wired = %v", err)
	}
}

func TestFrontDoorSubcommandsRejectInapplicableFlags(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func() error
		want []string
	}{
		{"app front-door rejects wire flag", func() error {
			return runApp([]string{"front-door", "--command", "--version", "repo"})
		}, []string{"app front-door does not accept --command", "belongs to front-door wire"}},
		{"app front-door rejects drift flag after positional", func() error {
			return runApp([]string{"front-door", "repo", "--binary", "door"})
		}, []string{"app front-door does not accept --binary"}},
		{"app front-door rejects unknown flag after positional", func() error {
			return runApp([]string{"front-door", "repo", "--json"})
		}, []string{"app front-door does not accept --json"}},
		{"app wire rejects new flag", func() error {
			return runApp([]string{"wire", "--original", "prog", "dir", "--command", "x", "--call", "y"})
		}, []string{"app wire does not accept --original", "belongs to front-door new"}},
		{"app lift rejects drift flag", func() error {
			return runApp([]string{"lift", "--binary", "door", "dir"})
		}, []string{"app lift does not accept --binary"}},
		{"app drift rejects wire flag", func() error {
			return runApp([]string{"drift", "--call", "f", "dir"})
		}, []string{"app drift does not accept --call"}},
		{"top-level new rejects drift flag", func() error {
			return runFrontDoor([]string{"new", "--binary", "door", "repo"})
		}, []string{"front-door new does not accept --binary"}},
		{"top-level wire rejects new flag", func() error {
			return runFrontDoor([]string{"wire", "--out", "dir", "door"})
		}, []string{"front-door wire does not accept --out"}},
		{"top-level lift rejects wire flag", func() error {
			return runFrontDoor([]string{"lift", "--command", "x", "door"})
		}, []string{"front-door lift does not accept --command"}},
		{"top-level drift rejects new flag", func() error {
			return runFrontDoor([]string{"drift", "--name", "x", "door"})
		}, []string{"front-door drift does not accept --name"}},
	} {
		err := tc.run()
		if err == nil {
			t.Errorf("%s: succeeded, want an explicit error", tc.name)
			continue
		}
		for _, want := range tc.want {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error = %q, want %q", tc.name, err, want)
			}
		}
	}
}

func TestFrontDoorAliasesKeepHelpValueAndArgErrors(t *testing.T) {
	if err := runApp([]string{"front-door"}); err == nil ||
		!strings.Contains(err.Error(), "app front-door takes one repository root") {
		t.Errorf("app front-door without repo = %v", err)
	}
	if err := runApp([]string{"front-door", "repo", "extra"}); err == nil ||
		!strings.Contains(err.Error(), "app front-door takes one repository root") {
		t.Errorf("app front-door with two repos = %v", err)
	}
	if err := runApp([]string{"wire", "door"}); err == nil ||
		!strings.Contains(err.Error(), "app wire needs --command and --call") {
		t.Errorf("app wire without flags = %v", err)
	}
	if err := runApp([]string{"drive", "door"}); err == nil ||
		!strings.Contains(err.Error(), "not \"drive\"") {
		t.Errorf("app unknown subcommand = %v", err)
	}
	if err := runApp([]string{"lift"}); err == nil ||
		!strings.Contains(err.Error(), "app lift takes one front door folder") {
		t.Errorf("app lift without dir = %v", err)
	}
	if err := runApp([]string{"drift", "a", "b"}); err == nil ||
		!strings.Contains(err.Error(), "app drift takes one front door folder") {
		t.Errorf("app drift with two dirs = %v", err)
	}
	// A flag value that looks like help is a value, not a request for help.
	repo := recordedFrontDoorRepo(t)
	dir := filepath.Join(repo, "door")
	if _, _, err := runFrontDoorCaptured(t, "new", repo, "--out", dir); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runFrontDoorCaptured(t, "wire", dir, "--command", "--version", "--call", "fn"); err != nil {
		t.Errorf("wire with a flag-shaped --command value: %v", err)
	}
	if err := runFrontDoor([]string{}); err == nil ||
		!strings.Contains(err.Error(), "front-door takes `new`, `wire`, `lift` or `drift`") {
		t.Errorf("front-door without subcommand = %v", err)
	}
	if err := runFrontDoor([]string{"nope"}); err == nil ||
		!strings.Contains(err.Error(), "not \"nope\"") {
		t.Errorf("front-door unknown subcommand = %v", err)
	}
}

func TestUsageDescribesTheAppFrontDoorAliases(t *testing.T) {
	for _, want := range []string{
		"app front-door [--original CMD] [--name NAME] [--out DIR] <repo>",
		"app wire <dir> --command CMD --call FN [--port MODULE]",
		"app lift <dir>",
		"app drift <dir> [--binary FILE]",
		"front-door new <repo>",
		"front-door wire <repo> --command CMD --call FN",
		"front-door lift <repo>",
		"front-door drift <dir> [--binary FILE]",
	} {
		if !strings.Contains(usage.Text, want) {
			t.Errorf("usage missing %q", want)
		}
	}
}
