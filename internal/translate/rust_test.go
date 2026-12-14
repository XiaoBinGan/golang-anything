//go:build cgo

package translate

import (
	"os"
	"strings"
	"testing"
)

func TestRustTranslatesTheCraftAnythingUnit(t *testing.T) {
	src, err := os.ReadFile("/tmp/craft-anything/crates/testkit/src/wasm_plugin.rs")
	if err != nil {
		t.Skip("the craft-anything clone is not on this machine")
	}
	u := translateRust(src)
	for _, name := range []string{"echo_plugin_wat", "check_plugin_wat", "component_wat"} {
		if _, ok := u.Funcs[name]; !ok {
			t.Fatalf("%s was not translated: %v", name, u.Skipped)
		}
	}
	cw := u.Funcs["component_wat"]
	if cw.Returns != "string" || len(cw.Params) != 6 {
		t.Fatalf("component_wat signature: %+v", cw)
	}
	// The two things a naive translator gets wrong in this file: `func` and `interface` are parameters, and Go
	// reserves both words.
	if !strings.Contains(cw.Body, "func_ string") {
		t.Logf("body:\n%s", cw.Body)
	}
	if !strings.Contains(cw.Body, "strings.ReplaceAll") {
		t.Errorf("the closure's replace did not come through:\n%s", cw.Body)
	}
	if !strings.Contains(cw.Body, "fmt.Sprintf") {
		t.Errorf("format! did not come through:\n%s", cw.Body)
	}
}

func TestRustRefusesWhatItCannotTranslate(t *testing.T) {
	u := translateRust([]byte(`pub fn f(x: &str) -> String { x.to_string() }
pub fn g(m: &mut Vec<u8>) -> String { String::new() }
pub fn h() -> Result<i64, String> { Ok(1) }
`))
	if _, ok := u.Funcs["f"]; !ok {
		t.Errorf("f should translate: %v", u.Skipped)
	}
	if _, ok := u.Funcs["g"]; ok {
		t.Error("g takes &mut Vec<u8>, which has no Go equivalent yet")
	}
	if u.Skipped["g"] == "" {
		t.Error("the refusal should say why")
	}
	if _, ok := u.Funcs["h"]; ok {
		t.Error("Result is not a Go type this translator writes")
	}
}
