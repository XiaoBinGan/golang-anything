package version

import (
	"runtime"
	"strings"
	"testing"
)

// TestStringNamesTheBuildAndTheToolchain: `--version` is what a bug report starts with, so it has to carry the runtime that built the binary — and it must never be empty or
// the shape `golang-anything ()`.
func TestStringNamesTheBuildAndTheToolchain(t *testing.T) {
	got := String()
	if !strings.HasPrefix(got, "golang-anything ") {
		t.Errorf("String() = %q, want it to start with the program name", got)
	}
	if !strings.Contains(got, "go"+strings.TrimPrefix(runtime.Version(), "go")) {
		t.Errorf("String() = %q, want it to carry the toolchain (%s)", got, runtime.Version())
	}
	if strings.Contains(got, "()") || strings.HasSuffix(got, " ") {
		t.Errorf("String() = %q has an empty field", got)
	}
}

func TestPackageVersionIsUsableInAPackageSpec(t *testing.T) {
	got := Package()
	if got == "" || strings.ContainsAny(got, " \t\r\n") {
		t.Fatalf("Package() = %q, want a version usable as name@version", got)
	}
}
