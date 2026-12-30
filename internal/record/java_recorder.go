package record

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
)

// javaRecorder writes a Recorder.java that calls every planned function with literal arguments and prints
// one line per call. A JVM has no JSON in its standard library and writing a parser into the harness would
// be a second thing to get wrong; the literals come from values.go, which reads the same pool.
//
// The harness answers the same shape the other recorders do: {"fn":…,"ok":…} or {"fn":…,"error":…}.
func javaRecorder(plan map[string]planEntry, className, classPackage string, only map[string]bool, extras ...[]inputCall) string {
	var b strings.Builder
	b.WriteString("import java.util.*;\n")
	// A unit from a real project lives in a package, and the recorder is in the default one: without this line javac answers "找不到符号 CharUtils" for every call site.
	if classPackage != "" {
		b.WriteString("import " + classPackage + "." + className + ";\n")
	}
	b.WriteString("\n")
	b.WriteString("public final class Recorder {\n")
	// The retry runner stops this recorder on a case that runs past the per-case
	// limit and starts it again with the resume flags: cases before `from` are
	// replayed without printing (so the original's state is preserved), omitted
	// indices are skipped, and progress names each case just before it runs.
	b.WriteString(`	static int gaFrom = 0;
	static final java.util.Set<Integer> gaOmit = new java.util.HashSet<Integer>();
	static java.io.PrintWriter gaProgress = null;

	static void gaInit() {
		try {
			String fp = System.getenv("GOLANG_ANYTHING_RECORD_FLAGS");
			if (fp != null && !fp.isEmpty()) {
				String text = new String(java.nio.file.Files.readAllBytes(java.nio.file.Paths.get(fp)), java.nio.charset.StandardCharsets.UTF_8);
				java.util.regex.Matcher fm = java.util.regex.Pattern.compile("\"from\"\\s*:\\s*([0-9]+)").matcher(text);
				if (fm.find()) gaFrom = Integer.parseInt(fm.group(1));
				java.util.regex.Matcher om = java.util.regex.Pattern.compile("\"omit\"\\s*:\\s*\\[([^\\]]*)\\]").matcher(text);
				if (om.find()) {
					for (String part : om.group(1).split(",")) {
						part = part.trim();
						if (!part.isEmpty()) gaOmit.add(Integer.valueOf(Integer.parseInt(part)));
					}
				}
			}
		} catch (Throwable t) { }
		String pp = System.getenv("GOLANG_ANYTHING_PROGRESS");
		if (pp == null || pp.isEmpty()) pp = System.getenv("RUST_ANYTHING_PROGRESS");
		if (pp != null && !pp.isEmpty()) {
			try { gaProgress = new java.io.PrintWriter(new java.io.FileWriter(pp, true)); } catch (Throwable t) { gaProgress = null; }
		}
	}

	static int gaBegin(int index) {
		if (gaOmit.contains(Integer.valueOf(index))) return 0;
		if (gaProgress != null) {
			gaProgress.println(index);
			gaProgress.flush();
		}
		return index < gaFrom ? 1 : 2;
	}

	static void gaDone() {
		if (gaProgress != null) {
			gaProgress.println("end");
			gaProgress.flush();
			gaProgress.close();
			gaProgress = null;
		}
	}

`)
	b.WriteString("\tstatic void emit(String fn, String argsJson, Object value) {\n")
	b.WriteString("\t\tSystem.out.println(\"{\\\"fn\\\":\\\"\" + fn + \"\\\",\\\"args\\\":\" + argsJson + \",\\\"ok\\\":\" + json(value) + \"}\");\n")
	b.WriteString("\t}\n")
	b.WriteString("\tstatic void fail(String fn, String argsJson, Throwable t) {\n")
	b.WriteString("\t\tString msg = t.getClass().getSimpleName() + \": \" + String.valueOf(t.getMessage());\n")
	// Use the same JSON quoting as successful values. The old field-specific
	// replace left tabs, carriage returns and other control bytes raw, so an
	// exception message could make the whole recording invalid JSONL.
	b.WriteString("\t\tSystem.out.println(\"{\\\"fn\\\":\\\"\" + fn + \"\\\",\\\"args\\\":\" + argsJson + \",\\\"error\\\":\" + quote(message(msg)) + \"}\");\n")
	b.WriteString("\t}\n")
	b.WriteString("\tstatic String json(Object v) {\n")
	b.WriteString("\t\tif (v == null) return \"null\";\n")
	b.WriteString("\t\tif (v instanceof String) return stringJson((String) v);\n")
	b.WriteString("\t\tif (v instanceof Character) return stringJson(String.valueOf(v));\n")
	b.WriteString("\t\tif (v instanceof Double) {\n")
	b.WriteString("\t\t\tdouble d = (Double) v;\n")
	b.WriteString("\t\t\tif (Double.isNaN(d)) return \"{\\\"$number\\\":\\\"NaN\\\"}\";\n")
	b.WriteString("\t\t\tif (Double.isInfinite(d)) return d > 0 ? \"{\\\"$number\\\":\\\"Infinity\\\"}\" : \"{\\\"$number\\\":\\\"-Infinity\\\"}\";\n")
	b.WriteString("\t\t\tif (d == 0 && 1 / d < 0) return \"{\\\"$number\\\":\\\"-0\\\"}\";\n")
	b.WriteString("\t\t\tif (d == Math.rint(d) && Math.abs(d) < 1e15) return Long.toString((long) d);\n")
	b.WriteString("\t\t\treturn Double.toString(d);\n")
	b.WriteString("\t\t}\n")
	b.WriteString("\t\tif (v instanceof Float) return json(((Float) v).doubleValue());\n")
	b.WriteString("\t\tif (v instanceof Number || v instanceof Boolean) return String.valueOf(v);\n")
	b.WriteString(`		if (v instanceof java.util.Map) {
			StringBuilder out = new StringBuilder("{");
			boolean first = true;
			for (java.util.Map.Entry<?, ?> entry : ((java.util.Map<?, ?>) v).entrySet()) {
				if (!first) out.append(',');
				first = false;
				out.append(quote(message(String.valueOf(entry.getKey())))).append(':').append(json(entry.getValue()));
			}
			return out.append('}').toString();
		}
		if (v instanceof Iterable) {
			StringBuilder out = new StringBuilder("[");
			boolean first = true;
			for (Object item : (Iterable<?>) v) {
				if (!first) out.append(',');
				first = false;
				out.append(json(item));
			}
			return out.append(']').toString();
		}
		if (v.getClass().isArray()) {
			int n = java.lang.reflect.Array.getLength(v);
			StringBuilder out = new StringBuilder("[");
			for (int i = 0; i < n; i++) {
				if (i > 0) out.append(',');
				out.append(json(java.lang.reflect.Array.get(v, i)));
			}
			return out.append(']').toString();
		}
		return quote(String.valueOf(v));
	}
`)
	b.WriteString(`	static String stringJson(String s) {
		if (hasLoneSurrogate(s)) {
			StringBuilder o = new StringBuilder("{\"$utf16\":[");
			for (int i = 0; i < s.length(); i++) {
				if (i > 0) o.append(',');
				o.append((int) s.charAt(i));
			}
			return o.append("]}").toString();
		}
		return quote(s);
	}

	static boolean hasLoneSurrogate(String s) {
		for (int i = 0; i < s.length(); i++) {
			char c = s.charAt(i);
			if (Character.isHighSurrogate(c) && i + 1 < s.length() && Character.isLowSurrogate(s.charAt(i + 1))) {
				i++;
			} else if (Character.isSurrogate(c)) {
				return true;
			}
		}
		return false;
	}

	// An error message or a map key stays a JSON string. A lone half cannot survive as text, so it
	// becomes the replacement character with the same rule the other recorders use.
	static String message(String s) {
		StringBuilder o = new StringBuilder();
		for (int i = 0; i < s.length(); i++) {
			char c = s.charAt(i);
			if (Character.isHighSurrogate(c) && i + 1 < s.length() && Character.isLowSurrogate(s.charAt(i + 1))) {
				o.append(c).append(s.charAt(++i));
			} else {
				o.append(Character.isSurrogate(c) ? (char) 0xFFFD : c);
			}
		}
		return o.toString();
	}

	static String quote(String s) {
		StringBuilder o = new StringBuilder("\"");
		for (char c : s.toCharArray()) {
			if (c == '"') o.append("\\\"");
			else if (c == '\\') o.append("\\\\");
			else if (c == '\n') o.append("\\n");
			else if (c == '\r') o.append("\\r");
			else if (c == '\t') o.append("\\t");
			else if (c < 0x20 || Character.isSurrogate(c)) o.append(String.format("\\u%04x", (int) c));
			else o.append(c);
		}
		return o.append('"').toString();
	}
`)
	// Each call is a try/catch pair. They are not all written into main: a method's bytecode is limited to 64 KB,
	// and 2,454 --inputs calls made javac answer "try 语句的代码过长". Batches of 150 calls go into separate
	// static methods that main calls in order.
	var lines []string
	caseIndex := 0
	addCall := func(name, invocation string, argsJSON string) {
		index := caseIndex
		caseIndex++
		state := fmt.Sprintf("gaState%d", index)
		at := strconv.Itoa(index)
		lines = append(lines, "\t\tint "+state+" = gaBegin("+at+");")
		lines = append(lines, "\t\tif ("+state+" == 2) { try { emit("+fmt.Sprintf("%q", name)+", "+argsJSON+", "+invocation+"); } catch (Throwable t) { fail("+fmt.Sprintf("%q", name)+", "+argsJSON+", t); } }")
		lines = append(lines, "\t\telse if ("+state+" == 1) { try { "+invocation+"; } catch (Throwable t) { } }")
	}
	// `--only` has to reach this loop: it is written as Go source here, not as a driver that could read an
	// argument, so the filter belongs at generation time. Without it `record --only isAsciiPrintable` on a
	// real class still recorded all 411 cases of all 16 functions.
	for name, entry := range plan {
		if len(only) > 0 && !only[name] {
			continue
		}
		types := entry.Types
		for _, args := range planCalls(types) {
			call := make([]string, len(args))
			for i, v := range args {
				call[i] = JavaLiteral(v, types[i])
			}
			target := entry.Path
			if !strings.Contains(target, ".") {
				target = className + "." + name
			}
			invocation := fmt.Sprintf("%s(%s)", target, strings.Join(call, ", "))
			addCall(name, invocation, ArgsJSONLiteral(args, types))
		}
	}
	// Calls from --inputs: the ones a person supplies when the generator's values cannot reach a branch.
	// Unlike generated table values, these come straight from JSON: validate each one against the declared
	// Java type instead of letting JavaLiteral truncate a double to int, turn a string into null, or index
	// an empty string for char. A bad line is skipped with a note rather than making javac reject the whole
	// recording.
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
			call := make([]string, len(c.Args))
			valid := true
			for i, v := range c.Args {
				w, lit, ok := javaInputLiteral(v, entry.Types[i])
				if !ok {
					fmt.Fprintf(os.Stderr, "golang-anything: note: %s argument %d is not a %s literal\n",
						c.Fn, i, entry.Types[i])
					valid = false
					break
				}
				wire[i], call[i] = w, lit
			}
			if valid {
				target := entry.Path
				if !strings.Contains(target, ".") {
					target = className + "." + c.Fn
				}
				invocation := fmt.Sprintf("%s(%s)", target, strings.Join(call, ", "))
				addCall(c.Fn, invocation, ArgsJSONLiteral(wire, entry.Types))
			}
		}
	}
	const perMethod = 300 // 150 calls: two lines each
	var methods []string
	var names []string
	for start := 0; start < len(lines); start += perMethod {
		end := start + perMethod
		if end > len(lines) {
			end = len(lines)
		}
		n := len(names)
		names = append(names, fmt.Sprintf("batch%d", n))
		methods = append(methods, fmt.Sprintf("\tstatic void batch%d() {\n%s\n\t}\n", n, strings.Join(lines[start:end], "\n")))
	}
	for _, m := range methods {
		b.WriteString(m)
	}
	b.WriteString("\tpublic static void main(String[] args) {\n")
	b.WriteString("\t\tgaInit();\n")
	for _, n := range names {
		b.WriteString("\t\t" + n + "();\n")
	}
	b.WriteString("\t\tgaDone();\n")
	b.WriteString("\t}\n}\n")
	return b.String()
}

