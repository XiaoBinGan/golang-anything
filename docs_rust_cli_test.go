package main

import (
	"strings"
	"testing"
)

func TestDocsExplainRustOffersTheSameOfflineGuideAsMCP(t *testing.T) {
	out, errOut := runWith(t, "docs", "explain", "rust", "E0382", "--domain", "web")
	if errOut != "" {
		t.Fatalf("stderr: %s", errOut)
	}
	for _, want := range []string{
		"Rust migration check (ownership)",
		"m01-ownership",
		"domain-web",
		"intermediate reads",
		"diff and gate",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("docs explain rust omitted %q:\n%s", want, out)
		}
	}

	index, _ := runWith(t, "docs", "rust")
	if !strings.Contains(index, "Domains: cli, web") || !strings.Contains(index, "E0382") {
		t.Errorf("docs rust index = %q", index)
	}
	legacy, _ := runWith(t, "docs", "explain", "inputs")
	if !strings.Contains(legacy, "record/fuzz") {
		t.Errorf("existing docs topic changed: %q", legacy)
	}
}

func TestDocsExplainRustRejectsUnknownAndRustOnlyArguments(t *testing.T) {
	for _, args := range [][]string{
		{"explain", "rust", "--domain", "cli"},
		{"explain", "rust", "E0382", "--domain", "other"},
		{"explain", "rust", "E0000"},
		{"explain", "rust", "E0382", "extra"},
		{"explain", "rust", "E0382", "--domain"},
		{"explain", "rust", "--unknown"},
		{"rust", "--domain", ""},
	} {
		if err := runDocs(args); err == nil {
			t.Errorf("docs %v was accepted", args)
		}
	}
}
