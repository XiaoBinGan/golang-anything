//go:build cgo

package ts

import "testing"

func TestNarrowNumericDialectsForJavaCSharpSwift(t *testing.T) {
	java := map[string]string{"short": "short", "byte": "byte", "long": "long", "Long": "long", "int": "int",
		"float": "float32", "Float": "float32", "double": "float", "Double": "float", "BigDecimal": "decimal"}
	for in, want := range java {
		if got := javaDialect(in); got != want {
			t.Errorf("javaDialect(%q) = %q, want %q", in, got, want)
		}
	}
	cs := map[string]string{"short": "short", "byte": "byte", "sbyte": "sbyte", "ushort": "ushort", "long": "long",
		"float": "float32", "Single": "float32", "double": "float", "decimal": "decimal", "Decimal": "decimal"}
	for in, want := range cs {
		if got := csDialect(in); got != want {
			t.Errorf("csDialect(%q) = %q, want %q", in, got, want)
		}
	}
	sw := map[string]string{"Int8": "sbyte", "UInt8": "byte", "Int16": "short", "UInt16": "ushort",
		"Int32": "int", "UInt32": "uint", "Int64": "long", "UInt64": "ulong", "Float": "float32", "Double": "float"}
	for in, want := range sw {
		if got := swiftType(in); got != want {
			t.Errorf("swiftType(%q) = %q, want %q", in, got, want)
		}
	}
}
