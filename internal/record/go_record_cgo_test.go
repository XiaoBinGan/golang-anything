//go:build cgo

package record

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/scaffold"
)

// Upstream go_record_cgo.rs: a Go package whose file carries a cgo preamble and an import "C"
// declaration is still recorded when the host toolchain can build cgo. The recorder must keep the
// original module's cgo enabled; force-disabling CGO would turn the import "C" into a build error.
func TestGoRecordUsesCgoWhenAvailableForTheOriginalModule(t *testing.T) {
	requireGo(t)
	enabled, err := exec.Command("go", "env", "CGO_ENABLED").Output()
	if err != nil || strings.TrimSpace(string(enabled)) != "1" {
		t.Skip("go env CGO_ENABLED is not 1")
	}
	root := t.TempDir()
	writeGoFile(t, filepath.Join(root, "go.mod"), "module example.com/textkit\n\ngo 1.22\n")
	writeGoFile(t, filepath.Join(root, "textkit.go"), `package textkit

// static int twice(int x) { return x * 2; }
import "C"

func Twice(x int) int { return int(C.twice(C.int(x))) }
`)
	unit := findGoUnit(t, root, ".")
	crate := filepath.Join(root, "port-go")
	if _, err := scaffold.Run(scaffold.Options{CrateDir: crate, Unit: unit, Crate: "example.com/textkit/port-go"}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	// The recorder build and driver inherit CGO_ENABLED; the cgo package only builds with it on.
	t.Setenv("CGO_ENABLED", "1")

	sum, err := Run(Options{CrateDir: crate, Unit: unit})
	if err != nil {
		t.Fatalf("record cgo package: %v", err)
	}
	if sum.Cases == 0 || sum.Functions != 1 {
		t.Fatalf("summary = %+v, want one function with cases", sum)
	}
	if sum.Dropped != 0 {
		t.Fatalf("dropped = %d (%+v), want every cgo-backed case recorded", sum.Dropped, sum.DroppedCases)
	}
	list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range list {
		if c.Fn != "Twice" || c.Err != "" {
			continue
		}
		if len(c.Args) == 1 && c.Args[0] == float64(2) && c.Ok == float64(4) {
			found = true
		}
	}
	if !found {
		t.Fatalf("cgo Twice(2) = 4 was not recorded: %+v", list)
	}
}
