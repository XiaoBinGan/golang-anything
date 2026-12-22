//go:build cgo

package obligations

import (
	"strings"
	"testing"
)

func TestCodeSourceTracksTheBodyAnErrorBelongsTo(t *testing.T) {
	source := ReadCodeSource(LangGo, "a.go", "package a\n\nfunc F(x int) int {\n\treturn x + 1\n}\n")
	if owner, ok := source.Owner("error:a.go#F:return x + 1"); !ok || owner != "F" {
		t.Fatalf("Owner(error) = (%q, %v), want F", owner, ok)
	}
	if source.Digest("export:a.go#F:return x + 1") != source.Digest("export:a.go#F") {
		t.Fatal("an error inside F should digest the whole body of F")
	}
}

func TestGoSemanticDigestIgnoresCommentsAndOtherFunctions(t *testing.T) {
	source := "package a\n\nfunc F(x int) int {\n\treturn x + 1 // one\n}\n\nfunc G(x int) int {\n\treturn x\n}\n"
	read := func(text string) string {
		return ReadCodeSource(LangGo, "a.go", text).Digest("export:a.go#F")
	}
	base := read(source)
	if got := read(strings.Replace(source, "// one", "// 1", 1)); got != base {
		t.Fatal("a comment change changed F's digest")
	}
	if got := read(strings.Replace(source, "return x\n", "return x - 1\n", 1)); got != base {
		t.Fatal("a change in G changed F's digest")
	}
	if got := read(strings.Replace(source, "return x + 1", "return x + 2", 1)); got == base {
		t.Fatal("a code change left F's digest unchanged")
	}
}

func TestGoSemanticDigestKeepsLiteralsAndExpressionShape(t *testing.T) {
	source := "package a\n\nfunc F(x int) (string, int) {\n\treturn \"x y\", x + 1\n}\n"
	read := func(text string) string {
		return ReadCodeSource(LangGo, "a.go", text).Digest("export:a.go#F")
	}
	base := read(source)
	if got := read(strings.Replace(source, `"x y"`, `"x  y"`, 1)); got == base {
		t.Fatal("a space inside a string literal did not change the digest")
	}
	if got := read(strings.Replace(source, "x + 1", "x - 1", 1)); got == base {
		t.Fatal("an operator change did not change the digest")
	}
}

func TestGoSemanticDigestResolvesDeclarationAndSkipsUnexportedFunctions(t *testing.T) {
	source := "package a\n\nfunc Exported(x int) int {\n\treturn x\n}\n\nfunc unexported(x int) int {\n\treturn x\n}\n"
	code := ReadCodeSource(LangGo, "a.go", source)
	if owner, ok := code.Owner("export:a.go#Exported"); !ok || owner != "Exported" {
		t.Fatalf("Owner(Exported) = (%q, %v)", owner, ok)
	}
	if _, ok := code.Owner("export:a.go#unexported"); ok {
		t.Fatal("upstream's Go reader does not name unexported functions")
	}
	if code.Digest("export:a.go#unexported") != Fingerprint([]byte(source)) {
		t.Fatal("an unexported function should fall back to the whole file")
	}
	if code.Digest("export:a.go#Missing") != Fingerprint([]byte(source)) {
		t.Fatal("an unknown export should fall back to the whole file")
	}
	// The upstream Go reader returns no exports for _test.go, so no body is named there.
	testCode := ReadCodeSource(LangGo, "a_test.go", source)
	if _, ok := testCode.Owner("export:a_test.go#Exported"); ok {
		t.Fatal("a Go test file should not contribute a semantic body")
	}
}

func TestGoSemanticDigestTreatsAReformattedFunctionAsTheSameCode(t *testing.T) {
	one := "package a\n\nfunc F(x int) int {\n\treturn x + 1 // sum\n}\n"
	two := "package a\n\nfunc F(\n\tx int,\n) int {\n\t/* sum */ return x + 1\n}\n"
	read := func(text string) string {
		return ReadCodeSource(LangGo, "a.go", text).Digest("export:a.go#First")
	}
	// The id names a body that does not exist: both must hash the whole file. This is a control
	// for the fallback, not a semantic comparison.
	if read(one) == read(two) {
		t.Fatal("whole-file digests of different text matched")
	}
	// With a real body, formatter-only changes must not matter.
	id := "export:a.go#F"
	s1 := ReadCodeSource(LangGo, "a.go", one).Digest(id)
	s2 := ReadCodeSource(LangGo, "a.go", two).Digest(id)
	if s1 != s2 {
		t.Fatalf("reformatted F changed the semantic digest: %s vs %s", s1, s2)
	}
}
