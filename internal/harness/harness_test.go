package harness

import (
	"iter"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

func pairs(items [][2]string) iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		for _, item := range items {
			if !yield(item[0], item[1]) {
				return
			}
		}
	}
}

func TestRecordedSecretsFindsValueByName(t *testing.T) {
	canary := strings.Join([]string{"EXAMPLE", "0000", "fake"}, "-")
	cases := "{\"fn\": \"setting\", \"args\": [\"A\"], \"ok\": \"" + canary + "\"}\n" +
		"{\"fn\": \"other\", \"args\": [], \"ok\": \"fine\"}\n" +
		"{\"fn\": \"quoted\", \"args\": [], \"ok\": \"has \\\"quote\\\" and tab\\t\"}\n"
	found := RecordedSecrets(cases, pairs([][2]string{{"MY_API_TOKEN", canary}}))
	if len(found) != 1 || found[0].Name != "MY_API_TOKEN" || len(found[0].Functions) != 1 || found[0].Functions[0] != "setting" {
		t.Fatalf("found = %#v", found)
	}
	// The value as JSON escapes it is found too.
	found = RecordedSecrets(cases, pairs([][2]string{{"DB_PASSWORD", "has \"quote\" and tab\t"}}))
	if len(found) != 1 || found[0].Name != "DB_PASSWORD" || len(found[0].Functions) != 1 || found[0].Functions[0] != "quoted" {
		t.Fatalf("escaped value found = %#v", found)
	}
	// Not reported: a name that is not secret-looking, a short value, or an absent one.
	quiet := RecordedSecrets(cases, pairs([][2]string{
		{"EDITOR_NAME", canary},
		{"API_TOKEN", "fine"},
		{"GITHUB_TOKEN", "not-in-the-cases"},
		{"GIT_AUTHOR_NAME", canary},
	}))
	if len(quiet) != 0 {
		t.Fatalf("unexpected findings = %#v", quiet)
	}
}

func TestRecordedSecretsDecodesEscapedStringsAndFallsBackToText(t *testing.T) {
	cases := "{\"fn\": \"setting\", \"args\": [], \"ok\": \"pre\\u003cfix-example\"}\n" +
		"{\"class\": \"Holder\", \"args\": [], \"ok\": {\"k\": [\"x pre<fix-example y\"]}}\n" +
		"not json pre<fix-example\n"
	found := RecordedSecrets(cases, pairs([][2]string{{"MY_SECRET", "pre<fix-example"}}))
	if len(found) != 1 {
		t.Fatalf("found = %#v", found)
	}
	want := []string{"setting", "Holder", "?"}
	if len(found[0].Functions) != len(want) {
		t.Fatalf("functions = %v, want %v", found[0].Functions, want)
	}
	for i := range want {
		if found[0].Functions[i] != want[i] {
			t.Fatalf("functions = %v, want %v", found[0].Functions, want)
		}
	}
}

func TestRecordedSecretsSearchesKeysAndSortsByName(t *testing.T) {
	cases := "{\"fn\": \"keys\", \"args\": [], \"ok\": {\"a pre<fix-example key\": 1}}\n"
	found := RecordedSecrets(cases, pairs([][2]string{
		{"Z_TOKEN", "pre<fix-example"},
		{"A_API_KEY", "pre<fix-example"},
	}))
	if len(found) != 2 || found[0].Name != "A_API_KEY" || found[1].Name != "Z_TOKEN" {
		t.Fatalf("found = %#v", found)
	}
	if strings.Contains(found[0].Functions[0], "pre<fix-example") {
		t.Fatalf("function name leaked the value: %q", found[0].Functions[0])
	}
}