// javaCharLiteral writes one rune as a Java char literal. Java chars are UTF-16 code units, so a rune
// outside the BMP has no single char to name. Control characters and source line separators are emitted as
// numeric casts instead of raw text; this also avoids Java's unicode-escape preprocessing.
func javaCharLiteral(r rune) (string, bool) {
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
		return fmt.Sprintf("(char)%d", r), true
	}
	return "'" + string(r) + "'", true
}

// javaUTF16Units reads the {"$utf16":[units]} marker used by the wire for strings JSON cannot spell.
// The marker is strict: exactly one member, an array, and every element an integer UTF-16 code unit.
// A marker with another field or a fractional unit is a malformed argument, not a value to approximate.
func javaUTF16Units(v any) ([]uint16, bool) {
	marker, ok := v.(map[string]any)
	if !ok || len(marker) != 1 {
		return nil, false
	}
	raw, ok := marker["$utf16"]
	if !ok {
		return nil, false
	}
	var items []any
	switch x := raw.(type) {
	case []any:
		items = x
	case []uint16:
		return x, true
	default:
		return nil, false
	}
	units := make([]uint16, 0, len(items))
	for _, item := range items {
		var n int64
		switch x := item.(type) {
		case int:
			n = int64(x)
		case int64:
			n = x
		case uint64:
			if x > 0xffff {
				return nil, false
			}
			n = int64(x)
		case float64:
			if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x || x < 0 || x > 0xffff {
				return nil, false
			}
			n = int64(x)
		default:
			return nil, false
		}
		if n < 0 || n > 0xffff {
			return nil, false
		}
		units = append(units, uint16(n))
	}
	return units, true
}

