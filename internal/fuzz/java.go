package fuzz

import (
	"fmt"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/record"
)

// javaFuzzSource writes a FuzzRunner.java that calls every fresh case with Java literals and prints one wire
// line per call. Java has no JSON in its stdlib, so the calls are compiled in, the way the recorder does it.
func javaFuzzSource(className, classPackage string, calls []cases.Case, types map[string][]string) string {
	var b strings.Builder
	if classPackage != "" {
		b.WriteString("import " + classPackage + "." + className + ";\n")
	}
	b.WriteString(`public final class FuzzRunner {
	static void emit(String fn, String argsJson, Object value) {
		System.out.println("{\"fn\":\"" + fn + "\",\"args\":" + argsJson + ",\"ok\":" + json(value) + "}");
	}
	static void fail(String fn, String argsJson, Throwable t) {
		String msg = t.getClass().getSimpleName() + ": " + String.valueOf(t.getMessage());
		msg = msg.replace("\\", "\\\\").replace("\"", "\\\"").replace("\n", "\\n");
		System.out.println("{\"fn\":\"" + fn + "\",\"args\":" + argsJson + ",\"error\":\"" + msg + "\"}");
	}
	static String json(Object v) {
		if (v == null) return "null";
		if (v instanceof String) return quote((String) v);
		if (v instanceof Character) return quote(String.valueOf(v));
		if (v instanceof Double) {
			double d = (Double) v;
			if (Double.isNaN(d)) return "{\"$number\":\"NaN\"}";
			if (Double.isInfinite(d)) return d > 0 ? "{\"$number\":\"Infinity\"}" : "{\"$number\":\"-Infinity\"}";
			if (d == 0 && 1 / d < 0) return "{\"$number\":\"-0\"}";
			if (d == Math.rint(d) && Math.abs(d) < 1e15) return Long.toString((long) d);
			return Double.toString(d);
		}
		if (v instanceof Float) return json(((Float) v).doubleValue());
		if (v instanceof Number || v instanceof Boolean) return String.valueOf(v);
		return quote(String.valueOf(v));
	}
	static String quote(String s) {
		StringBuilder o = new StringBuilder("\"");
		for (char c : s.toCharArray()) {
			if (c == '"') o.append("\\\"");
			else if (c == '\\') o.append("\\\\");
			else if (c == '\n') o.append("\\n");
			else if (c == '\r') o.append("\\r");
			else if (c == '\t') o.append("\\t");
			else if (c < 0x20) o.append(String.format("\\u%04x", (int) c));
			else o.append(c);
		}
		return o.append('"').toString();
	}
	public static void main(String[] args) {
`)
	for _, c := range calls {
		ts, ok := types[c.Fn]
		if !ok || len(ts) != len(c.Args) {
			continue
		}
		lits := make([]string, len(c.Args))
		for i, v := range c.Args {
			lits[i] = record.JavaLiteral(v, ts[i])
		}
		argsJSON := record.ArgsJSONLiteral(c.Args, ts)
		invocation := fmt.Sprintf("%s.%s(%s)", className, c.Fn, strings.Join(lits, ", "))
		b.WriteString("\t\ttry { emit(" + fmt.Sprintf("%q", c.Fn) + ", " + argsJSON + ", " + invocation + "); }\n")
		b.WriteString("\t\tcatch (Throwable t) { fail(" + fmt.Sprintf("%q", c.Fn) + ", " + argsJSON + ", t); }\n")
	}
	b.WriteString("\t}\n}\n")
	return b.String()
}