func TestRecordedSecretsReportsAFunctionOnce(t *testing.T) {
	cases := "{\"fn\": \"twice\", \"args\": [], \"ok\": \"secret-value-1\"}\n" +
		"{\"fn\": \"twice\", \"args\": [], \"ok\": \"secret-value-1 again\"}\n"
	found := RecordedSecrets(cases, pairs([][2]string{{"APP_SECRET", "secret-value-1"}}))
	if len(found) != 1 || len(found[0].Functions) != 1 || found[0].Functions[0] != "twice" {
		t.Fatalf("found = %#v", found)
	}
}

func TestUnicodeEnvSkipsInvalidNamesAndValues(t *testing.T) {
	t.Setenv("HARNESS_UNICODE_OK", "fine")
	seq := UnicodeEnv()
	seen := false
	seq(func(name, value string) bool {
		if name == "HARNESS_UNICODE_OK" && value == "fine" {
			seen = true
		}
		return true
	})
	if !seen {
		t.Fatal("valid environment variable was not yielded")
	}
	if runtime.GOOS == "windows" {
		return
	}
	t.Setenv("HARNESS_UNICODE_BAD", "bad-\xff-value")
	seq = UnicodeEnv()
	seq(func(name, value string) bool {
		if name == "HARNESS_UNICODE_BAD" {
			t.Fatalf("invalid value was yielded: %q", value)
		}
		return true
	})
}

func TestUnicodeEnvFiltersWithoutMutatingEnvironment(t *testing.T) {
	// The sequence must be reusable through fresh calls and see the live environment.
	t.Setenv("HARNESS_UNICODE_LIVE", "one")
	count := func() int {
		n := 0
		UnicodeEnv()(func(_, _ string) bool { n++; return true })
		return n
	}
	before := count()
	t.Setenv("HARNESS_UNICODE_LIVE2", "two")
	if after := count(); after <= before {
		t.Fatalf("environment count did not grow: %d -> %d", before, after)
	}
}

