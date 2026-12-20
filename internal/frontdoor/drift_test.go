package frontdoor

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDrift(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	bin := filepath.Join(dir, "go-app")
	for _, p := range []string{src, bin} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-time.Hour)
	now := time.Now()
	_ = os.Chtimes(bin, old, old)
	_ = os.Chtimes(src, now, now)
	d, err := Drift(dir, bin)
	if err != nil || !d.Stale {
		t.Fatalf("drift=%+v err=%v", d, err)
	}
}
