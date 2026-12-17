package record

import (
	"fmt"
	"math"
	"strings"
)

// kotlinRecorder writes a Recorder.kt for a Kotlin unit: the literal arguments, one call per line, the same
// shape the Java and C harnesses print. Kotlin is compiled, so a value of the wrong type is a compile error
// rather than a case that proves nothing.
func kotlinRecorder(plan map[string]planEntry, className, ktPackage string, only map[string]bool, extras ...[]inputCall) string {
	var b strings.Builder
	b.WriteString("import kotlin.math.*\n")
	if ktPackage != "" {
		// Real Kotlin units live in packages (Arrow: arrow.core); the Recorder is in the default package,
		// so it needs the unit's package import to resolve top-level and extension functions.
		b.WriteString("import " + ktPackage + ".*\n")
	}
	b.WriteString("\n")
	b.WriteString("fun emit(fn: String, args: String, value: Any?) {\n")
	b.WriteString("    println(\"{\\\"fn\\\":\\\"\" + fn + \"\\\",\\\"args\\\":\" + args + \",\\\"ok\\\":\" + json(value) + \"}\")\n")
	b.WriteString("}\n\n")
	b.WriteString("fun fail(fn: String, args: String, t: Throwable) {\n")
	b.WriteString("    val msg = (t::class.simpleName ?: \"Error\") + \": \" + (t.message ?: \"\")\n")
	b.WriteString("    val escaped = msg.replace(\"\\\\\\\\\", \"\\\\\\\\\\\\\\\\\").replace(\"\\\"\", \"\\\\\\\"\").replace(\"\\n\", \"\\\\n\")\n")
	b.WriteString("    println(\"{\\\"fn\\\":\\\"\" + fn + \"\\\",\\\"args\\\":\" + args + \",\\\"error\\\":\\\"\" + escaped + \"\\\"}\")\n")
	b.WriteString("}\n\n")
	b.WriteString(`fun json(v: Any?): String = when (v) {
    null -> "null"
    is String -> quote(v)
    is Char -> quote(v.toString())
    is Double -> when {
        v.isNaN() -> "{\"\$number\":\"NaN\"}"
        v.isInfinite() -> "{\"\$number\":\"" + (if (v > 0) "Infinity" else "-Infinity") + "\"}"
        v == 0.0 && 1.0 / v < 0 -> "{\"\$number\":\"-0\"}"
        v == floor(v) && abs(v) < 1e15 -> v.toLong().toString()
        else -> v.toString()
    }
    is Float -> json(v.toDouble())
    is Number, is Boolean -> v.toString()
    else -> quote(v.toString())
}

fun quote(s: String): String {
    val b = StringBuilder("\"")
    for (c in s) {
        when {
            c == '"' -> b.append("\\\"")
            c == '\\' -> b.append("\\\\")
            c == '\n' -> b.append("\\n")
            c == '\r' -> b.append("\\r")
            c == '\t' -> b.append("\\t")
            c < ' ' -> b.append("\\u%04x".format(c.code))
            else -> b.append(c)
        }
    }
    return b.append('"').toString()
}

`)
	var callLines []string
	for name, entry := range plan {
		if len(only) > 0 && !only[name] {
			continue
		}
		calls := planCalls(entry.Types)
		for _, args := range calls {
			lits := make([]string, len(args))
			for i, v := range args {
				lits[i] = KotlinLiteral(v, entry.Types[i])
			}
			// A promoted unit is a proxy, so the callable is `TimerPromoted.doubled` — the plan carries that path. The
			// bare name is what a free function is called by.
			callee := name
			if entry.Path != "" {
				callee = entry.Path
			}
			invocation := kotlinInvocation(callee, lits, entry.Extension)
			argsJSON := kotlinString(wireArgsJSON(args, entry.Types))
			callLines = append(callLines, "try { emit("+fmt.Sprintf("%q", name)+", "+argsJSON+", "+invocation+") }\ncatch (t: Throwable) { fail("+fmt.Sprintf("%q", name)+", "+argsJSON+", t) }")
		}
	}
	// Calls from --inputs: written into Recorder.kt, the way the plan calls are.
	for _, list := range extras {
		for _, c := range list {
			entry, ok := plan[c.Fn]
			if !ok || (len(only) > 0 && !only[c.Fn]) || len(c.Args) != len(entry.Types) {
				continue
			}
			lits := make([]string, len(c.Args))
			for i, v := range c.Args {
				lits[i] = KotlinLiteral(v, entry.Types[i])
			}
			callee := c.Fn
			if entry.Path != "" {
				callee = entry.Path
			}
			invocation := kotlinInvocation(callee, lits, entry.Extension)
			argsJSON := kotlinString(wireArgsJSON(c.Args, entry.Types))
			callLines = append(callLines, "try { emit("+fmt.Sprintf("%q", c.Fn)+", "+argsJSON+", "+invocation+") }\ncatch (t: Throwable) { fail("+fmt.Sprintf("%q", c.Fn)+", "+argsJSON+", t) }")
		}
	}
	// The JVM caps one method at 64 KB of bytecode. 2,300 --inputs calls in a single main() overflowed
	// kotlinc with "Method too large: RecorderKt.main ()V", so calls live in parts of 100.
	const partSize = 100
	var mainCalls strings.Builder
	part := 0
	for i := 0; i < len(callLines); i += partSize {
		end := i + partSize
		if end > len(callLines) {
			end = len(callLines)
		}
		fmt.Fprintf(&b, "fun gaCalls%d() {\n", part)
		for _, line := range callLines[i:end] {
			b.WriteString("    " + line + "\n")
		}
		b.WriteString("}\n\n")
		fmt.Fprintf(&mainCalls, "    gaCalls%d()\n", part)
		part++
	}
	b.WriteString("fun main() {\n" + mainCalls.String() + "}\n")
	return b.String()
}

