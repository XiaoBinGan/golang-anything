package fuzz

import (
	"fmt"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/record"
)

// csharpFuzzSource writes a Program.cs for one C# unit: the calls are compiled in with record.CsLiteral, and the
// printing helpers write the same wire lines as the other runners (NaN/Infinity/-0 as $number markers).
func csharpFuzzSource(className, classNamespace string, calls []cases.Case, types map[string][]string) string {
	var b strings.Builder
	b.WriteString("using System;\nusing System.Globalization;\nusing System.Text.Json;\n")
	if classNamespace != "" {
		b.WriteString("using " + classNamespace + ";\n")
	}
	b.WriteString(`
public static class FuzzRunner
{
	static string Json(object? v) => v switch
	{
		null => "null",
		string s => JsonSerializer.Serialize(s),
		char c => JsonSerializer.Serialize(c.ToString()),
		double d when double.IsNaN(d) => "{\"$number\":\"NaN\"}",
		double d when double.IsPositiveInfinity(d) => "{\"$number\":\"Infinity\"}",
		double d when double.IsNegativeInfinity(d) => "{\"$number\":\"-Infinity\"}",
		_ => JsonSerializer.Serialize(v),
	};
	static void Emit(string fn, string argsJson, object v)
	{
		Console.WriteLine("{\"fn\":\"" + fn + "\",\"args\":" + argsJson + ",\"ok\":" + Json(v) + "}");
	}
	static void Fail(string fn, string argsJson, Exception e)
	{
		string msg = e.GetType().Name + ": " + e.Message;
		msg = msg.Replace("\\", "\\\\").Replace("\"", "\\\"").Replace("\n", "\\n");
		Console.WriteLine("{\"fn\":\"" + fn + "\",\"args\":" + argsJson + ",\"error\":\"" + msg + "\"}");
	}
	public static void Main()
	{
`)
	for _, c := range calls {
		ts, ok := types[c.Fn]
		if !ok || len(ts) != len(c.Args) {
			continue
		}
		lits := make([]string, len(c.Args))
		for i, v := range c.Args {
			lits[i] = record.CsLiteral(v, ts[i])
		}
		argsJSON := record.ArgsJSONLiteral(c.Args, ts)
		invocation := fmt.Sprintf("%s.%s(%s)", className, c.Fn, strings.Join(lits, ", "))
		b.WriteString("\t\ttry { Emit(" + fmt.Sprintf("%q", c.Fn) + ", " + argsJSON + ", " + invocation + "); }\n")
		b.WriteString("\t\tcatch (Exception e) { Fail(" + fmt.Sprintf("%q", c.Fn) + ", " + argsJSON + ", e); }\n")
	}
	b.WriteString("\t}\n}\n")
	return b.String()
}
