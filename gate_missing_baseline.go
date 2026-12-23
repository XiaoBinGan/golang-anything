package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/app"
	"github.com/XiaoBinGan/golang-anything/internal/audit"
	"github.com/XiaoBinGan/golang-anything/internal/state"
)

// missingBaselineReview is the Go port of upstream gate.rs's missing_baseline_check. A tests
// baseline that disappears after a passing gate is not a fresh clone: it is how tests or
// assertions removed since then would go unnoticed. Restoring it, or accepting the loss with a
// reason that goes into the verdict and the audit log, is the only way past the check.
type missingBaselineReview struct {
	Passed       bool
	Note         string
	Detail       string
	Fix          string
	OwnerOptions string
}

// checkMissingBaseline applies upstream's missing-baseline rule to the Go tests baseline. It
// returns nil when the baseline exists or when no gate has passed here, since a first run has
// nothing to compare with and will save one. An acceptance reason turns the failure into a note;
// a pointer distinguishes an omitted flag from one given an empty reason.
func checkMissingBaseline(crateDir string, acceptReason *string) *missingBaselineReview {
	if readKnownDiffBaseline(crateDir) != nil || !lastGatePassedHere(crateDir) {
		return nil
	}
	if acceptReason != nil && strings.TrimSpace(*acceptReason) != "" {
		return &missingBaselineReview{
			Passed: true,
			Note: fmt.Sprintf(
				"%s was missing although the last gate here passed: accepted with --accept-missing-baseline: %s",
				knownDiffBaselineFile, strings.TrimSpace(*acceptReason),
			),
		}
	}
	return &missingBaselineReview{
		Detail: fmt.Sprintf(
			"%s is missing although the last gate here passed and saved it: tests or assertions removed since then would not be noticed",
			knownDiffBaselineFile,
		),
		Fix: "restore " + knownDiffBaselineFile,
		OwnerOptions: fmt.Sprintf(
			"if you know why it is gone, run `golang-anything gate %s --accept-missing-baseline \"<reason>\"` (the reason goes into the audit log)",
			app.CLIPath(crateDir),
		),
	}
}

// failureLine renders the check the way the other gate reviews do.
func (r *missingBaselineReview) failureLine() string {
	if r == nil || r.Passed {
		return ""
	}
	line := r.Detail
	if r.Fix != "" {
		line = strings.TrimSpace(line + "; " + r.Fix)
	}
	if r.OwnerOptions != "" {
		line = strings.TrimSpace(line + "; " + r.OwnerOptions)
	}
	return line
}

// lastGatePassedHere mirrors upstream's last_gate_passed_here and passed_before. A saved
// last-gate result that passed, or failed because this baseline was missing, keeps the check
// active until the baseline is restored or accepted. Current gate runs save that result; the
// audit log's gate entries remain the fallback for crates whose last result predates it, since
// a passing gate there proves this crate had a baseline to lose.
func lastGatePassedHere(crateDir string) bool {
	var saved struct {
		Passed bool     `json:"passed"`
		Failed []string `json:"failed"`
	}
	if state.Load(crateDir, state.LastGate, &saved) == nil {
		if saved.Passed {
			return true
		}
		for _, name := range saved.Failed {
			if name == "tests baseline" {
				return true
			}
		}
	}
	repo, crateName := gateAuditLocation(crateDir)
	entries, err := audit.Read(repo)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.Change != "gate" || entry.Gate == nil || !entry.Gate.Passed {
			continue
		}
		if crateName == "" || entry.CrateName == crateName {
			return true
		}
	}
	return false
}

// gateAuditLocation resolves the manifest shape audit.Gate writes through: a root-manifest crate
// logs in its repository, a self-contained Go crate in itself. The crate name keeps another
// crate's passing gate in a shared repository log from excusing this one.
func gateAuditLocation(crateDir string) (repo, crateName string) {
	repo = crateDir
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return repo, ""
	}
	var manifest struct {
		Root      string `json:"root"`
		Crate     string `json:"crate"`
		CrateName string `json:"crate_name"`
	}
	if json.Unmarshal(raw, &manifest) != nil {
		return repo, ""
	}
	crateName = manifest.CrateName
	if crateName == "" {
		crateName = manifest.Crate
	}
	if manifest.Root != "" {
		root := manifest.Root
		if !filepath.IsAbs(root) {
			root = filepath.Join(crateDir, filepath.FromSlash(root))
		}
		if abs, err := filepath.Abs(root); err == nil {
			root = abs
		}
		if resolved, err := filepath.EvalSymlinks(root); err == nil {
			root = resolved
		}
		repo = root
	}
	return repo, crateName
}
