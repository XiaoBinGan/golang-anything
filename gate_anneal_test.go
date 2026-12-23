package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckGateAnnealHonorsOffReportAndRequire(t *testing.T) {
	dir := t.TempDir()

	note, review := checkGateAnneal(dir)
	if note != "" || review != nil {
		t.Fatalf("without gate-settings.json: note=%q review=%+v, want neither", note, review)
	}

	for _, tc := range []struct {
		name       string
		body       string
		wantNote   string
		wantDetail string
	}{
		{"off", `{"anneal":"off"}`, "", ""},
		{"unrelated setting", `{"block_stdlib_copies":true}`, "", ""},
		{"report", `{"anneal":"report"}`, "does not run Anneal", ""},
		{"require", `{"anneal":"require"}`, "", "requires Anneal"},
		{"invalid", `{"anneal":"sometimes"}`, "", "anneal must be off, report or require"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeGateSettings(t, dir, tc.body)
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

func TestGateHonorsAnnealSetting(t *testing.T) {
	repo := t.TempDir()
	crate := filepath.Join(repo, "testdata", "sample", "port-rs")
	copyFixtureTree(t, filepath.Join("testdata", "sample", "port-rs"), crate)
	copyFixtureTree(t, filepath.Join("testdata", "sample", "src", "text.ts"), filepath.Join(repo, "testdata", "sample", "src", "text.ts"))
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module github.com/XiaoBinGan/golang-anything\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	writeGateSettings(t, crate, `{"anneal":"report"}`)
	if err := runDiff([]string{crate}, true); err != nil {
		t.Fatalf("gate with anneal=report: %v", err)
	}

	writeGateSettings(t, crate, `{"anneal":"require"}`)
	err := runDiff([]string{crate}, true)
	if err == nil {
		t.Fatal("gate passed with anneal=require even though Anneal is not run")
	}
	for _, want := range []string{
		"gate: anneal:",
		"gate-settings.json requires Anneal, and golang-anything gate does not run Anneal",
		"remove `\"anneal\": \"require\"` from gate-settings.json",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("gate error = %q, want %q", err, want)
		}
	}
}
