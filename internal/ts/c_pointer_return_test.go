//go:build cgo

package ts

import "testing"

func TestCPointerReturnIsAString(t *testing.T) {
	src := []byte("const char *echo(const char *s) { return s; }\n")
	file, err := ParseSource(src, C, "m.c")
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Fns) != 1 {
		t.Fatalf("fns = %+v, want echo", file.Fns)
	}
	fn := file.Fns[0]
	if fn.Returns != "String" || len(fn.Params) != 1 || fn.Params[0].Type != "String" {
		t.Errorf("echo = %+v, want String return and String param", fn)
	}
}
