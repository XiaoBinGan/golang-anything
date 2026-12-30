package record

import (
	"fmt"
	"math"
	"os"
	"strconv"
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
	// quote handles every control character, not just a newline; a tab or
	// carriage return in an exception message must not split or invalidate JSONL.
	b.WriteString("    println(\"{\\\"fn\\\":\\\"\" + fn + \"\\\",\\\"args\\\":\" + args + \",\\\"error\\\":\" + quote(msg) + \"}\")\n")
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
    is Map<*, *> -> v.entries.joinToString(separator = ",", prefix = "{", postfix = "}") { quote(it.key.toString()) + ":" + json(it.value) }
    is Iterable<*> -> v.joinToString(separator = ",", prefix = "[", postfix = "]") { json(it) }
    else -> if (v.javaClass.isArray) {
        val n = java.lang.reflect.Array.getLength(v)
        (0 until n).joinToString(separator = ",", prefix = "[", postfix = "]") { json(java.lang.reflect.Array.get(v, it)) }
    } else quote(v.toString())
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
	// The retry runner stops this recorder on a case that runs past the per-case
	// limit and starts it again with the resume flags: cases before `from` are
	// replayed without printing, omitted indices are skipped, and progress names
	// each case just before it runs.
	b.WriteString(`var gaFrom = 0
val gaOmit = HashSet<Int>()
var gaProgress: java.io.PrintWriter? = null

fun gaInit() {
    try {
        val fp = System.getenv("GOLANG_ANYTHING_RECORD_FLAGS")
        if (fp != null && fp.isNotEmpty()) {
            val text = String(java.nio.file.Files.readAllBytes(java.nio.file.Paths.get(fp)), java.nio.charset.StandardCharsets.UTF_8)
            val fm = Regex("\"from\"\\s*:\\s*(\\d+)").find(text)
            if (fm != null) gaFrom = fm.groupValues[1].toInt()
            val om = Regex("\"omit\"\\s*:\\s*\\[([^\\]]*)\\]").find(text)
            if (om != null) {
                for (part in om.groupValues[1].split(",")) {
                    val t = part.trim()
                    if (t.isNotEmpty()) gaOmit.add(t.toInt())
                }
            }
        }
    } catch (t: Throwable) { }
    var pp = System.getenv("GOLANG_ANYTHING_PROGRESS")
    if (pp == null || pp.isEmpty()) pp = System.getenv("RUST_ANYTHING_PROGRESS")
    if (pp != null && !pp.isEmpty()) {
        try { gaProgress = java.io.PrintWriter(java.io.FileWriter(pp, true), true) } catch (t: Throwable) { gaProgress = null }
    }
}

fun gaBegin(index: Int): Int {
    if (gaOmit.contains(index)) return 0
    val p = gaProgress
    if (p != null) {
        p.println(index)
        p.flush()
    }
    return if (index < gaFrom) 1 else 2
}

fun gaDone() {
    val p = gaProgress
    if (p != null) {
        p.println("end")
        p.flush()
        p.close()
        gaProgress = null
    }
}

`)
	var callLines []string
	caseIndex := 0
	addCall := func(name, argsJSON, invocation string) {
		index := caseIndex
		caseIndex++
		state := fmt.Sprintf("gaState%d", index)
		at := strconv.Itoa(index)
		callLines = append(callLines,
			"val "+state+" = gaBegin("+at+")\n"+
				"if ("+state+" == 2) { try { emit("+fmt.Sprintf("%q", name)+", "+argsJSON+", "+invocation+") } catch (t: Throwable) { fail("+fmt.Sprintf("%q", name)+", "+argsJSON+", t) } }\n"+
				"else if ("+state+" == 1) { try { "+invocation+" } catch (t: Throwable) { } }")
	}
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
			addCall(name, argsJSON, invocation)
		}
	}
	// Calls from --inputs: written into Recorder.kt, the way the plan calls are.
	// Unlike generated table values, these come straight from JSON: validate each one against the declared
	// Kotlin type instead of letting KotlinLiteral truncate a fraction, wrap a width, or write an invalid
	// Char. A bad line is skipped with a note rather than making kotlinc reject the whole recording.
	for _, list := range extras {
		for _, c := range list {
			entry, ok := plan[c.Fn]
			if !ok {
				if len(only) == 0 || only[c.Fn] {
					fmt.Fprintf(os.Stderr, "golang-anything: note: %s is not an export of this unit\n", c.Fn)
				}
				continue
			}
			if len(only) > 0 && !only[c.Fn] {
				continue
			}
			if len(c.Args) != len(entry.Types) {
				fmt.Fprintf(os.Stderr, "golang-anything: note: %s takes %d argument(s), the input has %d\n",
					c.Fn, len(entry.Types), len(c.Args))
				continue
			}
			wire := make([]any, len(c.Args))
			lits := make([]string, len(c.Args))
			valid := true
			for i, v := range c.Args {
				w, lit, ok := kotlinInputLiteral(v, entry.Types[i])
				if !ok {
					fmt.Fprintf(os.Stderr, "golang-anything: note: %s argument %d is not a %s literal\n",
						c.Fn, i, entry.Types[i])
					valid = false
					break
				}
				wire[i], lits[i] = w, lit
			}
			if !valid {
				continue
			}
			callee := c.Fn
			if entry.Path != "" {
				callee = entry.Path
			}
			invocation := kotlinInvocation(callee, lits, entry.Extension)
			argsJSON := kotlinString(wireArgsJSON(wire, entry.Types))
			addCall(c.Fn, argsJSON, invocation)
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
	b.WriteString("fun main() {\n    gaInit()\n" + mainCalls.String() + "    gaDone()\n}\n")
	return b.String()
}

// KotlinLiteral writes one Go value as a Kotlin expression.
func KotlinLiteral(v any, dialect string) string {
	switch x := v.(type) {
	case int64:
		return kotlinIntLiteral(x, dialect)
	case float64:
		if dialect == "int" || dialect == "long" || dialect == "short" || dialect == "byte" {
			// --inputs numbers decode as float64: an Int parameter still needs an Int literal, not 5.0.
			// The input path validates the value first; this keeps generated table calls unchanged.
			switch {
			case math.IsNaN(x):
				return "Double.NaN"
			case x > 1e308:
				return "Double.POSITIVE_INFINITY"
			case x < -1e308:
				return "Double.NEGATIVE_INFINITY"
			}
			return kotlinIntLiteral(int64(x), dialect)
		}
		return kotlinFloatLiteral(x, dialect)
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

// kotlinFloatLiteral writes one Go float64 as a Kotlin Double or Float expression. The declared type decides
// the spelling: Float needs the f suffix, and a whole Double needs 2.0 because Kotlin does not widen an Int
// literal to Double. A Float outside float32's range becomes the infinity the compiler would store, and a
// nonzero value below float32's smallest subnormal becomes the signed zero the parameter receives.
func kotlinFloatLiteral(x float64, dialect string) string {
	if dialect == "float32" {
		switch {
		case math.IsNaN(x):
			return "Float.NaN"
		case math.IsInf(x, 1) || x > math.MaxFloat32:
			return "Float.POSITIVE_INFINITY"
		case math.IsInf(x, -1) || x < -math.MaxFloat32:
			return "Float.NEGATIVE_INFINITY"
		case x != 0 && math.Abs(x) < math.SmallestNonzeroFloat32:
			if math.Signbit(x) {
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
	lit := strconv.FormatFloat(x, 'g', -1, 64)
	if (dialect == "float" || dialect == "double") && !strings.ContainsAny(lit, ".eE") {
		lit += ".0"
	}
	return lit
}

// kotlinCharLiteral writes one rune as a Kotlin Char literal. Kotlin Chars are UTF-16 code units, so a rune
// outside the BMP has no single Char to name. Controls and Unicode line separators are escaped so they cannot
// break the generated source.
func kotlinCharLiteral(r rune) (string, bool) {
	if r < 0 || r > 0xFFFF || (r >= 0xD800 && r <= 0xDFFF) {
		return "", false
	}
	switch r {
	case '\\':
		return `'\\'`, true
	case '\'':
		return `'\''`, true
	case '\n':
		return `'\n'`, true
	case '\r':
		return `'\r'`, true
	case '\t':
		return `'\t'`, true
	}
	if r < 0x20 || r == 0x7F || r == 0x85 || r == 0x2028 || r == 0x2029 {
		return fmt.Sprintf(`'\u%04x'`, r), true
	}
	return "'" + string(r) + "'", true
}

// kotlinInputLiteral validates one JSON-decoded --inputs argument against the declared Kotlin dialect and
// returns the value that goes on the wire with the Kotlin expression that passes it. Generated table calls
// keep using KotlinLiteral: their values already have the declared kind. A Float parameter receives a real
// float32, so the wire value is the rounded value rather than the wider JSON number.
func kotlinInputLiteral(v any, dialect string) (any, string, bool) {
	switch dialect {
	case "int", "long", "short", "byte":
		n, ok := javaInputSigned(v)
		if !ok || !javaSignedFits(dialect, n) {
			return nil, "", false
		}
		return n, kotlinIntLiteral(n, dialect), true
	case "boolean":
		b, ok := v.(bool)
		if !ok {
			return nil, "", false
		}
		return b, strconv.FormatBool(b), true
	case "boolean?":
		if v == nil {
			return nil, "null", true
		}
		b, ok := v.(bool)
		if !ok {
			return nil, "", false
		}
		return b, strconv.FormatBool(b), true
	case "String":
		s, ok := v.(string)
		if !ok {
			return nil, "", false
		}
		return s, kotlinString(s), true
	case "char":
		s, ok := v.(string)
		if !ok {
			return nil, "", false
		}
		runes := []rune(s)
		if len(runes) != 1 {
			return nil, "", false
		}
		lit, ok := kotlinCharLiteral(runes[0])
		if !ok {
			return nil, "", false
		}
		return s, lit, true
	case "float", "double":
		f, ok := javaInputFloat(v)
		if !ok {
			return nil, "", false
		}
		return f, kotlinFloatLiteral(f, dialect), true
	case "float32":
		f, ok := javaInputFloat(v)
		if !ok {
			return nil, "", false
		}
		// The target is a Kotlin Float: round first so the compiled call and the recorded wire agree.
		f = float64(float32(f))
		return f, kotlinFloatLiteral(f, "float32"), true
	case "any":
		switch x := v.(type) {
		case nil:
			return nil, "null", true
		case bool, string:
			return x, KotlinLiteral(x, "any"), true
		case int64:
			return x, strconv.FormatInt(x, 10), true
		case int:
			return int64(x), strconv.Itoa(x), true
		case float64:
			return x, KotlinLiteral(x, "any"), true
		}
	}
	return nil, "", false
}

// wireArgsJSON is the case's arguments as the wire spells them, unquoted.
func wireArgsJSON(args []any, types []string) string {
	parts := make([]string, len(args))
	for i, v := range args {
		// Raw characters in the JSON, not a \uXXXX escape for every non-ASCII rune: the Kotlin string literal
		// writer escapes what the source needs. Writing every non-ASCII rune as an escape produced cases
		// whose arguments were the six characters u d 8 3 d — which the recording then showed as a mismatch
		// in a port that was right.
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
			if r < 0x20 || r == 0x7F || r == 0x85 || r == 0x2028 || r == 0x2029 {
				fmt.Fprintf(&b, `\u%04x`, r)
				continue
			}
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
