package recording

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSaveInvocationStoresRelativeFolderAndKeepsTheRestOfTheManifest(t *testing.T) {
	root := t.TempDir()
	crateDir := filepath.Join(root, "rust", "unit")
	if err := os.MkdirAll(crateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"unit":"unit","fingerprint":"abc","big":123456789012345678901234567890,"note":"a<b>&"}`
	path := filepath.Join(crateDir, RecordedFromFile)
	if err := os.WriteFile(path, []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	args := []string{"record", "rust/unit", "--inputs", "in.jsonl", "--messages"}
	if err := SaveInvocation(crateDir, args, root); err != nil {
		t.Fatalf("SaveInvocation: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.HasSuffix(text, "\n") {
		t.Fatalf("saved manifest has no final newline: %q", text)
	}
	if !strings.Contains(text, "123456789012345678901234567890") {
		t.Fatalf("SaveInvocation lost the manifest's large number: %s", text)
	}
	if strings.Contains(text, `\u003c`) || strings.Contains(text, `\u0026`) {
		t.Fatalf("SaveInvocation HTML-escaped the manifest: %s", text)
	}

	var saved map[string]any
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatalf("saved manifest is not JSON: %v\n%s", err, text)
	}
	if saved["unit"] != "unit" || saved["fingerprint"] != "abc" || saved["note"] != "a<b>&" {
		t.Fatalf("SaveInvocation changed another field: %v", saved)
	}
	invocation, ok := saved["invocation"].(map[string]any)
	if !ok {
		t.Fatalf("manifest has no invocation object: %v", saved)
	}
	if invocation["cwd"] != "../.." {
		t.Errorf("saved cwd = %v, want ../..", invocation["cwd"])
	}
	if got, want := invocation["args"], []any{"record", "rust/unit", "--inputs", "in.jsonl", "--messages"}; !reflect.DeepEqual(got, want) {
		t.Errorf("saved args = %v, want %v", got, want)
	}

	back, err := SavedInvocation(crateDir)
	if err != nil {
		t.Fatalf("SavedInvocation: %v", err)
	}
	if !reflect.DeepEqual(back.Args, args) {
		t.Errorf("SavedInvocation args = %v, want %v", back.Args, args)
	}
	if back.Cwd != root {
		t.Errorf("SavedInvocation cwd = %q, want %q", back.Cwd, root)
	}

	entries, err := os.ReadDir(crateDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "."+RecordedFromFile+".") {
			t.Errorf("SaveInvocation left a temporary file: %s", entry.Name())
		}
	}
}

func TestSaveInvocationCopiesArgsAndWritesEmptyArgsAsAnArray(t *testing.T) {
	root := t.TempDir()
	crateDir := filepath.Join(root, "crate")
	if err := os.MkdirAll(crateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(crateDir, RecordedFromFile)
	if err := os.WriteFile(path, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	args := []string{"record", "crate"}
	if err := SaveInvocation(crateDir, args, crateDir); err != nil {
		t.Fatal(err)
	}
	args[0] = "changed"
	back, err := SavedInvocation(crateDir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back.Args, []string{"record", "crate"}) {
		t.Errorf("SaveInvocation kept the caller's slice: %v", back.Args)
	}
	if back.Cwd != crateDir {
		t.Errorf("same-folder cwd = %q, want %q", back.Cwd, crateDir)
	}

	if err := SaveInvocation(crateDir, nil, crateDir); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if invocation := saved["invocation"].(map[string]any); invocation["args"] == nil {
		t.Errorf("empty args were saved as null, want []: %s", raw)
	}
	back, err = SavedInvocation(crateDir)
	if err != nil {
		t.Fatal(err)
	}
	if back.Args == nil || len(back.Args) != 0 {
		t.Errorf("empty args read back as %#v, want a non-nil empty slice", back.Args)
	}
}

func TestSavedInvocationReadsAnAbsoluteFolderBackAsAbsolute(t *testing.T) {
	crateDir := t.TempDir()
	cwd := t.TempDir()
	encoded, err := json.Marshal(map[string]any{
		"invocation": map[string]any{"args": []string{"record"}, "cwd": cwd},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crateDir, RecordedFromFile), encoded, 0o644); err != nil {
		t.Fatal(err)
	}
	back, err := SavedInvocation(crateDir)
	if err != nil {
		t.Fatal(err)
	}
	if back.Cwd != cwd {
		t.Errorf("SavedInvocation joined an absolute cwd: %q, want %q", back.Cwd, cwd)
	}
}

func TestSavedInvocationRefusesMissingOrMalformedManifests(t *testing.T) {
	crateDir := t.TempDir()
	_, err := SavedInvocation(crateDir)
	if err == nil || !strings.Contains(err.Error(), "is missing or unreadable") {
		t.Fatalf("missing manifest error = %v", err)
	}
	for _, body := range []string{`not json`, `{} trailing`, ``} {
		if err := os.WriteFile(filepath.Join(crateDir, RecordedFromFile), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := SavedInvocation(crateDir); err == nil || !strings.Contains(err.Error(), "is missing or unreadable") {
			t.Errorf("SavedInvocation(%q) error = %v, want missing or unreadable", body, err)
		}
	}
}

func TestSavedInvocationRefusesManifestsWithoutAUsableInvocation(t *testing.T) {
	cases := []string{
		`{}`,
		`{"invocation":null}`,
		`{"invocation":[]}`,
		`{"invocation":{"args":["record"]}}`,
		`{"invocation":{"cwd":"."}}`,
		`{"invocation":{"args":"record","cwd":"."}}`,
		`{"invocation":{"args":null,"cwd":"."}}`,
		`{"invocation":{"args":["record",1],"cwd":"."}}`,
		`{"invocation":{"args":["record"],"cwd":1}}`,
	}
	for _, body := range cases {
		crateDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(crateDir, RecordedFromFile), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := SavedInvocation(crateDir)
		if err == nil || !strings.Contains(err.Error(), "does not say how the recording was made") {
			t.Errorf("SavedInvocation(%s) error = %v, want the older-recording explanation", body, err)
		}
	}
}

func TestSaveInvocationReportsAManifestItCannotRead(t *testing.T) {
	crateDir := t.TempDir()
	if err := SaveInvocation(crateDir, []string{"record"}, crateDir); err == nil || !strings.Contains(err.Error(), "reading") {
		t.Errorf("SaveInvocation without a manifest error = %v, want a reading error", err)
	}
	path := filepath.Join(crateDir, RecordedFromFile)
	for _, body := range []string{`not json`, `[]`, `null`, `{} trailing`} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := SaveInvocation(crateDir, []string{"record"}, crateDir); err == nil || !strings.Contains(err.Error(), "reading") {
			t.Errorf("SaveInvocation(%q) error = %v, want a reading error", body, err)
		}
	}
}

func TestFolderFromMatchesTheUpstreamCases(t *testing.T) {
	cases := []struct{ base, to, want string }{
		{"/a/b/c", "/a/b/c", "."},
		{"/a/b/c", "/a", "../.."},
		{"/a/b", "/a/x/y", "../x/y"},
		{"/a/b", "/a/b/x", "x"},
		{"/a/b", "/a/b/", "."},
		{"/a/b", "/", "../.."},
		{"/", "/a", "a"},
		{"a/b", "a/x/y", "../x/y"},
		{"a/b", "a/b", "."},
		{".", "x", "x"},
		{"a/b", ".", "../.."},
		{"/a/b", "relative/x", "relative/x"},
	}
	for _, c := range cases {
		if got := folderFrom(c.base, c.to); got != c.want {
			t.Errorf("folderFrom(%q, %q) = %q, want %q", c.base, c.to, got, c.want)
		}
	}
}
