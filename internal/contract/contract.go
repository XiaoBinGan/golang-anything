// Package contract verifies that a crate's manifest, cases and recorded-from metadata still agree,
// and produces a digest that a second job can pass back with --check.
package contract

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/fingerprint"
)

// Result is the contract report.
type Result struct {
	Schema    string   `json:"schema"`
	Digest    string   `json:"digest"`
	Language  string   `json:"language"`
	Functions []string `json:"functions"`
	Cases     int      `json:"cases"`
	Unit      string   `json:"unit"`
}

// Check verifies the manifest/cases hashes against recorded-from.json and returns a digest over the
// three files. A non-empty expected digest must match.
func Check(crateDir, expected string) (Result, error) {
	manifestRaw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return Result{}, err
	}
	casesRaw, err := os.ReadFile(filepath.Join(crateDir, "cases.jsonl"))
	if err != nil {
		return Result{}, err
	}
	metaRaw, err := os.ReadFile(filepath.Join(crateDir, "recorded-from.json"))
	if err != nil {
		return Result{}, err
	}
	var m struct {
		Unit    string `json:"unit"`
		Exports []struct {
			Name    string `json:"name"`
			Blocked string `json:"blocked"`
		} `json:"exports"`
	}
	if err := json.Unmarshal(manifestRaw, &m); err != nil {
		return Result{}, fmt.Errorf("contract: manifest: %w", err)
	}
	var meta struct {
		Manifest string `json:"manifest_sha256"`
		Cases    string `json:"cases_sha256"`
		Unit     string `json:"unit"`
	}
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		return Result{}, fmt.Errorf("contract: recorded-from: %w", err)
	}
	if meta.Manifest != fingerprint.Of(manifestRaw) {
		return Result{}, fmt.Errorf("contract: manifest changed since record")
	}
	if meta.Cases != fingerprint.Of(casesRaw) {
		return Result{}, fmt.Errorf("contract: cases changed since record")
	}
	if meta.Unit != "" && m.Unit != "" && meta.Unit != m.Unit {
		return Result{}, fmt.Errorf("contract: recorded unit %q does not match manifest unit %q", meta.Unit, m.Unit)
	}
	funcs := make([]string, 0, len(m.Exports))
	for _, e := range m.Exports {
		if e.Blocked == "" {
			funcs = append(funcs, e.Name)
		}
	}
	sort.Strings(funcs)
	list, err := cases.Read(filepath.Join(crateDir, "cases.jsonl"))
	if err != nil {
		return Result{}, err
	}
	all := append(append(append([]byte("golang-anything/contract@1\x00"), manifestRaw...), casesRaw...), metaRaw...)
	digest := fingerprint.Of(all)
	if expected != "" && expected != digest {
		return Result{}, fmt.Errorf("contract: digest mismatch: got %s, want %s", digest, expected)
	}
	unit := m.Unit
	if unit == "" {
		unit = meta.Unit
	}
	lang := strings.TrimPrefix(strings.ToLower(filepath.Ext(unit)), ".")
	return Result{Schema: "golang-anything/contract@1", Digest: digest, Language: lang, Functions: funcs, Cases: len(list), Unit: unit}, nil
}

// JSON renders a result as stable pretty JSON.
func (r Result) JSON() ([]byte, error) { return json.MarshalIndent(r, "", "  ") }
