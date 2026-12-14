//go:build cgo

package translate

import "testing"

func TestPythonTranslatesStringHelpers(t *testing.T) {
	src := []byte(`APP_DOCS = {"README.md", "NOTICE", "LICENSE"}

def notice(name):
    return name in APP_DOCS or re.fullmatch(r"OFL-[A-Za-z0-9_.-]+\.txt", name) is not None

def count(text):
    return len(text.split())

def is_blank(text):
    return text.strip() == ""
`)
	u := translatePython(src)
	for _, name := range []string{"notice", "count", "is_blank"} {
		fn, ok := u.Funcs[name]
		if !ok {
			t.Fatalf("%s was not translated: %v", name, u.Skipped)
		}
		t.Logf("%s(%v) %s {\n%s\n}", fn.Name, fn.Params, fn.Returns, fn.Body)
	}
	if len(u.Consts) != 1 {
		t.Errorf("the set constant should be emitted: %v", u.Consts)
	}
	// The membership must be a map lookup, not a scan: that is what the Go side of a set is.
	notice := u.Funcs["notice"]
	if notice.Returns != "bool" {
		t.Errorf("notice should answer bool, got %q", notice.Returns)
	}
}

func TestPythonRefusesWhatItCannotPinDown(t *testing.T) {
	u := translatePython([]byte(`def f(x):
    return x

def g(x):
    return x.split(",")

def h(*args):
    return None
`))
	if _, ok := u.Funcs["f"]; ok {
		t.Error("f's parameter has no type the body pins down")
	}
	if _, ok := u.Funcs["g"]; !ok {
		t.Errorf("g should translate: %v", u.Skipped)
	}
	if u.Skipped["f"] == "" {
		t.Error("the refusal should say why")
	}
}
