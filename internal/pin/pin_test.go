package pin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadSaveApply(t *testing.T) {
	dir := t.TempDir()
	p, err := Load(dir)
	if err != nil || p != nil {
		t.Fatalf("missing p=%v err=%v", p, err)
	}
	if Supported("python", "ffi") != true || Supported("typescript", "napi") != true || Supported("typescript", "ffi") != false {
		t.Fatal("supported")
	}
	if err := Save(dir, Default()); err != nil {
		t.Fatal(err)
	}
	p, err = Load(dir)
	if err != nil || p.NowMS != 1_700_000_000_000 || p.Seed != 1 {
		t.Fatalf("p=%v err=%v", p, err)
	}
	env := ApplyEnviron([]string{"PATH=/bin", NowMS + "=old", Seed + "=old", Case + "=4"}, p)
	joined := strings.Join(env, "\n")
	if strings.Contains(joined, "old") || strings.Contains(joined, Case+"=") || !strings.Contains(joined, NowMS+"=1700000000000") {
		t.Fatalf("env=%v", env)
	}
	if err := os.WriteFile(filepath.Join(dir, File), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("invalid json accepted")
	}
	if err := Disable(dir); err != nil {
		t.Fatal(err)
	}
}
