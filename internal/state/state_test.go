package state

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveLoadStamp(t *testing.T) {
	dir := t.TempDir()
	st := NewStamp("abc", "gate")
	if st.Schema != "golang-anything/gate@1" || st.At == "" {
		t.Fatalf("stamp=%+v", st)
	}
	if !Save(dir, LastGate, st) {
		t.Fatal("save failed")
	}
	var got Stamp
	if err := Load(dir, LastGate, &got); err != nil || got.Port != "abc" {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, LastGate)); err != nil {
		t.Fatal(err)
	}
}
