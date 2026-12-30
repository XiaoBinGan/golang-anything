package record

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
)

// csharpRecorder writes a Program.cs that calls every planned function with literal arguments and prints one
// line per call. dotnet has System.Text.Json in its standard library, but the case's own arguments still
// have to be written out: the harness is generated source, so the compiler checks every literal.
func csharpRecorder(plan map[string]planEntry, className, classNamespace string, only map[string]bool, extras ...[]inputCall) string {
	var b strings.Builder
	b.WriteString("using System;\nusing System.Collections.Generic;\nusing System.Globalization;\nusing System.IO;\nusing System.Text.Json;\n")
	// A unit from a real project lives in a namespace and the recorder does not: without this line every call
	// site fails with CS0103 ("MathUtils does not exist in the current context"), which is what `Newtonsoft.Json`
	// answered once its siblings stopped being copied.
	if classNamespace != "" {
		b.WriteString("using " + classNamespace + ";\n")
	}
	b.WriteString("\n")
	b.WriteString("public static class Recorder\n{\n")
	// The retry runner stops this recorder on a case that runs past the per-case
	// limit and starts it again with the resume flags: cases before `from` are
	// replayed without printing, omitted indices are skipped, and progress names
	// each case just before it runs.
	b.WriteString(`	static int gaFrom = 0;
	static HashSet<int> gaOmit = new HashSet<int>();
	static StreamWriter gaProgress = null;

	static void GaInit() {
		try {
			var fp = Environment.GetEnvironmentVariable("GOLANG_ANYTHING_RECORD_FLAGS");
			if (!string.IsNullOrEmpty(fp)) {
				using (var doc = JsonDocument.Parse(File.ReadAllText(fp))) {
					var root = doc.RootElement;
					if (root.TryGetProperty("from", out var fromEl)) gaFrom = fromEl.GetInt32();
					if (root.TryGetProperty("omit", out var omitEl) && omitEl.ValueKind == JsonValueKind.Array) {
						foreach (var item in omitEl.EnumerateArray()) gaOmit.Add(item.GetInt32());
					}
				}
			}
		} catch (Exception) { }
		var pp = Environment.GetEnvironmentVariable("GOLANG_ANYTHING_PROGRESS");
		if (string.IsNullOrEmpty(pp)) pp = Environment.GetEnvironmentVariable("RUST_ANYTHING_PROGRESS");
		if (!string.IsNullOrEmpty(pp)) {
			try { gaProgress = new StreamWriter(pp, true); gaProgress.AutoFlush = true; } catch (Exception) { gaProgress = null; }
		}
	}

	static int GaBegin(int index) {
		if (gaOmit.Contains(index)) return 0;
		if (gaProgress != null) { gaProgress.WriteLine(index); gaProgress.Flush(); }
		return index < gaFrom ? 1 : 2;
	}

	static void GaDone() {
		if (gaProgress != null) { gaProgress.WriteLine("end"); gaProgress.Flush(); gaProgress.Close(); gaProgress = null; }
	}

`)
	b.WriteString("\tstatic string Json(object? v) => v switch\n\t{\n")
	b.WriteString("\t\tnull => \"null\",\n")
	b.WriteString("\t\tstring s => JsonSerializer.Serialize(s),\n")
	b.WriteString("\t\tchar c => JsonSerializer.Serialize(c.ToString()),\n")
	b.WriteString("\t\tdouble d when double.IsNaN(d) => \"{\\\"$number\\\":\\\"NaN\\\"}\",\n")
	b.WriteString("\t\tdouble d when double.IsPositiveInfinity(d) => \"{\\\"$number\\\":\\\"Infinity\\\"}\",\n")
	b.WriteString("\t\tdouble d when double.IsNegativeInfinity(d) => \"{\\\"$number\\\":\\\"-Infinity\\\"}\",\n")
	b.WriteString("\t\t_ => JsonSerializer.Serialize(v),\n\t};\n\n")

	// Every call is two lines (the try and its catch). They go into batch methods rather than one Main:
	// 2,000+ --inputs calls in one method is what javac refused for Java ("try 语句的代码过长"), and C# has
	// the same 64 KB method body limit.
	var lines []string
	caseIndex := 0
	addCall := func(name string, lits []string, wire []any, types []string) {
		argsJSON := csString(wireArgsJSON(wire, types))
		invocation := fmt.Sprintf("%s.%s(%s)", className, name, strings.Join(lits, ", "))
		index := caseIndex
		caseIndex++
		state := fmt.Sprintf("gaState%d", index)
		at := strconv.Itoa(index)
		lines = append(lines, "\t\tint "+state+" = GaBegin("+at+");")
		lines = append(lines, "\t\tif ("+state+" == 2) { try { Console.WriteLine(\"{\\\"fn\\\":\\\"\" + "+csString(name)+
			" + \"\\\",\\\"args\\\":\" + "+argsJSON+" + \",\\\"ok\\\":\" + Json("+invocation+") + \"}\" ) ; }")
		lines = append(lines, "\t\tcatch (Exception e) { Console.WriteLine(\"{\\\"fn\\\":\\\"\" + "+csString(name)+
			" + \"\\\",\\\"args\\\":\" + "+argsJSON+" + \",\\\"error\\\":\\\"\" + "+csString("")+
			" + e.GetType().Name + \": \" + Escape(e.Message) + \"\\\"}\" ) ; } }")
		lines = append(lines, "\t\telse if ("+state+" == 1) { try { "+invocation+"; } catch (Exception) { } }")
	}

	for name, entry := range plan {
		if len(only) > 0 && !only[name] {
			continue
		}
		for _, args := range planCalls(entry.Types) {
			// The coercion happens once, before both the literal and the wire: casting inside `CsLiteral`
			// only made the compiled call numeric while `args.jsonl` still carried `-1`, `true` and `"a"`.
			// A recorded case has to be the call the port will actually receive.
			wire := make([]any, len(args))
			lits := make([]string, len(args))
			for i, v := range args {
				wire[i] = csNumeric(v, entry.Types[i])
				lits[i] = CsLiteral(wire[i], entry.Types[i])
			}
			addCall(name, lits, wire, entry.Types)
		}
	}
	// Calls from --inputs: the ones a person supplies when the generator's values cannot reach a branch.
	// Unlike the generated table, these values are typed by the caller: coerce or truncate them the way
	// csNumeric does and a request for Int("abc") turns into a call with 294. Validate each value against
	// the declared parameter and say why a line was skipped, as the Go recorder does.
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
				w, lit, ok := csharpInputLiteral(v, entry.Types[i])
				if !ok {
					fmt.Fprintf(os.Stderr, "golang-anything: note: %s argument %d is not a %s literal\n",
						c.Fn, i, entry.Types[i])
					valid = false
					break
				}
				wire[i], lits[i] = w, lit
			}
			if valid {
				addCall(c.Fn, lits, wire, entry.Types)
			}
		}
	}

	const perMethod = 300 // 150 calls: two lines each
	var names []string
	for start := 0; start < len(lines); start += perMethod {
		end := start + perMethod
		if end > len(lines) {
			end = len(lines)
		}
		n := len(names)
		names = append(names, fmt.Sprintf("Batch%d", n))
		b.WriteString(fmt.Sprintf("\tstatic void Batch%d()\n\t{\n%s\n\t}\n", n, strings.Join(lines[start:end], "\n")))
	}
	b.WriteString("\tpublic static void Main()\n\t{\n")
	b.WriteString("\t\tGaInit();\n")
	for _, n := range names {
		b.WriteString("\t\t" + n + "();\n")
	}
	b.WriteString("\t\tGaDone();\n")
	b.WriteString("\t}\n")
	b.WriteString("\tstatic string Escape(string s) => s.Replace(\"\\\\\", \"\\\\\\\\\").Replace(\"\\\"\", \"\\\\\\\"\").Replace(\"\\n\", \"\\\\n\");\n")
	b.WriteString("}\n")
	return b.String()
}

