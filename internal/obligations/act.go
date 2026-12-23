// This file ports the repository write mechanics of upstream
// src/obligations/standing/act.rs: one decision at a time under a repository lock, guarded
// targets, and a fresh temporary file renamed over each target so a reader never sees a
// half-written decision. The read-only policy that chooses waivable ids, expands patterns and
// snapshots families lives in standing_world.go; this file carries the write path those acts
// commit through. Building the ADR record and serializing the updated decisions remain outside
// this bounded port.

package obligations

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// DecisionLockFile serializes decision writers from the repository root. It matches upstream
// act.rs LOCK_FILE.
const DecisionLockFile = "rust/.rust-anything/obligations.lock"

// decisionTempTries is how many temporary names are tried before giving up.
const decisionTempTries = 16

var decisionTempCounter atomic.Uint64

// decisionTempNameFunc returns candidate temporary names for a target file.
type decisionTempNameFunc func(name string) []string

// lockDecisions opens and exclusively locks the repository decision lock, returning the
// canonical root and a release function. The caller must call release exactly once.
func lockDecisions(root string) (string, func() error, error) {
	canonical, err := canonicalRepositoryRoot(root)
	if err != nil {
		return "", nil, err
	}
	if err := checkDecisionTarget(canonical, DecisionLockFile); err != nil {
		return "", nil, err
	}
	path := filepath.Join(canonical, filepath.FromSlash(DecisionLockFile))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", nil, fmt.Errorf("could not create %s: %w", filepath.Dir(path), err)
	}
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o666)
	if err != nil {
		return "", nil, fmt.Errorf("could not open %s: %w", DecisionLockFile, err)
	}
	unlock, err := lockDecisionFile(file)
	if err != nil {
		_ = file.Close()
		return "", nil, fmt.Errorf("could not lock %s: %w", DecisionLockFile, err)
	}
	release := func() error {
		unlockErr := unlock()
		closeErr := file.Close()
		if unlockErr != nil {
			return unlockErr
		}
		return closeErr
	}
	return canonical, release, nil
}

// decisionGlob matches a pattern whose `*` means any run of characters, against the whole id.
// It ports upstream act.rs glob.
func decisionGlob(pattern, text string) bool {
	parts := strings.Split(pattern, "*")
	first := parts[0]
	tail, ok := strings.CutPrefix(text, first)
	if !ok {
		return false
	}
	rest := parts[1:]
	if len(rest) == 0 {
		return tail == ""
	}
	last := rest[len(rest)-1]
	for _, part := range rest[:len(rest)-1] {
		at := strings.Index(tail, part)
		if at < 0 {
			return false
		}
		tail = tail[at+len(part):]
	}
	return strings.HasSuffix(tail, last)
}

// decisionCountText names a number of things with the plural upstream writes.
func decisionCountText(n int, noun string) string {
	switch {
	case n == 1:
		return fmt.Sprintf("1 %s", noun)
	case noun == "family":
		return fmt.Sprintf("%d families", n)
	default:
		return fmt.Sprintf("%d %ss", n, noun)
	}
}

// checkDecisionTarget refuses a target that is not a plain file inside the repository, or a
// file that does not exist yet under a folder of the repository. Links must stay inside after
// they are resolved; a broken link does not pass either. It ports upstream check_target.
func checkDecisionTarget(root, rel string) error {
	canonical, err := canonicalRepositoryRoot(root)
	if err != nil {
		return err
	}
	root = canonical
	dir := filepath.Join(root, "rust")
	if _, err := os.Lstat(dir); err == nil {
		info, statErr := os.Stat(dir)
		if statErr != nil || !info.IsDir() || !decisionStaysInside(root, "rust") {
			return fmt.Errorf("rust is a link that leaves the repository or not a folder: nothing is written")
		}
	}
	file := filepath.Join(root, filepath.FromSlash(rel))
	if _, err := os.Lstat(file); err == nil {
		info, statErr := os.Stat(file)
		if statErr != nil || !info.Mode().IsRegular() || !decisionStaysInside(root, rel) {
			return fmt.Errorf("%s is a link that leaves the repository or not a regular file: nothing is written", rel)
		}
	}
	return nil
}

