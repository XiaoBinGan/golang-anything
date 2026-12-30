package app

import (
	"fmt"
	"os"
	"path/filepath"
)

// recordingPublish is one transaction over the files an app recording owns.
// Regular files and removed files are committed together with an optional
// replacement directory (the fresh snapshot). A failed commit restores every
// target it moved, so the previous recording stays usable.
type recordingPublish struct {
	dir         string
	files       map[string][]byte
	remove      []string
	removeDir   string
	dirReplace  string
	dirContents string
}

func (p *recordingPublish) commit() error {
	stage, err := os.MkdirTemp(p.dir, ".record-stage-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	backup, err := os.MkdirTemp(p.dir, ".record-backup-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(backup)

	type step struct {
		target  string
		stage   string
		backup  string
		install bool
		isDir   bool
	}
	var steps []step
	for name, body := range p.files {
		staged := filepath.Join(stage, "f-"+name)
		if err := os.WriteFile(staged, body, 0o644); err != nil {
			return fmt.Errorf("writing %s: %w", filepath.Join(p.dir, name), err)
		}
		steps = append(steps, step{target: filepath.Join(p.dir, name), stage: staged, install: true})
	}
	for _, name := range p.remove {
		steps = append(steps, step{target: filepath.Join(p.dir, name)})
	}
	if p.removeDir != "" {
		steps = append(steps, step{target: filepath.Join(p.dir, p.removeDir), isDir: true})
	}
	if p.dirReplace != "" {
		staged := filepath.Join(stage, "d-"+filepath.Base(p.dirReplace))
		if err := copyHTTPRecordTree(p.dirContents, staged, 0); err != nil {
			return err
		}
		steps = append(steps, step{target: filepath.Join(p.dir, p.dirReplace), stage: staged, install: true, isDir: true})
	}

	// Preflight before moving anything. Existing regular files must still be
	// writable (a read-only recording file is a failed write, not a rename),
	// and a directory where a file belongs is the same failure.
	for i := range steps {
		steps[i].backup = filepath.Join(backup, fmt.Sprintf("b-%d", i))
		info, err := os.Lstat(steps[i].target)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		if steps[i].isDir {
			if !info.IsDir() {
				return fmt.Errorf("replacing %s: it is not a folder", steps[i].target)
			}
			continue
		}
		if info.IsDir() {
			return fmt.Errorf("writing %s: it is a directory", steps[i].target)
		}
		if info.Mode().IsRegular() {
			file, err := os.OpenFile(steps[i].target, os.O_WRONLY, 0)
			if err != nil {
				return fmt.Errorf("writing %s: %w", steps[i].target, err)
			}
			_ = file.Close()
		}
	}

	committed := 0
	rollback := func() {
		for i := committed - 1; i >= 0; i-- {
			step := steps[i]
			_ = os.RemoveAll(step.target)
			if _, err := os.Lstat(step.backup); err == nil {
				_ = os.Rename(step.backup, step.target)
			}
		}
	}
	for i := range steps {
		step := &steps[i]
		if _, err := os.Lstat(step.target); err == nil {
			if err := os.Rename(step.target, step.backup); err != nil {
				rollback()
				return err
			}
		}
		if step.install {
			if err := os.Rename(step.stage, step.target); err != nil {
				// Put this target's own backup back before unwinding earlier steps.
				if _, statErr := os.Lstat(step.backup); statErr == nil {
					_ = os.Rename(step.backup, step.target)
				}
				rollback()
				return err
			}
		}
		committed++
	}
	return nil
}
