package fuzz

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

func TestParseGenerator(t *testing.T) {
	calls, err := parseGenerator([]byte(`{"fn":"f","args":[1]}` + "\n" + `{"fn":"g","args":["x"]}` + "\n"))
	if err != nil || len(calls) != 2 || calls[0].Fn != "f" || calls[1].Args[0] != "x" {
		t.Fatalf("calls=%+v err=%v", calls, err)
	}
	if _, err := parseGenerator([]byte("not json\n")); err == nil {
		t.Fatal("bad JSON accepted")
	}
}

func TestGeneratorGetsThisRunsSeedAndCount(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh is not available")
	}
	t.Setenv("GOLANG_ANYTHING_SEED", "999")
	t.Setenv("GOLANG_ANYTHING_CASES", "999")
	t.Setenv("RUST_ANYTHING_SEED", "999")
	t.Setenv("RUST_ANYTHING_CASES", "999")
	script := `printf '{"fn":"f","args":[%s,%s,%s,%s]}\n' "$GOLANG_ANYTHING_SEED" "$GOLANG_ANYTHING_CASES" "$RUST_ANYTHING_SEED" "$RUST_ANYTHING_CASES"`
	calls, err := runGenerator([]string{"sh", "-c", script}, 42, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0].Fn != "f" {
		t.Fatalf("calls=%+v", calls)
	}
	want := []any{float64(42), float64(7), float64(42), float64(7)}
	got, _ := json.Marshal(calls[0].Args)
	raw, _ := json.Marshal(want)
	if string(got) != string(raw) {
		t.Fatalf("generator args = %s, want %s", got, raw)
	}
}

func TestGeneratorErrorCarriesStderrAndSeed(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh is not available")
	}
	_, err := runGenerator([]string{"sh", "-c", "echo broken >&2; exit 3"}, 42, 7)
	if err == nil {
		t.Fatal("a failing generator was accepted")
	}
	for _, want := range []string{"broken", "seed 42"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestGeneratorMustNotBeEmpty(t *testing.T) {
	if _, err := runGenerator(nil, 1, 1); err == nil || !strings.Contains(err.Error(), "--generator is empty") {
		t.Fatalf("err=%v", err)
	}
}

func TestDropRecordedKeepsOnlyFreshCallsOnce(t *testing.T) {
	recorded := []cases.Case{{Fn: "f", Args: []any{float64(1)}}}
	generated := []cases.Case{
		{Fn: "f", Args: []any{float64(1)}}, // already recorded
		{Fn: "f", Args: []any{float64(2)}},
		{Fn: "f", Args: []any{float64(2)}}, // repeat within this generator run
		{Fn: "g"},
	}
	got := dropRecorded(generated, recorded)
	if len(got) != 2 || got[0].Fn != "f" || got[0].Args[0] != float64(2) || got[1].Fn != "g" {
		t.Fatalf("dropRecorded = %+v", got)
	}
}
