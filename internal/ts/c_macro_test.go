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
	for _, fn := range file.Fns {
		if fn.Name == "bad" && fn.Blocked == "" {
			t.Errorf("bad should remain blocked: %+v", fn)
		}
	}
}
