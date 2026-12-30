package fuzz

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/diff"
)

func TestGeneratorCoversTheTypesAndTheSeedRepeats(t *testing.T) {
	// The same seed must draw the same values: a finding is only useful if it can be replayed.
	for _, kind := range []string{"string", "number", "boolean", "string[]", "number[]", "object", "any"} {
		a, err := json.Marshal(draw(kind, 42, 20))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(draw(kind, 42, 20))
		if string(a) != string(b) {
			t.Errorf("%s: the same seed drew different values:\n%s\n%s", kind, a, b)
		}
		c, _ := json.Marshal(draw(kind, 43, 20))
		if string(a) == string(c) && kind != "boolean" {
			t.Errorf("%s: another seed drew the same values (%s)", kind, a)
		}
	}
}

// draw runs the generator the way Run does, with a fresh source per seed.
func draw(kind string, seed int64, n int) []any {
	gen := newSource(seed)
	out := make([]any, n)
	for i := range out {
		out[i] = valueOf(gen, kind)
	}
	return out
}

func TestRunRefusesWithoutACrate(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"),
		[]byte(`{"unit":"src/a.ts","exports":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(Options{CrateDir: dir}); err == nil {
		t.Error("a crate with no export has nothing to fuzz")
	}
}

// The fuzz alphabet has to carry the punctuation that changes what a function does. It drifted from the
// recorder's table once: 200 fresh draws could not find a shellQuote that had dropped its quote
// escaping, while the recorded cases could.
func TestTheAlphabetHasLoadBearingPunctuation(t *testing.T) {
	gen := newSource(1)
	seen := map[rune]bool{}
	for i := 0; i < 20000; i++ {
		for _, r := range randomString(gen) {
			seen[r] = true
		}
	}
	for _, want := range []rune{'\'', '"', '\\', '|', ';', '$', '`', '/', '~', '=', '@'} {
		if !seen[want] {
			t.Errorf("the alphabet never produces %q", want)
		}
	}
}

func TestRustFuzzArgCoercesNumbers(t *testing.T) {
	if got := rustFuzzArg(3.47, "long"); got != int64(3) {
		t.Errorf("rustFuzzArg(3.47, long) = %#v, want int64(3)", got)
	}
	if got := rustFuzzArg(3.47, "float"); got != 3.47 {
		t.Errorf("rustFuzzArg(3.47, float) = %#v, want 3.47", got)
	}
}

func TestValueOfNarrowDialectsDrawInRange(t *testing.T) {
	ranges := map[string][2]int64{
		"byte":   {0, 255},
		"ushort": {0, 65535},
		"short":  {-32768, 32767},
		"sbyte":  {-128, 127},
	}
	for seed := int64(1); seed <= 20; seed++ {
		gen := newSource(seed)
		for dialect, lo := range map[string][2]int64{
			"byte": {0, 255}, "ushort": {0, 65535}, "short": {-32768, 32767}, "sbyte": {-128, 127},
		} {
			_ = lo
			for i := 0; i < 50; i++ {
				v, ok := valueOf(gen, dialect).(int64)
				if !ok || v < ranges[dialect][0] || v > ranges[dialect][1] {
					t.Fatalf("valueOf(%q) = %v, want in [%d,%d]", dialect, v, ranges[dialect][0], ranges[dialect][1])
				}
			}
		}
	}
}

func TestRunRoundsUsesTheBudgetAndStopsOnAnEmptyRound(t *testing.T) {
	now := time.Unix(0, 0)
	rounds, err := runRounds(10*time.Second, func() time.Time { return now }, func(int) (bool, error) {
		now = now.Add(3 * time.Second)
		return false, nil
	})
	if err != nil || rounds != 4 {
		t.Fatalf("budget 10s, 3s per round: rounds=%d err=%v, want 4", rounds, err)
	}

	now = time.Unix(0, 0)
	rounds, err = runRounds(10*time.Second, func() time.Time { return now }, func(n int) (bool, error) {
		now = now.Add(time.Second)
		return n == 1, nil // the second round has nothing fresh
	})
	if err != nil || rounds != 2 {
		t.Fatalf("empty second round: rounds=%d err=%v, want 2", rounds, err)
	}

	calls := 0
	rounds, err = runRounds(0, func() time.Time { return time.Unix(0, 0) }, func(int) (bool, error) {
		calls++
		return false, nil
	})
	if err != nil || rounds != 1 || calls != 1 {
		t.Fatalf("no budget: rounds=%d calls=%d err=%v, want one round", rounds, calls, err)
	}

	boom := errors.New("boom")
	rounds, err = runRounds(10*time.Second, func() time.Time { return now }, func(n int) (bool, error) {
		if n == 2 {
			return false, boom
		}
		return false, nil
	})
	if !errors.Is(err, boom) || rounds != 3 {
		t.Fatalf("failing third round: rounds=%d err=%v, want 3 and boom", rounds, err)
	}
}

