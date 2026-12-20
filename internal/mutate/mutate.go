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

var integer = regexp.MustCompile(`\b[0-9]+\b`)

// Mutants returns up to limit textual mutations of src, each changing one integer literal.
func Mutants(src string, limit int) []string {
	locs := integer.FindAllStringIndex(src, -1)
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
		}
		out = append(out, r)
		os.RemoveAll(tmp)
	}
	return out, nil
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
