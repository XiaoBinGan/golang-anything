package analyze

import (
	"reflect"
	"testing"
)

// The dependency pass takes the imports from the parse that already produced the units. The files
// here do not exist, so falling back to re-reading them would find no edges and fail the test.
func TestResolveDepsUsesParsedImports(t *testing.T) {
	units := []Unit{{ID: "src/a.ts"}, {ID: "src/b.ts"}}
	byPath := map[string]int{"src/a.ts": 0, "src/b.ts": 1}
	resolveDeps(t.TempDir(), units, byPath, map[string][]string{
		"src/a.ts": {"./b"},
		"src/b.ts": {},
	})
	if want := []string{"src/b.ts"}; !reflect.DeepEqual(units[0].InternalDeps, want) {
		t.Fatalf("a.ts deps = %v, want %v", units[0].InternalDeps, want)
	}
	if len(units[1].InternalDeps) != 0 {
		t.Fatalf("b.ts deps = %v, want none", units[1].InternalDeps)
	}
}
