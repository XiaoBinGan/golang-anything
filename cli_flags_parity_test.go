package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestV630HelpListsRemainingUpstreamFlags covers the commands whose flags were
// already wired but missing from the per-command help pages.
func TestV630HelpListsRemainingUpstreamFlags(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"build", "--help"}, []string{"--profile", "--abi", "--api", "--ndk", "--jni-libs", "--fast"}},
		{[]string{"profile", "--help"}, []string{"--json", "--lang", "--hotpath", "--pprof", "--strip-prefix"}},
		{[]string{"app", "replay", "--help"}, []string{"--build", "--command", "--timeout", "--port", "--case", "--redact", "--json"}},
		{[]string{"enable", "--help"}, []string{"--only", "--partial", "--force", "--async", "--json"}},
		{[]string{"disable", "--help"}, []string{"--json"}},
	} {
		got := runCLIProcess(t, tc.args...)
		if got.code != 0 {
			t.Fatalf("%v exited %d: %s", tc.args, got.code, got.stderr)
		}
		for _, flag := range tc.want {
			if !strings.Contains(got.stdout, flag) {
				t.Errorf("%v help lacks %s:\n%s", tc.args, flag, got.stdout)
			}
		}
	}
}

// TestEnableOnlyAcceptsRepeatedFlags proves --only is repeatable as upstream
// declares: a second --only must collect, not replace, the first selection.
func TestEnableOnlyAcceptsRepeatedFlags(t *testing.T) {
	root := t.TempDir()
	crate := filepath.Join(root, "demo")
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "src", "a.ts"),
		"export function pad(x: number): number { return x }\nexport function twice(x: number): number { return x * 2 }\n")
	write(filepath.Join(crate, "golang-anything.json"),
		`{"unit":"src/a.ts","crate":"example.com/demo","exports":[{"name":"pad"},{"name":"twice"}]}`)
	write(filepath.Join(crate, "index.cjs"), "")
	write(filepath.Join(crate, "addon.node"), "")

	got := runCLIProcess(t, "enable", "--force", "--only", "pad", "--only", "twice", crate)
	if got.code != 0 {
		t.Fatalf("enable exited %d: %s", got.code, got.stderr)
	}
	enabled, err := os.ReadFile(filepath.Join(root, "src", "a.ts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"pad", "twice"} {
		if !strings.Contains(string(enabled), name) {
			t.Errorf("enabled source lacks the repeated --only selection %q:\n%s", name, enabled)
		}
	}
}

// TestRemainingUpstreamFlagUsageErrors pins the conflicts and value checks
// around the restored flags.
func TestRemainingUpstreamFlagUsageErrors(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"build android flags need profile", []string{"build", "--abi", "arm64-v8a", root}, "need --profile android"},
		{"profile hotpath excludes pprof", []string{"profile", root, "--hotpath", "--pprof", "profile.pb.gz"}, "either --hotpath or --pprof"},
		{"app replay build excludes command", []string{"app", "replay", "--build", "a", "--command", "b", root}, "accepts --command or --build, not both"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := runCLIProcess(t, tc.args...)
			if got.code == 0 {
				t.Fatalf("%v succeeded, want a usage error", tc.args)
			}
			if !strings.Contains(got.stderr, tc.want) {
				t.Errorf("stderr = %q, want it to contain %q", got.stderr, tc.want)
			}
		})
	}
}
