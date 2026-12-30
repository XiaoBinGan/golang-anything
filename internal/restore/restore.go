package restore

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The copy of a round's recording files, under the crate's state folder, and
// the list of which were present. The marker sits beside the copy, not in it:
// a round that ended writes the marker before deleting its copy. A copy it
// could not delete (a read-only folder, an immutable file, a read-only volume)
// is left with the marker next to it, and recovery discards that copy instead
// of putting it back over what the finished round kept.
const (
	fuzzStateDir        = ".golang-anything"
	restoreDirName      = "fuzz-restore"
	restoreListName     = "present.txt"
	restoreFinishedName = "fuzz-restore-finished"
)

// roundFiles are the files a fuzz round overwrites and puts back: the
// recording and the port driver's answers. Scratch inputs are rewritten on
// every round and do not need a copy.
func roundFiles(crateDir string) []string {
	return []string{
		filepath.Join(crateDir, "cases.jsonl"),
		filepath.Join(crateDir, "work", "answers.jsonl"),
	}
}

func restoreDir(crateDir string) string {
	return filepath.Join(crateDir, fuzzStateDir, restoreDirName)
}

func restoreFinished(crateDir string) string {
	return filepath.Join(crateDir, fuzzStateDir, restoreFinishedName)
}

// Dir is the folder where an interrupted round keeps its copy.
func Dir(crateDir string) string { return restoreDir(crateDir) }

// Finished is the marker beside a copy that a finished round could not delete.
func Finished(crateDir string) string { return restoreFinished(crateDir) }

func removeIfExists(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// isFinished reports whether the marker exists. A marker that is not a
// regular file cannot have been written by this package, so it is rejected.
func isFinished(path string) (bool, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("invalid restore marker %s", path)
	}
	return true, nil
}

// optionalRead ignores only an absent file. A failed read is not evidence
// that a recording did not exist.
func optionalRead(path string) ([]byte, bool, error) {
	raw, err := os.ReadFile(path)
	if err == nil {
		return raw, true, nil
	}
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	return nil, false, err
}

type savedFile struct {
	path    string
	present bool
	data    []byte
}

// Point is the in-memory copy every round keeps, plus, for a top-level round,
// the disk copy the next reader can recover after interruption. A drop without
// an explicit Restore is handled by the caller's deferred restore; a failed
// restore leaves the disk copy unmarked for the next reader.
type Point struct {
	crateDir string
	files    []savedFile
	snapshot bool
}

func nestedPoint(crateDir string) (*Point, error) {
	point := &Point{crateDir: crateDir}
	for _, path := range roundFiles(crateDir) {
		raw, present, err := optionalRead(path)
		if err != nil {
			return nil, fmt.Errorf("saving %s: %w", path, err)
		}
		point.files = append(point.files, savedFile{path: path, present: present, data: raw})
	}
	return point, nil
}