func javaUTF16StringLiteral(units []uint16) string {
	parts := make([]string, len(units))
	for i, unit := range units {
		parts[i] = strconv.Itoa(int(unit))
	}
	return "new String(new char[]{" + strings.Join(parts, ", ") + "})"
}

// javaInputSigned accepts integral JSON numbers (float64 after decoding) and integers supplied directly by
// a test. Fractions, non-numbers, NaN and values outside int64 are not integer arguments.
func javaInputSigned(v any) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case int:
		return int64(x), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x ||
			x < -9223372036854775808.0 || x >= 9223372036854775808.0 {
			return 0, false
		}
		return int64(x), true
	}
	return 0, false
}

func javaSignedFits(dialect string, n int64) bool {
	switch dialect {
	case "int":
		return n >= math.MinInt32 && n <= math.MaxInt32
	case "short":
		return n >= math.MinInt16 && n <= math.MaxInt16
	case "byte":
		return n >= math.MinInt8 && n <= math.MaxInt8
	}
	return true
}

// javaInputFloat accepts JSON numbers and numeric values supplied directly by a test.
func javaInputFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int64:
		return float64(x), true
	case int:
		return float64(x), true
	case uint64:
		return float64(x), true
	}
	return 0, false
}

// javaInputLiteral validates one JSON-decoded --inputs argument against the parameter dialect and returns
// the value that goes on the wire together with the Java expression that passes it. Generated table calls
// keep using JavaLiteral: those values already have the declared kind. A Java float parameter is a real
// float32, so the wire value is the rounded value the method actually receives, not the wider JSON number.
func javaInputLiteral(v any, dialect string) (any, string, bool) {
	switch dialect {
	case "int", "long", "short", "byte":
		n, ok := javaInputSigned(v)
		if !ok || !javaSignedFits(dialect, n) {
			return nil, "", false
		}
		return n, javaIntLiteral(n, dialect), true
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
		if v == nil {
			return nil, "null", true
		}
		if s, ok := v.(string); ok {
			return s, javaString(s), true
		}
		if units, ok := javaUTF16Units(v); ok {
			return units, javaUTF16StringLiteral(units), true
		}
		return nil, "", false
	case "char":
		if s, ok := v.(string); ok {
			runes := []rune(s)
			if len(runes) != 1 {
				return nil, "", false
			}
			lit, ok := javaCharLiteral(runes[0])
			if !ok {
				return nil, "", false
			}
			return s, lit, true
		}
		if units, ok := javaUTF16Units(v); ok && len(units) == 1 {
			return units, fmt.Sprintf("(char)%d", units[0]), true
		}
		return nil, "", false
	case "float", "float32":
		f, ok := javaInputFloat(v)
		if !ok {
			return nil, "", false
		}
		if dialect == "float32" {
			// The target parameter is float, not double: convert first so the wire and the call agree.
			f = float64(float32(f))
		}
		return f, JavaLiteral(f, dialect), true
	case "decimal":
		f, ok := javaInputFloat(v)
		if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, "", false
		}
		// BigDecimal has no NaN or infinity and no fixed width limit. JavaLiteral builds it from the
		// exact decimal spelling of the JSON number.
		return f, JavaLiteral(f, dialect), true
	case "any":
		switch x := v.(type) {
		case nil:
			return nil, "null", true
		case bool, string:
			return x, JavaLiteral(x, "any"), true
		case int64:
			return x, strconv.FormatInt(x, 10), true
		case int:
			return int64(x), strconv.Itoa(x), true
		case float64:
			return x, JavaLiteral(x, "any"), true
		}
	}
	return nil, "", false
}