// csString writes a C# string literal, verbatim where that is simpler.
func csString(s string) string {
	var b strings.Builder
	b.WriteString("@\"")
	for _, r := range s {
		if r == '"' {
			b.WriteString(`""`)
			continue
		}
		b.WriteRune(r)
	}
	b.WriteByte('"')
	return b.String()
}

// csLiteral writes one Go value as a C# expression.
func CsLiteral(v any, dialect string) string {
	// A numeric parameter must get a numeric literal, and `ulong`/`uint` need the cast: the value table is
	// shared across types, so `IntLength(ulong)` was handed `1` and `true` and dotnet answered CS1503.
	numeric := map[string]bool{"int": true, "long": true, "ulong": true, "uint": true, "short": true,
		"ushort": true, "byte": true, "sbyte": true}
	if numeric[strings.TrimSuffix(dialect, "?")] {
		var n int64
		switch x := v.(type) {
		case int64:
			n = x
		case float64:
			n = int64(x)
		case bool:
			if x {
				n = 1
			}
		case string:
			d := 0
			for _, r := range x {
				d += int(r)
			}
			n = int64(d)
		}
		if dialect == "ulong" || dialect == "uint" || dialect == "ushort" || dialect == "byte" {
			if n < 0 {
				n = -n
			}
		}
		if strings.TrimSuffix(dialect, "?") != "int" {
			return fmt.Sprintf("(%s)%d", strings.TrimSuffix(dialect, "?"), n)
		}
		return fmt.Sprintf("%d", n)
	}
	if dialect == "decimal" {
		// C# decimal has no implicit conversion from double: the literal carries the m suffix and no exponent.
		switch x := v.(type) {
		case int64:
			return fmt.Sprintf("%dm", x)
		case float64:
			return strconv.FormatFloat(x, 'f', -1, 64) + "m"
		}
		return "0m"
	}
	switch x := v.(type) {
	case int64:
		return fmt.Sprintf("%d", x)
	case float64:
		if dialect == "float32" {
			// A C# float parameter has no implicit conversion from a double literal: write 0.5f / float.NaN.
			switch {
			case x != x:
				return "float.NaN"
			case x > math.MaxFloat32:
				return "float.PositiveInfinity"
			case x < -math.MaxFloat32:
				return "float.NegativeInfinity"
			case x != 0 && math.Abs(x) < math.SmallestNonzeroFloat32:
				// 1e-300f is CS0594 (constant out of range for float); the double rounds to 0.0f.
				if x < 0 {
					return "-0.0f"
				}
				return "0.0f"
			}
			lit := fmt.Sprintf("%v", x)
			if !strings.ContainsAny(lit, ".eE") {
				lit += ".0"
			}
			return lit + "f"
		}
		switch {
		case x != x:
			return "double.NaN"
		case x > 1e308:
			return "double.PositiveInfinity"
		case x < -1e308:
			return "double.NegativeInfinity"
		}
		return fmt.Sprintf("%v", x)
	case bool:
		return fmt.Sprintf("%v", x)
	case string:
		if dialect == "char" {
			runes := []rune(x)
			if len(runes) == 1 {
				if lit, ok := csharpCharLiteral(runes[0]); ok {
					return lit
				}
			}
			return "null"
		}
		return csString(x)
	}
	return "null"
}

