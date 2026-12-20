//go:build cgo

package ts

import "testing"

func TestCppNamespaceFunctionKeepsQualifiedNameAndStringView(t *testing.T) {
	src := []byte("namespace f3d::detail {\nsize_t levenshtein(const std::string_view& a, const std::string_view& b) { return 0; }\n}\n")
	file, err := ParseSource(src, Cpp, "levenshtein.cxx")
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Fns) != 1 {
		t.Fatalf("fns = %+v", file.Fns)
	}
	fn := file.Fns[0]
	if fn.Name != "f3d::detail::levenshtein" {
		t.Errorf("name = %q, want qualified name", fn.Name)
	}
	if fn.Returns != "int" || len(fn.Params) != 2 || fn.Params[0].Type != "String" || fn.Params[1].Type != "String" {
		t.Errorf("fn = %+v, want int(String,String)", fn)
	}
}
