package fuzz

import (
	"reflect"
	"strings"
	"testing"
)

func TestSplitCommandLineKeepsQuotedWordsTogether(t *testing.T) {
	got, err := SplitCommandLine(`node '/tmp/a b/gen.mjs' --name "two words" plain\ arg`)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"node", "/tmp/a b/gen.mjs", "--name", "two words", "plain arg"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SplitCommandLine = %#v, want %#v", got, want)
	}
}

func TestSplitCommandLineRejectsShellOperators(t *testing.T) {
	for _, line := range []string{
		"node gen.mjs | tee out",
		`node "$(echo gen.mjs)"`,
		"node `echo gen.mjs`",
	} {
		if _, err := SplitCommandLine(line); err == nil {
			t.Errorf("SplitCommandLine(%q) accepted a shell construct", line)
		} else if line == "node gen.mjs | tee out" && !strings.Contains(err.Error(), "shell operator") {
			t.Errorf("operator error = %v", err)
		}
	}
}

func TestSplitCommandLineTreatsCommentsOutsideAWord(t *testing.T) {
	got, err := SplitCommandLine("node gen.mjs # not arguments")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"node", "gen.mjs"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("SplitCommandLine = %#v, want %#v", got, want)
	}
}
