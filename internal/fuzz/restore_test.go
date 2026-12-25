package fuzz

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/harness"
)

func restoreFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"),
		[]byte(`{"unit":"src/a.ts","exports":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte("old recording\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func readRestoreFile(t *testing.T, dir, rel string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestRestorePointPutsRecordingBackAndRemovesNewFiles(t *testing.T) {
	dir := restoreFixture(t)
	answers := filepath.Join(dir, "work", "answers.jsonl")
	point, err := saveRestorePoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte("fuzz calls\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(answers, []byte("port answers\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := point.restore(); err != nil {
		t.Fatal(err)
	}
	if got := readRestoreFile(t, dir, "cases.jsonl"); got != "old recording\n" {
		t.Fatalf("cases.jsonl = %q, want the original recording", got)
	}
	if _, err := os.Stat(answers); !os.IsNotExist(err) {
		t.Fatalf("answers.jsonl still exists after restore: %v", err)
	}
	if _, err := os.Stat(restoreDir(dir)); !os.IsNotExist(err) {
		t.Fatalf("snapshot dir still exists after restore: %v", err)
	}
	if _, err := os.Stat(restoreFinished(dir)); !os.IsNotExist(err) {
		t.Fatalf("finished marker still exists after restore: %v", err)
	}
	// Restoring twice is a no-op: the guard is consumed once.
	if err := point.restore(); err != nil {
		t.Fatal(err)
	}
}

func TestRecoverInterruptedRestoresAnUnfinishedSnapshot(t *testing.T) {
	dir := restoreFixture(t)
	point, err := saveRestorePoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte("fuzz calls\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "work", "answers.jsonl"), []byte("port answers\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Simulate a killed process: the guard is never restored. The disk copy
	// stays unmarked, as the deleted process would have left it.
	_ = point
	msg, err := RecoverInterrupted(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "restored cases.jsonl") {
		t.Fatalf("recovery message = %q, want a restored notice", msg)
	}
	if got := readRestoreFile(t, dir, "cases.jsonl"); got != "old recording\n" {
		t.Fatalf("cases.jsonl = %q, want the original recording", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "work", "answers.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("answers.jsonl still exists after recovery: %v", err)
	}
	if _, err := os.Stat(restoreDir(dir)); !os.IsNotExist(err) {
		t.Fatalf("snapshot dir still exists after recovery: %v", err)
	}
	if msg, err := RecoverInterrupted(dir); err != nil || msg != "" {
		t.Fatalf("second recovery = %q, %v; want nothing to do", msg, err)
	}
}

func TestRecoverInterruptedWaitsForNoLiveRun(t *testing.T) {
	dir := restoreFixture(t)
	if _, err := saveRestorePoint(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte("live round\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	unlock, err := harness.LockRecording(dir)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := RecoverInterrupted(dir)
	if err != nil || msg != "" {
		t.Fatalf("recovery while locked = %q, %v; want nothing done", msg, err)
	}
	if got := readRestoreFile(t, dir, "cases.jsonl"); got != "live round\n" {
		t.Fatalf("live recording was changed to %q", got)
	}
	unlock()
	msg, err = RecoverInterrupted(dir)
	if err != nil || !strings.Contains(msg, "restored") {
		t.Fatalf("recovery after unlock = %q, %v; want restored", msg, err)
	}
	if got := readRestoreFile(t, dir, "cases.jsonl"); got != "old recording\n" {
		t.Fatalf("cases.jsonl = %q, want the original recording", got)
	}
}

func TestAnUnfinishedSnapshotBlocksANewSaveUntilRecovered(t *testing.T) {
	dir := restoreFixture(t)
	if _, err := saveRestorePoint(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := saveRestorePoint(dir); err == nil || !strings.Contains(err.Error(), "recover") {
		t.Fatalf("second save error = %v, want a recover-first error", err)
	}
	if _, err := RecoverInterrupted(dir); err != nil {
		t.Fatal(err)
	}
	point, err := saveRestorePoint(dir)
	if err != nil {
		t.Fatalf("save after recovery: %v", err)
	}
	if err := point.restore(); err != nil {
		t.Fatal(err)
	}
}

func TestFinishedSnapshotIsLeftOutOfTheRecording(t *testing.T) {
	dir := restoreFixture(t)
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte("kept by the finished round\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(restoreDir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(restoreDir(dir), "present.txt"), []byte("cases.jsonl"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(restoreDir(dir), "cases.jsonl"), []byte("older copy\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(restoreFinished(dir), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	msg, err := putBackLocked(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "left cases.jsonl") {
		t.Fatalf("message = %q, want a leave-as-is notice", msg)
	}
	if got := readRestoreFile(t, dir, "cases.jsonl"); got != "kept by the finished round\n" {
		t.Fatalf("cases.jsonl = %q, a finished round's copy was put back", got)
	}
}

func TestBadRestoreListLeavesTheOnlyCopyAlone(t *testing.T) {
	dir := restoreFixture(t)
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte("current recording\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(restoreDir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(restoreDir(dir), "present.txt"),
		[]byte("cases.jsonl\nnot-a-round-file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(restoreDir(dir), "cases.jsonl"), []byte("older copy\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := putBackLocked(dir); err == nil || !strings.Contains(err.Error(), "invalid restore list") {
		t.Fatalf("putBackLocked error = %v, want invalid restore list", err)
	}
	if got := readRestoreFile(t, dir, "cases.jsonl"); got != "current recording\n" {
		t.Fatalf("cases.jsonl = %q, want the current recording left alone", got)
	}
	if _, err := os.Stat(filepath.Join(restoreDir(dir), "cases.jsonl")); err != nil {
		t.Fatalf("snapshot copy was discarded: %v", err)
	}
}

func TestUnreadableRestoreListKeepsTheSnapshot(t *testing.T) {
	dir := restoreFixture(t)
	if err := os.MkdirAll(filepath.Join(restoreDir(dir), "present.txt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := putBackLocked(dir); err == nil {
		t.Fatal("putBackLocked succeeded with a directory as present.txt")
	}
	if _, err := os.Stat(restoreDir(dir)); err != nil {
		t.Fatalf("snapshot was discarded after an unreadable list: %v", err)
	}
}

func TestEmptyRestoreListRemovesFilesCreatedByTheRound(t *testing.T) {
	dir := restoreFixture(t)
	if err := os.MkdirAll(restoreDir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(restoreDir(dir), "present.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "work", "answers.jsonl"), []byte("new answers\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if msg, err := putBackLocked(dir); err != nil || !strings.Contains(msg, "restored") {
		t.Fatalf("putBackLocked = %q, %v; want restored", msg, err)
	}
	for _, rel := range []string{"cases.jsonl", "work/answers.jsonl"} {
		if _, err := os.Stat(filepath.Join(dir, rel)); !os.IsNotExist(err) {
			t.Fatalf("%s still exists: %v", rel, err)
		}
	}
}

func TestMissingRestoreListRemovesAnIncompleteCopyOnly(t *testing.T) {
	dir := restoreFixture(t)
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte("untouched recording\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(restoreDir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if msg, err := putBackLocked(dir); err != nil || msg != "" {
		t.Fatalf("putBackLocked = %q, %v; want nothing to do", msg, err)
	}
	if got := readRestoreFile(t, dir, "cases.jsonl"); got != "untouched recording\n" {
		t.Fatalf("cases.jsonl = %q, want it untouched", got)
	}
	if _, err := os.Stat(restoreDir(dir)); !os.IsNotExist(err) {
		t.Fatalf("incomplete snapshot still exists: %v", err)
	}
}

func TestNonFileFinishedMarkerIsRejected(t *testing.T) {
	dir := restoreFixture(t)
	if err := os.MkdirAll(restoreDir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(restoreFinished(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := putBackLocked(dir); err == nil || !strings.Contains(err.Error(), "invalid restore marker") {
		t.Fatalf("putBackLocked error = %v, want invalid restore marker", err)
	}
}

func TestRunWaitsForTheRecordingLock(t *testing.T) {
	dir := restoreFixture(t)
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte("{\"fn\":\"f\",\"args\":[],\"ok\":1}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	unlock, err := harness.LockRecording(dir)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := Run(Options{CrateDir: dir})
		done <- err
	}()
	select {
	case err := <-done:
		unlock()
		t.Fatalf("Run finished while the recording lock was held: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	unlock()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not continue after the recording lock was released")
	}
}

func TestRunRecoversAnInterruptedRecordingBeforeReadingIt(t *testing.T) {
	dir := restoreFixture(t)
	recording := "{\"fn\":\"f\",\"args\":[],\"ok\":1}\n"
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte(recording), 0o644); err != nil {
		t.Fatal(err)
	}
	// A round was killed after putting its fuzz calls into cases.jsonl.
	if err := os.MkdirAll(restoreDir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(restoreDir(dir), "present.txt"), []byte("cases.jsonl"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(restoreDir(dir), "cases.jsonl"), []byte(recording), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte("not a case line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Run(Options{CrateDir: dir})
	if err == nil || !strings.Contains(err.Error(), "nothing to fuzz") {
		t.Fatalf("Run error = %v, want the recovered recording to parse and the empty manifest to stop it", err)
	}
	if got := readRestoreFile(t, dir, "cases.jsonl"); got != recording {
		t.Fatalf("cases.jsonl = %q, want %q", got, recording)
	}
}

func TestRunHoldingLockUsesTheCallersRecordingLock(t *testing.T) {
	dir := restoreFixture(t)
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte("{\"fn\":\"f\",\"args\":[],\"ok\":1}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	unlock, err := harness.LockRecording(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	done := make(chan error, 1)
	go func() {
		_, err := RunHoldingLock(Options{CrateDir: dir})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "nothing to fuzz") {
			t.Fatalf("RunHoldingLock error = %v, want the empty-manifest stop without waiting for its own lock", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunHoldingLock waited for a lock its caller already held")
	}
}
