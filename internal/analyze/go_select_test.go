package analyze

import (
	"go/build"
	"os"
	"path/filepath"
	"testing"
)

// matchGoFile short-circuits the common case, so it has to give go/build the same answer for every
// shape that can change the selection: build tags, GOOS/GOARCH suffixes and ignored names.
func TestMatchGoFileAgreesWithMatchFile(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"plain.go":       "package p\n",
		"under_score.go": "package p\n",
		"tagged.go":      "//go:build windows\n\npackage p\n",
		"plus.go":        "// +build linux\n\npackage p\n",
		"bad_tag.go":     "//go:build (\n\npackage p\n",
		"foo_linux.go":   "package p\n",
		"foo_windows.go": "package p\n",
		"foo_amd64.go":   "package p\n",
		"_ignored.go":    "package p\n",
		".hidden.go":     "package p\n",
	}
	for name, src := range files {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		want, wantErr := build.Default.MatchFile(dir, name)
		read, readErr := os.ReadFile(path)
		got, gotErr := matchGoFile(dir, name, path, read, readErr)
		if got != want || (gotErr != nil) != (wantErr != nil) {
			t.Errorf("%s: matchGoFile = (%v, %v), MatchFile = (%v, %v)", name, got, gotErr, want, wantErr)
		}
	}
}

// A missing file must still behave as MatchFile did: an OS-suffixed name that is not selected is
// skipped without an error, while a selected missing file reports the read failure.
func TestMatchGoFileUnreadableParity(t *testing.T) {
	dir := t.TempDir()
	other := "windows"
	if build.Default.GOOS == "windows" {
		other = "linux"
	}
	for _, name := range []string{"missing.go", "missing_" + other + ".go"} {
		path := filepath.Join(dir, name)
		_, readErr := os.ReadFile(path)
		if readErr == nil {
			t.Fatal("missing file was readable")
		}
		want, wantErr := build.Default.MatchFile(dir, name)
		got, gotErr := matchGoFile(dir, name, path, nil, readErr)
		if got != want || (gotErr != nil) != (wantErr != nil) {
			t.Errorf("%s: matchGoFile = (%v, %v), MatchFile = (%v, %v)", name, got, gotErr, want, wantErr)
		}
	}
}
