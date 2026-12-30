package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// FreshDir is the snapshot of a CLI recording's --fresh paths, below the
// resolved cases directory. A server's snapshot lives below http/ instead.
const FreshDir = "files"

// freshPath validates one path a case or a --fresh list names. Paths are
// relative to the repository or the run's working directory and never escape
// it, including on Windows where a drive or a backslash would escape.
func freshPath(raw string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(raw))
	if clean == "." || clean == ".." || filepath.IsAbs(clean) || filepath.VolumeName(clean) != "" ||
		strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%q must be a relative path inside the folder", raw)
	}
	return clean, nil
}

// prepareFreshRun makes a private working directory holding a copy of the
// fresh snapshot with the case's removals and input files applied. The
// returned digests are the baseline that separates files the case wrote from
// files it left untouched.
func prepareFreshRun(snapshot string, in Case) (string, map[string]string, error) {
	work, err := os.MkdirTemp("", "golang-anything-app-run-*")
	if err != nil {
		return "", nil, err
	}
	fail := func(err error) (string, map[string]string, error) {
		_ = os.RemoveAll(work)
		return "", nil, err
	}
	if snapshot != "" {
		if err := copyHTTPRecordTree(snapshot, work, 0); err != nil {
			return fail(err)
		}
	}
	for _, raw := range in.Remove {
		rel, err := freshPath(raw)
		if err != nil {
			return fail(fmt.Errorf("case %s: remove: %w", in.Name, err))
		}
		target := filepath.Join(work, rel)
		inside, err := filepath.Rel(work, target)
		if err != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) {
			return fail(fmt.Errorf("case %s: remove %q escapes the working directory", in.Name, raw))
		}
		if err := os.RemoveAll(target); err != nil {
			return fail(err)
		}
	}
	for raw, body := range in.Files {
		rel, err := freshPath(raw)
		if err != nil {
			return fail(fmt.Errorf("case %s: files: %w", in.Name, err))
		}
		target := filepath.Join(work, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return fail(err)
		}
		if err := os.WriteFile(target, []byte(body), 0o644); err != nil {
			return fail(err)
		}
	}
	before, err := digestTree(work)
	if err != nil {
		return fail(err)
	}
	return work, before, nil
}

// digestTree hashes every regular file below root by its slash-separated path.
// Only content matters: a file rewritten with the same bytes is not a write.
func digestTree(root string) (map[string]string, error) {
	digests := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Type()&os.ModeSymlink != 0 || entry.IsDir() || !entry.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		digests[filepath.ToSlash(rel)] = hex.EncodeToString(sum[:])
		return nil
	})
	return digests, err
}

// freshChanges compares the finished working directory with its baseline.
// Written holds new or changed regular files; Removed names baseline files
// that are gone. Both are empty when the case did not change any file.
func freshChanges(work string, before map[string]string) (map[string]string, []string, error) {
	after, err := digestTree(work)
	if err != nil {
		return nil, nil, err
	}
	written := map[string]string{}
	for rel, digest := range after {
		if before[rel] == digest {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(work, filepath.FromSlash(rel)))
		if err != nil {
			return nil, nil, err
		}
		written[rel] = string(raw)
	}
	if len(written) == 0 {
		written = nil
	}
	removed := make([]string, 0)
	for rel := range before {
		if _, ok := after[rel]; !ok {
			removed = append(removed, rel)
		}
	}
	sort.Strings(removed)
	if len(removed) == 0 {
		removed = nil
	}
	return written, removed, nil
}

// resolveFreshWords makes repository files named in argv absolute, as upstream
// resolve_word does, so a case can run from its own working directory.
func resolveFreshWords(repo string, words []string) []string {
	out := append([]string{}, words...)
	for i, word := range out {
		if word == "" || strings.HasPrefix(word, "-") {
			continue
		}
		path := filepath.Join(repo, word)
		looksLikePath := strings.ContainsAny(word, `/\`)
		info, err := os.Stat(path)
		if (!looksLikePath && err != nil) || errors.Is(err, os.ErrNotExist) {
			continue
		}
		if info != nil && info.IsDir() {
			// Upstream resolves only a file named directly; a directory word
			// stays an argument unless it was already spelled as a path.
			if !looksLikePath {
				continue
			}
		}
		if abs, err := filepath.Abs(path); err == nil {
			out[i] = abs
		}
	}
	return out
}

func compareCaseFiles(want, got Case) string {
	if !equalStrings(want.Removed, got.Removed) {
		return "removed files differ: expected " + listOrNone(want.Removed) + ", got " + listOrNone(got.Removed)
	}
	if len(want.Written) != len(got.Written) {
		return "written files differ: expected " + mapNames(want.Written) + ", got " + mapNames(got.Written)
	}
	for path, body := range want.Written {
		if actual, ok := got.Written[path]; !ok || actual != body {
			return "written files differ: " + path
		}
	}
	return ""
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func listOrNone(items []string) string {
	if len(items) == 0 {
		return "none"
	}
	return strings.Join(items, ", ")
}

func mapNames(files map[string]string) string {
	if len(files) == 0 {
		return "none"
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// readRecordedCases reads the cases already in the cases folder. A missing
// cases.json is a first recording; malformed JSON is an error rather than a
// silent replacement of a file a person may have edited.
func readRecordedCases(dir string) ([]Case, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "cases.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var cases []Case
	if err := json.Unmarshal(raw, &cases); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", filepath.Join(dir, "cases.json"), err)
	}
	return cases, nil
}

func equalStringMaps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		if other, ok := b[key]; !ok || other != value {
			return false
		}
	}
	return true
}
