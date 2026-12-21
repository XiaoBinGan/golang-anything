package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseContinuationAndEncoding(t *testing.T) {
	dir := t.TempDir()
	text := "# Port rules\n\n- Dates are UTC, never the\n  local time zone.\n- keep  key order\n"
	if err := os.WriteFile(filepath.Join(dir, "RULES.md"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Read(dir)
	if err != nil || len(got) != 2 || got[0] != "Dates are UTC, never the local time zone." || got[1] != "keep key order" {
		t.Fatalf("rules=%v err=%v", got, err)
	}
	wide := string([]byte{0xff, 0xfe})
	// write UTF-16LE BOM plus "- wide rule\n"
	u := []uint16{'#', ' ', 'w', 'i', 'd', 'e', '\n', '-', ' ', 'r', 'u', 'l', 'e', '\n'}
	out := []byte{0xff, 0xfe}
	for _, x := range u {
		out = append(out, byte(x), byte(x>>8))
	}
	_ = wide
	if err := os.WriteFile(filepath.Join(dir, "RULES.md"), out, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = Read(dir)
	if err != nil || len(got) != 1 || got[0] != "rule" {
		t.Fatalf("utf16 rules=%v err=%v", got, err)
	}
	o, err := Add(dir, []string{"new  rule"})
	if err != nil || len(o.Added) != 1 {
		t.Fatalf("add=%+v err=%v", o, err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "RULES.md"))
	if len(raw) < 2 || raw[0] != 0xff || raw[1] != 0xfe || !strings.Contains(string(raw), "n\x00e\x00w\x00") {
		t.Fatalf("encoding not preserved: % x", raw)
	}
}
