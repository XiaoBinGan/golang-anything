package audit

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestUTC(t *testing.T) {
	cases := []struct {
		secs uint64
		want string
	}{
		{0, "1970-01-01T00:00:00Z"},
		{951_782_400, "2000-02-29T00:00:00Z"},
		{1_700_000_000, "2023-11-14T22:13:20Z"},
		{4_107_542_399, "2100-02-28T23:59:59Z"},
	}
	for _, c := range cases {
		if got := UTC(c.secs); got != c.want {
			t.Fatalf("UTC(%d) = %q, want %q", c.secs, got, c.want)
		}
	}
}

func TestCommitEmptyOnNonRepo(t *testing.T) {
	if Commit(t.TempDir()) != "" {
		t.Fatal("expected empty commit")
	}
}

func TestCommitIsTheFullHeadSHA(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=agent", "GIT_AUTHOR_EMAIL=agent@local",
			"GIT_COMMITTER_NAME=agent", "GIT_COMMITTER_EMAIL=agent@local")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	run("init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "file.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "file.txt")
	run("commit", "-qm", "one")
	want, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	got := Commit(dir)
	if got != strings.TrimSpace(string(want)) {
		t.Fatalf("Commit = %q, want %q", got, strings.TrimSpace(string(want)))
	}
	if len(got) != 40 {
		t.Fatalf("Commit length = %d, want 40", len(got))
	}
}
