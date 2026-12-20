// Package equiv compares a crate's current Go port with a reference port on the recorded cases.
package equiv

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/XiaoBinGan/golang-anything/internal/diff"
)

// Result is the equivalence report.
type Result struct {
	Reference  string `json:"reference"`
	Cases      int    `json:"cases"`
	Matched    int    `json:"matched"`
	Mismatches int    `json:"mismatches"`
	OK         bool   `json:"ok"`
}

// Run copies a crate, replaces its port.go with reference, and compares that copy against the
// recorded cases. It never edits the original crate.
func Run(crateDir, reference string) (Result, error) {
	if reference == "" {
		return Result{}, fmt.Errorf("equiv: --reference is required")
	}
	raw, err := os.ReadFile(reference)
	if err != nil {
		return Result{}, err
	}
	tmp, err := os.MkdirTemp("", "ga-equiv-")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(tmp)
	if err := copyTree(crateDir, tmp); err != nil {
		return Result{}, err
	}
	if err := os.WriteFile(filepath.Join(tmp, "port.go"), raw, 0o644); err != nil {
		return Result{}, err
	}
	out, err := diff.Run(diff.Options{CrateDir: tmp})
	if err != nil {
		return Result{}, err
	}
	return Result{Reference: reference, Cases: out.Cases, Matched: out.Matched, Mismatches: len(out.Mismatch), OK: len(out.Mismatch) == 0 && out.Matched == out.Cases}, nil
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

// JSON renders a result.
func (r Result) JSON() ([]byte, error) { return json.MarshalIndent(r, "", "  ") }
