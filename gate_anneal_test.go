package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/anneal"
)

const unsafeFixtureGo = `package port

import "unsafe"

// SAFETY: this fixture only names the type.
var _ unsafe.Pointer
`

func writeUnsafeFixture(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "unsafe_fixture.go"), []byte(unsafeFixtureGo), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeAnnealRequest(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "anneal"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(anneal.Request)), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func fakeAnnealProgram(t *testing.T, dir, receipt string, exit int) string {
	t.Helper()
	path := filepath.Join(dir, "fake-cargo-anneal")
	body := "#!/bin/sh\n[ \"$1\" = anneal ] && [ \"$2\" = verify ] || exit 9\n" +
		"while [ $# -gt 0 ]; do if [ \"$1\" = --receipt-out ]; then out=\"$2\"; fi; shift; done\n" +
		"cat > \"$out\" <<'EOF'\n" + receipt + "\nEOF\n" +
		"echo 'from anneal' >&2\nexit " + string(rune('0'+exit)) + "\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCheckGateAnnealHonorsOffReportAndRequire(t *testing.T) {
	t.Setenv(anneal.ProgramEnv, "")
	t.Setenv(anneal.UpstreamEnv, "")
	t.Setenv("PATH", t.TempDir())

	t.Run("without settings or unsafe uses", func(t *testing.T) {
		note, review := checkGateAnneal(t.TempDir())
		if note != "" || review != nil {
			t.Fatalf("no settings: note=%q review=%+v, want neither", note, review)
		}
	})

	for _, tc := range []struct {
		name       string
		body       string
		unsafe     bool
		wantNote   string
		wantDetail string
	}{
		{"off", `{"anneal":"off"}`, true, "", ""},
		{"unrelated setting", `{"block_stdlib_copies":true}`, false, "", ""},
		{"report without unsafe", `{"anneal":"report"}`, false, "", ""},
		{"report with unsafe", `{"anneal":"report"}`, true, "it is not installed", ""},
		{"require without unsafe", `{"anneal":"require"}`, false, "", "requires Anneal, and it is not installed"},
		{"require with unsafe", `{"anneal":"require"}`, true, "", "requires Anneal, and it is not installed"},
		{"invalid", `{"anneal":"sometimes"}`, false, "", "anneal must be off, report or require"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeGateSettings(t, dir, tc.body)
			if tc.unsafe {
				writeUnsafeFixture(t, dir)
			}
			note, review := checkGateAnneal(dir)
			if tc.wantNote != "" {
				if !strings.Contains(note, tc.wantNote) {
					t.Fatalf("note = %q, want it to contain %q", note, tc.wantNote)
				}
				if review != nil {
					t.Fatalf("report produced a check: %+v", review)
				}
				return
			}
			if note != "" {
				t.Fatalf("note = %q, want none", note)
			}
			if tc.wantDetail == "" {
				if review != nil {
					t.Fatalf("check = %+v, want none", review)
				}
				return
			}
			if review == nil || review.Passed {
				t.Fatalf("check = %+v, want a failed review", review)
			}
			if !strings.Contains(review.Detail, tc.wantDetail) {
				t.Fatalf("detail = %q, want it to contain %q", review.Detail, tc.wantDetail)
			}
			if !strings.Contains(review.failureLine(), gateSettingsFile) {
				t.Fatalf("failure line = %q, want the settings file named", review.failureLine())
			}
		})
	}
}

