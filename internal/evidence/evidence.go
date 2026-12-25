// Package evidence stamps and fingerprints replay evidence for the evidence summaries.
//
// A saved diff, gate or mutation result is only useful while the build and recorded inputs it
// names are still the current ones. The helpers here compute those identities once so confidence
// and next can distinguish a current receipt from an absent, stale or malformed one.
package evidence

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/diff"
	"github.com/XiaoBinGan/golang-anything/internal/mutate"
	"github.com/XiaoBinGan/golang-anything/internal/state"
)

// PortVersion covers the hand-written Go port and module files. Tests, generated bridge files,
// work products and local tooling are excluded, matching the gate/bench port stamp.
func PortVersion(crateDir string) string {
	type source struct {
		rel  string
		data []byte
	}
	var files []source
	hasPort := false
	_ = filepath.WalkDir(crateDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if entry.IsDir() {
			if path == crateDir {
				return nil
			}
			name := entry.Name()
			if strings.HasPrefix(name, ".") || name == "work" || name == "vendor" || name == "testdata" || name == "cmd" {
				return fs.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(crateDir, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if rel == "go.mod" || rel == "go.sum" {
			if data, err := os.ReadFile(path); err == nil {
				files = append(files, source{rel: rel, data: data})
			}
			return nil
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") ||
			rel == "answer.go" || rel == "wire.go" || rel == "wasm_support.go" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		hasPort = true
		files = append(files, source{rel: rel, data: data})
		return nil
	})
	if !hasPort {
		return ""
	}
	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })
	digest := sha256.New()
	for _, file := range files {
		digest.Write([]byte(file.rel))
		digest.Write([]byte{0})
		digest.Write(file.data)
		digest.Write([]byte{0})
	}
	return hex.EncodeToString(digest.Sum(nil))
}

// inputFiles are the recorded inputs that decide what a replay compares. A receipt naming a
// different digest is stale even when its counts still look plausible.
var inputFiles = []string{
	"golang-anything.json",
	"cases.jsonl",
	"known-diffs.json",
	"known-failures.txt",
	"recorded-from.json",
}

// InputID fingerprints the manifest, recorded cases and accepted-difference files. Missing
// optional files are represented by their absence so adding or deleting one changes the id.
func InputID(crateDir string) (string, error) {
	digest := sha256.New()
	for _, rel := range inputFiles {
		path := filepath.Join(crateDir, filepath.FromSlash(rel))
		raw, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		digest.Write([]byte(rel))
		digest.Write([]byte{0})
		if err == nil {
			digest.Write([]byte{1})
			digest.Write(raw)
		} else {
			digest.Write([]byte{0})
		}
		digest.Write([]byte{0})
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

// ReplayReceipt is the saved diff/gate replay observation. It deliberately stores counts and
// identities, never recorded arguments, answers or diagnostics.
type ReplayReceipt struct {
	Schema       string `json:"schema"`
	At           string `json:"at"`
	Port         string `json:"port"`
	ReplayID     string `json:"replay_id,omitempty"`
	Cases        int    `json:"cases"`
	Matched      int    `json:"matched"`
	Failed       int    `json:"failed"`
	KnownFailing int    `json:"known_failing,omitempty"`
	Accepted     int    `json:"accepted,omitempty"`
	Missing      int    `json:"missing,omitempty"`
	Groups       int    `json:"groups,omitempty"`
}

// MutationReceipt is the saved mutation observation.
type MutationReceipt struct {
	Schema  string          `json:"schema"`
	At      string          `json:"at"`
	Port    string          `json:"port"`
	Inputs  string          `json:"inputs,omitempty"`
	Cases   int             `json:"cases"`
	Mutants []MutantReceipt `json:"mutants"`
}

// MutantReceipt is one mutation trial's classification.
type MutantReceipt struct {
	Variant    string `json:"variant"`
	Cases      int    `json:"cases"`
	Matched    int    `json:"matched"`
	Mismatches int    `json:"mismatches"`
	Killed     bool   `json:"killed"`
	Error      string `json:"error,omitempty"`
}

// SaveReplay publishes the current diff observation as .golang-anything/last-diff.json. A
// crate without a bridge manifest keeps no evidence receipt.
func SaveReplay(crateDir string, out diff.Outcome) bool {
	if _, err := os.Stat(filepath.Join(crateDir, "golang-anything.json")); err != nil {
		return false
	}
	id, err := InputID(crateDir)
	if err != nil {
		return false
	}
	failed := out.Cases - out.Matched - out.KnownFailing
	if failed < 0 {
		failed = 0
	}
	receipt := ReplayReceipt{
		Schema:       state.Schema("diff"),
		At:           state.Now(),
		Port:         PortVersion(crateDir),
		ReplayID:     id,
		Cases:        out.Cases,
		Matched:      out.Matched,
		Failed:       failed,
		KnownFailing: out.KnownFailing,
		Accepted:     out.Accepted,
		Missing:      len(out.Missing),
		Groups:       len(out.Groups),
	}
	return state.Save(crateDir, state.LastDiff, receipt)
}

// SaveMutation publishes a completed mutation run as .golang-anything/last-mutation.json.
func SaveMutation(crateDir string, results []mutate.Result) bool {
	if _, err := os.Stat(filepath.Join(crateDir, "golang-anything.json")); err != nil {
		return false
	}
	id, err := InputID(crateDir)
	if err != nil {
		return false
	}
	cases := 0
	mutants := make([]MutantReceipt, 0, len(results))
	for i, r := range results {
		if r.Cases > cases {
			cases = r.Cases
		}
		variant := r.Variant
		if variant == "" {
			variant = "variant-" + itoa(i+1)
		}
		mutants = append(mutants, MutantReceipt{
			Variant: variant, Cases: r.Cases, Matched: r.Matched, Mismatches: r.Mismatches,
			Killed: r.Killed, Error: r.Error,
		})
	}
	receipt := MutationReceipt{
		Schema:  state.Schema("mutate"),
		At:      state.Now(),
		Port:    PortVersion(crateDir),
		Inputs:  id,
		Cases:   cases,
		Mutants: mutants,
	}
	return state.Save(crateDir, state.LastMutation, receipt)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// ErrNoManifest reports that a crate has no bridge manifest.
var ErrNoManifest = errors.New("golang-anything.json not found")
