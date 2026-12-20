package result

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
	s, err := Slice(arr, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if ss := s.([]any); len(ss) != 1 || fmt.Sprint(ss[0].(map[string]any)["x"]) != "2" {
		t.Fatalf("slice=%v", ss)
	}
}

func TestLoadFromRejectsUnsafeIDs(t *testing.T) {
	dir := t.TempDir()
	parent := t.TempDir()
	// A valid file outside dir that "../secret" would reach.
	if err := os.WriteFile(filepath.Join(parent, "secret.json"), []byte(`{"outside":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(parent, "results")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ok.json"), []byte(`{"inside":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", ".", "..", "../secret", "a/b", `a\b`, "x..y"} {
		if _, err := LoadFrom(dir, id); err == nil {
			t.Errorf("LoadFrom accepted unsafe id %q", id)
		}
	}
	if _, err := LoadFrom(dir, "ok"); err != nil {
		t.Fatalf("LoadFrom rejected a plain id: %v", err)
	}
}

func TestLoadFromRejectsTrailingData(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bad.json"), []byte(`{"a":1} trailing`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFrom(dir, "bad"); err == nil || !strings.Contains(err.Error(), "trailing") {
		t.Fatalf("err = %v, want trailing-data error", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "two.json"), []byte(`{"a":1}{"b":2}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFrom(dir, "two"); err == nil {
		t.Fatal("LoadFrom accepted a second JSON value")
	}
}

func TestPointerRootAndEmptyKey(t *testing.T) {
	v := map[string]any{"": "empty-key", "a": float64(1)}
	got, err := Pointer(v, "")
	if err != nil || got == nil {
		t.Fatalf("empty pointer = %v, %v", got, err)
	}
	got, err = Pointer(v, "/")
	if err != nil || fmt.Sprint(got) != "empty-key" {
		t.Fatalf(`pointer "/" = %v, %v; want the empty-key member`, got, err)
	}
	if _, err := Pointer(map[string]any{}, "/"); err == nil {
		t.Fatal(`pointer "/" did not report a missing empty key`)
	}
}

func TestPointerRejectsNonCanonicalArrayIndex(t *testing.T) {
	v := []any{"zero", "one"}
	if _, err := Pointer(v, "/01"); err == nil {
		t.Fatal("pointer accepted a leading-zero array index")
	}
	if _, err := Pointer(v, "/"); err == nil {
		t.Fatal("pointer accepted an empty array index")
	}
	got, err := Pointer(v, "/1")
	if err != nil || fmt.Sprint(got) != "one" {
		t.Fatalf(`pointer "/1" = %v, %v`, got, err)
	}
}

func TestSliceRejectsNegativeOffsetAndLimit(t *testing.T) {
	arr := []any{"a", "b"}
	if _, err := Slice(arr, -1, 0); err == nil {
		t.Fatal("Slice accepted a negative offset")
	}
	if _, err := Slice(arr, 0, -1); err == nil {
		t.Fatal("Slice accepted a negative limit")
	}
	if _, err := Slice(map[string]any{"a": 1}, 0, 1); err == nil {
		t.Fatal("Slice accepted a limit on a non-array")
	}
	got, err := Slice(arr, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.([]any)) != 1 {
		t.Fatalf("slice = %v", got)
	}
}
