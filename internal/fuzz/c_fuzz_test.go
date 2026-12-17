package fuzz

import (
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

func TestCFuzzSourceCppCarriesStringEmitterAndStd17(t *testing.T) {
	src := cFuzzSource("m.cc", true, []cases.Case{{Fn: "foo"}},
		map[string][]string{"foo": {}}, map[string]string{"foo": "String"})
	if !strings.Contains(src, "const std::string &v") {
		t.Errorf("C++ fuzz harness has no std::string emit overload:\n%s", src)
	}
	if !strings.Contains(src, `emit_str("foo"`) {
		t.Errorf("C++ fuzz harness does not emit the string answer:\n%s", src)
	}
}
