//go:build cgo

package ts

import (
	"strings"
	"testing"
)

func TestUnsupportedTypesAreBlockedNotPlanned(t *testing.T) {
	cases := []struct {
		name string
		lang Lang
		file string
		src  string
		fn   string
	}{
		{"java array param", Java, "M.java",
			"public final class M {\n  public static int first(int[] xs) { return xs.length; }\n}\n", "first"},
		{"java void return", Java, "M.java",
			"public final class M {\n  public static void noop(int n) {}\n}\n", "noop"},
		{"kotlin list param", Kotlin, "M.kt",
			"fun first(xs: List<Int>): Int { return xs.size }\n", "first"},
		{"csharp list param", CSharp, "M.cs",
			"public static class M {\n  public static int First(List<int> xs) { return xs.Count; }\n}\n", "First"},
		{"swift array param", Swift, "M.swift",
			"public func first(_ xs: [Int]) -> Int { return xs.count }\n", "first"},
		{"swift void return", Swift, "M.swift",
			"public func noop(_ n: Int) { }\n", "noop"},
		{"swift optional param", Swift, "M.swift",
			"public func maybe(_ s: String?) -> String? { return s }\n", "maybe"},
		{"swift optional return", Swift, "M.swift",
			"public func num(_ n: Int?) -> Int? { return n }\n", "num"},
		{"c++ struct param", Cpp, "M.cpp",
			"struct Row { int n; };\nint get(Row r) { return r.n; }\n", "get"},
		{"c++ struct return", Cpp, "M.cpp",
			"struct Row { int n; };\nRow make() { return Row{1}; }\n", "make"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			file, err := ParseSource([]byte(c.src), c.lang, c.file)
			if err != nil {
				t.Fatal(err)
			}
			for _, fn := range file.Fns {
				if fn.Name != c.fn {
					continue
				}
				if fn.Blocked == "" || !strings.Contains(fn.Blocked, "recorder") {
					t.Errorf("%s should be blocked with a recorder reason, got %+v", c.fn, fn)
				}
				return
			}
			t.Fatalf("%s not found in %+v", c.fn, file.Fns)
		})
	}
}

func TestSupportedTypesStayUnblocked(t *testing.T) {
	file, err := ParseSource([]byte("public final class M {\n  public static int tw(int n) { return n * 2; }\n}\n"), Java, "M.java")
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Fns) != 1 || file.Fns[0].Blocked != "" {
		t.Errorf("supported Java export was blocked: %+v", file.Fns)
	}
	swift, err := ParseSource([]byte("public func good(_ n: Int) -> Int { return n + 1 }\n"), Swift, "M.swift")
	if err != nil {
		t.Fatal(err)
	}
	if len(swift.Fns) != 1 || swift.Fns[0].Blocked != "" {
		t.Errorf("supported Swift export was blocked: %+v", swift.Fns)
	}
	cpp, err := ParseSource([]byte("struct Row { int n; };\nint twice(int n) { return n * 2; }\n"), Cpp, "M.cpp")
	if err != nil {
		t.Fatal(err)
	}
	if len(cpp.Fns) != 1 || cpp.Fns[0].Blocked != "" {
		t.Errorf("supported C++ export was blocked: %+v", cpp.Fns)
	}
}
