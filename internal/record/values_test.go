package record

import (
	"math"
	"testing"
)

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
	// Without the size check an empty table passes the loop below: the rule is "every value is non-nil",
	// and zero values satisfy it. The table has to carry both booleans for the control to mean anything.
	if len(nonNull) != 2 {
		t.Fatalf("boolean table = %v, want true and false", nonNull)
	}
	for _, v := range nonNull {
		if v == nil {
			t.Fatalf("boolean table must not contain nil: %v", nonNull)
		}
	}
	nullable := LiteralValues("boolean?")
	if len(nullable) != 3 {
		t.Fatalf("boolean? table = %v, want true, false and nil", nullable)
	}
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

func TestKotlinIntegerLiteralsCarryTheWidth(t *testing.T) {
	cases := []struct {
		n       int64
		dialect string
		want    string
	}{
		{7, "int", "7"},
		{7, "long", "7L"},
		{-9223372036854775808, "long", "Long.MIN_VALUE"},
		{7, "short", "(7).toShort()"},
		{7, "byte", "(7).toByte()"},
	}
	for _, c := range cases {
		if got := KotlinLiteral(c.n, c.dialect); got != c.want {
			t.Errorf("KotlinLiteral(%d, %q) = %s, want %s", c.n, c.dialect, got, c.want)
		}
	}
	if got := KotlinLiteral(float64(5), "long"); got != "5L" {
		t.Errorf("KotlinLiteral(5.0, long) = %s, want 5L", got)
	}
}

func TestByteTableStaysInOneByte(t *testing.T) {
	values := LiteralValues("byte")
	if len(values) == 0 {
		t.Fatal("byte table is empty; the range check below would pass on nothing")
	}
	for _, v := range values {
		n, ok := v.(int64)
		if !ok || n < 0 || n > 255 {
			t.Errorf("byte table has %v, want 0..255", v)
		}
	}
}

func TestUshortTableFitsSixteenBits(t *testing.T) {
	values := LiteralValues("ushort")
	if len(values) == 0 {
		t.Fatal("ushort table is empty; the range check below would pass on nothing")
	}
	for _, v := range values {
		n, ok := v.(int64)
		if !ok || n < 0 || n > 65535 {
			t.Errorf("ushort table has %v, want 0..65535", v)
		}
	}
}

func TestKotlinFloatLiteralsCarryTheFSuffix(t *testing.T) {
	cases := []struct {
		v    float64
		want string
	}{
		{0.5, "0.5f"},
		{2.0, "2.0f"},
		{math.NaN(), "Float.NaN"},
		{math.Inf(1), "Float.POSITIVE_INFINITY"},
		{math.Inf(-1), "Float.NEGATIVE_INFINITY"},
	}
	for _, c := range cases {
		if got := KotlinLiteral(c.v, "float32"); got != c.want {
			t.Errorf("KotlinLiteral(%v, float32) = %s, want %s", c.v, got, c.want)
		}
	}
}
