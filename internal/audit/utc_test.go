package audit

import "testing"

func TestUTC(t *testing.T) {
	if got := UTC(0); got != "1970-01-01T00:00:00Z" {
		t.Fatalf("got=%q", got)
	}
}

func TestCommitEmptyOnNonRepo(t *testing.T) {
	if Commit(t.TempDir()) != "" {
		t.Fatal("expected empty commit")
	}
}
