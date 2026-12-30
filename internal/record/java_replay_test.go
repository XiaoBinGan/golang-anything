package record

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/wire"
)

func requireJavaRecordingTools(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"javac", "java"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}
}

// recordJavaSource runs the real record path for one source and returns the recorded cases.
func recordJavaSource(t *testing.T, rel, source, inputs string) (Summary, []cases.Case, string) {
	t.Helper()
	root := t.TempDir()
	unitPath := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unitPath, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := analyze.Run(root)
	if err != nil {
		t.Fatal(err)
	}
	var unit analyze.Unit
	for _, candidate := range report.Units {
		if candidate.ID == rel {
			unit = candidate
			break
		}
	}
	if unit.ID == "" {
		t.Fatalf("Java unit %s was not analyzed; units = %+v", rel, report.Units)
	}
	inputPath := ""
	if inputs != "" {
		inputPath = filepath.Join(root, "inputs.jsonl")
		if err := os.WriteFile(inputPath, []byte(inputs), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	crate := filepath.Join(root, "crate")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	sum, err := Run(Options{CrateDir: crate, Unit: unit, Inputs: inputPath})
	if err != nil {
		t.Fatalf("recording %s: %v", rel, err)
	}
	list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatalf("cases.jsonl is not strict replay evidence: %v", err)
	}
	return sum, list, crate
}

func TestJavaPackageDeclarationWithCommentsRecords(t *testing.T) {
	requireJavaRecordingTools(t)
	const rel = "src/main/java/com/measured/Sample.java"
	source := "/* header comment */\npackage com. /* package comment */ measured; // trailing comment\n" +
		"public final class Sample { public static int twice(int n) { return n * 2; } }\n"
	sum, list, _ := recordJavaSource(t, rel, source, "")
	if sum.Cases == 0 || len(list) == 0 {
		t.Fatalf("recording a commented package declaration produced no cases: %+v", sum)
	}
	root := t.TempDir()
	unitPath := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unitPath, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := javaPackage(unitPath); got != "com.measured" {
		t.Fatalf("javaPackage = %q, want com.measured", got)
	}
	if got, want := javaSourceRoot(unitPath), filepath.Join(root, "src", "main", "java"); got != want {
		t.Fatalf("javaSourceRoot = %q, want %q", got, want)
	}
}

func TestJavaNestedClassExportsRecord(t *testing.T) {
	requireJavaRecordingTools(t)
	tests := []struct {
		name, rel, source string
		exports           []string
	}{
		{
			name: "nested", rel: "src/main/java/acme/Outer.java",
			source: "package acme;\npublic class Outer {\n" +
				"  public static int top(int n) { return n + 1; }\n" +
				"  public static class Inner { public static int twice(int n) { return n * 2; } }\n}\n",
			exports: []string{"top", "twice"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sum, list, crate := recordJavaSource(t, tc.rel, tc.source, "")
			if sum.Cases == 0 {
				t.Fatalf("recording produced no cases: %+v", sum)
			}
			found := map[string]bool{}
			for _, c := range list {
				found[c.Fn] = true
			}
			for _, name := range tc.exports {
				if !found[name] {
					t.Errorf("cases lack export %s; got %v", name, found)
				}
			}
			recorder, err := os.ReadFile(filepath.Join(crate, "work", "Recorder.java"))
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "nested" && !strings.Contains(string(recorder), "Outer.Inner.twice(") {
				t.Errorf("nested export was not called through its outer type:\n%s", recorder)
			}
		})
	}
}

func TestJavaRecordKeepsLoneSurrogatesInReplayShape(t *testing.T) {
	requireJavaRecordingTools(t)
	const rel = "src/main/java/acme/Quoted.java"
	source := `package acme;
public class Quoted {
    public static String tail(String s) { return s.substring(1); }
    public static int length(String s) { return s.length(); }
    public static String fail(String s) { throw new IllegalArgumentException("bad:" + s.substring(0, 2)); }
}
`
	inputs := strings.Join([]string{
		`{"fn":"tail","args":["😀"]}`,
		`{"fn":"length","args":[{"$utf16":[97,55357]}]}`,
		`{"fn":"fail","args":["a😀"]}`,
		`{"fn":"length","args":[{"$utf16":[97],"extra":1}]}`,
		`{"fn":"length","args":[{"$utf16":[97.5]}]}`,
	}, "\n") + "\n"
	sum, list, _ := recordJavaSource(t, rel, source, inputs)
	if sum.Cases == 0 {
		t.Fatalf("recording produced no cases: %+v", sum)
	}

	var tails, markerArgs int
	var markerLength, badError bool
	for _, c := range list {
		if len(c.Args) == 0 {
			continue
		}
		if c.Fn == "tail" && len(c.Args) == 1 && c.Args[0] == "😀" {
			if units, ok := wire.Decode(c.Ok).(wire.UTF16); ok && len(units) == 1 && units[0] == 0xde00 {
				tails++
			}
		}
		if c.Fn == "length" && len(c.Args) == 1 {
			if units, ok := wire.Decode(c.Args[0]).(wire.UTF16); ok {
				markerArgs++
				if reflect.DeepEqual([]uint16(units), []uint16{97, 0xd83d}) {
					if n, ok := c.Ok.(float64); ok && n == 2 {
						markerLength = true
					}
				}
			}
		}
		if c.Fn == "fail" && len(c.Args) == 1 && c.Args[0] == "a😀" {
			if c.Err == "IllegalArgumentException: bad:a\uFFFD" {
				badError = true
			}
		}
	}
	if tails == 0 {
		t.Error("a Java String result with a lone surrogate did not become a $utf16 marker")
	}
	if markerArgs != 1 || !markerLength {
		t.Errorf("well-formed $utf16 marker cases = %d, length recorded = %v; malformed markers must be rejected", markerArgs, markerLength)
	}
	if !badError {
		t.Error("an exception message with a lone surrogate was not handled as replacement text")
	}
}
