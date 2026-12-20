// Package selftest runs a few deterministic in-process checks against the tool's own evidence and
// fixture helpers. It is intentionally small; the full negative suite remains scripts/negative.sh.
package selftest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/contract"
	"github.com/XiaoBinGan/golang-anything/internal/fingerprint"
	"github.com/XiaoBinGan/golang-anything/internal/newapp"
	"github.com/XiaoBinGan/golang-anything/internal/rules"
	"github.com/XiaoBinGan/golang-anything/internal/spec"
)

// Result is one selftest check.
type Result struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// tempDir makes the one per-check workspace. A failed MkdirTemp must stop the check: an
// empty dir would make filepath.Join(dir, name) relative to the process CWD and could
// overwrite real repository files.
func tempDir(name string) (string, error) {
	dir, err := os.MkdirTemp("", name)
	if err != nil {
		return "", fmt.Errorf("selftest: create temp directory: %w", err)
	}
	return dir, nil
}

func writeFile(path string, body []byte) error {
	if err := os.WriteFile(path, body, 0o644); err != nil {
		return fmt.Errorf("selftest: write %s: %w", filepath.Base(path), err)
	}
	return nil
}

func failed(name string, err error) []Result {
	return []Result{{Name: name, OK: false, Detail: err.Error()}}
}

// Run executes the built-in checks. Setup errors are reported as failed checks, never as
// a silent pass.
func Run() []Result {
	var out []Result
	// contract must accept a matching recording and reject a changed manifest.
	dir, err := tempDir("ga-selftest-contract-")
	if err != nil {
		return failed("selftest contract fixture", err)
	}
	defer os.RemoveAll(dir)
	manifest := []byte(`{"unit":"a.ts","exports":[{"name":"twice","blocked":""}]}`)
	casesRaw := []byte(`{"fn":"twice","args":[2],"ok":4}` + "\n")
	meta := []byte(`{"manifest_sha256":"` + fingerprint.Of(manifest) + `","cases_sha256":"` + fingerprint.Of(casesRaw) + `","unit":"a.ts"}`)
	if err := writeFile(filepath.Join(dir, "golang-anything.json"), manifest); err != nil {
		return failed("selftest contract fixture", err)
	}
	if err := writeFile(filepath.Join(dir, "cases.jsonl"), casesRaw); err != nil {
		return failed("selftest contract fixture", err)
	}
	if err := writeFile(filepath.Join(dir, "recorded-from.json"), meta); err != nil {
		return failed("selftest contract fixture", err)
	}
	_, err = contract.Check(dir, "")
	changed := append([]byte{}, manifest...)
	changed = append(changed, ' ')
	if err := writeFile(filepath.Join(dir, "golang-anything.json"), changed); err != nil {
		return failed("selftest contract fixture", err)
	}
	_, badErr := contract.Check(dir, "")
	out = append(out, Result{Name: "contract detects a changed manifest", OK: err == nil && badErr != nil})

	// duplicate cases must be minimized.
	list := []cases.Case{{Fn: "f", Args: []any{float64(1)}, Ok: float64(2)}, {Fn: "f", Args: []any{float64(1)}, Ok: float64(2)}}
	kept, dropped := cases.Minimize(list)
	out = append(out, Result{Name: "cases minimize exact duplicate", OK: len(kept) == 1 && len(dropped) == 1})

	// new + spec approval must round-trip.
	appDir, err := tempDir("ga-selftest-app-")
	if err != nil {
		return append(out, Result{Name: "selftest app fixture", OK: false, Detail: err.Error()})
	}
	defer os.RemoveAll(appDir)
	_, newErr := newapp.New(appDir, "demo")
	_, approveErr := spec.Approve(appDir, nil)
	checkOut, checkErr := spec.Check(appDir, nil)
	out = append(out, Result{Name: "new + spec approve/check", OK: newErr == nil && approveErr == nil && checkErr == nil && checkOut.OK})

	// rules must deduplicate.
	rulesDir, err := tempDir("ga-selftest-rules-")
	if err != nil {
		return append(out, Result{Name: "selftest rules fixture", OK: false, Detail: err.Error()})
	}
	defer os.RemoveAll(rulesDir)
	o, ruleErr := rules.Add(rulesDir, []string{"keep zero", "keep zero"})
	out = append(out, Result{Name: "rules deduplicate", OK: ruleErr == nil && len(o.Added) == 1 && len(o.Skipped) == 1})
	return out
}

// JSON renders results.
func JSON(results []Result) ([]byte, error) { return json.MarshalIndent(results, "", "  ") }
