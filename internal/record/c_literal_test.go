package record

import "testing"

func TestCLiteralWritesIntegerDialectInputsAsIntegers(t *testing.T) {
	for _, c := range []struct {
		v       float64
		dialect string
		want    string
	}{
		{123456789, "int", "123456789L"},
		{-987654321, "int", "-987654321L"},
		{4294967295, "uint", "4294967295L"},
		{3.5, "float", "3.5"},
	} {
		if got := CLiteral(c.v, c.dialect); got != c.want {
			t.Errorf("CLiteral(%v, %q) = %q, want %q", c.v, c.dialect, got, c.want)
		}
	}
}
