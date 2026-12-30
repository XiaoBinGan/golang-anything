//go:build cgo

package analyze

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A Swift `async` or `throws` declaration cannot be called by the generated synchronous recorder:
// the call would need `await` or `try` and swiftc would reject the whole recording. Analyze has to
// block those exports, with a reason, instead of offering them as bridgeable.
func TestSwiftThrowingAndAsyncExportsAreBlocked(t *testing.T) {
	root := t.TempDir()
	source := "public func load(_ n: Int) async -> Int { return n }\n" +
		"public func parse(_ s: String) throws -> Int { return Int(s)! }\n" +
		"public func plain(_ n: Int) -> Int { return n + 1 }\n"
	if err := os.WriteFile(filepath.Join(root, "Text.swift"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := Run(root)
	if err != nil {
		t.Fatal(err)
	}
	blocked := map[string]string{}
	for _, u := range rep.Units {
		if u.ID != "Text.swift" {
			continue
		}
		for _, e := range u.Exports {
			blocked[e.Name] = e.Blocked
		}
	}
	if len(blocked) != 3 {
		t.Fatalf("exports = %+v, want load, parse and plain", blocked)
	}
	if !strings.Contains(blocked["load"], "async") {
		t.Errorf("load block reason = %q, want async", blocked["load"])
	}
	if !strings.Contains(blocked["parse"], "throw") {
		t.Errorf("parse block reason = %q, want throwing", blocked["parse"])
	}
	if blocked["plain"] != "" {
		t.Errorf("plain block reason = %q, want unblocked", blocked["plain"])
	}
}
