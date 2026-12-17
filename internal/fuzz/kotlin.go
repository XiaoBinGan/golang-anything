package fuzz

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/record"
)

// kotlinFuzzSource writes a FuzzRunner.kt: the calls are compiled in with record.KotlinLiteral, and the
// printing helpers are the same ones the Kotlin recorder uses (NaN/Infinity/-0 as $number markers).
func kotlinFuzzSource(calls []cases.Case, paths map[string]string, types map[string][]string, extensions map[string]bool, ktPackage string) string {
	var b strings.Builder
	b.WriteString("import kotlin.math.*\n")
	if ktPackage != "" {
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

fun main() {
`)
	for _, c := range calls {
		ts, ok := types[c.Fn]
		if !ok || len(ts) != len(c.Args) {
			continue
		}
		lits := make([]string, len(c.Args))
		for i, v := range c.Args {
			lits[i] = record.KotlinLiteral(v, ts[i])
		}
		argsJSON, err := json.Marshal(c.Args)
		if err != nil {
			continue
		}
		callee := paths[c.Fn]
		if callee == "" {
			callee = c.Fn
		}
		invocation := fmt.Sprintf("%s(%s)", callee, strings.Join(lits, ", "))
		if extensions[c.Fn] && len(lits) > 0 {
			invocation = fmt.Sprintf("%s.%s(%s)", lits[0], callee, strings.Join(lits[1:], ", "))
		}
		b.WriteString("    try { emit(" + fmt.Sprintf("%q", c.Fn) + ", " + kotlinQuote(string(argsJSON)) + ", " + invocation + ") }\n")
		b.WriteString("    catch (t: Throwable) { fail(" + fmt.Sprintf("%q", c.Fn) + ", " + kotlinQuote(string(argsJSON)) + ", t) }\n")
	}
	b.WriteString("}\n")
	return b.String()
}

// kotlinQuote writes a Kotlin string literal: $ starts a template there and Kotlin has no \u escape.
func kotlinQuote(s string) string {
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
