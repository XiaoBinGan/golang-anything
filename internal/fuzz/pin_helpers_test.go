package fuzz

import (
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/pin"
)

func pinnedFuzzEnv(nowMS, seed string) []string {
	env := make([]string, 0, len(os.Environ())+4)
	for _, item := range os.Environ() {
		name, _, _ := strings.Cut(item, "=")
		if name == pin.NowMS || name == pin.Seed || name == pin.Case || name == "TZ" {
			continue
		}
		env = append(env, item)
	}
	return append(env, pin.NowMS+"="+nowMS, pin.Seed+"="+seed, "TZ=UTC")
}

func writeFuzzCalls(t *testing.T, calls []string) (dir, callsPath, outPath string) {
	t.Helper()
	dir = t.TempDir()
	callsPath = filepath.Join(dir, "calls.jsonl")
	outPath = filepath.Join(dir, "out.jsonl")
	if err := os.WriteFile(callsPath, []byte(strings.Join(calls, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, callsPath, outPath
}

func readFuzzAnswers(t *testing.T, path string) map[string][]float64 {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]float64{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		var answer struct {
			Fn    string  `json:"fn"`
			OK    float64 `json:"ok"`
			Error string  `json:"error"`
		}
		if err := json.Unmarshal([]byte(line), &answer); err != nil {
			t.Fatalf("answer %q: %v", line, err)
		}
		if answer.Error != "" {
			t.Errorf("%s failed: %s", answer.Fn, answer.Error)
			continue
		}
		out[answer.Fn] = append(out[answer.Fn], answer.OK)
	}
	return out
}

func TestFuzzOriginalJsInjectsPinAndRestartsPerCase(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on PATH")
	}
	dir, callsPath, outPath := writeFuzzCalls(t, []string{
		`{"fn":"draw","args":[0]}`,
		`{"fn":"draw","args":[1]}`,
		`{"fn":"clock","args":[0]}`,
		`{"fn":"draw","args":[2]}`,
	})
	unit := filepath.Join(dir, "unit.mjs")
	if err := os.WriteFile(unit, []byte(
		"export const clock = (n) => Date.now()\n"+
			"export const draw = (n) => Math.random()\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "fuzz-original.mjs")
	if err := os.WriteFile(script, []byte(originalJSScript()), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("node", script, unit, callsPath, outPath)
	cmd.Env = pinnedFuzzEnv("1700000000000", "7")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fuzz JS original failed: %v\n%s", err, out)
	}
	got := readFuzzAnswers(t, outPath)
	if len(got["draw"]) != 3 || len(got["clock"]) != 1 {
		t.Fatalf("answers = %#v", got)
	}
	want := (&pin.Generator{Seed: 7}).Random()
	for i, v := range got["draw"] {
		if math.Abs(v-want) > 1e-12 {
			t.Errorf("draw case %d = %v, want %v: the stream did not restart", i, v, want)
		}
	}
	if got["clock"][0] != 1_700_000_000_000 {
		t.Errorf("clock = %v, want 1700000000000", got["clock"][0])
	}
}

func TestFuzzOriginalPythonInjectsPinAndRestartsPerCase(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	dir, callsPath, outPath := writeFuzzCalls(t, []string{
		`{"fn":"draw","args":[0]}`,
		`{"fn":"draw","args":[1]}`,
		`{"fn":"clock","args":[0]}`,
		`{"fn":"draw","args":[2]}`,
	})
	unit := filepath.Join(dir, "unit.py")
	if err := os.WriteFile(unit, []byte(
		"import random, time\n\n"+
			"def clock(n):\n    return time.time()\n\n"+
			"def draw(n):\n    return random.random()\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "fuzz-original.py")
	if err := os.WriteFile(script, []byte(originalPythonScript()), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("python3", script, unit, callsPath, outPath)
	cmd.Env = pinnedFuzzEnv("1700000000000", "7")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fuzz Python original failed: %v\n%s", err, out)
	}
	got := readFuzzAnswers(t, outPath)
	if len(got["draw"]) != 3 || len(got["clock"]) != 1 {
		t.Fatalf("answers = %#v", got)
	}
	want := (&pin.Generator{Seed: 7}).Random()
	for i, v := range got["draw"] {
		if math.Abs(v-want) > 1e-12 {
			t.Errorf("draw case %d = %v, want %v: the stream did not restart", i, v, want)
		}
	}
	if math.Abs(got["clock"][0]-1_700_000_000) > 1e-9 {
		t.Errorf("clock = %v, want 1700000000 seconds", got["clock"][0])
	}
}
