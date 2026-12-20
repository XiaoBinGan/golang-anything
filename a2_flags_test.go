package main

import (
	"encoding/json"
	"flag"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func testFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// Known flags stay flags after positional arguments; value flags take their value with them, booleans
// do not consume a following argument, and repeatable flags keep every occurrence in order.
func TestParseInterspersedFlagsAfterPositionals(t *testing.T) {
	fs := testFlagSet("flags")
	asJSON := fs.Bool("json", false, "")
	only := fs.String("only", "", "")
	depth := fs.Int("depth", 0, "")
	timeout := fs.Duration("timeout", 0, "")
	var results multiValue
	fs.Var(&results, "results", "")

	err := parseInterspersedFlags(fs, []string{
		"first", "--only", "f", "second", "--json", "--depth=2",
		"--results", "one.json", "third", "--results=two.json", "--timeout", "3s",
	})
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	if !*asJSON || *only != "f" || *depth != 2 || *timeout != 3*time.Second {
		t.Errorf("flags = json:%v only:%q depth:%d timeout:%s", *asJSON, *only, *depth, *timeout)
	}
	if want := []string{"one.json", "two.json"}; !reflect.DeepEqual([]string(results), want) {
		t.Errorf("repeatable results = %v, want %v", []string(results), want)
	}
	if want := []string{"first", "second", "third"}; !reflect.DeepEqual(fs.Args(), want) {
		t.Errorf("positionals = %v, want %v", fs.Args(), want)
	}
}

// A value beginning with '-' belongs to the value flag, not to another flag.
func TestParseInterspersedFlagsKeepsAFlagValueBeginningWithDash(t *testing.T) {
	fs := testFlagSet("flags")
	only := fs.String("only", "", "")
	if err := parseInterspersedFlags(fs, []string{"crate", "--only", "-weird"}); err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	if *only != "-weird" {
		t.Errorf("--only = %q, want -weird", *only)
	}
	if want := []string{"crate"}; !reflect.DeepEqual(fs.Args(), want) {
		t.Errorf("positionals = %v, want %v", fs.Args(), want)
	}
}

// Unknown flags after a positional are not swallowed: they stay in fs.Args, so the command's usual
// argument check fails and misplacedFlag can still name the flag. Before any positional, the FlagSet
// keeps reporting the unknown flag itself, as Go's flag parser always did.
func TestParseInterspersedFlagsUnknownFlags(t *testing.T) {
	fs := testFlagSet("bench")
	fs.Bool("json", false, "")
	if err := parseInterspersedFlags(fs, []string{"crate", "--bogus", "--json"}); err != nil {
		t.Fatalf("unknown flag after a positional should stay positional, got parse error: %v", err)
	}
	if want := []string{"crate", "--bogus"}; !reflect.DeepEqual(fs.Args(), want) {
		t.Fatalf("positionals = %v, want %v (unknown flag must not be swallowed)", fs.Args(), want)
	}
	if bad := misplacedFlag(fs.Args()); bad != "--bogus" {
		t.Errorf("misplacedFlag = %q, want --bogus", bad)
	}

	before := testFlagSet("bench")
	before.Bool("json", false, "")
	if err := parseInterspersedFlags(before, []string{"--bogus", "crate"}); err == nil ||
		!strings.Contains(err.Error(), "flag provided but not defined") {
		t.Errorf("unknown flag before a positional error = %v, want flag provided but not defined", err)
	}
}

// "--" ends flag recognition and every later token stays untouched for the workload.
func TestParseInterspersedFlagsTerminatorPreservesWorkload(t *testing.T) {
	args := []string{"repo", "--json", "--", "node", "app.js", "--only", "workload-arg"}
	pre, workload := splitWorkload(args)
	fs := testFlagSet("profile")
	jsonOut := fs.Bool("json", false, "")
	if err := parseInterspersedFlags(fs, pre); err != nil {
		t.Fatalf("parse before -- failed: %v", err)
	}
	if !*jsonOut {
		t.Error("--json before -- was not parsed")
	}
	if want := []string{"repo"}; !reflect.DeepEqual(fs.Args(), want) {
		t.Errorf("positionals = %v, want %v", fs.Args(), want)
	}
	if want := []string{"node", "app.js", "--only", "workload-arg"}; !reflect.DeepEqual(workload, want) {
		t.Errorf("workload = %v, want %v", workload, want)
	}

	direct := testFlagSet("flags")
	directJSON := direct.Bool("json", false, "")
	directOnly := direct.String("only", "", "")
	if err := parseInterspersedFlags(direct, []string{"repo", "--", "--json", "--only", "x", "--bogus"}); err != nil {
		t.Fatalf("parse with -- failed: %v", err)
	}
	if *directJSON || *directOnly != "" {
		t.Errorf("flags = json:%v only:%q, want both empty after --", *directJSON, *directOnly)
	}
	if want := []string{"repo", "--json", "--only", "x", "--bogus"}; !reflect.DeepEqual(direct.Args(), want) {
		t.Errorf("positionals = %v, want %v", direct.Args(), want)
	}
}

// App subcommands use the same helper and keep their subcommand positionals separate from flags.
func TestParseAppFlagsAfterPositionals(t *testing.T) {
	fs := newAppFlagSet("inspect")
	jsonOut := fs.Bool("json", false, "")
	method := fs.String("method", "", "")
	status := fs.Int("status", -1, "")
	pos, err := parseAppFlags(fs, []string{"root", "--json", "--method", "GET", "--status=200"})
	if err != nil {
		t.Fatalf("parseAppFlags failed: %v", err)
	}
	if want := []string{"root"}; !reflect.DeepEqual(pos, want) {
		t.Errorf("positionals = %v, want %v", pos, want)
	}
	if !*jsonOut || *method != "GET" || *status != 200 {
		t.Errorf("flags = json:%v method:%q status:%d", *jsonOut, *method, *status)
	}

	unknown := newAppFlagSet("inspect")
	if _, err := parseAppFlags(unknown, []string{"--bogus", "root"}); err == nil ||
		!strings.Contains(err.Error(), "flag provided but not defined") {
		t.Errorf("unknown app flag before positional error = %v, want flag provided but not defined", err)
	}
}

// The top-level examples that motivated the change keep their positional argument and still print JSON.
func TestMixedFlagsReachTopLevelCommands(t *testing.T) {
	t.Run("analyze", func(t *testing.T) {
		repo := t.TempDir()
		out, errOut := runWith(t, "analyze", repo, "--json")
		if strings.TrimSpace(errOut) != "" {
			t.Fatalf("analyze stderr = %q", errOut)
		}
		var report struct {
			Root string `json:"root"`
		}
		if err := json.Unmarshal([]byte(out), &report); err != nil {
			t.Fatalf("analyze --json output = %q: %v", out, err)
		}
		if report.Root == "" {
			t.Error("analyze JSON has no root")
		}
	})

	t.Run("coverage", func(t *testing.T) {
		crate := t.TempDir()
		if err := os.WriteFile(filepath.Join(crate, "cases.jsonl"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		out, errOut := runWith(t, "coverage", crate, "--json")
		if strings.TrimSpace(errOut) != "" {
			t.Fatalf("coverage stderr = %q", errOut)
		}
		var report struct {
			Lines json.RawMessage `json:"lines"`
		}
		if err := json.Unmarshal([]byte(out), &report); err != nil {
			t.Fatalf("coverage --json output = %q: %v", out, err)
		}
		if len(report.Lines) == 0 {
			t.Error("coverage JSON has no lines object")
		}
	})

	t.Run("enable", func(t *testing.T) {
		err := runEnable([]string{t.TempDir(), "--only", "f", "--async"})
		if err == nil {
			t.Fatal("enable succeeded without a crate manifest")
		}
		if strings.Contains(err.Error(), "enable takes one crate folder") {
			t.Errorf("enable treated its flags after the crate as positionals: %v", err)
		}
	})

	t.Run("projects", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/sample\n\ngo 1.24\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		resultPath := filepath.Join(root, "worth-it.json")
		result, err := json.Marshal(map[string]string{"repo": root, "verdict": "go"})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(resultPath, result, 0o644); err != nil {
			t.Fatal(err)
		}
		out, errOut := runWith(t, "projects", root, "--results", resultPath, "--json")
		if strings.TrimSpace(errOut) != "" {
			t.Fatalf("projects stderr = %q", errOut)
		}
		var report struct {
			Projects []struct {
				Root    string `json:"root"`
				WorthIt string `json:"worth_it"`
			} `json:"projects"`
		}
		if err := json.Unmarshal([]byte(out), &report); err != nil {
			t.Fatalf("projects --json output = %q: %v", out, err)
		}
		if len(report.Projects) != 1 || report.Projects[0].WorthIt != "go" {
			t.Errorf("projects = %+v, want one project annotated from --results", report.Projects)
		}
	})
}

// The old diagnostic is still available for unknown flags that remain after a positional.
func TestMisplacedFlagStillReportsKnownFlagAfterPositional(t *testing.T) {
	if bad := misplacedFlag([]string{"crate", "--only", "f"}); bad != "--only" {
		t.Errorf("misplacedFlag = %q, want --only", bad)
	}
	if bad := misplacedFlag([]string{"--unit", "src/a.ts", "--only", "f", "crate"}); bad != "" {
		t.Errorf("misplacedFlag reported %q for flags in valid order", bad)
	}
	if bad := misplacedFlag([]string{"crate", "--", "--only", "f"}); bad != "" {
		t.Errorf("misplacedFlag reported %q after --, want none", bad)
	}
}
