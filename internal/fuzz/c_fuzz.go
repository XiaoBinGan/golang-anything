package fuzz

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/record"
)

// cFuzzSource writes a C or C++ harness that includes the unit and calls every fresh case, printing the same
// wire lines the recorder does. The recorder's own emitters are duplicated here because they are built inside
// cRecorder's string; the probe is small enough to keep local.
func cFuzzSource(unitPath string, cpp bool, calls []cases.Case, types map[string][]string, returns map[string]string) string {
	var b strings.Builder
	if cpp {
		b.WriteString("#include <string>\n#include <cstdio>\n#include <cstring>\n#include <cmath>\n#include <stdexcept>\n")
	} else {
		b.WriteString("#include <stdio.h>\n#include <string.h>\n#include <math.h>\n")
	}
	b.WriteString("#include \"" + unitPath + "\"\n\n")
	b.WriteString(`static void quote(const char *s) {
	putchar('"');
	for (const char *p = s; *p; p++) {
		unsigned char c = (unsigned char) *p;
		if (c == '"') fputs("\\\"", stdout);
		else if (c == '\\') fputs("\\\\", stdout);
		else if (c == '\n') fputs("\\n", stdout);
		else if (c == '\r') fputs("\\r", stdout);
		else if (c == '\t') fputs("\\t", stdout);
		else if (c < 0x20) printf("\\u%04x", c);
		else putchar(c);
	}
	putchar('"');
}
static void emit_int(const char *fn, const char *args, long v) {
	printf("{\"fn\":\"%s\",\"args\":%s,\"ok\":%ld}\n", fn, args, v);
}
static void emit_float(const char *fn, const char *args, double v) {
	if (isnan(v)) printf("{\"fn\":\"%s\",\"args\":%s,\"ok\":{\"$number\":\"NaN\"}}\n", fn, args);
	else if (isinf(v)) printf("{\"fn\":\"%s\",\"args\":%s,\"ok\":{\"$number\":\"%s\"}}\n", fn, args, v > 0 ? "Infinity" : "-Infinity");
	else if (v == 0 && signbit(v)) printf("{\"fn\":\"%s\",\"args\":%s,\"ok\":{\"$number\":\"-0\"}}\n", fn, args);
	else if (v == (long long) v && fabs(v) < 1e15) printf("{\"fn\":\"%s\",\"args\":%s,\"ok\":%lld}\n", fn, args, (long long) v);
	else printf("{\"fn\":\"%s\",\"args\":%s,\"ok\":%.17g}\n", fn, args, v);
}
static void emit_str(const char *fn, const char *args, const char *v) {
	printf("{\"fn\":\"%s\",\"args\":%s,\"ok\":", fn, args);
	quote(v ? v : "");
	printf("}\n");
}
static void emit_bool(const char *fn, const char *args, int v) {
	printf("{\"fn\":\"%s\",\"args\":%s,\"ok\":%s}\n", fn, args, v ? "true" : "false");
}
static void emit_error(const char *fn, const char *args, const char *kind, const char *msg) {
	printf("{\"fn\":\"%s\",\"args\":%s,\"error\":\"%s: %s\"}\n", fn, args, kind, msg ? msg : "");
}
`)
	if cpp {
		b.WriteString("static void emit_str(const char *fn, const char *args, const std::string &v) { emit_str(fn, args, v.c_str()); }\n")
	}
	b.WriteString("int main(void) {\n")
	for _, c := range calls {
		ts, ok := types[c.Fn]
		if !ok || len(ts) != len(c.Args) {
			continue
		}
		lits := make([]string, len(c.Args))
		for i, v := range c.Args {
			lits[i] = record.CLiteral(v, ts[i])
		}
		argsJSON, err := json.Marshal(c.Args)
		if err != nil {
			continue
		}
		call := fmt.Sprintf("%s(%s)", c.Fn, strings.Join(lits, ", "))
		emitter := cFuzzEmitter(returns[c.Fn])
		if cpp {
			b.WriteString("\ttry { " + emitter + "(" + cStringLocal(c.Fn) + ", " + cStringLocal(string(argsJSON)) + ", " + call + "); }\n")
			b.WriteString("\tcatch (const std::exception &e) { emit_error(" + cStringLocal(c.Fn) + ", " + cStringLocal(string(argsJSON)) + ", \"Error\", e.what()); }\n")
			b.WriteString("\tcatch (...) { emit_error(" + cStringLocal(c.Fn) + ", " + cStringLocal(string(argsJSON)) + ", \"Error\", \"unknown\"); }\n")
		} else {
			b.WriteString("\t" + emitter + "(" + cStringLocal(c.Fn) + ", " + cStringLocal(string(argsJSON)) + ", " + call + ");\n")
		}
	}
	b.WriteString("\treturn 0;\n}\n")
	return b.String()
}

func cFuzzEmitter(returns string) string {
	switch returns {
	case "int":
		return "emit_int"
	case "float":
		return "emit_float"
	case "String":
		return "emit_str"
	case "boolean":
		return "emit_bool"
	}
	return "emit_int"
}

// cStringLocal writes a C string literal for a small JSON/name string.
func cStringLocal(s string) string {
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