// planCalls is the same paired walk and bounded cross product the other recorders do, over dialect names.
// PlanCalls is planCalls for the bench package: the same generated workload.
func PlanCalls(types []string) [][]any { return planCalls(types) }

func planCalls(types []string) [][]any {
	if len(types) == 0 {
		return [][]any{{}}
	}
	tables := make([][]any, len(types))
	longest := 0
	for i, t := range types {
		tables[i] = LiteralValues(t)
		if len(tables[i]) > longest {
			longest = len(tables[i])
		}
	}
	var calls [][]any
	for i := 0; i < longest; i++ {
		args := make([]any, len(tables))
		for j := range tables {
			args[j] = tables[j][i%len(tables[j])]
		}
		calls = append(calls, args)
	}
	const head = 6
	truncated := make([][]any, len(tables))
	for i := range tables {
		if len(tables[i]) > head {
			truncated[i] = tables[i][:head]
		} else {
			truncated[i] = tables[i]
		}
	}
	if len(truncated) <= 3 {
		stack := [][]any{{}}
		for _, column := range truncated {
			var next [][]any
			for _, prefix := range stack {
				for _, v := range column {
					row := append(append([]any{}, prefix...), v)
					next = append(next, row)
				}
			}
			stack = next
		}
		calls = append(calls, stack...)
	} else {
		for j := range truncated {
			for _, v := range tables[j] {
				args := make([]any, len(tables))
				for k := range tables {
					args[k] = tables[k][0]
				}
				args[j] = v
				calls = append(calls, args)
			}
		}
	}
	return calls
}

