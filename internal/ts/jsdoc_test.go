package ts

import "testing"

func TestJSDocParseAndTypes(t *testing.T) {
	doc := ParseJSDoc("\n * Splits a line.\n * @param {string} source - text\n * @param {string} [delimiter=\",\"]\n * @param {Object} opts\n * @param {boolean} opts.trim\n * @param {number} [opts.limit]\n * @returns {string[]}\n")
	if doc.Param("source") == nil || doc.Param("source").TSType != "string" || !doc.Param("delimiter").Optional {
		t.Fatalf("doc=%+v", doc)
	}
	if doc.Param("opts").TSType != "{ trim: boolean; limit?: number }" || doc.Returns != "string[]" {
		t.Fatalf("doc=%+v", doc)
	}
	for in, want := range map[string]string{"string": "string", "Array.<String>": "Array<string>", "?number": "(number) | null", "Object.<string, number>": "Record<string, number>", "...string": "(string)[]", "*": "unknown"} {
		got, _, ok := JSDocToTS(in)
		if !ok || got != want {
			t.Errorf("%q => %q %v, want %q", in, got, ok, want)
		}
	}
	if _, _, ok := JSDocToTS("function(string): number"); ok {
		t.Fatal("function type accepted")
	}
}
