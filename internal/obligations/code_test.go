package obligations

import (
	"strings"
	"testing"
)

func TestFingerprintIsFNV1A64(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"", "cbf29ce484222325"},
		{"a", "af63dc4c8601ec8c"},
		{"foobar", "85944171f73967e8"},
	} {
		if got := Fingerprint([]byte(tc.in)); got != tc.want {
			t.Fatalf("Fingerprint(%q) = %s, want %s", tc.in, got, tc.want)
		}
	}
}

func TestIDOwnerFollowsExportAndErrorIDs(t *testing.T) {
	for _, tc := range []struct {
		id   string
		want string
	}{
		{"export:a.ts#Box", "Box"},
		{"export:a.ts#Box.get", "Box.get"},
		{"error:a.py#parse:raise ValueError('a:b')", "parse"},
		{"error:a.ts#Box.get:throw new Error('a:b')", "Box.get"},
		{"error:a.ts#Box.get", "Box.get"},
		{"command:a.ts#run", "command:a.ts#run"},
		{"env:PORT", "env:PORT"},
		{"export:no-hash", "export:no-hash"},
		{"", ""},
	} {
		if got := IDOwner(tc.id); got != tc.want {
			t.Fatalf("IDOwner(%q) = %q, want %q", tc.id, got, tc.want)
		}
	}
}

func TestCodeSourceAliasAndWholeFileFallback(t *testing.T) {
	source := CodeSource{
		lang: LangTS,
		file: "a.js",
		text: "function local(a) { return a + 1 }\nexport { local as f }\n",
		bodies: []codeBody{
			{name: "local", tokens: []byte("(function_declaration\nlocal\n)")},
			{name: "other", tokens: []byte("(function_declaration\nother\n)")},
		},
		aliases: []Alias{{Name: "f", Local: "local"}},
	}
	owner, ok := source.Owner("export:a.js#f")
	if !ok || owner != "local" {
		t.Fatalf("Owner(alias) = (%q, %v), want local", owner, ok)
	}
	if got, want := source.Digest("export:a.js#f"), source.Digest("export:a.js#local"); got != want {
		t.Fatalf("alias digest = %s, want local body digest %s", got, want)
	}
	if source.Digest("export:a.js#f") == source.Digest("export:a.js#other") {
		t.Fatal("digests of two different bodies match")
	}

	if _, ok := source.Owner("export:a.js#missing"); ok {
		t.Fatal("an id with no body should not resolve")
	}
	if got, want := source.Digest("export:a.js#missing"), Fingerprint([]byte(source.text)); got != want {
		t.Fatalf("whole-file digest = %s, want %s", got, want)
	}
}

func TestCodeSourceNormalisesOnlyLineEndingsItCanRead(t *testing.T) {
	goLF := ReadCodeSource(LangGo, "a.go", "package a\nfunc F() int { return 1 }\n")
	goCRLF := ReadCodeSource(LangGo, "a.go", "package a\r\nfunc F() int { return 1 }\r\n")
	if goLF.text != goCRLF.text {
		t.Fatalf("CRLF not normalised for Go: %q vs %q", goLF.text, goCRLF.text)
	}
	ts := ReadCodeSource(LangTS, "a.ts", "const x = 1\rconst y = 2\r")
	if strings.Contains(ts.text, "\r") {
		t.Fatalf("lone CR not normalised for TS: %q", ts.text)
	}
}