// csharpCharLiteral writes one rune as a C# char literal. A backslash or newline was copied verbatim
// before, so `--inputs '["\\"]'` produced `'\'` and broke the generated file; a rune outside the BMP has
// no single UTF-16 code unit to be a C# char at all.
func csharpCharLiteral(r rune) (string, bool) {
	if r > 0xFFFF || (r >= 0xD800 && r <= 0xDFFF) {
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
	// Controls and the Unicode line separators cannot stand raw in C# source.
	if r < 0x20 || r == 0x7F || r == 0x85 || r == 0x2028 || r == 0x2029 {
		return fmt.Sprintf(`'\u%04x'`, r), true
	}
	return "'" + string(r) + "'", true
}

// csharpInputLiteral validates one JSON-decoded --inputs argument against the parameter's dialect and
// returns the value that goes on the wire with the C# expression that passes it. Generated calls keep
// using CsLiteral: their tables are already the right kinds, and a wrong input is skipped with a note
// rather than compiled into an expression that makes dotnet fail the whole recording.
func csharpInputLiteral(v any, dialect string) (any, string, bool) {
	literalInt := func(n int64) (any, string, bool) {
		switch dialect {
		case "int":
			return n, strconv.FormatInt(n, 10), true
		case "long", "short", "sbyte":
			return n, fmt.Sprintf("(%s)%d", dialect, n), true
		}
		return nil, "", false
	}
	literalUint := func(n uint64) (any, string, bool) {
		switch dialect {
		case "ulong":
			return n, fmt.Sprintf("(ulong)%d", n), true
		case "uint", "ushort", "byte":
			return n, fmt.Sprintf("(%s)%d", dialect, n), true
		}
		return nil, "", false
	}
	switch dialect {
	case "int", "long", "short", "sbyte":
		n, ok := csharpInputSigned(v)
		if !ok || !csharpSignedFits(dialect, n) {
			return nil, "", false
		}
		return literalInt(n)
	case "uint", "ulong", "ushort", "byte":
		n, ok := csharpInputUnsigned(v)
		if !ok || !csharpUnsignedFits(dialect, n) {
			return nil, "", false
		}
		return literalUint(n)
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
		return s, csString(s), true
	case "char":
		s, ok := v.(string)
		if !ok {
			return nil, "", false
		}
		runes := []rune(s)
		if len(runes) != 1 {
			return nil, "", false
		}
		lit, ok := csharpCharLiteral(runes[0])
		if !ok {
			return nil, "", false
		}
		return s, lit, true
	case "float":
		f, ok := csharpInputFloat(v)
		if !ok {
			return nil, "", false
		}
		return f, CsLiteral(f, "float"), true
	case "float32":
		f, ok := csharpInputFloat(v)
		if !ok {
			return nil, "", false
		}
		return f, CsLiteral(f, "float32"), true
	case "decimal":
		f, ok := csharpInputFloat(v)
		if !ok || math.IsNaN(f) || math.IsInf(f, 0) || math.Abs(f) > 79228162514264337593543950335.0 ||
			(f != 0 && math.Abs(f) < 1e-28) {
			return nil, "", false
		}
		return f, CsLiteral(f, "decimal"), true
	case "any":
		switch x := v.(type) {
		case nil:
			return nil, "null", true
		case bool, string:
			return x, CsLiteral(x, "any"), true
		case int64:
			return x, strconv.FormatInt(x, 10), true
		case int:
			return int64(x), strconv.Itoa(x), true
		case float64:
			return x, CsLiteral(x, "any"), true
		}
	}
	return nil, "", false
}

// csharpInputSigned accepts the integral JSON number (float64 after decoding) or a test's integer.
func csharpInputSigned(v any) (int64, bool) {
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

func csharpSignedFits(dialect string, n int64) bool {
	switch dialect {
	case "int":
		return n >= math.MinInt32 && n <= math.MaxInt32
	case "short":
		return n >= math.MinInt16 && n <= math.MaxInt16
	case "sbyte":
		return n >= math.MinInt8 && n <= math.MaxInt8
	}
	return true
}

// csharpInputUnsigned rejects negatives (csNumeric took their absolute value for the generated table) and
// fractions, and checks the width before converting out of a float64.
func csharpInputUnsigned(v any) (uint64, bool) {
	switch x := v.(type) {
	case uint64:
		return x, true
	case int64:
		if x < 0 {
			return 0, false
		}
		return uint64(x), true
	case int:
		if x < 0 {
			return 0, false
		}
		return uint64(x), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x || x < 0 || x >= 18446744073709551616.0 {
			return 0, false
		}
		return uint64(x), true
	}
	return 0, false
}

func csharpUnsignedFits(dialect string, n uint64) bool {
	switch dialect {
	case "uint":
		return n <= math.MaxUint32
	case "ushort":
		return n <= math.MaxUint16
	case "byte":
		return n <= math.MaxUint8
	}
	return true
}

// csharpInputFloat accepts the JSON number (float64) or an integer supplied directly by a test.
func csharpInputFloat(v any) (float64, bool) {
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

// csNumeric turns a table value into the number the C# literal will be: booleans become 0/1, strings their
// rune sum, negatives their absolute value for the unsigned kinds. Everything else passes through.
func csNumeric(v any, dialect string) any {
	numeric := map[string]bool{"int": true, "long": true, "ulong": true, "uint": true, "short": true,
		"ushort": true, "byte": true, "sbyte": true}
	if !numeric[strings.TrimSuffix(dialect, "?")] {
		return v
	}
	var n int64
	switch x := v.(type) {
	case int64:
		n = x
	case float64:
		n = int64(x)
	case bool:
		if x {
			n = 1
		}
	case string:
		for _, r := range x {
			n += int64(r)
		}
	}
	switch strings.TrimSuffix(dialect, "?") {
	case "ulong", "uint", "ushort", "byte":
		if n < 0 {
			n = -n
		}
	}
	return n
}
