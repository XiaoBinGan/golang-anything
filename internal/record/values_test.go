package record

import "testing"

// TestJavaCharLiteralForABackslash: `javac` reads `'\\\\'` as an unterminated character literal, and a real JDK unit hit exactly that — `Objects.toString("x y z", '\\\\')` would not compile.
func TestJavaCharLiteralForABackslash(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"\\", `'\\'`},
		{"'", `'\''`},
		{"a", `'a'`},
		{"\x01", `(char)1`},
	} {
		if got := javaCharOrString(c.in); got != c.want {
			t.Errorf("javaCharOrString(%q) = %s, want %s", c.in, got, c.want)
		}
	}
}

func TestBooleanDialectsSplitNullableAndNonNull(t *testing.T) {
	nonNull := LiteralValues("boolean")
	for _, v := range nonNull {
		if v == nil {
			t.Fatalf("boolean table must not contain nil: %v", nonNull)
		}
	}
	nullable := LiteralValues("boolean?")
	hasNil := false
	for _, v := range nullable {
		if v == nil {
			hasNil = true
		}
	}
	if !hasNil {
		t.Fatalf("boolean? must carry nil: %v", nullable)
	}
}

func TestKotlinLiteralWritesWholeFloatAsDouble(t *testing.T) {
	if got := KotlinLiteral(float64(2), "float"); got != "2.0" {
		t.Errorf("KotlinLiteral(2.0) = %s, want 2.0", got)
	}
	if got := KotlinLiteral(0.5, "float"); got != "0.5" {
		t.Errorf("KotlinLiteral(0.5) = %s, want 0.5", got)
	}
	// A number from --inputs arrives as float64; an Int parameter must still get an Int literal.
	if got := KotlinLiteral(float64(5), "int"); got != "5" {
		t.Errorf("KotlinLiteral(5, int) = %s, want 5", got)
	}
}
