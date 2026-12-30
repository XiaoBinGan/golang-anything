// Package mutate makes small text mutations of a Go port and checks whether the recorded cases detect them.
package mutate

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"

	"github.com/XiaoBinGan/golang-anything/internal/batchcheck"
	"github.com/XiaoBinGan/golang-anything/internal/diff"
)

// Result is one mutation result.
type Result struct {
	Variant    string `json:"variant"`
	Cases      int    `json:"cases"`
	Matched    int    `json:"matched"`
	Mismatches int    `json:"mismatches"`
	Killed     bool   `json:"killed"`
	Error      string `json:"error,omitempty"`
}

var integerOnce sync.Once
var integerRE *regexp.Regexp

// integer compiles once on first use; zero-value vars keep this package init-task free.
func integer() *regexp.Regexp {
	integerOnce.Do(func() { integerRE = regexp.MustCompile(`\b[0-9]+\b`) })
	return integerRE
}

// Mutants returns up to limit textual mutations of src, each changing one integer literal.
func Mutants(src string, limit int) []string {
	locs := integer().FindAllStringIndex(src, -1)
	if limit <= 0 || limit > len(locs) {
		limit = len(locs)
	}
	out := make([]string, 0, limit)
	for _, loc := range locs[:limit] {
		n, err := strconv.Atoi(src[loc[0]:loc[1]])
		if err != nil {
			continue
		}
		repl := strconv.Itoa(n + 1)
		out = append(out, src[:loc[0]]+repl+src[loc[1]:])
	}
	return out
}

// Run copies crateDir for every mutation, writes the mutated port.go and compares it with the
// recorded cases through diff.Run. It does not modify the original crate.
func Run(crateDir string, limit int, variantFiles []string) ([]Result, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "port.go"))
	if err != nil {
		return nil, err
	}
	var variants []string
	if len(variantFiles) > 0 {
		for _, f := range variantFiles {
			b, err := os.ReadFile(f)
			if err != nil {
				return nil, err
			}
			variants = append(variants, string(b))
		}
	} else {
		variants = Mutants(string(raw), limit)
	}
	// A crate with custom batch indexes must replay them for each trial too,
	// as upstream's mutation harness does. Prepare is only consulted when the
	// manifest exists so crates that predate manifests keep their old shape.
	expectedBatches := 0
	if _, statErr := os.Stat(filepath.Join(crateDir, "golang-anything.json")); statErr == nil {
		plans, perr := batchcheck.Prepare(crateDir)
		if perr != nil {
			return nil, perr
		}
		expectedBatches = len(plans)
	}
	var out []Result
	for i, v := range variants {
		tmp, err := os.MkdirTemp("", "ga-mutate-")
		if err != nil {
			return nil, err
		}
		if err := copyTree(crateDir, tmp); err != nil {
			os.RemoveAll(tmp)
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(tmp, "port.go"), []byte(v), 0o644); err != nil {
			os.RemoveAll(tmp)
			return nil, err
		}
		r := Result{Variant: fmt.Sprintf("variant-%d", i+1)}
		diffOut, derr := diff.Run(diff.Options{CrateDir: tmp})
		if derr != nil {
			r.Error = derr.Error()
		} else {
			r.Cases, r.Matched, r.Mismatches = diffOut.Cases, diffOut.Matched, len(diffOut.Mismatch)
			r.Killed = r.Mismatches > 0
			if expectedBatches > 0 {
				r.Error = replayBatches(tmp, expectedBatches)
			}
		}
		out = append(out, r)
		os.RemoveAll(tmp)
	}
	return out, nil
}

// replayBatches runs the trial's custom batch indexes and reports why the
// trial is not a complete mutation replay. An incomplete or failed batch
// replay is an error for the trial, not a killed mutant, matching upstream's
// classify step.
func replayBatches(trialDir string, expected int) string {
	batches, err := batchcheck.RunMutationReplay(trialDir)
	if err != nil {
		return "custom batch replay failed: " + err.Error()
	}
	if len(batches) != expected {
		return fmt.Sprintf("custom batch replay exercised %d of %d original indexes", len(batches), expected)
	}
	for _, b := range batches {
		if b.Error != nil || b.Failed != 0 || b.RankFailed != 0 || b.LeftOut != 0 ||
			b.NotDecoded != 0 || len(b.UsedKnownDiffs) != 0 || b.Cases == 0 || b.Groups == 0 ||
			b.Passed != b.Cases || b.RankPassed != b.RankChecks {
			return "custom batch replay failed or left out recorded calls"
		}
	}
	return ""
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "work" || rel == "portctl" || rel == "libport.dylib" || rel == "addon.node" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.Create(target)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		closeErr := out.Close()
		if err != nil {
			return err
		}
		return closeErr
	})
}

// JSON renders results.
func JSON(rs []Result) ([]byte, error) { return json.MarshalIndent(rs, "", "  ") }
