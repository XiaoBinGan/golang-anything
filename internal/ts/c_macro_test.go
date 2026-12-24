//go:build cgo

package ts

import "testing"

func TestCExportMacroBetweenTypeAndNameIsTolerated(t *testing.T) {
	src := []byte("uLong ZEXPORT compressBound(uLong sourceLen) { return 1; }\n")
	file, err := ParseSource(src, C, "compress.c")
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Fns) != 1 {
		t.Fatalf("fns = %+v, want compressBound", file.Fns)
	}
	fn := file.Fns[0]
	if fn.Name != "compressBound" || fn.Blocked != "" || fn.Returns != "int" || len(fn.Params) != 1 || fn.Params[0].Type != "int" {
		t.Errorf("compressBound = %+v, want an unblocked int(int) export", fn)
	}
}

func TestCRealParseErrorStillBlocks(t *testing.T) {
	src := []byte("int bad( { return 1; }\nuLong ZEXPORT good(uLong n) { return n; }\n")
	file, err := ParseSource(src, C, "m.c")
	if err != nil {
		t.Fatal(err)
	}
	// The error makes the parser drop `bad` entirely; that is fine, exporting it is not. Track the whole
	// contract so an empty Fns slice (or a vanished `good`) cannot make this test pass on nothing.
	seenGood := false
	for _, fn := range file.Fns {
		if fn.Name == "good" {
			seenGood = true
			if fn.Blocked != "" {
				t.Errorf("the intact function was blocked by its neighbour's parse error: %+v", fn)
			}
		}
		if fn.Name == "bad" && fn.Blocked == "" {
			t.Errorf("bad should remain blocked: %+v", fn)
		}
	}
	if !seenGood {
		t.Fatalf("good not found in %+v; the parse dropped the entire file", file.Fns)
	}
}
