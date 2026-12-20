// Package spec approves and checks the small spec/cases files created by `new`.
package spec

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/fingerprint"
)

// Outcome is the result of approve/check.
type Outcome struct {
	Dir        string   `json:"dir"`
	Approved   []string `json:"approved,omitempty"`
	Checked    []string `json:"checked,omitempty"`
	Unapproved []string `json:"unapproved,omitempty"`
	Changed    []string `json:"changed,omitempty"`
	OK         bool     `json:"ok"`
}

// CaseFiles returns spec/cases/*.json names (without extension), sorted.
func CaseFiles(dir string) ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(dir, "spec", "cases", "*.json"))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range matches {
		out = append(out, strings.TrimSuffix(filepath.Base(m), ".json"))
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
	return m, nil
}

// Approve records hashes for all cases (or only the named ones).
func Approve(dir string, only []string) (Outcome, error) {
	files, err := CaseFiles(dir)
	if err != nil {
		return Outcome{}, err
	}
	if len(files) == 0 {
		return Outcome{}, fmt.Errorf("spec: no cases in %s/spec/cases", dir)
	}
	selected := map[string]bool{}
	for _, n := range only {
		selected[n] = true
	}
	approved, err := readApproved(dir)
	if err != nil {
		return Outcome{}, err
	}
	out := Outcome{Dir: dir}
	for _, name := range files {
		if len(selected) > 0 && !selected[name] {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, "spec", "cases", name+".json"))
		if err != nil {
			return Outcome{}, err
		}
		approved[name] = fingerprint.Of(raw)
		out.Approved = append(out.Approved, name)
	}
	if len(out.Approved) == 0 {
		return Outcome{}, fmt.Errorf("spec: named cases not found")
	}
	raw, _ := json.MarshalIndent(approved, "", "  ")
	if err := os.WriteFile(approvedPath(dir), append(raw, '\n'), 0o644); err != nil {
		return Outcome{}, err
	}
	out.OK = true
	return out, nil
}

// Check verifies that each case exists, is approved and has not changed since approval.
func Check(dir string, only []string) (Outcome, error) {
	files, err := CaseFiles(dir)
	if err != nil {
		return Outcome{}, err
	}
	if len(files) == 0 {
		return Outcome{}, fmt.Errorf("spec: no cases in %s/spec/cases", dir)
	}
	approved, err := readApproved(dir)
	if err != nil {
		return Outcome{}, err
	}
	selected := map[string]bool{}
	for _, n := range only {
		selected[n] = true
	}
	out := Outcome{Dir: dir}
	for _, name := range files {
		if len(selected) > 0 && !selected[name] {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, "spec", "cases", name+".json"))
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
	out.OK = len(out.Unapproved) == 0 && len(out.Changed) == 0 && len(out.Checked) > 0
	return out, nil
}

// JSON renders an outcome.
func (o Outcome) JSON() ([]byte, error) { return json.MarshalIndent(o, "", "  ") }
