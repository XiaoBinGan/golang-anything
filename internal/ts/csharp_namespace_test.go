//go:build cgo

package ts

import "testing"

// TestCSharpClassesInsideNamespace: every real C# library puts its classes in a namespace, and the walk only
// looked at the root's children — `Newtonsoft.Json` answered "0 units" over 22 MB of source while Pester's
// namespace-less `Tracer.cs` worked. Found by analysing real repositories; the node that holds the classes is
// the namespace's `declaration_list`, one level below the namespace itself.
func TestCSharpClassesInsideNamespace(t *testing.T) {
	body := "public static class S\n{\n    public static bool IsEmpty(string v) { return v.Length == 0; }\n}\n"
	for name, src := range map[string]string{
		"plain":      body,
		"namespaced": "namespace A.B\n{\n" + body + "}\n",
	} {
		f, err := ParseSource([]byte(src), CSharp, "t.cs")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(f.Fns) != 1 || f.Fns[0].Name != "IsEmpty" {
			t.Fatalf("%s: got %d functions, want IsEmpty", name, len(f.Fns))
		}
	}
}
