package fuzz

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/record"
)

// swiftFuzzSource writes main.swift for the fresh calls: record.SwiftLiteral for the arguments, the external
// labels from the unit's source (Swift's call-site labels are not in the manifest), and jq/jd/emit helpers
// that print the same wire lines the Swift recorder does.
func swiftFuzzSource(calls []cases.Case, paths map[string]string, types map[string][]string, labels map[string][]string, returns map[string]string) string {
	var b strings.Builder
	b.WriteString(`import Foundation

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

`)
	n := 0
	for _, c := range calls {
		ts, ok := types[c.Fn]
		if !ok || len(ts) != len(c.Args) {
			continue
		}
		lits := make([]string, len(c.Args))
		good := true
		for i, v := range c.Args {
			lit, ok := record.SwiftLiteral(v, ts[i])
			if !ok {
				good = false
				break
			}
			if ls := labels[c.Fn]; i < len(ls) && ls[i] != "" && ls[i] != "_" {
				lit = ls[i] + ": " + lit
			}
			lits[i] = lit
		}
		if !good {
			continue
		}
		okExpr, ok := swiftFuzzOK(returns[c.Fn], fmt.Sprintf("r%d", n))
		if !ok {
			continue
		}
		argsJSON, err := json.Marshal(c.Args)
		if err != nil {
			continue
		}
		callee := paths[c.Fn]
		if callee == "" {
			callee = c.Fn
		}
		b.WriteString("let r" + fmt.Sprint(n) + " = " + callee + "(" + strings.Join(lits, ", ") + ")\n")
		b.WriteString("emit(" + record.SwiftQuote(c.Fn) + ", " + record.SwiftQuote(string(argsJSON)) + ", " + okExpr + ")\n")
		n++
	}
	return b.String()
}

func swiftFuzzOK(returns, v string) (string, bool) {
	switch returns {
	case "int", "long", "short", "sbyte", "uint", "ulong", "ushort", "byte":
		return "String(" + v + ")", true
	case "boolean":
		return v + ` ? "true" : "false"`, true
	case "float", "float32":
		return "jd(Double(" + v + "))", true
	case "String", "char":
		return "jq(String(" + v + "))", true
	}
	return "", false
}
