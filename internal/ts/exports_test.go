package ts

import "testing"

func TestValidModuleBinding(t *testing.T) {
	if !ValidModuleBinding("foo_1") || ValidModuleBinding("class") || ValidModuleBinding("eval") || ValidModuleBinding("bad-name") {
		t.Fatal("binding validation")
	}
	r := ReExport{Kind: "all", From: "./a"}
	if r.From != "./a" {
		t.Fatal(r)
	}
}
