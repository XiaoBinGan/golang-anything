package fuzz

import "github.com/XiaoBinGan/golang-anything/internal/restore"

// The recording restore point lives in internal/restore, a leaf package:
// recording.Verify and cases.MinimizeCrate recover an interrupted round too,
// and importing fuzz for that would make a cycle through cases. These wrappers
// keep the fuzz package's existing names and behavior.

type restorePoint struct {
	point *restore.Point
}

func restoreDir(crateDir string) string {
	return restore.Dir(crateDir)
}

func restoreFinished(crateDir string) string {
	return restore.Finished(crateDir)
}

func saveRestorePoint(crateDir string) (*restorePoint, error) {
	point, err := restore.SavePoint(crateDir)
	if err != nil {
		return nil, err
	}
	return &restorePoint{point: point}, nil
}

func (p *restorePoint) restore() error {
	if p == nil || p.point == nil {
		return nil
	}
	point := p.point
	p.point = nil
	return point.Restore()
}

func putBackLocked(crateDir string) (string, error) {
	return restore.PutBackLocked(crateDir)
}

// RecoverInterrupted puts back what an interrupted fuzz round left in the
// recording. It does nothing while a live run holds the recording lock.
func RecoverInterrupted(crateDir string) (string, error) {
	return restore.RecoverInterrupted(crateDir)
}