func TestCheckGateAnnealRunsExplicitProgramAndMapsResult(t *testing.T) {
	dir := t.TempDir()
	writeUnsafeFixture(t, dir)
	writeAnnealRequest(t, dir)
	writeGateSettings(t, dir, `{"anneal":"report"}`)
	program := fakeAnnealProgram(t, dir, `{"status":"selected_unit_verified"}`, 0)
	t.Setenv(anneal.ProgramEnv, program)

	note, review := checkGateAnneal(dir)
	if note != "" {
		t.Fatalf("verified report note = %q, want none", note)
	}
	if review == nil || !review.Passed || review.Skipped {
		t.Fatalf("verified report review = %+v", review)
	}
	if review.Detail != "verified (selected_unit_verified); receipt in "+anneal.Receipt {
		t.Fatalf("verified detail = %q", review.Detail)
	}
	if review.Proof == nil || len(review.Claims) != 1 || review.Claims[0].Level() != anneal.LevelProven ||
		review.Claims[0].Outcome() != anneal.ClaimPassed || review.Reason != "" || review.Outcome != anneal.ClaimPassed {
		t.Fatalf("verified proof/claim = proof %+v claims %+v reason %q", review.Proof, review.Claims, review.Reason)
	}

	writeGateSettings(t, dir, `{"anneal":"require"}`)
	if _, review = checkGateAnneal(dir); review == nil || !review.Passed {
		t.Fatalf("verified require review = %+v", review)
	}

	// A proof that does not verify warns in report mode but fails require mode, keeping the
	// receipt's bounded detail and the rerun advice.
	failed := fakeAnnealProgram(t, dir, `{"status":"proof_failed","phase":"audit","detail":"type mismatch\nat Proof.lean:3"}`, 1)
	t.Setenv(anneal.ProgramEnv, failed)
	writeGateSettings(t, dir, `{"anneal":"report"}`)
	_, review = checkGateAnneal(dir)
	if review == nil || !review.Passed || review.Detail != "warning: failed: proof_failed in phase `audit`: type mismatch\nat Proof.lean:3" {
		t.Fatalf("failed report review = %+v", review)
	}
	if review.Reason != "Anneal did not accept it" || review.Outcome != anneal.ClaimWarning || len(review.Claims) != 1 ||
		review.Claims[0].Level() != anneal.LevelUnknown || review.Claims[0].Outcome() != anneal.ClaimWarning {
		t.Fatalf("failed report claim = %+v, reason %q", review.Claims, review.Reason)
	}
	writeGateSettings(t, dir, `{"anneal":"require"}`)
	_, review = checkGateAnneal(dir)
	if review == nil || review.Passed || !strings.Contains(review.Fix, "cargo anneal verify --request "+anneal.Request) {
		t.Fatalf("failed require review = %+v", review)
	}
	if len(review.Claims) != 1 || review.Claims[0].Outcome() != anneal.ClaimWarning ||
		review.Outcome != anneal.ClaimFailed || review.Reason != "Anneal did not accept it" {
		t.Fatalf("required failure lost its warning claim: %+v, outcome %q, reason %q", review.Claims, review.Outcome, review.Reason)
	}
}

func TestGateHonorsAnnealSetting(t *testing.T) {
	repo := t.TempDir()
	crate := filepath.Join(repo, "testdata", "sample", "port-rs")
	copyFixtureTree(t, filepath.Join("testdata", "sample", "port-rs"), crate)
	copyFixtureTree(t, filepath.Join("testdata", "sample", "src", "text.ts"), filepath.Join(repo, "testdata", "sample", "src", "text.ts"))
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module github.com/XiaoBinGan/golang-anything\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// No unsafe uses: report mode says nothing and the gate passes.
	writeGateSettings(t, crate, `{"anneal":"report"}`)
	t.Setenv(anneal.ProgramEnv, filepath.Join(repo, "no-such-anneal"))
	t.Setenv(anneal.UpstreamEnv, "")
	if err := runDiff([]string{crate}, true); err != nil {
		t.Fatalf("gate with anneal=report and no unsafe uses: %v", err)
	}

	// With a kept unsafe use but no request, report mode is a note and the gate still passes;
	// require mode cannot skip the same missing proof.
	writeUnsafeFixture(t, crate)
	if err := runDiff([]string{crate}, true); err != nil {
		t.Fatalf("gate with anneal=report and an unproven unsafe use: %v", err)
	}

	writeGateSettings(t, crate, `{"anneal":"require"}`)
	err := runDiff([]string{crate}, true)
	if err == nil {
		t.Fatal("gate passed with anneal=require even though no proof was checked")
	}
	for _, want := range []string{
		"gate: anneal:",
		"gate-settings.json requires Anneal, and the crate has no anneal/request.json",
		"add it with the functions to verify",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("gate error = %q, want %q", err, want)
		}
	}
}
