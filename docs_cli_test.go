package main

import (
	"strings"
	"testing"
)

func TestDocsCLIListsTopicsAndAnswersLanguages(t *testing.T) {
	out, _ := runWith(t, "docs")
	for _, want := range []string{
		"Topics (golang-anything docs explain <topic>):", "inputs", "types", "status", "rust",
		"Languages for `types` and `status`:", "typescript", "python", "go", "lua",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("docs without arguments lacks %q:\n%s", want, out)
		}
	}

	out, _ = runWith(t, "docs", "explain")
	if !strings.Contains(out, "Topics (golang-anything docs explain <topic>):") {
		t.Errorf("docs explain = %q", out)
	}

	out, _ = runWith(t, "docs", "explain", "types", "java")
	for _, want := range []string{"# Types: Java", "| `int` | `int32` |", "| `double` | `float64` |"} {
		if !strings.Contains(out, want) {
			t.Errorf("docs explain types java lacks %q:\n%s", want, out)
		}
	}

	out, _ = runWith(t, "docs", "explain", "status", "python")
	if !strings.Contains(out, "| Python | yes | python3 |") || !strings.Contains(out, "## Commands that apply to Python") {
		t.Errorf("docs explain status python = %q", out)
	}

	out, _ = runWith(t, "docs", "explain", "inputs")
	if !strings.Contains(out, "record/fuzz") {
		t.Errorf("docs explain inputs changed: %q", out)
	}
}

func TestDocsCLIHelpAndTopicArgumentErrors(t *testing.T) {
	out, _ := runWith(t, "docs", "--help")
	if !strings.Contains(out, "docs brief <crate>") || !strings.Contains(out, "docs explain rust") {
		t.Errorf("docs --help = %q", out)
	}
	out, _ = runWith(t, "docs", "explain", "--help")
	if !strings.Contains(out, "usage:") || !strings.Contains(out, "Topics:") {
		t.Errorf("docs explain --help = %q", out)
	}

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"explain", "types"}, "name a language"},
		{[]string{"explain", "types", "cobol"}, "unknown language"},
		{[]string{"explain", "inputs", "extra"}, "only `types`, `status` and `rust` take another argument"},
		{[]string{"explain", "--domain", "web", "types", "python"}, "--domain applies only to `docs explain rust`"},
		{[]string{"explain", "types", "python", "extra"}, "at most one language"},
	} {
		err := runDocs(tc.args)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("docs %v err = %v, want %q", tc.args, err, tc.want)
		}
	}
}
