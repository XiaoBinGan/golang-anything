package recording

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/pin"
)

func TestSettingsPutBackRestoresChangedAndRemovesNewFiles(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, ManifestFile), `{"language":"ts"}`)
	saved, err := SaveSettings(dir)
	if err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	writeTestFile(t, filepath.Join(dir, ManifestFile), `{"language":"go"}`)
	writeTestFile(t, filepath.Join(dir, pin.File), "new pin")
	writeTestFile(t, filepath.Join(dir, filepath.FromSlash(pin.Helper)), "new helper")
	if err := saved.PutBack(); err != nil {
		t.Fatalf("PutBack: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, ManifestFile)); err != nil || string(got) != `{"language":"ts"}` {
		t.Fatalf("manifest after PutBack = %q, %v", got, err)
	}
	for _, name := range []string{pin.File, pin.Helper} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name))); !os.IsNotExist(err) {
			t.Fatalf("%s still exists after PutBack: %v", name, err)
		}
	}
}

func TestSettingsRefuseAFileTheyCannotRead(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ManifestFile), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	_, err := SaveSettings(dir)
	if err == nil || !strings.Contains(err.Error(), "cannot read") ||
		!strings.Contains(err.Error(), ManifestFile) {
		t.Fatalf("SaveSettings error = %v, want cannot read and the manifest path", err)
	}
}

func TestSettingsPutBackAfterKeepsTheOriginalError(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, ManifestFile), "{}")
	saved, err := SaveSettings(dir)
	if err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, ManifestFile)); err != nil {
		t.Fatalf("remove manifest: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ManifestFile, "in-the-way"), 0o755); err != nil {
		t.Fatalf("mkdir in the way: %v", err)
	}
	original := errors.New("recording failed")
	got := saved.PutBackAfter(original)
	if got == nil {
		t.Fatal("PutBackAfter returned nil after the restore failed")
	}
	text := got.Error()
	for _, want := range []string{"recording failed", "not put back", ManifestFile} {
		if !strings.Contains(text, want) {
			t.Fatalf("PutBackAfter error %q does not contain %q", text, want)
		}
	}
}

func TestSettingsPutBackAfterReturnsTheOriginalErrorWhenRestored(t *testing.T) {
	dir := t.TempDir()
	saved, err := SaveSettings(dir)
	if err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	original := errors.New("recording failed")
	if got := saved.PutBackAfter(original); got != original {
		t.Fatalf("PutBackAfter = %v, want the original error", got)
	}
}

func TestSettingsPutBackReplacesTheManifestWhole(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ManifestFile)
	old := []byte(`{"language":"ts"}`)
	if err := os.WriteFile(path, old, 0o644); err != nil {
		t.Fatal(err)
	}
	saved, err := SaveSettings(dir)
	if err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	changed := []byte(`{"language":"go"}`)
	if err := os.WriteFile(path, changed, 0o644); err != nil {
		t.Fatal(err)
	}
	opened := filepath.Join(dir, "opened.json")
	if err := os.Link(path, opened); err != nil {
		t.Fatal(err)
	}
	if err := saved.PutBack(); err != nil {
		t.Fatalf("PutBack: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(old) {
		t.Fatalf("manifest after PutBack = %q, %v; want %q", got, err, old)
	}
	got, err = os.ReadFile(opened)
	if err != nil || string(got) != string(changed) {
		t.Fatalf("reader's manifest = %q, %v; want the changed file %q, not an in-place rewrite", got, err, changed)
	}
}
