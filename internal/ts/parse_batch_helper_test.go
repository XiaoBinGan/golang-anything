//go:build !cgo

package ts

import (
	"os"
	"path/filepath"
	"testing"
)

// The cgo-free build goes through the helper's batch protocol. The normal test run builds the
// helper with cgo; a no-cgo developer run can point GOLANG_ANYTHING_PARSE_FOR_TEST at one.
func TestHelperParseBatchKeepsOrderAndErrors(t *testing.T) {
	helperPath := os.Getenv("GOLANG_ANYTHING_PARSE_FOR_TEST")
	if helperPath == "" {
		t.Skip("set GOLANG_ANYTHING_PARSE_FOR_TEST to a built cgo helper to run this")
	}
	shared = helper{}
	t.Setenv("GOLANG_ANYTHING_PARSE", helperPath)
	dir := t.TempDir()
	a := filepath.Join(dir, "a.ts")
	b := filepath.Join(dir, "b.ts")
	if err := os.WriteFile(a, []byte("export function alpha(x: number) { return x + 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("export function beta(x: string) { return x.length }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing.ts")
	files, errs := ParseBatch([]string{a, missing, b})
	if len(files) != 3 || len(errs) != 3 {
		t.Fatalf("lengths: files=%d errs=%d", len(files), len(errs))
	}
	if errs[0] != nil || errs[1] == nil || errs[2] != nil {
		t.Fatalf("errors = %v", errs)
	}
	if files[0] == nil || len(files[0].Fns) != 1 || files[0].Fns[0].Name != "alpha" {
		t.Fatalf("a.ts = %+v", files[0])
	}
	if files[2] == nil || len(files[2].Fns) != 1 || files[2].Fns[0].Name != "beta" {
		t.Fatalf("b.ts = %+v", files[2])
	}
}
