package main

import (
	"strings"
	"testing"
)

func TestFuzzTimeNamesTheRangeAndTheValue(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"--time", "-1", dir},
		{"--time=-1", dir},
		{"--time", "NaN", dir},
	} {
		err := runFuzz(args)
		if err == nil {
			t.Fatalf("runFuzz(%v) accepted an invalid time", args)
		}
		value := args[1]
		if args[0] != "--time" {
			value = "-1"
		}
		for _, want := range []string{"`--time` must be 0 or more seconds (0 runs one round), not " + value, "seconds of 0 or more"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("runFuzz(%v) error = %v, want %q", args, err, want)
			}
		}
	}
}

func TestFuzzCasesZeroIsRefusedBeforeReadingTheCrate(t *testing.T) {
	for _, args := range [][]string{
		{"--cases", "0", t.TempDir()},
		{"--count", "0", t.TempDir()},
	} {
		err := runFuzz(args)
		if err == nil || !strings.Contains(err.Error(), "--cases` must be at least 1") {
			t.Errorf("runFuzz(%v) = %v, want at least one case", args, err)
		}
	}
}

func TestFuzzGeneratorPipelineIsRefusedButQuotesAreNot(t *testing.T) {
	err := runFuzz([]string{"--generator", "node gen.mjs | tee out", t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "shell operator") {
		t.Fatalf("generator with a pipeline = %v, want a shell-operator error", err)
	}
	// A quoted command is one generator argument, not a shell operator. The missing crate error
	// proves the split succeeded and execution went on to read it.
	err = runFuzz([]string{"--generator", "node '/tmp/gen.mjs' --mode 'a b'", t.TempDir()})
	if err == nil || strings.Contains(err.Error(), "shell operator") || strings.Contains(err.Error(), "cannot split") {
		t.Fatalf("quoted generator = %v, want the crate read error", err)
	}
}
