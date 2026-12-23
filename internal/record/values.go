package record

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/pool"
)

// The value tables for the languages whose harness is generated as source: Java, C and C++ cannot be handed
// a JSON value and asked to decode it without a parser, so the calls are written out as literals. The
// JavaScript, Python and Ruby recorders carry their own tables because their runtimes can read JSON; these
// three read the Go one.
//
// The strings come from pool.Values(), which is the same list the recorder for TypeScript uses, so a value
// nobody thought of is still in one place.

// LiteralValues answers the values one dialect type may take, as Go values.
func LiteralValues(dialect string) []any {
	strings := pool.Values()
	var out []any
	switch dialect {
	case "int":
		for _, n := range []int64{0, 1, -1, 2, 7, -13, 100, 1 << 20, -(1 << 20), math.MaxInt32, math.MinInt32} {
			out = append(out, n)
		}
	case "float", "float32":
		for _, f := range []float64{0, 1, -1, 2, 0.5, -0.5, 1e6, -1e6, math.NaN(), math.Inf(1), math.Inf(-1),
			3.0, math.SmallestNonzeroFloat64} {
			out = append(out, f)
		}
	case "decimal":
		// decimal/BigDecimal have no NaN or Infinity: the shared float table would write them as literals the
		// types cannot hold.
		for _, f := range []float64{0, 1, -1, 2, 0.5, -0.5, 1000, -1000, 3, 12345.6789} {
			out = append(out, f)
		}
	case "uint":
		// 32 bits: a value past the width is a literal the compiler refuses (CS0221 on
		// `(uint)1099511627776`), so the big ones belong to `ulong` alone.
		for _, n := range []int64{0, 1, 9, 10, 99, 100, 1000, 12345, 1 << 20, 4294967295} {
			out = append(out, n)
		}
	case "ushort":
		// 16 bits: 4294967295 in this table came from sharing it with uint, and C# answered CS0221 on
		// `(ushort)4294967295` while Swift's UInt16 could not hold it either.
		for _, n := range []int64{0, 1, 9, 10, 99, 100, 1000, 12345, 65535} {
			out = append(out, n)
		}
	case "byte", "sbyte":
		// One byte only: 4294967295 was in this table (shared with uint/ushort) and Kotlin's
		// `(4294967295).toByte()` failed with "value out of range" — the literal itself does not fit an Int.
		for _, n := range []int64{0, 1, 9, 10, 99, 100, 127} {
			out = append(out, n)
		}
	case "ulong":
		for _, n := range []int64{0, 1, 9, 10, 99, 100, 1000, 12345, 1 << 31, 1 << 40, 1 << 60} {
			out = append(out, n)
		}
	case "long":
		for _, n := range []int64{0, 1, -1, 2, 7, -13, 100, 12345, math.MinInt64, math.MaxInt64} {
			out = append(out, n)
		}
	case "short":
		for _, n := range []int64{0, 1, -1, 2, 7, -13, 100, 12345, -32768, 32767} {
			out = append(out, n)
		}
	case "boolean":
		// Non-nullable booleans (Java primitive boolean, Kotlin Boolean, C# bool, Swift Bool) must not be
		// handed nil: kotlinc answered "null cannot be a value of a non-null type Boolean" and dotnet
		// CS1503 "cannot convert <null> to bool". Nullable declarations use the "boolean?" dialect below.
		out = append(out, true, false)
	case "boolean?":
		// nil is a nullable boolean's third value (Java boxed Boolean, Kotlin Boolean?, C# bool?): without it
		// `BooleanUtils.negate` answered only true/false and its null branch — the one that matters — was
		// never called.
		out = append(out, true, false, nil)
	case "String":
		for _, s := range strings {
			out = append(out, s)
		}
	case "bytes":
		// A byte container, as the case file spells one: an array of numbers. The empty one and one with a NUL
		// are what a parser and a hash function answer differently on.
		out = append(out,
			[]any{},
			[]any{int64(104), int64(105)},
			[]any{int64(0), int64(255), int64(10)},
			[]any{int64(128), int64(0), int64(127), int64(65)},
		)
	case "char":
		out = append(out, "a", "Z", "0", " ", "é")
	default:
		// "any": a little of everything, so a port cannot pass by assuming one kind
		out = append(out, int64(0), int64(1), int64(-1), true, false)
		if len(strings) > 8 {
			strings = strings[:8]
		}
		for _, s := range strings {
			out = append(out, s)
		}
	}
	return out
}

