package obligations

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func evidenceTestRoot(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("resolve test root: %v", err)
	}
	return root
}

func evidenceWriteTestFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("make parent of %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestEvidenceOpenDistinguishesAbsentFileReadableFileAndFolder(t *testing.T) {
	root := evidenceTestRoot(t)
	evidenceWriteTestFile(t, filepath.Join(root, "f"), "x")
	if err := os.Mkdir(filepath.Join(root, "d"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	if got := evidenceOpenBytes(root, "nope"); got.kind != evidenceSourceAbsent {
		t.Fatalf("missing file = %+v", got)
	}
	if got := evidenceOpenBytes(root, "f"); got.kind != evidenceSourceBytes || string(got.bytes) != "x" {
		t.Fatalf("regular file = %+v", got)
	}
	if got := evidenceOpen(root, "f"); got.absent || got.refusal != "" || got.text != "x" {
		t.Fatalf("text file = %+v", got)
	}
	if got := evidenceOpen(root, "d"); got.refusal != "not a regular file" {
		t.Fatalf("folder refusal = %q", got.refusal)
	}
}

func TestEvidenceOpenRefusesBinaryTextAndLinksLeavingRoot(t *testing.T) {
	root := evidenceTestRoot(t)
	evidenceWriteTestFile(t, filepath.Join(root, "binary"), string([]byte{0xff, 'x'}))
	if got := evidenceOpen(root, "binary"); got.refusal != "could not be read as text" {
		t.Fatalf("non-UTF-8 refusal = %q", got.refusal)
	}

	outside := evidenceTestRoot(t)
	evidenceWriteTestFile(t, filepath.Join(outside, "secret"), "secret")
	if err := os.Symlink(filepath.Join(outside, "secret"), filepath.Join(root, "leak")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if got := evidenceOpenBytes(root, "leak"); got.kind != evidenceSourceRefused || got.refusal != "a link that leaves the repository" {
		t.Fatalf("out-of-root link = %+v", got)
	}

	if err := os.Symlink(filepath.Join(root, "gone"), filepath.Join(root, "dangling")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if got := evidenceOpenBytes(root, "dangling"); got.kind != evidenceSourceRefused || got.refusal != "a link to nothing" {
		t.Fatalf("dangling link = %+v", got)
	}
}

func TestEvidenceListMissingIsEmptyAndFileIsNotAFolder(t *testing.T) {
	root := evidenceTestRoot(t)
	evidenceWriteTestFile(t, filepath.Join(root, "f"), "x")
	if got, why := evidenceList(root, "nope"); why != "" || len(got) != 0 {
		t.Fatalf("missing folder = %v, %q", got, why)
	}
	if got, why := evidenceList(root, "f"); why != "not a folder" {
		t.Fatalf("file list = %v, %q", got, why)
	}

	evidenceWriteTestFile(t, filepath.Join(root, "d", "z.toml"), "z")
	evidenceWriteTestFile(t, filepath.Join(root, "d", "a.toml"), "a")
	got, why := evidenceList(root, "d")
	if why != "" || !reflect.DeepEqual(got, []string{"a.toml", "z.toml"}) {
		t.Fatalf("sorted names = %v, %q", got, why)
	}
}

func TestEvidenceListRefusesFolderWithNonUTF8EntryName(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("invalid UTF-8 names are not representable on this platform")
	}
	root := evidenceTestRoot(t)
	dir := filepath.Join(root, "d")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	evidenceWriteTestFile(t, filepath.Join(dir, "ok.txt"), "x")
	if _, why := evidenceList(root, "d"); why != "" {
		t.Fatalf("valid folder refused: %q", why)
	}
	odd := string([]byte{0xff}) + ".txt"
	if err := os.WriteFile(filepath.Join(dir, odd), []byte("x"), 0o644); err != nil {
		t.Skipf("file system refuses a non-UTF-8 name: %v", err)
	}
	why := func() string {
		_, why := evidenceList(root, "d")
		return why
	}()
	if !strings.Contains(why, "not UTF-8") {
		t.Fatalf("non-UTF-8 entry refusal = %q", why)
	}
}

func TestParseEvidenceUnitCasesCountsBlankLinesAndSkipsNonObjects(t *testing.T) {
	cases := parseEvidenceUnitCases("{\"fn\":\"a\"}\n\nnot json\n[1]\nnull\n{\"fn\":\"b\"}\n")
	lines := make([]int, 0, len(cases))
	for _, c := range cases {
		lines = append(lines, c.Line)
	}
	if !reflect.DeepEqual(lines, []int{1, 6}) {
		t.Fatalf("lines = %v", lines)
	}
	if cases[0].Value["fn"] != "a" || cases[1].Value["fn"] != "b" {
		t.Fatalf("values = %#v", cases)
	}

	crlf := parseEvidenceUnitCases("{\"fn\":\"a\"}\r\n\r\n{\"fn\":\"b\"}\r\n")
	if len(crlf) != 2 || crlf[0].Line != 1 || crlf[1].Line != 3 {
		t.Fatalf("CRLF cases = %#v", crlf)
	}
}

func TestEvidenceReadUnitCasesMissingIsNotARefusalAndUnsafeFilesAreReported(t *testing.T) {
	root := evidenceTestRoot(t)
	if cases, why := evidenceReadUnitCases(root, "rust/a"); len(cases) != 0 || why != "" {
		t.Fatalf("missing cases = %v, %q", cases, why)
	}

	evidenceWriteTestFile(t, filepath.Join(root, "rust", "a", "cases.jsonl"), "{\"fn\":\"a\"}\n")
	cases, why := evidenceReadUnitCases(root, "rust/a")
	if why != "" || len(cases) != 1 || cases[0].Line != 1 {
		t.Fatalf("valid cases = %#v, %q", cases, why)
	}

	evidenceWriteTestFile(t, filepath.Join(root, "rust", "bad", "cases.jsonl"), string([]byte{0xff}))
	cases, why = evidenceReadUnitCases(root, "rust/bad")
	if len(cases) != 0 || why != "rust/bad/cases.jsonl: could not be read as text" {
		t.Fatalf("binary cases = %#v, %q", cases, why)
	}

	if err := os.MkdirAll(filepath.Join(root, "rust", "dir", "cases.jsonl"), 0o755); err != nil {
		t.Fatalf("mkdir cases: %v", err)
	}
	cases, why = evidenceReadUnitCases(root, "rust/dir")
	if len(cases) != 0 || why != "rust/dir/cases.jsonl: not a regular file" {
		t.Fatalf("directory cases = %#v, %q", cases, why)
	}

	outside := evidenceTestRoot(t)
	evidenceWriteTestFile(t, filepath.Join(outside, "cases.jsonl"), "{\"fn\":\"outside\"}\n")
	if err := os.MkdirAll(filepath.Join(root, "rust", "link"), 0o755); err != nil {
		t.Fatalf("mkdir link crate: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "cases.jsonl"), filepath.Join(root, "rust", "link", "cases.jsonl")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	cases, why = evidenceReadUnitCases(root, "rust/link")
	if len(cases) != 0 || why != "rust/link/cases.jsonl: a link that leaves the repository" {
		t.Fatalf("out-of-root cases = %#v, %q", cases, why)
	}
}

func TestEvidenceUnitReferencesAreSortedDeduplicatedAndAbsoluteByLine(t *testing.T) {
	crates := []evidenceUnitCrate{
		{Folder: "rust/b", Cases: []evidenceUnitCase{{Line: 5}, {Line: 1}}},
		{Folder: "rust/a", Cases: []evidenceUnitCase{{Line: 3}, {Line: 3}}},
		{Folder: "rust/b", Cases: []evidenceUnitCase{{Line: 5}}},
	}
	got := evidenceUnitReferences(crates)
	want := []string{"unit:rust/a:3", "unit:rust/b:1", "unit:rust/b:5"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("references = %v, want %v", got, want)
	}
}
