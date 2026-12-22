// Package spec approves and checks the small spec/cases files created by `new`.
package spec

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/app"
	"github.com/XiaoBinGan/golang-anything/internal/fingerprint"
)

// Outcome is the result of approve/check.
type Outcome struct {
	Dir        string   `json:"dir"`
	Approved   []string `json:"approved,omitempty"`
	Checked    []string `json:"checked,omitempty"`
	Unapproved []string `json:"unapproved,omitempty"`
	Changed    []string `json:"changed,omitempty"`
	Missing    []string `json:"missing,omitempty"`
	OK         bool     `json:"ok"`
}

// CaseFiles returns spec/cases/*.json names (without extension), sorted. The
// app config and the app recording's manifest and metadata share the folder,
// but they are not runnable cases.
func CaseFiles(dir string) ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(dir, "spec", "cases", "*.json"))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range matches {
		base := filepath.Base(m)
		if base == app.ConfigFile || base == "cases.json" || base == "meta.json" {
			continue
		}
		out = append(out, strings.TrimSuffix(base, ".json"))
	}
	sort.Strings(out)
	return out, nil
}

func approvedPath(dir string) string { return filepath.Join(dir, "spec", "approved.json") }

func readApproved(dir string) (map[string]string, error) {
	raw, err := os.ReadFile(approvedPath(dir))
	if os.IsNotExist(err) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("spec/approved.json: %w", err)
	}
	if m == nil {
		m = map[string]string{}
	}
	return m, nil
}

// loadCaseFile reads one case and validates its shape. The returned bytes are
// the exact bytes that are fingerprinted, so validation and hashing cannot
// disagree about what was read.
func loadCaseFile(dir, name string) ([]byte, RunCase, error) {
	path := filepath.Join(dir, "spec", "cases", name+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, RunCase{}, err
	}
	var c RunCase
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, RunCase{}, fmt.Errorf("spec/cases/%s.json: %w", name, err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, RunCase{}, fmt.Errorf("spec/cases/%s.json: unexpected trailing data", name)
	}
	if strings.TrimSpace(c.Name) == "" {
		return nil, RunCase{}, fmt.Errorf("spec/cases/%s.json: name is required", name)
	}
	return raw, c, nil
}

// Approve records hashes for all cases (or only the named ones). Approvals for
// case files that no longer exist are dropped so a later Check sees the
// current set of cases.
func Approve(dir string, only []string) (Outcome, error) {
	files, err := CaseFiles(dir)
	if err != nil {
		return Outcome{}, err
	}
	if len(files) == 0 {
		return Outcome{}, fmt.Errorf("spec: no cases in %s/spec/cases", dir)
	}
	existing := make(map[string]bool, len(files))
	for _, name := range files {
		existing[name] = true
	}
	selected := make(map[string]bool, len(only))
	var unknown []string
	seen := make(map[string]bool, len(only))
	for _, name := range only {
		selected[name] = true
		if !existing[name] && !seen[name] {
			seen[name] = true
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return Outcome{}, fmt.Errorf("spec: named cases not found: %s", strings.Join(unknown, ", "))
	}
	approved, err := readApproved(dir)
	if err != nil {
		return Outcome{}, err
	}
	out := Outcome{Dir: dir}
	next := make(map[string]string, len(files))
	for _, name := range files {
		if len(selected) > 0 && !selected[name] {
			// Keep the existing approval for an untouched case, but only if
			// that case still exists (deleted cases are pruned).
			if hash, ok := approved[name]; ok {
				next[name] = hash
			}
			continue
		}
		raw, _, err := loadCaseFile(dir, name)
		if err != nil {
			return Outcome{}, err
		}
		next[name] = fingerprint.Of(raw)
		out.Approved = append(out.Approved, name)
	}
	raw, _ := json.MarshalIndent(next, "", "  ")
	if err := os.WriteFile(approvedPath(dir), append(raw, '\n'), 0o644); err != nil {
		return Outcome{}, err
	}
	out.OK = true
	return out, nil
}

// Check verifies that every case exists, is approved and has not changed since
// approval. Approved cases whose files were deleted are reported in Missing and
// fail the check even when only a subset of the remaining cases is checked.
func Check(dir string, only []string) (Outcome, error) {
	files, err := CaseFiles(dir)
	if err != nil {
		return Outcome{}, err
	}
	approved, err := readApproved(dir)
	if err != nil {
		return Outcome{}, err
	}
	if len(files) == 0 && len(approved) == 0 {
		return Outcome{}, fmt.Errorf("spec: no cases in %s/spec/cases", dir)
	}
	selected := make(map[string]bool, len(only))
	for _, name := range only {
		selected[name] = true
	}
	existing := make(map[string]bool, len(files))
	for _, name := range files {
		existing[name] = true
	}
	out := Outcome{Dir: dir}
	for name := range approved {
		if !existing[name] {
			out.Missing = append(out.Missing, name)
		}
	}
	sort.Strings(out.Missing)
	for _, name := range files {
		if len(selected) > 0 && !selected[name] {
			continue
		}
		raw, _, err := loadCaseFile(dir, name)
		if err != nil {
			return Outcome{}, err
		}
		want, ok := approved[name]
		if !ok {
			out.Unapproved = append(out.Unapproved, name)
			continue
		}
		if want != fingerprint.Of(raw) {
			out.Changed = append(out.Changed, name)
			continue
		}
		out.Checked = append(out.Checked, name)
	}
	out.OK = len(out.Missing) == 0 && len(out.Unapproved) == 0 && len(out.Changed) == 0 && len(out.Checked) > 0
	return out, nil
}

// JSON renders an outcome.
func (o Outcome) JSON() ([]byte, error) { return json.MarshalIndent(o, "", "  ") }