func TestOriginalHarnessRunsAFreshProcessForEachObservation(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh is not available")
	}
	dir := t.TempDir()
	counter := filepath.Join(dir, "count")
	script := `n=0
if [ -f "$1" ]; then n=$(cat "$1"); fi
echo $((n + 1)) > "$1"
printf '{"fn":"f","args":[0],"ok":%d}\n' "$n"`
	runner := originalHarness{command: func() *exec.Cmd {
		return exec.Command("sh", "-c", script, "sh", counter)
	}}
	first, err := runner.answer(filepath.Join(dir, "unused.jsonl"), nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := runner.answer(filepath.Join(dir, "unused.jsonl"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(first), `"ok":0`) || !strings.Contains(string(second), `"ok":1`) {
		t.Fatalf("observations = %q then %q, want ok 0 then ok 1 from separate processes", first, second)
	}
}

func TestStableAnswersNeedsBothObservationsToAgree(t *testing.T) {
	calls := []cases.Case{
		{Fn: "f", Args: []any{float64(1)}},
		{Fn: "g", Args: []any{float64(1)}},
		{Fn: "h", Args: []any{float64(1)}},
		{Fn: "lost", Args: []any{float64(1)}},
	}
	first := []cases.Case{
		{Fn: "f", Args: []any{float64(1)}, Ok: float64(2)},
		{Fn: "g", Args: []any{float64(1)}, Ok: float64(7)},
		{Fn: "h", Args: []any{float64(1)}, Ok: float64(1)},
	}
	second := []cases.Case{
		{Fn: "g", Args: []any{float64(1)}, Ok: float64(9)},
		{Fn: "f", Args: []any{float64(1)}, Ok: float64(2)},
	}
	want, nondeterministic, dropped := stableAnswers(calls, first, second, 1e-9)
	if len(want) != 1 || want[0].Fn != "f" || want[0].Ok != float64(2) {
		t.Fatalf("stableAnswers = %+v, want only f=2", want)
	}
	if nondeterministic != 2 || dropped != 1 {
		t.Fatalf("nondeterministic=%d dropped=%d, want 2 and 1", nondeterministic, dropped)
	}
}

func TestStableAnswersConsumesOneSecondObservationPerRepeatedCall(t *testing.T) {
	calls := []cases.Case{
		{Fn: "f", Args: []any{float64(1)}},
		{Fn: "f", Args: []any{float64(1)}},
	}
	first := []cases.Case{
		{Fn: "f", Args: []any{float64(1)}, Ok: float64(2)},
		{Fn: "f", Args: []any{float64(1)}, Ok: float64(2)},
	}
	second := []cases.Case{{Fn: "f", Args: []any{float64(1)}, Ok: float64(2)}}
	want, nondeterministic, dropped := stableAnswers(calls, first, second, 1e-9)
	if len(want) != 1 || nondeterministic != 1 || dropped != 0 {
		t.Fatalf("want=%d nondeterministic=%d dropped=%d, want 1, 1, 0", len(want), nondeterministic, dropped)
	}
}

func TestStableAnswersUsesComparisonRulesButExactSkips(t *testing.T) {
	calls := []cases.Case{
		{Fn: "errText", Args: []any{"x"}},
		{Fn: "errKind", Args: []any{"x"}},
		{Fn: "skip", Args: []any{"x"}},
	}
	first := []cases.Case{
		{Fn: "errText", Args: []any{"x"}, Err: "TypeError: first"},
		{Fn: "errKind", Args: []any{"x"}, Err: "TypeError: first"},
		{Fn: "skip", Args: []any{"x"}, Skip: "first reason"},
	}
	second := []cases.Case{
		{Fn: "errText", Args: []any{"x"}, Err: "TypeError: second"},
		{Fn: "errKind", Args: []any{"x"}, Err: "RangeError: first"},
		{Fn: "skip", Args: []any{"x"}, Skip: "second reason"},
	}
	want, nondeterministic, dropped := stableAnswers(calls, first, second, 1e-9)
	if len(want) != 1 || want[0].Fn != "errText" || nondeterministic != 2 || dropped != 0 {
		t.Fatalf("want=%+v nondeterministic=%d dropped=%d, want stable errText and 2 unstable", want, nondeterministic, dropped)
	}
}

func TestFreshCallsCarriesSeenAcrossRounds(t *testing.T) {
	seen := map[string]bool{diff.CallKey("count", []any{"recorded"}): true}
	first := []cases.Case{
		{Fn: "count", Args: []any{"recorded"}},
		{Fn: "count", Args: []any{"new"}},
		{Fn: "count", Args: []any{"new"}}, // repeats within one round are not fresh either
	}
	got := freshCalls(first, seen)
	if len(got) != 1 || got[0].Args[0] != "new" {
		t.Fatalf("freshCalls = %+v, want only the new call", got)
	}
	again := []cases.Case{{Fn: "count", Args: []any{"new"}}}
	if got := freshCalls(again, seen); len(got) != 0 {
		t.Fatalf("the next round saw %+v as fresh, want exhausted", got)
	}
}

// A generator that answers each round by seed: seed 7 draws one fresh call, seed 8 repeats it.
// With a time budget the run must open round 2, ask the generator for seed 8, find nothing
// fresh, and stop cleanly instead of failing or reusing seed 7.
func TestRunWithTimeBudgetAdvancesTheSeedAndStopsOnExhaustion(t *testing.T) {
	for _, tool := range []string{"node", "sh", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is needed for the sample fixture: %v", tool, err)
		}
	}
	root := copySampleFixture(t)
	seeds := filepath.Join(root, "seeds.txt")
	script := filepath.Join(root, "generator.sh")
	body := "printf '%s\\n' \"$GOLANG_ANYTHING_SEED\" >> \"$1\"\n" +
		"printf '%s\\n' '{\"fn\":\"count\",\"args\":[\"__fuzz_round_seed__\"]}'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := Run(Options{
		CrateDir:   filepath.Join(root, "testdata", "sample", "port-rs"),
		Count:      1,
		Seed:       7,
		TimeBudget: time.Hour,
		Generator:  []string{"sh", script, seeds},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Seed != 7 || res.Rounds != 2 || res.Calls != 1 || res.Matched != 1 || len(res.Mismatch) != 0 {
		t.Fatalf("result = %+v, want seed 7, 2 rounds, 1/1 matching call", res)
	}
	raw, err := os.ReadFile(seeds)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(string(raw)); len(got) != 2 || got[0] != "7" || got[1] != "8" {
		t.Fatalf("generator saw seeds %v, want [7 8]", got)
	}
}