// argsJSONLiteral writes the arguments as a Java string holding the JSON the case file needs.
func ArgsJSONLiteral(args []any, types []string) string {
	parts := make([]string, len(args))
	for i, v := range args {
		parts[i] = wireJSON(v, types[i])
	}
	return javaString("[" + strings.Join(parts, ",") + "]")
}

// wireJSON is the value as the wire spells it: the same markers the other recorders write.
func wireJSON(v any, dialect string) string {
	switch x := v.(type) {
	case []uint16:
		parts := make([]string, len(x))
		for i, unit := range x {
			parts[i] = strconv.Itoa(int(unit))
		}
		return `{"$utf16":[` + strings.Join(parts, ",") + `]}`
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float64:
		switch {
		case math.IsNaN(x):
			return `{"$number":"NaN"}`
		case math.IsInf(x, 1):
			return `{"$number":"Infinity"}`
		case math.IsInf(x, -1):
			return `{"$number":"-Infinity"}`
		case x == 0 && math.Signbit(x):
			return `{"$number":"-0"}`
		}
		return strconv.FormatFloat(x, 'g', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case string:
		if dialect == "char" {
			return stringJSON(string([]rune(x)[:1]))
		}
		return stringJSON(x)
	}
	return "null"
}

// stringJSON quotes a string for the wire, escaping what would end it.
func stringJSON(s string) string {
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
			// Non-ASCII stays as UTF-8: JSON allows it, and \u%04x on a rune above 0xFFFF wrote five hex
			// digits (\u1f600), which Go's JSON decoder read as \u1f60 followed by "0" — an emoji argument
			// became "ὠ0" in cases.jsonl while the original had answered the emoji.
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
