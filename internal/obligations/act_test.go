package obligations

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDecisionGlobMatchesWholeIDsOnly(t *testing.T) {
	for _, test := range []struct {
		pattern string
		text    string
		want    bool
	}{
		{"export:*", "export:a.ts#f", true},
		{"*", "anything", true},
		{"export:a.ts#f", "export:a.ts#f", true},
		{"export:a.ts#f", "export:a.ts#fg", false},
		{"*#f", "export:a.ts#f", true},
		{"*#f", "export:a.ts#fg", false},
		{"flag:*/--x*", "flag:a.ts#run/--xy", true},
		{"flag:*/--x*", "flag:a.ts#run/--y", false},
		{"a*b*c", "aXbYc", true},
		{"a*b*c", "aXcYb", false},
		// The pieces do not overlap: `ab*ba` needs four characters.
		{"ab*ba", "aba", false},
		{"ab*ba", "abba", true},
	} {
		if got := decisionGlob(test.pattern, test.text); got != test.want {
			t.Errorf("decisionGlob(%q, %q)=%v want %v", test.pattern, test.text, got, test.want)
		}
	}
}

func TestDecisionCountTextUsesUpstreamPlurals(t *testing.T) {
	for _, test := range []struct {
		n    int
		noun string
		want string
	}{
		{1, "obligation", "1 obligation"},
		{3, "obligation", "3 obligations"},
		{1, "family", "1 family"},
		{2, "family", "2 families"},
	} {
		if got := decisionCountText(test.n, test.noun); got != test.want {
			t.Errorf("decisionCountText(%d, %q)=%q want %q", test.n, test.noun, got, test.want)
		}
	}
}

func TestDecisionTempNamesDifferAndAreNotJustThePID(t *testing.T) {
	names := decisionTempNames("a.toml")
	if len(names) != decisionTempTries {
		t.Fatalf("got %d names, want %d", len(names), decisionTempTries)
	}
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			t.Fatalf("duplicate temporary name %q in %#v", name, names)
		}
		seen[name] = true
	}
	byPID := ".a.toml." + strconv.Itoa(os.Getpid()) + ".tmp"
	if seen[byPID] {
		t.Fatalf("guessable name %q in %#v", byPID, names)
	}
}

func TestCreateDecisionTempSkipsTakenNamesAndNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".a.tmp"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".b.tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	path, file, err := createDecisionTemp(dir, []string{".a.tmp", ".b.tmp", ".c.tmp"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("new"); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if filepath.Base(path) != ".c.tmp" {
		t.Fatalf("created %s want .c.tmp", path)
	}
	got, err := os.ReadFile(filepath.Join(dir, ".a.tmp"))
	if err != nil || string(got) != "mine" {
		t.Fatalf(".a.tmp=%q err=%v, want untouched mine", got, err)
	}
	if _, _, err := createDecisionTemp(dir, []string{".a.tmp", ".b.tmp"}); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("all taken error=%v, want ErrExist", err)
	}
	got, err = os.ReadFile(filepath.Join(dir, ".a.tmp"))
	if err != nil || string(got) != "mine" {
		t.Fatalf("after failed create .a.tmp=%q err=%v, want untouched mine", got, err)
	}
}

func TestDecisionAtomicWriteSkipsPlantedTemporaryLinks(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("symbolic links need extra privileges on Windows")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "rust")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	victim := filepath.Join(outside, "victim.txt")
	if err := os.WriteFile(victim, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(dir, ".a.tmp")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "missing.txt"), filepath.Join(dir, ".b.tmp")); err != nil {
		t.Fatal(err)
	}
	names := func(string) []string { return []string{".a.tmp", ".b.tmp", ".c.tmp"} }
	if err := writeDecisionAtomic(root, "rust/t.toml", "x = 1\n", names); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, "rust", "t.toml"))
	if err != nil || string(got) != "x = 1\n" {
		t.Fatalf("target=%q err=%v", got, err)
	}
	got, err = os.ReadFile(victim)
	if err != nil || string(got) != "keep" {
		t.Fatalf("outside victim=%q err=%v, want keep", got, err)
	}
	if _, err := os.Lstat(filepath.Join(outside, "missing.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("broken symlink target was created: err=%v", err)
	}
	if info, err := os.Lstat(filepath.Join(dir, ".a.tmp")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("planted link was replaced: info=%v err=%v", info, err)
	}

	// With only a planted link available, the write fails rather than following it.
	onlyLink := func(string) []string { return []string{".a.tmp"} }
	err = writeDecisionAtomic(root, "rust/other.toml", "x = 2\n", onlyLink)
	if err == nil || !strings.Contains(err.Error(), "could not write rust/other.toml") {
		t.Fatalf("planted link error=%v", err)
	}
	got, err = os.ReadFile(victim)
	if err != nil || string(got) != "keep" {
		t.Fatalf("outside victim after refused write=%q err=%v, want keep", got, err)
	}
	if _, err := os.Lstat(filepath.Join(root, "rust", "other.toml")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("target exists after refused write: err=%v", err)
	}
}

