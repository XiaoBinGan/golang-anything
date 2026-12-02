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