// KotlinLiteral writes one Go value as a Kotlin expression.
func KotlinLiteral(v any, dialect string) string {
	switch x := v.(type) {
	case int64:
		return kotlinIntLiteral(x, dialect)
	case float64:
		if dialect == "float32" {
			// A Kotlin Float parameter cannot take a Double literal: write 0.5f / Float.NaN /
			// Float.POSITIVE_INFINITY instead (kotlinc: actual type is Double, but Float was expected).
			switch {
			case x != x:
				return "Float.NaN"
			case x > 1e308:
				return "Float.POSITIVE_INFINITY"
			case x < -1e308:
				return "Float.NEGATIVE_INFINITY"
			}
			lit := fmt.Sprintf("%v", x)
			if !strings.ContainsAny(lit, ".eE") {
				lit += ".0"
			}
			return lit + "f"
		}
		switch {
		case x != x:
			return "Double.NaN"
		case x > 1e308:
			return "Double.POSITIVE_INFINITY"
		case x < -1e308:
			return "Double.NEGATIVE_INFINITY"
		}
		if dialect == "int" || dialect == "long" || dialect == "short" || dialect == "byte" {
			// --inputs numbers decode as float64: an Int parameter still needs an Int literal, not 5.0.
			return kotlinIntLiteral(int64(x), dialect)
		}
		lit := fmt.Sprintf("%v", x)
		// Kotlin does not widen an Int literal to Double: a whole float like 2 must be written 2.0, or
		// `half(2)` fails with "actual type is Int, but Double was expected".
		if (dialect == "float" || dialect == "double") && !strings.ContainsAny(lit, ".eE") {
			lit += ".0"
		}
		return lit
	case bool:
		return fmt.Sprintf("%v", x)
	case string:
		if dialect == "char" {
			return "'" + strings.ReplaceAll(strings.ReplaceAll(x, `\`, `\\`), "'", `\'`) + "'"
		}
		return kotlinString(x)
	}
	return "null"
}

// wireArgsJSON is the case's arguments as the wire spells them, unquoted.
func wireArgsJSON(args []any, types []string) string {
	parts := make([]string, len(args))
	for i, v := range args {
		// Raw characters, not \uXXXX: Kotlin has no \u escape in string literals, and a source file is
		// UTF-8 anyway. Writing the escape produced cases whose arguments were the six characters u d 8 3 d
		// — which the recording then showed as a mismatch in a port that was right.
		parts[i] = wireJSONUTF8(v, types[i])
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// kotlinString writes a Kotlin string literal: $ starts a template there, so it is escaped where Java would
// not need to.
func kotlinString(s string) string {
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
		case '$':
			b.WriteString(`\$`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// wireJSONUTF8 is wireJSON with real characters: only what JSON itself needs escaping is escaped.
func wireJSONUTF8(v any, dialect string) string {
	s := wireJSON(v, dialect)
	if !strings.HasPrefix(s, `"`) {
		return s
	}
	// Rebuild the string from the value: wireJSON escaped every non-ASCII rune, and the escapes are what
	// we are undoing.
	if str, ok := v.(string); ok {
		if dialect == "char" {
			str = string([]rune(str)[:1])
		}
		return rawJSONString(str)
	}
	return s
}

// rawJSONString quotes a string for JSON, leaving every character that JSON allows as itself.
func rawJSONString(s string) string {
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
			if r < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, r)
				continue
			}
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// kotlinIntLiteral writes an integer for the declared Kotlin width: Kotlin does not widen integer literals,
// so a Long parameter needs 7L, a Short parameter (7).toShort() and a Byte parameter (7).toByte(). A plain
// 7 reached them as an Int literal and kotlinc answered "actual type is 'Int', but 'Long'/'Short' was expected".
func kotlinIntLiteral(n int64, dialect string) string {
	switch dialect {
	case "long":
		if n == math.MinInt64 {
			// `-9223372036854775808L` is out of range in Kotlin: unary minus applies after the literal.
			return "Long.MIN_VALUE"
		}
		return fmt.Sprintf("%dL", n)
	case "short":
		return fmt.Sprintf("(%d).toShort()", n)
	case "byte":
		return fmt.Sprintf("(%d).toByte()", n)
	}
	return fmt.Sprintf("%d", n)
}

// kotlinInvocation spells one call. An extension function's first parameter is the receiver:
// `receiver.escaped(args...)`, not `escaped(receiver, args...)`.
func kotlinInvocation(callee string, lits []string, extension bool) string {
	if extension && len(lits) > 0 {
		return fmt.Sprintf("%s.%s(%s)", lits[0], callee, strings.Join(lits[1:], ", "))
	}
	return fmt.Sprintf("%s(%s)", callee, strings.Join(lits, ", "))
}