// SavePoint snapshots the recording before a round writes fresh calls
// into it. A snapshot without a finished marker belongs to an interrupted run
// and must be recovered before a new snapshot may replace it.
func SavePoint(crateDir string) (*Point, error) {
	dir := restoreDir(crateDir)
	finished := restoreFinished(crateDir)
	if _, err := os.Stat(dir); err == nil {
		done, err := isFinished(finished)
		if err != nil {
			return nil, err
		}
		if !done {
			return nil, fmt.Errorf("recover %s before starting another round", dir)
		}
		if err := os.RemoveAll(dir); err != nil {
			return nil, fmt.Errorf("removing the previous snapshot %s: %w", dir, err)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if err := removeIfExists(finished); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	var present []string
	for _, path := range roundFiles(crateDir) {
		if _, err := os.Stat(path); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		name := filepath.Base(path)
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0o644); err != nil {
			return nil, err
		}
		present = append(present, name)
	}
	listTmp := filepath.Join(dir, restoreListName+".tmp")
	if err := os.WriteFile(listTmp, []byte(strings.Join(present, "\n")), 0o644); err != nil {
		return nil, err
	}
	if err := os.Rename(listTmp, filepath.Join(dir, restoreListName)); err != nil {
		return nil, err
	}
	point, err := nestedPoint(crateDir)
	if err != nil {
		// Leave the unmarked snapshot for recovery: a later reader can put the
		// files back, as it can after an interrupted process.
		return nil, err
	}
	point.snapshot = true
	return point, nil
}

// Restore consumes the guard once. An error leaves the disk copy unmarked and
// intact for the next reader, even if some files were already restored.
func (p *Point) Restore() error {
	snapshot := p.snapshot
	p.snapshot = false
	err := p.rewind()
	p.files = nil
	if err != nil {
		return err
	}
	if snapshot {
		return retireSnapshot(p.crateDir)
	}
	return nil
}

func (p *Point) rewind() error {
	for _, saved := range p.files {
		if saved.present {
			if err := writeWholeFile(saved.path, saved.data); err != nil {
				return fmt.Errorf("restoring %s: %w", saved.path, err)
			}
			continue
		}
		if err := os.Remove(saved.path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("restoring %s: %w", saved.path, err)
		}
	}
	return nil
}

func retireSnapshot(crateDir string) error {
	finished := restoreFinished(crateDir)
	file, err := os.OpenFile(finished, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("marking the restored snapshot %s: %w", finished, err)
	}
	_ = file.Close()
	if err := os.RemoveAll(restoreDir(crateDir)); err == nil {
		_ = os.Remove(finished)
	}
	return nil
}

// textLines mirrors Rust's str::lines for the presence list: no line for an
// empty file, CRLF stripped, and a final newline that does not make an empty
// name.
func textLines(text string) []string {
	if text == "" {
		return nil
	}
	text = strings.TrimSuffix(text, "\n")
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	return lines
}

// putBackLocked puts the files of an interrupted round back from its copy.
// The caller holds the recording lock.
func PutBackLocked(crateDir string) (string, error) {
	dir := restoreDir(crateDir)
	finished := restoreFinished(crateDir)
	if _, err := os.Stat(dir); err != nil {
		if !os.IsNotExist(err) {
			return "", err
		}
		// A marker of a copy this crate no longer has says nothing about the
		// next copy.
		_ = os.Remove(finished)
		return "", nil
	}
	done, err := isFinished(finished)
	if err != nil {
		return "", err
	}
	if done {
		// The round that made this copy ended: it put the recording back and
		// what it kept is there now. The copy only outlived the run because it
		// could not be deleted, so putting it back would undo what was kept.
		// The marker stays for as long as the copy does.
		if err := os.RemoveAll(dir); err == nil {
			_ = os.Remove(finished)
		}
		return fmt.Sprintf("left cases.jsonl and its lists as they are: %s is the copy of a `fuzz`, `held-out` or state exploration run that finished and could not delete it, and putting it back would undo what that run kept", dir), nil
	}
	rawList, present, err := optionalRead(filepath.Join(dir, restoreListName))
	if err != nil {
		return "", err
	}
	if !present {
		// The copy was still being made, so the recording was not touched yet.
		if err := os.RemoveAll(dir); err != nil {
			return "", err
		}
		_ = os.Remove(finished)
		return "", nil
	}
	paths := roundFiles(crateDir)
	known := make(map[string]bool, len(paths))
	for _, path := range paths {
		known[filepath.Base(path)] = true
	}
	listed := make(map[string]bool)
	for _, name := range textLines(string(rawList)) {
		if !known[name] {
			return "", fmt.Errorf("invalid restore list in %s", dir)
		}
		listed[name] = true
	}
	for _, path := range paths {
		name := filepath.Base(path)
		if listed[name] {
			raw, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				return "", err
			}
			if err := writeWholeFile(path, raw); err != nil {
				return "", err
			}
			continue
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return "", err
		}
	}
	if err := retireSnapshot(crateDir); err != nil {
		return "", err
	}
	return fmt.Sprintf("restored cases.jsonl and its lists from the copy an interrupted `fuzz`, `held-out` or state exploration left in %s", dir), nil
}

// RecoverInterrupted puts back what an interrupted fuzz round left in the
// recording. It does nothing while a live run holds the recording lock.
// Commands that read the recording more than once should call it first.
func RecoverInterrupted(crateDir string) (string, error) {
	dir, err := filepath.Abs(crateDir)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(restoreDir(dir)); err != nil {
		if os.IsNotExist(err) {
			// The marker of a copy that is gone says nothing about the next
			// round. A finished round normally removes it with its copy; clean
			// a leftover here even when there is nothing to restore.
			finished := restoreFinished(dir)
			done, markerErr := isFinished(finished)
			if markerErr != nil {
				return "", markerErr
			}
			if done {
				if removeErr := os.Remove(finished); removeErr != nil && !os.IsNotExist(removeErr) {
					return "", removeErr
				}
			}
			return "", nil
		}
		return "", err
	}
	unlock, taken, err := tryLockRecovery(dir)
	if err != nil || !taken {
		return "", err
	}
	defer unlock()
	return PutBackLocked(dir)
}
