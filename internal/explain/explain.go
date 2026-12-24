// Package explain holds the short documentation and crate-brief views used by the docs command.
package explain

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

var topics = map[string]string{
	"inputs":   "record/fuzz draw boundary values from declared parameter types; pass --inputs for real calls.",
	"messages": "record records error messages; gate compares them when the recording includes them.",
	"values":   "the wire keeps values JSON cannot carry as markers: $number for -0/NaN/Infinity, $utf16 for lone surrogates, $undefined for undefined.",
	"types":    "a language's source types map to Go port types through the scaffold entry point; blocked exports state the reason.",
	"status":   "language status is recorded in README.md and docs/manual.md; 16 languages are wired for analyze/record/fuzz/bench/profile/coverage.",
	"dev":      "the fast loop is analyze -> scaffold -> record -> edit port.go -> diff -> gate.",
	"rust":     "this Go port targets Go; Rust is supported as a source language for unit recording. For Rust migration checks, run `golang-anything docs explain rust`.",
}

// Topics lists the docs explain topics.
func Topics() []string {
	return []string{"inputs", "messages", "values", "types", "status", "dev", "rust"}
}

// Explain answers one topic; an unknown topic names the available topics.
func Explain(topic string) (string, error) {
	if topic == "" {
		return "Topics: " + strings.Join(Topics(), ", "), nil
	}
	if text, ok := topics[strings.ToLower(topic)]; ok {
		return text, nil
	}
	return "", fmt.Errorf("unknown docs topic %q; topics: %s", topic, strings.Join(Topics(), ", "))
}

// Brief describes a crate's unit, files, exports, cases, recording and coverage.
func Brief(crateDir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return "", err
	}
	var m struct {
		Unit    string   `json:"unit"`
		Crate   string   `json:"crate"`
		Files   []string `json:"files"`
		Exports []struct {
			Name    string `json:"name"`
			Blocked string `json:"blocked"`
		} `json:"exports"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", fmt.Errorf("golang-anything.json: %w", err)
	}
	list, _ := cases.Read(filepath.Join(crateDir, "cases.jsonl"))
	errors := 0
	for _, c := range list {
		if c.Err != "" || c.Panic != "" {
			errors++
		}
	}
	blocked := 0
	for _, e := range m.Exports {
		if e.Blocked != "" {
			blocked++
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Unit: %s\nCrate: %s\nFiles: %s\nExports: %d (%d blocked)\nCases: %d (%d errors)\n",
		m.Unit, m.Crate, strings.Join(m.Files, ", "), len(m.Exports), blocked, len(list), errors)
	if meta, err := os.ReadFile(filepath.Join(crateDir, "recorded-from.json")); err == nil {
		var r struct {
			Unit string `json:"unit"`
			SHA  string `json:"sha256"`
		}
		if json.Unmarshal(meta, &r) == nil && r.SHA != "" {
			fmt.Fprintf(&b, "Recording: %s @ %s\n", r.Unit, r.SHA)
		}
	}
	if cov, err := os.ReadFile(filepath.Join(crateDir, "coverage.json")); err == nil {
		var c struct {
			Measured bool    `json:"measured"`
			Percent  float64 `json:"percent"`
			Covered  int     `json:"covered"`
			Total    int     `json:"total"`
		}
		if json.Unmarshal(cov, &c) == nil && c.Measured {
			fmt.Fprintf(&b, "Coverage: %.1f%% (%d/%d lines)\n", c.Percent, c.Covered, c.Total)
		}
	}
	return b.String(), nil
}
