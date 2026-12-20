//go:build cgo

package ts

import "testing"

func TestKotlinWidthDialectsAreDistinct(t *testing.T) {
	cases := map[string]string{"Int": "int", "Long": "long", "Short": "short", "Byte": "byte", "Boolean": "boolean", "Boolean?": "boolean?", "Float": "float32", "Double": "float"}
	for in, want := range cases {
		if got := ktDialect(in); got != want {
			t.Errorf("ktDialect(%q) = %q, want %q", in, got, want)
		}
	}
}
