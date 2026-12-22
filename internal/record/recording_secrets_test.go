package record

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

const (
	recordingSecretEnv   = "GA_RECORD_TEST_API_TOKEN"
	recordingSecretValue = "EXAMPLE-1111-fake"
)

func writeRecordingSecretUnit(t *testing.T, source, name string) (string, analyze.Unit) {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(repo, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "src", "unit.ts"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(repo, "rust", "unit-go")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	return crate, analyze.Unit{
		ID:    "src/unit.ts",
		Files: []string{"src/unit.ts"},
		Exports: []analyze.Export{{
			Name:    name,
			Returns: "string",
			Line:    1,
		}},
	}
}

func requireNodeForRecordingSecretTest(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on PATH")
	}
}

func TestRunPublishesACleanRecordingWithSecretInEnvironment(t *testing.T) {
	requireNodeForRecordingSecretTest(t)
	crate, unit := writeRecordingSecretUnit(t,
		"export const clean = (): string => 'safe-output'\n", "clean")
	// The scan sees this variable on every recording; only a value the
	// function actually returns belongs in the recording.
	t.Setenv(recordingSecretEnv, recordingSecretValue)

	sum, err := Run(Options{CrateDir: crate, Unit: unit})
	if err != nil {
		t.Fatalf("clean recording refused: %v", err)
	}
	if sum.Cases == 0 || sum.Functions != 1 {
		t.Fatalf("summary = %+v, want recorded cases for one function", sum)
	}
	raw, err := os.ReadFile(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "safe-output") {
		t.Fatalf("clean recording lacks its answer: %s", raw)
	}
	if _, err := os.Stat(filepath.Join(crate, "recorded-from.json")); err != nil {
		t.Fatalf("clean recording has no metadata: %v", err)
	}
}

func TestRunRestoresACleanPreviousRecordingWhenTheNewOneHoldsASecret(t *testing.T) {
	requireNodeForRecordingSecretTest(t)
	crate, unit := writeRecordingSecretUnit(t,
		"export const leak = (): string => process.env.GA_RECORD_TEST_API_TOKEN ?? 'missing'\n", "leak")
	previous := `{"fn":"old","args":[],"ok":"safe"}` + "\n"
	previousMeta := `{"unit":"previous"}` + "\n"
	casesPath := filepath.Join(crate, "cases.jsonl")
	metaPath := filepath.Join(crate, "recorded-from.json")
	if err := os.WriteFile(casesPath, []byte(previous), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(metaPath, []byte(previousMeta), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(recordingSecretEnv, recordingSecretValue)

	_, err := Run(Options{CrateDir: crate, Unit: unit})
	if err == nil {
		t.Fatal("expected a recording holding an environment secret to be refused")
	}
	for _, want := range []string{
		recordingSecretEnv + " (in leak)",
		"cases.jsonl is meant to be committed",
		"previous recording put back",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to contain %q", err, want)
		}
	}
	if strings.Contains(err.Error(), recordingSecretValue) {
		t.Fatalf("error leaked the environment value: %q", err)
	}
	got, readErr := os.ReadFile(casesPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(got) != previous {
		t.Fatalf("recording = %q, want previous %q", got, previous)
	}
	gotMeta, readErr := os.ReadFile(metaPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(gotMeta) != previousMeta {
		t.Fatalf("refused run rewrote recording metadata: %q", gotMeta)
	}
}

func TestRunRemovesALeakingRecordingWithoutACleanPrevious(t *testing.T) {
	requireNodeForRecordingSecretTest(t)
	crate, unit := writeRecordingSecretUnit(t,
		"export const leak = (): string => process.env.GA_RECORD_TEST_API_TOKEN ?? 'missing'\n", "leak")
	t.Setenv(recordingSecretEnv, recordingSecretValue)

	_, err := Run(Options{CrateDir: crate, Unit: unit})
	if err == nil {
		t.Fatal("expected a recording holding an environment secret to be refused")
	}
	if !strings.Contains(err.Error(), "it was removed") {
		t.Fatalf("error = %q, want it to say the recording was removed", err)
	}
	if strings.Contains(err.Error(), recordingSecretValue) {
		t.Fatalf("error leaked the environment value: %q", err)
	}
	casesPath := filepath.Join(crate, "cases.jsonl")
	if _, statErr := os.Stat(casesPath); !os.IsNotExist(statErr) {
		t.Fatalf("leaking recording still exists: %v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(crate, "recorded-from.json")); !os.IsNotExist(statErr) {
		t.Fatalf("refused run wrote recording metadata: %v", statErr)
	}
}
