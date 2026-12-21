package sourcemap

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseAndOriginal(t *testing.T) {
	m, err := Parse(`{"version":3,"sources":["../src/a.ts"],"names":[],"mappings":"AAAA,SAEI;;E"}`, "/repo/dist")
	if err != nil {
		t.Fatal(err)
	}
	if o := m.Original(0, 8); o == nil || o.Line != 0 || o.Column != 0 {
		t.Fatalf("o=%+v", o)
	}
	if o := m.Original(0, 9); o == nil || o.Line != 2 || o.Column != 4 || o.File != "/repo/src/a.ts" {
		t.Fatalf("o=%+v", o)
	}
	if o := m.Original(2, 5); o != nil {
		t.Fatalf("o=%+v", o)
	}
}

func TestFieldsRunOn(t *testing.T) {
	m, err := Parse(`{"version":3,"sources":["a.ts"],"mappings":"IACE;AAEA"}`, "/repo/dist")
	if err != nil {
		t.Fatal(err)
	}
	if o := m.Original(0, 4); o == nil || o.Line != 1 || o.Column != 2 {
		t.Fatalf("o=%+v", o)
	}
	if o := m.Original(1, 0); o == nil || o.Line != 3 || o.Column != 2 {
		t.Fatalf("o=%+v", o)
	}
}

func TestForScriptDataURL(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "a.js")
	if err := os.WriteFile(script, []byte("//# sourceMappingURL=data:application/json;base64,eyJ2ZXJzaW9uIjozLCJzb3VyY2VzIjpbXSwibWFwcGluZ3MiOiIifQ=="), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := ForScript(script)
	if err != nil || m == nil {
		t.Fatalf("m=%v err=%v", m, err)
	}
}