func TestRunDoesNotCompareOrKeepNondeterministicOriginalAnswers(t *testing.T) {
	for _, tool := range []string{"node", "sh", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is needed for the sample fixture: %v", tool, err)
		}
	}
	root := copySampleFixture(t)
	crate := filepath.Join(root, "testdata", "sample", "port-rs")
	unit := filepath.Join(root, "testdata", "sample", "src", "text.ts")
	counter := filepath.Join(root, "count-calls.txt")
	source, err := os.ReadFile(unit)
	if err != nil {
		t.Fatal(err)
	}
	oldCount := "export function count(text: string): number {\n" +
		"  let n = 0\n" +
		"  for (let i = 0; i < text.length; i++) {\n" +
		"    if (text[i] === ' ') n++\n" +
		"  }\n" +
		"  return n\n" +
		"}"
	if !strings.Contains(string(source), oldCount) {
		t.Fatalf("sample unit no longer contains the count function")
	}
	quotedCounter, err := json.Marshal(counter)
	if err != nil {
		t.Fatal(err)
	}
	newCount := "import { existsSync, readFileSync, writeFileSync } from 'node:fs'\n\n" +
		"export function count(text: string): number {\n" +
		"  const path = " + string(quotedCounter) + "\n" +
		"  const n = existsSync(path) ? Number(readFileSync(path, 'utf8')) : 0\n" +
		"  writeFileSync(path, String(n + 1))\n" +
		"  return n\n" +
		"}"
	if err := os.WriteFile(unit, []byte(strings.Replace(string(source), oldCount, newCount, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	generator := []string{"sh", "-c", `printf '%s\n' '{"fn":"count","args":["__nondeterministic_argument__"]}'`}
	res, err := Run(Options{CrateDir: crate, Count: 1, Seed: 7, Keep: true, Generator: generator})
	if err != nil {
		t.Fatal(err)
	}
	if res.Calls != 0 || res.Matched != 0 || res.Nondeterministic != 1 || res.Dropped != 0 ||
		res.Kept != 0 || len(res.Mismatch) != 0 {
		t.Fatalf("result = %+v, want one nondeterministic call, no comparison and nothing kept", res)
	}
	after, err := os.ReadFile(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("the recording changed after a nondeterministic run")
	}
	rawCounter, err := os.ReadFile(counter)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(rawCounter)); got != "2" {
		t.Fatalf("the original answered %s calls, want two observations", got)
	}
}

func copySampleFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, rel := range []string{"src", "port-rs"} {
		src := filepath.Join("..", "..", "testdata", "sample", rel)
		if err := copyTree(src, filepath.Join(root, "testdata", "sample", rel)); err != nil {
			t.Fatal(err)
		}
	}
	// The driver imports the sample port by the repository's module path; a temp copy needs the
	// same module root and testdata/sample layout above it so `go run ./cmd/godriver` resolves it.
	if err := os.WriteFile(filepath.Join(root, "go.mod"),
		[]byte("module github.com/XiaoBinGan/golang-anything\n\ngo 1.24.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, raw, info.Mode().Perm())
	})
}

