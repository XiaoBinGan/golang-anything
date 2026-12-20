package result

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestPointerAndSlice(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "r.json"), []byte(`{"items":[{"x":1},{"x":2},{"x":3}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	v, err := LoadFrom(dir, "r")
	if err != nil {
		t.Fatal(err)
	}
	got, err := Pointer(v, "/items/1/x")
	if err != nil || fmt.Sprint(got) != "2" {
		t.Fatalf("got=%v err=%v", got, err)
	}
	arr, _ := Pointer(v, "/items")
	if s := Slice(arr, 1, 1); len(s.([]any)) != 1 || fmt.Sprint(s.([]any)[0].(map[string]any)["x"]) != "2" {
		t.Fatalf("slice=%v", s)
	}
}
