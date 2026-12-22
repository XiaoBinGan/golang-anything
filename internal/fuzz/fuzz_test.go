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
