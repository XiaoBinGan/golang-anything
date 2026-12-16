package record

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// swiftHarnessHead is prepended to the generated main.swift: the same wire lines the other recorders print,
// with NaN/±Infinity/-0 as $number markers and a JSON quoter for string answers.
const swiftHarnessHead = `import Foundation

func jq(_ s: String) -> String {
    var out = "\""
    for u in s.unicodeScalars {
        switch u {
        case "\"": out += "\\\""
        case "\\": out += "\\\\"
        case "\n": out += "\\n"
        case "\r": out += "\\r"
        case "\t": out += "\\t"
        default:
            if u.value < 0x20 {
                out += String(format: "\\u%04x", u.value)
            } else {
                out.unicodeScalars.append(u)
            }
        }
    }
    return out + "\""
}

func jd(_ d: Double) -> String {
    if d.isNaN { return "{\"$number\":\"NaN\"}" }
    if d.isInfinite { return d > 0 ? "{\"$number\":\"Infinity\"}" : "{\"$number\":\"-Infinity\"}" }
    if d == 0 && d.sign == .minus { return "{\"$number\":\"-0\"}" }
    if d == d.rounded() && abs(d) < 1e15 { return String(Int64(d)) }
    return String(d)
}

func emit(_ fn: String, _ args: String, _ ok: String) {
    print("{\"fn\":\"" + fn + "\",\"args\":" + args + ",\"ok\":" + ok + "}")
}

`

// swiftRecorder writes main.swift for a Swift unit. Calls use the external labels Swift requires ("text:" for
// `text s: String`); the compiler checks every literal, as with the Java, C# and C harnesses.
func swiftRecorder(plan map[string]planEntry, only map[string]bool, extras ...[]inputCall) string {
	var b strings.Builder
	b.WriteString(swiftHarnessHead)
	n := 0
	add := func(name string, entry planEntry, args []any) {
		if !swiftSupported(entry.Returns) || len(args) != len(entry.Types) {
			return
		}
		lits := make([]string, len(args))
		for i, v := range args {
			lit, ok := swiftLiteral(v, entry.Types[i])
			if !ok {
				return
			}
			label := ""
			if i < len(entry.Labels) {
				label = entry.Labels[i]
			}
			if label != "" && label != "_" {
				lit = label + ": " + lit
			}
			lits[i] = lit
		}
		callee := entry.Path
		if callee == "" {
			callee = name
		}
		invocation := callee + "(" + strings.Join(lits, ", ") + ")"
		v := fmt.Sprintf("r%d", n)
		n++
		b.WriteString("let " + v + " = " + invocation + "\n")
		b.WriteString("emit(" + swiftQuote(name) + ", " + swiftQuote(wireArgsJSON(args, entry.Types)) + ", " + swiftOK(entry.Returns, v) + ")\n")
	}
	for name, entry := range plan {
		if len(only) > 0 && !only[name] {
			continue
		}
		for _, args := range planCalls(entry.Types) {
			add(name, entry, args)
		}
	}
	for _, list := range extras {
		for _, c := range list {
			entry, ok := plan[c.Fn]
			if !ok || (len(only) > 0 && !only[c.Fn]) {
				continue
			}
			add(c.Fn, entry, c.Args)
		}
	}
	return b.String()
}

func swiftSupported(returns string) bool {
	switch returns {
	case "int", "long", "short", "sbyte", "uint", "ulong", "ushort", "byte", "float", "float32",
		"boolean", "String", "char":
		return true
	}
	return false
}

func swiftOK(returns, v string) string {
	switch returns {
	case "int", "long", "short", "sbyte", "uint", "ulong", "ushort", "byte":
		return "String(" + v + ")"
	case "boolean":
		return v + ` ? "true" : "false"`
	case "float", "float32":
		return "jd(Double(" + v + "))"
	default:
		return "jq(String(" + v + "))"
	}
}

func swiftLiteral(v any, dialect string) (string, bool) {
	switch dialect {
	case "int", "long", "short", "sbyte", "uint", "ulong", "ushort", "byte":
		switch n := v.(type) {
		case int64:
			if n == math.MinInt64 {
				return "Int64.min", true
			}
			return fmt.Sprintf("%d", n), true
		case float64:
			nn := int64(n)
			if nn == math.MinInt64 {
				return "Int64.min", true
			}
			return fmt.Sprintf("%d", nn), true
		}
	case "float", "float32":
		var f float64
		switch n := v.(type) {
		case float64:
			f = n
		case int64:
			f = float64(n)
		default:
			return "", false
		}
		var lit string
		switch {
		case math.IsNaN(f):
			lit = "Double.nan"
		case math.IsInf(f, 1):
			lit = "Double.infinity"
		case math.IsInf(f, -1):
			lit = "-Double.infinity"
		default:
			lit = strconv.FormatFloat(f, 'g', -1, 64)
		}
		if dialect == "float32" {
			// A Swift Float parameter cannot take a Double literal (1e+06, Double.nan): wrap the value.
			return "Float(" + lit + ")", true
		}
		return lit, true
	case "boolean":
		if b, ok := v.(bool); ok {
			if b {
				return "true", true
			}
			return "false", true
		}
	case "String", "char":
		if s, ok := v.(string); ok {
			return swiftQuote(s), true
		}
	}
	return "", false
}

func swiftQuote(s string) string {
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
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// SwiftLiteral and SwiftQuote are exported for the fuzz runner, which writes the same literals and string
// quoting as the recorder's generated main.swift.
func SwiftLiteral(v any, dialect string) (string, bool) { return swiftLiteral(v, dialect) }

func SwiftQuote(s string) string { return swiftQuote(s) }
