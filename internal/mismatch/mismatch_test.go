package mismatch

import (
	"strings"
	"testing"
)

func TestHashCanonical(t *testing.T) {
	a := Hash(map[string]any{"b": 1, "a": 2})
	b := Hash(map[string]any{"a": 2, "b": 1})
	if a != b || len(a) != 16 {
		t.Fatalf("hash=%q %q", a, b)
	}
	if Hash("x") == Hash("y") {
		t.Fatal("distinct strings collided")
	}
}

func TestRedactPath(t *testing.T) {
	got := RedactPath(`args["password"]["nested"]`)
	if !strings.HasPrefix(got, "args[\"#") || strings.Contains(got, "password") || !strings.HasSuffix(got, `"]`) {
		t.Fatalf("got=%q", got)
	}
	if RedactPath("plain") != "plain" {
		t.Fatal("plain path changed")
	}
}

func TestRedactMismatch(t *testing.T) {
	m := map[string]any{"fn": "f", "args": []any{"secret"}, "expected": map[string]any{"ok": "secret"}, "actual": map[string]any{"ok": "other"}, "at": map[string]any{"path": "args[\"password\"]", "context": "x"}}
	r := RedactMismatch(m)
	if r["case"] == "" || strings.Contains(r["at"].(map[string]any)["path"].(string), "password") {
		t.Fatalf("r=%v", r)
	}
	if r["expected_hash"] == nil || r["actual_hash"] == nil {
		t.Fatalf("r=%v", r)
	}
}
