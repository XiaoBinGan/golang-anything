// Package harness ports the pure, reusable half of rust-anything's harness
// and the batch-sweep run orchestration: the options a recording run carries
// and the guards that refuse impossible ones, module resolution for a case's
// unit, the environment-secret scan, Python keyword-only argument splitting,
// library installation, and the sealed handshake the bench driver uses to
// return timings.
//
// The Go pipeline records through internal/record, diffs through internal/diff
// and generates fresh calls through internal/fuzz; this package holds the
// helpers those stages share rather than growing another recorder.
package harness

import (
	"fmt"
	"path/filepath"

	"github.com/XiaoBinGan/golang-anything/internal/recording"
)

// RecordOptions is the part of a recording run that selects inputs and the
// original module. It mirrors upstream's RecordOptions; empty optional paths
// stand for upstream's None.
type RecordOptions struct {
	// CrateDir is the folder that holds the port being recorded for.
	CrateDir string
	// Count is the number of generated cases per function.
	Count int
	// Inputs is a JSONL file of calls to replay as they are.
	Inputs string
	// Module imports the original from this JS module instead of its source file.
	Module string
	// ResolveFrom is the folder whose node_modules resolves the original's imports.
	ResolveFrom string
	// NodeArgs are extra flags passed to node.
	NodeArgs []string
	// Sandbox runs the original without network or repository writes.
	Sandbox bool
}

// Manifest is the part of a unit manifest the harness helpers need: the root
// the unit's files are relative to, the unit itself, and its language.
type Manifest struct {
	Root string
	// Unit is the ported unit's path relative to Root.
	Unit string
	// Language is the original's language as the manifest names it, such as
	// "typescript", "javascript" or "python".
	Language recording.Language
}

// ModulePath returns the module a case of file is imported from: opts.Module
// when given, canonicalized, else the file under the manifest root. It is the
// Go form of upstream's harness::module_path.
func ModulePath(opts RecordOptions, manifest Manifest, file string) (string, error) {
	if opts.Module != "" {
		path, err := canonicalPath(opts.Module)
		if err != nil {
			return "", fmt.Errorf("resolving %s: %w", opts.Module, err)
		}
		return path, nil
	}
	return filepath.Join(manifest.Root, file), nil
}

// canonicalPath resolves path the way Rust's Path::canonicalize does: absolute,
// with symlinks and "." / ".." removed, and an error when it does not exist.
func canonicalPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}
