package analyze

import (
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// The list the plan quotes has to be the list the parser accepts: every extension in ReadableExtensions must resolve through
// LangOf, or the sentence promises a language the tool cannot open. The reverse is what went wrong: the sentence said it read
// only TypeScript, JS and Python while six more languages worked, and `.go` used to be on the list without being read.
func TestReadableExtensionsAreTheOnesLangOfAccepts(t *testing.T) {
	for _, ext := range ReadableExtensions {
		if _, ok := ts.LangOf("file" + ext); !ok {
			t.Errorf("ReadableExtensions lists %s, but LangOf does not accept it", ext)
		}
	}
	if _, ok := ts.LangOf("file.go"); !ok {
		t.Errorf("LangOf no longer accepts .go, but ReadableExtensions lists it and go/parser reads it")
	}
	if _, ok := ts.LangOf("file.swift"); !ok {
		t.Errorf("LangOf no longer accepts .swift, but ReadableExtensions lists it")
	}
	if _, ok := ts.LangOf("file.pl"); ok {
		t.Errorf("LangOf accepts .pl, so it belongs in ReadableExtensions")
	}
}

// The other half: nothing in `unsupported` may be a language the parser accepts, or the plan would call a file unreadable
// while the rest of the tool reads it.
func TestUnsupportedNamesOnlyUnreadLanguages(t *testing.T) {
	for ext := range unsupported {
		if _, ok := ts.LangOf("file" + ext); ok {
			t.Errorf("unsupported lists %s, but LangOf accepts it", ext)
		}
	}
}
