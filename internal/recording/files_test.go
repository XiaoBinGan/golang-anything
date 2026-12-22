package recording

import (
	"reflect"
	"strings"
	"testing"
)

func TestFileChangesFromNamesChangedAddedAndRemovedFiles(t *testing.T) {
	saved := map[string]any{FileDigestsField: map[string]any{
		"src/a.ts": "a",
		"src/b.ts": "old-b",
		"src/c.ts": "removed-c",
		"src/d.ts": 7,
		"src/g.ts": "removed-g",
	}}
	now := FileDigests{
		"src/a.ts": "a",
		"src/b.ts": "new-b",
		"src/d.ts": "d",
		"src/e.ts": "e",
		"src/f.ts": "f",
	}
	got, ok := FileChangesFrom(saved, now)
	if !ok {
		t.Fatal("FileChangesFrom rejected a readable digest object")
	}
	want := FileChanges{
		Changed: []string{"src/b.ts", "src/d.ts"},
		Added:   []string{"src/e.ts", "src/f.ts"},
		Removed: []string{"src/c.ts", "src/g.ts"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("FileChangesFrom = %#v, want %#v", got, want)
	}
	if got.IsEmpty() {
		t.Fatal("changes with entries reported themselves empty")
	}
}

func TestFileChangesFromMatchesEqualDigestsAndAcceptsAnEmptyChangeSet(t *testing.T) {
	saved := map[string]any{FileDigestsField: map[string]any{"src/a.ts": "a"}}
	got, ok := FileChangesFrom(saved, FileDigests{"src/a.ts": "a"})
	if !ok || !got.IsEmpty() {
		t.Fatalf("FileChangesFrom = %#v, %v; want an empty change set", got, ok)
	}
	if len(got.Added) != 0 || len(got.Changed) != 0 || len(got.Removed) != 0 {
		t.Fatalf("an exact match has changes: %#v", got)
	}
	got, ok = FileChangesFrom(map[string]any{FileDigestsField: map[string]any{}}, FileDigests{})
	if !ok || !got.IsEmpty() {
		t.Fatalf("empty saved and current digests = %#v, %v; want an empty change set", got, ok)
	}
}

func TestFileChangesFromRejectsRecordingsWithoutReadableDigests(t *testing.T) {
	for _, saved := range []map[string]any{
		nil,
		{},
		{"other": "value"},
		{FileDigestsField: nil},
		{FileDigestsField: []any{"src/a.ts"}},
		{FileDigestsField: "not an object"},
	} {
		got, ok := FileChangesFrom(saved, FileDigests{"src/a.ts": "a"})
		if ok {
			t.Fatalf("FileChangesFrom(%#v) accepted an unreadable digest value: %#v", saved, got)
		}
		if !got.IsEmpty() {
			t.Fatalf("FileChangesFrom(%#v) returned partial changes on refusal: %#v", saved, got)
		}
	}
}

func TestDigestKeyNormalizesLikeTheRecordedManifest(t *testing.T) {
	for relative, want := range map[string]string{
		"src/../util.ts":     "util.ts",
		"./a/./b.ts":         "a/b.ts",
		"../x.ts":            "../x.ts",
		"../../x.ts":         "../../x.ts",
		"../../../x.ts":      "../../../x.ts",
		"a/../../../x.ts":    "../../x.ts",
		"/home/someone/x.ts": "(outside the repository)/x.ts",
		"/home/someone/dir/": "(outside the repository)/dir",
		"/":                  "(outside the repository)/",
		"a//b.ts":            "a/b.ts",
		"":                   "",
		".":                  "",
	} {
		if got := DigestKey(relative); got != want {
			t.Errorf("DigestKey(%q) = %q, want %q", relative, got, want)
		}
	}
}

func TestDigestKeyKeepsNonUTF8NamesDistinct(t *testing.T) {
	one := DigestKey("pkg/h\xff.go")
	two := DigestKey("pkg/h\xfe.go")
	if one == two {
		t.Fatalf("different non-UTF-8 names share a key: %q", one)
	}
	if one == DigestKey("pkg/h\uFFFD.go") {
		t.Fatalf("a non-UTF-8 name collides with the replacement-character name: %q", one)
	}
	if one == DigestKey(one) {
		t.Fatalf("the percent-encoded key collides with a normal path: %q", one)
	}
	if !strings.Contains(one, "%FF") {
		t.Fatalf("DigestKey did not percent-encode the invalid byte: %q", one)
	}
}
