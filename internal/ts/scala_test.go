//go:build cgo

package ts

import "testing"

func TestScalaExportsReadsObjectMethods(t *testing.T) {
	src := []byte("object Calc {\n  def twice(n: Int): Int = n * 2\n  def greet(name: String): String = \"hi \" + name\n}\nclass Util { def add(a: Int, b: Int): Int = a + b }\n")
	f, err := ParseSource(src, Scala, "Calc.scala")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Fns) != 2 {
		t.Fatalf("Scala exports = %d, want 2: %+v", len(f.Fns), f.Fns)
	}
	if f.Fns[0].Name != "twice" || f.Fns[0].Receiver != "Calc" || len(f.Fns[0].Params) != 1 || f.Fns[0].Params[0].Name != "n" || f.Fns[0].Returns != "Int" {
		t.Errorf("first Scala export = %+v", f.Fns[0])
	}
	if f.Fns[1].Name != "greet" || f.Fns[1].Receiver != "Calc" || len(f.Fns[1].Params) != 1 {
		t.Errorf("second Scala export = %+v", f.Fns[1])
	}
}
