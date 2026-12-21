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

func TestGeneratorMulberry32(t *testing.T) {
	g := &Generator{Seed: 7}
	got := []uint32{g.NextU32(), g.NextU32(), g.NextU32()}
	want := []uint32{0, 0, 0}
	// independently computed with the documented wrapping formula
	var state uint32 = 7
	for i := range want {
		state += 0x6D2B79F5
		x := (state ^ (state >> 15)) * (state | 1)
		x ^= x + (x^(x>>7))*(x|61)
		want[i] = x ^ x>>14
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("got=%v want=%v", got, want)
		}
	}
}
