// Package selftest runs a few deterministic in-process checks against the tool's own evidence and
// fixture helpers. It is intentionally small; the full negative suite remains scripts/negative.sh.
package selftest

import (
	"encoding/json"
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

// Run executes the built-in checks.
func Run() []Result {
	var out []Result
	// contract must accept a matching recording and reject a changed manifest.
	dir, _ := os.MkdirTemp("", "ga-selftest-contract-")
	defer os.RemoveAll(dir)
	manifest := []byte(`{"unit":"a.ts","exports":[{"name":"twice","blocked":""}]}`)
	casesRaw := []byte(`{"fn":"twice","args":[2],"ok":4}` + "\n")
	meta := []byte(`{"manifest_sha256":"` + fingerprint.Of(manifest) + `","cases_sha256":"` + fingerprint.Of(casesRaw) + `","unit":"a.ts"}`)
	_ = os.WriteFile(filepath.Join(dir, "golang-anything.json"), manifest, 0o644)
	_ = os.WriteFile(filepath.Join(dir, "cases.jsonl"), casesRaw, 0o644)
	_ = os.WriteFile(filepath.Join(dir, "recorded-from.json"), meta, 0o644)
	_, err := contract.Check(dir, "")
	changed := append([]byte{}, manifest...)
	changed = append(changed, ' ')
	_ = os.WriteFile(filepath.Join(dir, "golang-anything.json"), changed, 0o644)
	_, badErr := contract.Check(dir, "")
	out = append(out, Result{Name: "contract detects a changed manifest", OK: err == nil && badErr != nil})

	// duplicate cases must be minimized.
	list := []cases.Case{{Fn: "f", Args: []any{float64(1)}, Ok: float64(2)}, {Fn: "f", Args: []any{float64(1)}, Ok: float64(2)}}
	kept, dropped := cases.Minimize(list)
	out = append(out, Result{Name: "cases minimize exact duplicate", OK: len(kept) == 1 && len(dropped) == 1})

	// new + spec approval must round-trip.
	appDir := filepath.Join(dir, "app")
	// dir is already used by files; make a fresh sibling.
	_ = appDir
	appDir, _ = os.MkdirTemp("", "ga-selftest-app-")
	defer os.RemoveAll(appDir)
	_, newErr := newapp.New(appDir, "demo")
	_, approveErr := spec.Approve(appDir, nil)
	checkOut, checkErr := spec.Check(appDir, nil)
	out = append(out, Result{Name: "new + spec approve/check", OK: newErr == nil && approveErr == nil && checkErr == nil && checkOut.OK})

	// rules must deduplicate.
	rulesDir, _ := os.MkdirTemp("", "ga-selftest-rules-")
	defer os.RemoveAll(rulesDir)
	o, ruleErr := rules.Add(rulesDir, []string{"keep zero", "keep zero"})
	out = append(out, Result{Name: "rules deduplicate", OK: ruleErr == nil && len(o.Added) == 1 && len(o.Skipped) == 1})
	return out
}

// JSON renders results.
func JSON(results []Result) ([]byte, error) { return json.MarshalIndent(results, "", "  ") }
