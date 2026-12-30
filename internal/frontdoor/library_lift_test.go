package frontdoor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLibraryLiftRefusesExportsStillInTheOriginal(t *testing.T) {
	const api = `{"unit":"src/text.py","module":"text","exports":["slug","walk"]}`
	unit := "src/text.py"
	state := libraryState(api)
	state.Units = []WiredUnit{{
		Name: "text", Crate: "text-go", Path: "../text-go", Commands: []string{},
		Switch: KillSwitch("text-go"), Unit: &unit, Kept: []string{"walk"},
	}}
	dir := saveLibraryState(t, state)
	before, err := os.ReadFile(filepath.Join(dir, StateFile))
	if err != nil {
		t.Fatal(err)
	}
	ok, wired, total, err := CanLift(dir)
	if err != nil || ok || wired != 1 || total != 2 {
		t.Fatalf("CanLift library = %v, %d/%d, %v; want false, 1/2", ok, wired, total, err)
	}
	if _, err := Lift(dir); err == nil ||
		!strings.Contains(err.Error(), "still only in the original") ||
		!strings.Contains(err.Error(), "src/text.py: walk") {
		t.Fatalf("blocked library lift error = %v", err)
	}
	after, err := os.ReadFile(filepath.Join(dir, StateFile))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("a refused library lift changed the state")
	}
}

func TestLibraryLiftRewritesTheCrateAndIsIdempotent(t *testing.T) {
	repo := t.TempDir()
	writeLibrarySource(t, repo, "src/text.ts",
		"export function twice(x: number) { return x * 2 }\nexport function join(a: string, b: string) { return a + b }\n")
	out, err := ScaffoldLibrary(LibraryFrontDoorOptions{Repo: repo, Name: "Text Kit"})
	if err != nil {
		t.Fatalf("ScaffoldLibrary: %v", err)
	}
	if _, err := WireLibraryCrate(out.Dir, LibraryWireOptions{
		Unit: "src/text.ts", Crate: "text-go", Path: "../text-go",
	}, false); err != nil {
		t.Fatalf("WireLibraryCrate: %v", err)
	}
	ok, wired, total, err := CanLift(out.Dir)
	if err != nil || !ok || wired != 2 || total != 2 {
		t.Fatalf("CanLift library = %v, %d/%d, %v; want true, 2/2", ok, wired, total, err)
	}
	path, err := Lift(out.Dir)
	if err != nil {
		t.Fatalf("Lift library: %v", err)
	}
	libPath := filepath.Join(out.Dir, "src", "lib.rs")
	if path != libPath {
		t.Fatalf("lift path = %q, want %q", path, libPath)
	}
	lib, err := os.ReadFile(libPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Written by `golang-anything front-door lift`",
		"pub use text_go::port as text;",
	} {
		if !strings.Contains(string(lib), want) {
			t.Errorf("lifted lib.rs missing %q:\n%s", want, lib)
		}
	}
	if strings.Contains(string(lib), "Still only in the original") {
		t.Fatalf("lifted lib.rs still names pending units:\n%s", lib)
	}
	state, err := LoadState(repo)
	if err != nil {
		t.Fatal(err)
	}
	if !state.Lifted {
		t.Fatal("library lift did not set lifted")
	}
	if _, err := Lift(out.Dir); err != nil {
		t.Fatalf("second Lift: %v", err)
	}
	if _, err := WireLibraryCrate(out.Dir, LibraryWireOptions{
		Unit: "src/text.ts", Crate: "text-go", Path: "../text-go",
	}, false); err == nil || !strings.Contains(err.Error(), "lifted") {
		t.Fatalf("wire after lift error = %v", err)
	}
}

func TestLibraryLiftWithNoUnitsPointsAtWire(t *testing.T) {
	repo := t.TempDir()
	writeLibrarySource(t, repo, "src/text.ts", "export function twice(x: number) { return x * 2 }\n")
	out, err := ScaffoldLibrary(LibraryFrontDoorOptions{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	_, err = Lift(out.Dir)
	if err == nil {
		t.Fatal("lifting a library with no wired units succeeded")
	}
	for _, want := range []string{
		"still only in the original",
		"no unit is wired yet: run `golang-anything app wire ",
		"<unit crate>` first",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("lift error = %v, want %q", err, want)
		}
	}
}