func TestDecisionAtomicWriteCleansTemporaryAfterRenameFailure(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "rust", "t.toml")
	if err := os.MkdirAll(filepath.Join(target, "inside"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := writeDecisionAtomic(root, "rust/t.toml", "x = 1\n", defaultDecisionTempNames)
	if err == nil || !strings.Contains(err.Error(), "could not write rust/t.toml") {
		t.Fatalf("rename error=%v", err)
	}
	entries, err := os.ReadDir(filepath.Join(root, "rust"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "t.toml" {
		t.Fatalf("rust entries=%v, want only t.toml", entries)
	}
}

func TestCommitDecisionReportsADRLeftWithoutItsDecision(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "rust", ".blocked.tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	names := func(name string) []string {
		if strings.HasSuffix(name, ".toml") {
			return []string{".blocked.tmp"}
		}
		return decisionTempNames(name)
	}
	err := commitDecisionWith(root, "ADR-005", "# Decisions\n", "waive = 1\n", names)
	if err == nil {
		t.Fatal("commit unexpectedly succeeded")
	}
	if !strings.Contains(err.Error(), "ADR-005 was written to rust/DECISIONS.md without its decision") {
		t.Fatalf("error=%v", err)
	}
	got, readErr := os.ReadFile(filepath.Join(root, filepath.FromSlash(ADRFile)))
	if readErr != nil || string(got) != "# Decisions\n" {
		t.Fatalf("ADR=%q err=%v", got, readErr)
	}
	if _, statErr := os.Lstat(filepath.Join(root, filepath.FromSlash(DecisionFile))); !errors.Is(statErr, fs.ErrNotExist) {
		t.Fatalf("decisions file exists after failed write: err=%v", statErr)
	}
}

func TestDecisionLockSerializesWriters(t *testing.T) {
	root := t.TempDir()
	canonical, release, err := lockDecisions(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(canonical, filepath.FromSlash(DecisionLockFile))); err != nil {
		t.Fatalf("lock file was not created: %v", err)
	}
	var attempted atomic.Bool
	done := make(chan error, 1)
	go func() {
		attempted.Store(true)
		_, secondRelease, err := lockDecisions(root)
		if err != nil {
			done <- err
			return
		}
		done <- secondRelease()
	}()
	deadline := time.Now().Add(2 * time.Second)
	for !attempted.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !attempted.Load() {
		_ = release()
		t.Fatal("second writer did not start")
	}
	select {
	case err := <-done:
		_ = release()
		t.Fatalf("second writer acquired the lock before release: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("second writer failed after release: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("second writer did not acquire the lock after release")
	}
}

func TestDecisionTargetsRejectLinksLeavingRepository(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "outside.toml")
	if err := os.WriteFile(outsideFile, []byte("x = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rustDir := filepath.Join(root, "rust")
	if os.PathSeparator != '\\' {
		if err := os.Symlink(outside, rustDir); err != nil {
			t.Fatal(err)
		}
		if err := checkDecisionTarget(root, DecisionFile); err == nil ||
			!strings.Contains(err.Error(), "rust is a link that leaves the repository") {
			t.Fatalf("escaping rust directory error=%v", err)
		}
		if err := os.Remove(rustDir); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(rustDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if os.PathSeparator != '\\' {
		target := filepath.Join(root, filepath.FromSlash(DecisionFile))
		if err := os.Symlink(outsideFile, target); err != nil {
			t.Fatal(err)
		}
		if err := checkDecisionTarget(root, DecisionFile); err == nil ||
			!strings.Contains(err.Error(), DecisionFile+" is a link that leaves the repository") {
			t.Fatalf("escaping decisions file error=%v", err)
		}
		if err := os.Remove(target); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(outside, "missing"), target); err != nil {
			t.Fatal(err)
		}
		if err := checkDecisionTarget(root, DecisionFile); err == nil ||
			!strings.Contains(err.Error(), DecisionFile+" is a link that leaves the repository") {
			t.Fatalf("broken decisions link error=%v", err)
		}
		if err := os.Remove(target); err != nil {
			t.Fatal(err)
		}
		lockOutside := filepath.Join(outside, "locked")
		if err := os.WriteFile(lockOutside, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		lockPath := filepath.Join(root, filepath.FromSlash(DecisionLockFile))
		if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(lockOutside, lockPath); err != nil {
			t.Fatal(err)
		}
		if _, _, err := lockDecisions(root); err == nil ||
			!strings.Contains(err.Error(), DecisionLockFile+" is a link that leaves the repository") {
			t.Fatalf("escaping lock link error=%v", err)
		}
	}
}

func TestDecisionAtomicWriteReplacesPlainLinkWithoutFollowingIt(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("symbolic links need extra privileges on Windows")
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "rust"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	victim := filepath.Join(outside, "victim.txt")
	if err := os.WriteFile(victim, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "rust", "t.toml")
	if err := os.Symlink(victim, target); err != nil {
		t.Fatal(err)
	}
	if err := writeDecisionAtomic(root, "rust/t.toml", "x = 1\n", defaultDecisionTempNames); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "x = 1\n" {
		t.Fatalf("target=%q err=%v", got, err)
	}
	if info, err := os.Lstat(target); err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("target was not replaced by a plain file: info=%v err=%v", info, err)
	}
	got, err = os.ReadFile(victim)
	if err != nil || string(got) != "keep" {
		t.Fatalf("outside victim=%q err=%v, want keep", got, err)
	}
}

func TestCommitDecisionWritesBothTargets(t *testing.T) {
	root := t.TempDir()
	journal := "# Decisions\n\n## ADR-005: Waive one obligation\nContext: `export:a.go#F`\n"
	decisions := "[[waive]]\nitems = [\"export:a.go#F\"]\n"
	if err := commitDecision(root, "ADR-005", journal, decisions); err != nil {
		t.Fatal(err)
	}
	gotJournal, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(ADRFile)))
	if err != nil || string(gotJournal) != journal {
		t.Fatalf("journal=%q err=%v", gotJournal, err)
	}
	gotDecisions, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(DecisionFile)))
	if err != nil || string(gotDecisions) != decisions {
		t.Fatalf("decisions=%q err=%v", gotDecisions, err)
	}
	entries, err := os.ReadDir(filepath.Join(root, "rust"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("rust entries=%v, want only the journal and decisions files", entries)
	}
}