func TestModulePathPrefersTheCanonicalModule(t *testing.T) {
	dir := t.TempDir()
	module := filepath.Join(dir, "entry.mjs")
	if err := os.WriteFile(module, []byte("export {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := RecordOptions{Module: module}
	got, err := ModulePath(opts, Manifest{Root: dir}, "src/unit.ts")
	if err != nil {
		t.Fatal(err)
	}
	abs, err := filepath.Abs(module)
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(abs)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("module path = %q, want %q", got, want)
	}
}

func TestModulePathFallsBackToTheManifestRoot(t *testing.T) {
	got, err := ModulePath(RecordOptions{}, Manifest{Root: "/repo"}, "src/unit.ts")
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join("/repo", "src/unit.ts") {
		t.Fatalf("module path = %q", got)
	}
}

func TestModulePathRejectsAMissingModule(t *testing.T) {
	_, err := ModulePath(RecordOptions{Module: filepath.Join(t.TempDir(), "absent.mjs")}, Manifest{Root: "/repo"}, "unit.ts")
	if err == nil {
		t.Fatal("expected an error for a missing module")
	}
	if !strings.Contains(err.Error(), "resolving") {
		t.Fatalf("error = %v", err)
	}
}

func param(name string, keywordOnly bool) ts.Param {
	return ts.Param{Name: name, Type: "any", KeywordOnly: keywordOnly}
}

func TestSplitKeywordOnlyMovesNamedArgumentsIntoKwargs(t *testing.T) {
	params := []ts.Param{param("a", false), param("sep", true), param("b", false), param("end", true)}
	record := map[string]any{"args": []any{1, "-", 2, "!"}}
	SplitKeywordOnly(params, record)
	args := record["args"].([]any)
	if len(args) != 2 || args[0] != 1 || args[1] != 2 {
		t.Fatalf("args = %#v", args)
	}
	kwargs := record["kwargs"].(map[string]any)
	if len(kwargs) != 2 || kwargs["sep"] != "-" || kwargs["end"] != "!" {
		t.Fatalf("kwargs = %#v", kwargs)
	}
}

func TestSplitKeywordOnlyLeavesOutUndefinedKeywordArgument(t *testing.T) {
	params := []ts.Param{param("a", false), param("sep", true)}
	record := map[string]any{"args": []any{1, map[string]any{"$undefined": true}}}
	SplitKeywordOnly(params, record)
	args := record["args"].([]any)
	if len(args) != 1 || args[0] != 1 {
		t.Fatalf("args = %#v", args)
	}
	kwargs := record["kwargs"].(map[string]any)
	if len(kwargs) != 0 {
		t.Fatalf("kwargs = %#v", kwargs)
	}
}

func TestSplitKeywordOnlyChangesNothingWithoutKeywordOnlyParams(t *testing.T) {
	params := []ts.Param{param("a", false), param("b", false)}
	record := map[string]any{"args": []any{1, 2}}
	SplitKeywordOnly(params, record)
	if len(record) != 1 {
		t.Fatalf("record changed: %#v", record)
	}
	args := record["args"].([]any)
	if len(args) != 2 || args[0] != 1 || args[1] != 2 {
		t.Fatalf("args = %#v", args)
	}
}

func TestSplitKeywordOnlyKeepsExtraArgumentsAndSkipsCasesWithoutArgs(t *testing.T) {
	params := []ts.Param{param("sep", true)}
	record := map[string]any{"args": []any{"-", 9}}
	SplitKeywordOnly(params, record)
	args := record["args"].([]any)
	if len(args) != 1 || args[0] != 9 {
		t.Fatalf("args = %#v", args)
	}
	kwargs := record["kwargs"].(map[string]any)
	if len(kwargs) != 1 || kwargs["sep"] != "-" {
		t.Fatalf("kwargs = %#v", kwargs)
	}
	withoutArgs := map[string]any{"name": "f"}
	SplitKeywordOnly(params, withoutArgs)
	if len(withoutArgs) != 1 || withoutArgs["name"] != "f" {
		t.Fatalf("case changed: %#v", withoutArgs)
	}
}

func TestSplitKeywordOnlyTreatsTheMarkerKeyAsUndefined(t *testing.T) {
	params := []ts.Param{param("sep", true)}
	record := map[string]any{"args": []any{map[string]any{"$undefined": false}}}
	SplitKeywordOnly(params, record)
	if kwargs := record["kwargs"].(map[string]any); len(kwargs) != 0 {
		t.Fatalf("kwargs = %#v", kwargs)
	}
}

func TestInstallDatedUsesTheLockfileWrittenDuringTheBuild(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Cargo.toml"), []byte("[package]\nname = \"x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	built := filepath.Join(dir, "built.so")
	if err := os.WriteFile(built, []byte("lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Cargo.lock"), []byte("version = 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	started := time.Now().Add(-time.Hour)
	locked := time.Now().Add(-30 * time.Minute).Truncate(time.Second)
	if err := os.Chtimes(filepath.Join(dir, "Cargo.lock"), locked, locked); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "x.node")
	if err := InstallDated(built, dest, dir, started); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if diff := info.ModTime().Sub(locked); diff < -time.Second || diff > time.Second {
		t.Fatalf("installed file dated %v, want %v", info.ModTime(), locked)
	}
	if content, err := os.ReadFile(dest); err != nil || string(content) != "lib" {
		t.Fatalf("content = %q, err = %v", content, err)
	}
}

func TestInstallDatedFallsBackToTheBuildStart(t *testing.T) {
	dir := t.TempDir()
	built := filepath.Join(dir, "built.so")
	if err := os.WriteFile(built, []byte("lib"), 0o644); err != nil {
		t.Fatal(err)
	}
	started := time.Now().Add(-time.Hour).Truncate(time.Second)
	dest := filepath.Join(dir, "x.node")
	if err := InstallDated(built, dest, dir, started); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if diff := info.ModTime().Sub(started); diff < -time.Second || diff > time.Second {
		t.Fatalf("installed file dated %v, want %v", info.ModTime(), started)
	}
}
