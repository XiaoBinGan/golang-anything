//go:build cgo

package ts

import "testing"

func TestKotlinExtensionReceiverBecomesFirstParam(t *testing.T) {
	src := []byte("package arrow.core\npublic fun String.escaped(): String = replace(\"a\", \"b\")\n")
	file, err := ParseSource(src, Kotlin, "string.kt")
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Fns) != 1 {
		t.Fatalf("fns = %+v", file.Fns)
	}
	fn := file.Fns[0]
	if fn.Name != "escaped" || !fn.Extension || fn.Returns != "String" {
		t.Fatalf("fn = %+v, want escaped extension returning String", fn)
	}
	if len(fn.Params) != 1 || fn.Params[0].Name != "receiver" || fn.Params[0].Type != "String" {
		t.Errorf("params = %+v, want receiver: String first", fn.Params)
	}
}

func TestKotlinNormalFunctionHasNoExtension(t *testing.T) {
	file, err := ParseSource([]byte("fun twice(n: Int): String = n.toString()\n"), Kotlin, "M.kt")
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Fns) != 1 || file.Fns[0].Extension || file.Fns[0].Returns != "String" || len(file.Fns[0].Params) != 1 {
		t.Errorf("fn = %+v, want a normal String-returning function", file.Fns)
	}
}

func TestKotlinExpressionBodyWithoutReturnTypeIsBlocked(t *testing.T) {
	file, err := ParseSource([]byte("package demo\nfun add(a: Int, b: Int) = a + b\n"), Kotlin, "Demo.kt")
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Fns) != 1 {
		t.Fatalf("fns = %+v, want one", file.Fns)
	}
	if file.Fns[0].Blocked == "" {
		t.Fatalf("expression body without an explicit return type must be blocked: %+v", file.Fns[0])
	}
}

func TestKotlinExplicitReturnTypeExpressionBodyStaysPlanned(t *testing.T) {
	file, err := ParseSource([]byte("fun twice(n: Int): Int = n * 2\n"), Kotlin, "M.kt")
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Fns) != 1 || file.Fns[0].Blocked != "" || file.Fns[0].Returns != "int" {
		t.Fatalf("explicit expression body = %+v, want unblocked returning int", file.Fns)
	}
}