// The recording already holding every generated call is an exhausted run, not a failure: the
// first run keeps the fresh case with its source, and the same generator then reports zero cases.
func TestRunReportsNoFreshCasesAfterKeepingEveryGeneratedCall(t *testing.T) {
	for _, tool := range []string{"node", "sh", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is needed for the sample fixture: %v", tool, err)
		}
	}
	root := copySampleFixture(t)
	crate := filepath.Join(root, "testdata", "sample", "port-rs")
	generator := []string{"sh", "-c", `printf '%s\n' '{"fn":"count","args":["__fuzz_parity_fresh__"]}'`}
	first, err := Run(Options{
		CrateDir: crate, Count: 1, CountSet: true, Seed: 7, Keep: true, KeepAll: true,
		Generator: generator, GeneratorCommand: "sh -c count",
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.Cases != 1 || first.Matched != 1 || first.Kept != 1 || first.Failed != 0 {
		t.Fatalf("first run = %+v, want one fresh matching kept case", first)
	}
	raw, err := os.ReadFile(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	var last map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &last); err != nil {
		t.Fatal(err)
	}
	from, ok := last["from"].(map[string]any)
	if !ok || from["source"] != "fuzz" || from["seed"] != float64(7) || from["round"] != float64(1) {
		t.Fatalf("kept case from = %v, want fuzz seed 7 round 1", last["from"])
	}

	second, err := Run(Options{
		CrateDir: crate, Count: 1, CountSet: true, Seed: 7,
		Generator: generator, GeneratorCommand: "sh -c count",
	})
	if err != nil {
		t.Fatal(err)
	}
	if second.Calls != 0 || second.Cases != 0 || second.Passed != 0 || second.Failed != 0 || len(second.Mismatch) != 0 {
		t.Fatalf("exhausted run = %+v, want no fresh calls and no failure", second)
	}
}

func TestRunRejectsExplicitZeroCases(t *testing.T) {
	root := copySampleFixture(t)
	_, err := Run(Options{CrateDir: filepath.Join(root, "testdata", "sample", "port-rs"), Count: 0, CountSet: true, Seed: 1})
	if err == nil || !strings.Contains(err.Error(), "--cases` must be at least 1") {
		t.Fatalf("Run with --cases 0 = %v, want at least one", err)
	}
}

func TestRunRefusesAnUnsupportedUnitInsteadOfTryingNode(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "unit.go"), []byte("package unit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"),
		[]byte(`{"unit":"src/unit.go","exports":[{"name":"add","params":["int","int"]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Run(Options{CrateDir: dir, Count: 1, CountSet: true, Seed: 1})
	if err == nil || !strings.Contains(err.Error(), "no runner for .go") {
		t.Fatalf("unsupported unit error = %v, want a named runner refusal", err)
	}
}

func TestFreshCallsKeepsKeywordOnlyVariantsWithTheSamePositionalArgs(t *testing.T) {
	seen := map[string]bool{}
	a := cases.Case{Fn: "pick", Args: []any{true}, Kwargs: map[string]any{"a": 1.0, "b": 2.0}}
	b := cases.Case{Fn: "pick", Args: []any{true}, Kwargs: map[string]any{"a": 3.0, "b": 4.0}}
	got := freshCalls([]cases.Case{a, b}, seen)
	if len(got) != 2 {
		t.Fatalf("freshCalls merged kwargs cases: %+v", got)
	}
	if again := freshCalls([]cases.Case{a}, seen); len(again) != 0 {
		t.Fatalf("the same kwargs case was fresh again: %+v", again)
	}
}