// JavaLiteral writes one Go value as a Java expression. An optional dialect ("char" or "String") decides
// whether a one-rune string is a char literal or a String literal; without it the old one-rune heuristic is
// kept for callers that do not know the parameter type.
func JavaLiteral(v any, dialect ...string) string {
	d := ""
	if len(dialect) > 0 {
		d = dialect[0]
	}
	switch x := v.(type) {
	case int64:
		return javaIntLiteral(x, d)
	case float64:
		switch d {
		case "int", "long", "short", "byte":
			// --inputs numbers decode as float64: an integer parameter must still get an integer literal.
			// Before this, 123456789 became 1.23456789e+08 and javac rejected the double-to-int conversion.
			return javaIntLiteral(int64(x), d)
		}
		if d == "decimal" {
			// BigDecimal has no primitive conversion from a double literal: construct it from the digits.
			return `new java.math.BigDecimal("` + strconv.FormatFloat(x, 'f', -1, 64) + `")`
		}
		if d == "float32" {
			// Java needs an f suffix for a float parameter: a double literal is a lossy conversion error.
			switch {
			case math.IsNaN(x):
				return "Float.NaN"
			case math.IsInf(x, 1), x > math.MaxFloat32:
				return "Float.POSITIVE_INFINITY"
			case math.IsInf(x, -1), x < -math.MaxFloat32:
				return "Float.NEGATIVE_INFINITY"
			case x != 0 && math.Abs(x) < math.SmallestNonzeroFloat32:
				// 5e-324f is "浮点数过小" in javac; (float) of the double is 0.0.
				if x < 0 {
					return "-0.0f"
				}
				return "0.0f"
			}
			lit := strconv.FormatFloat(x, 'g', -1, 64)
			if !strings.ContainsAny(lit, ".eE") {
				lit += ".0"
			}
			return lit + "f"
		}
		switch {
		case math.IsNaN(x):
			return "Double.NaN"
		case math.IsInf(x, 1):
			return "Double.POSITIVE_INFINITY"
		case math.IsInf(x, -1):
			return "Double.NEGATIVE_INFINITY"
		}
		return strconv.FormatFloat(x, 'g', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case string:
		if d == "char" || (d == "" && len([]rune(x)) == 1) {
			return javaCharOrString(x)
		}
		return javaString(x)
	}
	return "null"
}

// javaCharOrString writes a one-rune value as a char literal, which is what a char parameter needs.
func javaCharOrString(s string) string {
	r := []rune(s)[0]
	if r == '\'' {
		// Same shape as the backslash below: the Java source is `'\''`, five characters, not six.
		return `'\''`
	}
	if r == '\\' {
		// A Java char literal for a backslash is `'\\'` as written in Java source, i.e. four characters: quote, backslash, backslash, quote. It used to carry two escaped
		// backslashes (`'\\\\'` in the output), which javac rejects with 未结束的字符文字 — that is what a real JDK unit found.
		return `'\\'`
	}
	if r < 0x20 {
		return fmt.Sprintf("(char)%d", r)
	}
	return "'" + string(r) + "'"
}

// javaString writes a Java string literal, escaping what would end it.
func javaString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 || r == 0x7F {
				// Java translates \uXXXX before parsing, so a unicode escape for a control character can
				// become raw source (or a line terminator) and break the string literal. Octal escapes name
				// the same UTF-16 code unit without going through that preprocessing.
				fmt.Fprintf(&b, `\%03o`, r)
				continue
			}
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// javaIntLiteral writes an integer for the declared Java width; shared by int64 table values and the
// float64 numbers that --inputs decodes.
func javaIntLiteral(x int64, d string) string {
	switch d {
	case "long":
		if x == math.MinInt64 {
			return "Long.MIN_VALUE"
		}
		return fmt.Sprintf("%dL", x)
	case "short":
		return fmt.Sprintf("(short)%d", x)
	case "byte":
		return fmt.Sprintf("(byte)%d", x)
	}
	if x > math.MaxInt32 || x < math.MinInt32 {
		return fmt.Sprintf("(int)%dL", x)
	}
	return strconv.FormatInt(x, 10)
}