// decisionStaysInside reports whether the resolved path rel is still under root.
func decisionStaysInside(root, rel string) bool {
	path := filepath.Join(root, filepath.FromSlash(rel))
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	inside, err := filepath.Rel(root, resolved)
	if err != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) || filepath.IsAbs(inside) {
		return false
	}
	return true
}

// decisionTempNames returns temporary names that cannot be guessed from the process alone: the
// process, the time in nanoseconds and a counter. It ports upstream temp_names.
func decisionTempNames(name string) []string {
	names := make([]string, 0, decisionTempTries)
	for i := 0; i < decisionTempTries; i++ {
		nanos := time.Now().UnixNano()
		if nanos < 0 {
			nanos = 0
		}
		n := decisionTempCounter.Add(1) - 1
		names = append(names, fmt.Sprintf(".%s.%d.%x.%d.tmp", name, os.Getpid(), uint64(nanos), n))
	}
	return names
}

// createDecisionTemp creates the first candidate that does not exist. O_EXCL with O_CREATE
// does not follow a link and fails if anything already has the name, so a planted link is never
// written through. It ports upstream create_temp.
func createDecisionTemp(dir string, candidates []string) (string, *os.File, error) {
	for _, candidate := range candidates {
		path := filepath.Join(dir, candidate)
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
		if err == nil {
			return path, file, nil
		}
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return "", nil, err
	}
	return "", nil, &os.PathError{Op: "create", Path: dir, Err: fs.ErrExist}
}

// writeDecisionAtomic writes text to rel entirely or not at all: a fresh temporary file in the
// same folder, synced, then renamed over the target. A link in place is replaced by a plain
// file, never followed. The temporary is removed if the write or rename fails. It ports
// upstream write.
func writeDecisionAtomic(root, rel, text string, names decisionTempNameFunc) error {
	target := filepath.Join(root, filepath.FromSlash(rel))
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("could not create %s: %w", dir, err)
	}
	temp, file, err := createDecisionTemp(dir, names(filepath.Base(target)))
	if err != nil {
		return fmt.Errorf("could not write %s: %w", rel, err)
	}
	_, writeErr := file.WriteString(text)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	_ = file.Close()
	if writeErr != nil {
		_ = os.Remove(temp)
		return fmt.Errorf("could not write %s: %w", rel, writeErr)
	}
	// The permissions of a plain file already there pass to the new one; a link gives none.
	if info, err := os.Lstat(target); err == nil && info.Mode().IsRegular() {
		_ = os.Chmod(temp, info.Mode())
	}
	if err := os.Rename(temp, target); err != nil {
		_ = os.Remove(temp)
		return fmt.Errorf("could not write %s: %w", rel, err)
	}
	return nil
}

// defaultDecisionTempNames returns the standard temporary candidates for a target name.
func defaultDecisionTempNames(name string) []string {
	return decisionTempNames(name)
}

// commitDecision writes the ADR journal and then the decisions text, after checking that both
// targets can be written. It ports upstream commit.
func commitDecision(root, id, adrText, decisionsText string) error {
	return commitDecisionWith(root, id, adrText, decisionsText, defaultDecisionTempNames)
}

// commitDecisionWith is commitDecision with injectable temporary names, so tests can force the
// second write to fail after the first has landed.
func commitDecisionWith(root, id, adrText, decisionsText string, names decisionTempNameFunc) error {
	if err := checkDecisionTarget(root, ADRFile); err != nil {
		return err
	}
	if err := checkDecisionTarget(root, DecisionFile); err != nil {
		return err
	}
	if err := writeDecisionAtomic(root, ADRFile, adrText, names); err != nil {
		return err
	}
	if err := writeDecisionAtomic(root, DecisionFile, decisionsText, names); err != nil {
		return fmt.Errorf(
			"%w\n%s was written to %s without its decision: remove that section, or run the command again (it takes the next number)",
			err, id, ADRFile)
	}
	return nil
}
