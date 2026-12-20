package spec

import (
	"os"
	"path/filepath"
	"testing"
)

func TestApproveAndCheck(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "spec", "cases"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "spec", "cases", "hello.json")
	if err := os.WriteFile(p, []byte(`{"name":"hello"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if o, err := Check(dir, nil); err != nil || o.OK {
		t.Fatalf("check before approve = %+v, %v", o, err)
	}
	if o, err := Approve(dir, nil); err != nil || !o.OK {
		t.Fatalf("approve = %+v, %v", o, err)
	}
	if o, err := Check(dir, nil); err != nil || !o.OK {
		t.Fatalf("check = %+v, %v", o, err)
	}
	if err := os.WriteFile(p, []byte(`{"name":"changed"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if o, err := Check(dir, nil); err != nil || o.OK || len(o.Changed) != 1 {
		t.Fatalf("changed check = %+v, %v", o, err)
	}
}
