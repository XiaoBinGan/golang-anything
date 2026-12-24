package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/anneal"
	"github.com/XiaoBinGan/golang-anything/internal/audit"
	"github.com/XiaoBinGan/golang-anything/internal/state"
)

func TestGateChecksTextAlignsDetailFixAndOwnerOptions(t *testing.T) {
	checks := []audit.GateCheck{
		{Name: "behavior", Passed: true, Detail: "9/9 recorded cases match", Fix: "advice on a passing check is not printed"},
		{
			Name: "known failures", Passed: false,
			Detail:       "1 entry was added since the last passing gate\nsecond line of the detail",
			Fix:          "fix the port and remove the line from known-failures.txt",
			OwnerOptions: "if it is meant to fail, run `golang-anything gate crate --accept-known-failures 1`",
		},
		{Name: "held-out", Passed: true, Skipped: true, Detail: "skipped: known failures are listed"},
	}
	got := gateChecksText(checks, false)
	want := "pass  behavior       9/9 recorded cases match\n" +
		"FAIL  known failures 1 entry was added since the last passing gate\n" +
		"                     second line of the detail\n" +
		"                     fix: fix the port and remove the line from known-failures.txt\n" +
		"                     only the owner decides: if it is meant to fail, run `golang-anything gate crate --accept-known-failures 1`\n" +
		"skip  held-out       skipped: known failures are listed\n" +
		"Gate failed.\n"
	if got != want {
		t.Fatalf("gate checks text:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(got, "advice on a passing check") {
		t.Fatalf("a passing check printed its fix:\n%s", got)
	}
}

func TestGateChecksTextReportsPassedOutcome(t *testing.T) {
	got := gateChecksText([]audit.GateCheck{
		{Name: "behavior", Passed: true, Detail: "3/3 recorded cases match"},
	}, true)
	if !strings.Contains(got, "pass  behavior 3/3 recorded cases match\n") || !strings.HasSuffix(got, "Gate passed.\n") {
		t.Fatalf("gate checks text = %q", got)
	}
	if strings.Contains(got, "Gate failed.") {
		t.Fatalf("a passing outcome printed failure: %q", got)
	}
}

func TestGateCheckOutcomeMatchesUpstreamNames(t *testing.T) {
	for _, test := range []struct {
		check audit.GateCheck
		want  string
	}{
		{audit.GateCheck{Passed: true}, "passed"},
		{audit.GateCheck{Passed: false}, "failed"},
		{audit.GateCheck{Passed: true, Skipped: true}, "not_run"},
	} {
		if got := gateCheckOutcome(test.check); got != test.want {
			t.Errorf("outcome of %+v = %q, want %q", test.check, got, test.want)
		}
	}
}

func TestGateFailurePrintsChecksAndSavesTheirAdvice(t *testing.T) {
	repo := t.TempDir()
	crate := filepath.Join(repo, "testdata", "sample", "port-rs")
	copyFixtureTree(t, filepath.Join("testdata", "sample", "port-rs"), crate)
	copyFixtureTree(t, filepath.Join("testdata", "sample", "src", "text.ts"), filepath.Join(repo, "testdata", "sample", "src", "text.ts"))
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module github.com/XiaoBinGan/golang-anything\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeGateSettings(t, crate, `{"anneal":"require"}`)
	// Name a program and leave the request absent: require mode must fail for the missing
	// proof on every host, installed cargo-anneal or not.
	t.Setenv(anneal.ProgramEnv, filepath.Join(repo, "no-such-anneal"))
	t.Setenv(anneal.UpstreamEnv, "")

	oldOut := os.Stdout
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = outW
	done := make(chan string, 1)
	go func() {
		raw, _ := io.ReadAll(outR)
		done <- string(raw)
	}()
	runErr := runDiff([]string{crate}, true)
	outW.Close()
	os.Stdout = oldOut
	out := <-done
	outR.Close()
	if runErr == nil || !strings.Contains(runErr.Error(), "gate: anneal:") {
		t.Fatalf("required Anneal gate = %v, want anneal failure", runErr)
	}
	for _, want := range []string{
		"comparison: exact",
		"progress: passing 328, known-failing 0, failing 0 of 328 cases",
		"FAIL  anneal",
		"requires Anneal, and the crate has no anneal/request.json",
		"fix: add it with the functions to verify",
		"Gate failed.",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("failed gate output has no %q:\n%s", want, out)
		}
	}

	var saved lastGateResult
	if err := state.Load(crate, state.LastGate, &saved); err != nil {
		t.Fatalf("load last gate: %v", err)
	}
	found := false
	for _, check := range saved.Checks {
		if check.Name != "anneal" {
			continue
		}
		found = true
		if check.Passed || check.Outcome != "failed" || !strings.Contains(check.Detail, "requires Anneal") ||
			!strings.Contains(check.Fix, "add it with the functions to verify") {
			t.Fatalf("saved anneal check = %+v, want its failed detail and fix", check)
		}
	}
	if !found {
		t.Fatalf("saved checks = %+v, want anneal", saved.Checks)
	}
}
