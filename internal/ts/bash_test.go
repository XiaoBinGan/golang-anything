//go:build cgo

package ts

import "testing"

func TestBashExportsReadsFunctionsAndPositionalArgs(t *testing.T) {
	src := []byte("f() {\n  echo hi\n}\nfunction g {\n  echo \"$1 $2\"\n}\n_hidden() { true; }\n")
	f, err := ParseSource(src, Bash, "lib.sh")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Fns) != 2 {
		t.Fatalf("Bash exports = %d, want 2: %+v", len(f.Fns), f.Fns)
	}
	if f.Fns[0].Name != "f" || len(f.Fns[0].Params) != 0 {
		t.Errorf("first Bash export = %+v", f.Fns[0])
	}
	if f.Fns[1].Name != "g" || len(f.Fns[1].Params) != 2 || f.Fns[1].Params[0].Name != "arg1" {
		t.Errorf("second Bash export = %+v", f.Fns[1])
	}
}
