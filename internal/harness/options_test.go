package harness

import (
	"os"
	"path/filepath"

	"github.com/XiaoBinGan/golang-anything/internal/recording"
	"strings"
	"testing"
)

func TestCheckCountRefusesZeroGeneratedCasesWithoutInputs(t *testing.T) {
	if err := CheckCount(RecordOptions{}); err == nil {
		t.Fatal("count 0 with no inputs was accepted")
	} else if !strings.Contains(err.Error(), "--count 1") || !strings.Contains(err.Error(), "--inputs") {
		t.Fatalf("error = %v", err)
	}
	if err := CheckCount(RecordOptions{Count: 1}); err != nil {
		t.Fatalf("count 1: %v", err)
	}
	if err := CheckCount(RecordOptions{Inputs: "calls.jsonl"}); err != nil {
		t.Fatalf("inputs with count 0: %v", err)
	}
}

func TestCheckNodeFlagsAllowsNodeLanguagesAndNoFlags(t *testing.T) {
	opts := RecordOptions{
		Module:      "built.js",
		ResolveFrom: ".",
		NodeArgs:    []string{"--import=tsx"},
	}
	for _, language := range []string{"ts", "typescript", "js", "javascript", "TypeScript"} {
		if err := CheckNodeFlags(opts, Manifest{Language: recording.Language(language)}); err != nil {
			t.Fatalf("%s: %v", language, err)
		}
	}
	if err := CheckNodeFlags(RecordOptions{}, Manifest{Language: "python"}); err != nil {
		t.Fatalf("python without node flags: %v", err)
	}
	if err := CheckNodeFlags(RecordOptions{Count: 3}, Manifest{Language: "ruby"}); err != nil {
		t.Fatalf("ruby without node flags: %v", err)
	}
}

func TestCheckNodeFlagsNamesTheFirstOffendingFlag(t *testing.T) {
	all := RecordOptions{
		Module:      "built.js",
		ResolveFrom: ".",
		NodeArgs:    []string{"--import=tsx"},
	}
	for _, test := range []struct {
		opts RecordOptions
		want string
	}{
		{all, "--module is for TS/JS crates, and this crate is Python"},
		{RecordOptions{ResolveFrom: ".", NodeArgs: []string{"--import=tsx"}}, "--node-arg is for TS/JS crates, and this crate is Python"},
		{RecordOptions{ResolveFrom: "."}, "--resolve-from is for TS/JS crates, and this crate is Python"},
	} {
		err := CheckNodeFlags(test.opts, Manifest{Language: "python"})
		if err == nil || err.Error() != test.want {
			t.Fatalf("error = %v, want %q", err, test.want)
		}
	}
	err := CheckNodeFlags(RecordOptions{Module: "built.js"}, Manifest{Language: "swift"})
	if err == nil || err.Error() != "--module is for TS/JS crates, and this crate is Swift" {
		t.Fatalf("swift error = %v", err)
	}
	if err := CheckNodeFlags(RecordOptions{Module: "built.js"}, Manifest{}); err != nil {
		t.Fatalf("zero language should mean TS/JS, got %v", err)
	}
}

func TestCheckOriginalRefusesAMissingUnit(t *testing.T) {
	root := t.TempDir()
	err := CheckOriginal(RecordOptions{}, Manifest{Root: root, Unit: "src/unit.ts"})
	if err == nil {
		t.Fatal("missing unit was accepted")
	}
	want := filepath.Join(root, "src/unit.ts")
	if !strings.Contains(err.Error(), "the original src/unit.ts is not at "+want) {
		t.Fatalf("error = %v", err)
	}
	if !strings.Contains(err.Error(), "golang-anything bridge") {
		t.Fatalf("error does not name the repair: %v", err)
	}
}

func TestCheckOriginalAcceptsTheUnitOrAGivenModule(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "unit.ts"), []byte("export {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := Manifest{Root: root, Unit: "src/unit.ts"}
	if err := CheckOriginal(RecordOptions{}, manifest); err != nil {
		t.Fatalf("existing unit: %v", err)
	}
	if err := CheckOriginal(RecordOptions{Module: "built.js"}, Manifest{Root: root, Unit: "absent.ts"}); err != nil {
		t.Fatalf("given module: %v", err)
	}
}

func TestAllowDroppedUsesTheLargerOfFlagAndEnvironment(t *testing.T) {
	t.Setenv("RUST_ANYTHING_ALLOW_DROPPED", "")
	if got := AllowDropped(2); got != 2 {
		t.Fatalf("empty env: %d", got)
	}
	t.Setenv("RUST_ANYTHING_ALLOW_DROPPED", "5")
	if got := AllowDropped(2); got != 5 {
		t.Fatalf("larger env: %d", got)
	}
	if got := AllowDropped(9); got != 9 {
		t.Fatalf("larger flag: %d", got)
	}
	if got := AllowDropped(-1); got != 5 {
		t.Fatalf("negative flag: %d", got)
	}
	for _, bad := range []string{"nope", "-3"} {
		t.Setenv("RUST_ANYTHING_ALLOW_DROPPED", bad)
		if got := AllowDropped(1); got != 1 {
			t.Fatalf("env %q: %d", bad, got)
		}
	}
	t.Setenv("RUST_ANYTHING_ALLOW_DROPPED", " 4 ")
	if got := AllowDropped(0); got != 4 {
		t.Fatalf("surrounding space: %d", got)
	}
}
