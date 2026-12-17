package record

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// csharpRecorder writes a Program.cs that calls every planned function with literal arguments and prints one
// line per call. dotnet has System.Text.Json in its standard library, but the case's own arguments still
// have to be written out: the harness is generated source, so the compiler checks every literal.
func csharpRecorder(plan map[string]planEntry, className, classNamespace string, only map[string]bool, extras ...[]inputCall) string {
	var b strings.Builder
	b.WriteString("using System;\nusing System.Globalization;\nusing System.Text.Json;\n")
	// A unit from a real project lives in a namespace and the recorder does not: without this line every call
	// site fails with CS0103 ("MathUtils does not exist in the current context"), which is what `Newtonsoft.Json`
	// answered once its siblings stopped being copied.
	if classNamespace != "" {
		b.WriteString("using " + classNamespace + ";\n")
	}
	b.WriteString("\n")
	b.WriteString("public static class Recorder\n{\n")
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
	addCall := func(name string, lits []string, wire []any, types []string) {
		argsJSON := csString(wireArgsJSON(wire, types))
		invocation := fmt.Sprintf("%s.%s(%s)", className, name, strings.Join(lits, ", "))
		lines = append(lines, "\t\ttry { Console.WriteLine(\"{\\\"fn\\\":\\\"\" + "+csString(name)+
			" + \"\\\",\\\"args\\\":\" + "+argsJSON+" + \",\\\"ok\\\":\" + Json("+invocation+") + \"}\") ; }")
		lines = append(lines, "\t\tcatch (Exception e) { Console.WriteLine(\"{\\\"fn\\\":\\\"\" + "+csString(name)+
			" + \"\\\",\\\"args\\\":\" + "+argsJSON+" + \",\\\"error\\\":\\\"\" + "+csString("")+
			" + e.GetType().Name + \": \" + Escape(e.Message) + \"\\\"}\") ; }")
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
	for _, list := range extras {
		for _, c := range list {
			entry, ok := plan[c.Fn]
			if !ok || (len(only) > 0 && !only[c.Fn]) || len(c.Args) != len(entry.Types) {
				continue
			}
			wire := make([]any, len(c.Args))
			lits := make([]string, len(c.Args))
			for i, v := range c.Args {
				wire[i] = csNumeric(v, entry.Types[i])
				lits[i] = CsLiteral(wire[i], entry.Types[i])
			}
			addCall(c.Fn, lits, wire, entry.Types)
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
	for _, n := range names {
		b.WriteString("\t\t" + n + "();\n")
	}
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
			return "'" + strings.ReplaceAll(string([]rune(x)[:1]), "'", `\'`) + "'"
		}
		return csString(x)
	}
	return "null"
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
