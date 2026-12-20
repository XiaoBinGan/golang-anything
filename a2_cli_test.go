package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/diff"
	"github.com/XiaoBinGan/golang-anything/internal/usage"
)

func TestAppRemovedAliasesAreExplicitlyUnimplemented(t *testing.T) {
	for _, tc := range []struct {
		alias  string
		replay string
	}{
		{"capture", "record"},
		{"shadow-replay", "replay"},
		{"client-check", "replay"},
	} {
		err := runApp([]string{tc.alias, "--command", "x", "repo"})
		if err == nil {
			t.Errorf("app %s succeeded, want an explicit not-implemented error", tc.alias)
			continue
		}
		if !strings.Contains(err.Error(), "not implemented") || !strings.Contains(err.Error(), tc.replay) {
			t.Errorf("app %s error = %q, want not implemented and a pointer to app %s", tc.alias, err, tc.replay)
		}
	}
}

func TestDiffRejectsGateOnlyFlags(t *testing.T) {
	for _, args := range [][]string{
		{"--heldout", "1", "crate"},
		{"--heldout-seed=2", "crate"},
		{"--junit-from", "saved.json", "crate"},
		{"--junit-out", "out.xml", "crate"},
	} {
		err := runDiff(args, false)
		if err == nil {
			t.Errorf("diff %s succeeded, want an explicit error", strings.Join(args, " "))
			continue
		}
		if !strings.Contains(err.Error(), "diff does not support") {
			t.Errorf("diff %s error = %q, want diff does not support", strings.Join(args, " "), err)
		}
	}
}

func TestGateJUnitFromReadsSavedJSONAndWritesStdout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gate.json")
	saved := diff.Outcome{
		PerFn:    map[string]int{"f": 2, "g": 1},
		Mismatch: []diff.Mismatch{{Fn: "g", Why: "wrong", Expected: "1"}},
	}
	raw, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	out, errOut := runWith(t, "gate", "--junit-from", path)
	if !strings.Contains(out, `<testsuite`) || !strings.Contains(out, `tests="2"`) ||
		!strings.Contains(out, `failures="1"`) || !strings.Contains(out, `name="g"`) {
		t.Fatalf("JUnit stdout = %q, want a two-case suite with g failing", out)
	}
	if strings.Contains(out, "recorded cases match") {
		t.Fatalf("JUnit stdout contains gate prose: %q", out)
	}
	if strings.TrimSpace(errOut) != "" {
		t.Fatalf("--junit-from wrote stderr: %q", errOut)
	}
}

func TestGateJUnitFromRejectsBadInputAndCrate(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runDiff([]string{"--junit-from", bad}, true); err == nil ||
		!strings.Contains(err.Error(), "is not diff/gate JSON") {
		t.Errorf("bad JSON error = %v, want invalid diff/gate JSON", err)
	}
	if err := runDiff([]string{"--junit-from", bad, "crate"}, true); err == nil ||
		!strings.Contains(err.Error(), "takes no crate argument") {
		t.Errorf("extra crate error = %v, want no crate argument", err)
	}
}

func TestBenchCompareRejectsExtraPositionalsAndRunFlags(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--compare", "before.json", "--compare", "after.json", "crate"}, "takes no positional arguments"},
		{[]string{"--compare", "before.json", "--compare", "after.json", "--min-ms", "5"}, "does not accept run flags"},
		{[]string{"--compare", "before.json", "--compare", "after.json", "--repeat", "2"}, "does not accept run flags"},
	} {
		err := runBench(tc.args)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("bench %s error = %v, want %q", strings.Join(tc.args, " "), err, tc.want)
		}
	}
}

func TestUsageDescribesTheA2CLIContract(t *testing.T) {
	for _, forbidden := range []string{"aliases: capture=record", "others=replay"} {
		if strings.Contains(usage.Text, forbidden) {
			t.Errorf("usage still advertises the removed aliases: %q", forbidden)
		}
	}
	for _, want := range []string{
		"not implemented; use record or replay",
		"gate     --junit-from FILE",
		"gate     [--json] [--junit-out FILE]",
		"bench    --compare BEFORE --compare AFTER",
	} {
		if !strings.Contains(usage.Text, want) {
			t.Errorf("usage missing %q", want)
		}
	}
}
