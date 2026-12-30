package record

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
)

// cRetryPrelude is the per-case progress/skip/omit protocol shared by the C and C++ recorders.
// A fresh recorder replays the calls before From without emitting them, skips Omit (the inputs
// that ran past the per-case limit), reports each started call to the progress file, and emits
// only from From on.
func cRetryPrelude() string {
	return `#include <stdlib.h>
#include <stdio.h>
#include <string.h>

static int record_wanted = 1;
static int record_index = 0;
static int record_from = 0;
static int record_ready = 0;
static int *record_omit = NULL;
static int record_omit_count = 0;
static FILE *record_progress_file = NULL;

static void record_init(void) {
	const char *flags = getenv("GOLANG_ANYTHING_RECORD_FLAGS");
	if (flags && *flags) {
		FILE *f = fopen(flags, "r");
		if (f) {
			char buf[65536];
			size_t n = fread(buf, 1, sizeof(buf) - 1, f);
			buf[n] = '\0';
			fclose(f);
			char *p = strstr(buf, "\"from\"");
			if (p) { char *c = strchr(p, ':'); if (c) record_from = atoi(c + 1); }
			p = strstr(buf, "\"omit\"");
			if (p) {
				char *start = strchr(p, '[');
				char *end = start ? strchr(start, ']') : NULL;
				if (start && end) {
					for (char *q = start + 1; q < end; ) {
						while (q < end && (*q < '0' || *q > '9')) q++;
						if (q >= end) break;
						int value = 0;
						while (q < end && *q >= '0' && *q <= '9') { value = value * 10 + (*q - '0'); q++; }
						int *grown = (int *) realloc(record_omit, (size_t)(record_omit_count + 1) * sizeof(int));
						if (grown) { record_omit = grown; record_omit[record_omit_count++] = value; }
					}
				}
			}
		}
	}
	const char *path = getenv("GOLANG_ANYTHING_PROGRESS");
	if (!path || !*path) path = getenv("RUST_ANYTHING_PROGRESS");
	if (path && *path) record_progress_file = fopen(path, "a");
}

static int start_record_case(const char *name) {
	if (!record_ready) { record_ready = 1; record_init(); }
	int index = record_index++;
	for (int i = 0; i < record_omit_count; i++) {
		if (record_omit[i] == index) { record_wanted = 0; return 0; }
	}
	if (record_progress_file) {
		fprintf(record_progress_file, "%d %s\n", index, name);
		fflush(record_progress_file);
	}
	record_wanted = index >= record_from;
	return 1;
}

`
}

// cRecorder writes a C or C++ program that calls every planned function with literal arguments and prints
// one line per call, the same shape the Java recorder emits. A C compiler cannot be handed JSON either, so
// the calls are source.
//
// A C++ unit is compiled as C++ so `throw` and std::string work; a C unit is compiled as C.
func cRecorder(plan map[string]planEntry, cpp bool, only map[string]bool, extras ...[]inputCall) string {
	var b strings.Builder
	if cpp {
		b.WriteString("#include <string>\n#include <cstdio>\n#include <cmath>\n#include <stdexcept>\n\n")
		b.WriteString("static void quote(const char *s) {\n")
		b.WriteString("\tputchar('\"');\n")
		b.WriteString("\tfor (const char *p = s; *p; p++) {\n")
		b.WriteString("\t\tunsigned char c = (unsigned char) *p;\n")
		b.WriteString("\t\tif (c == '\"') fputs(\"\\\\\\\"\", stdout);\n")
		b.WriteString("\t\telse if (c == '\\\\') fputs(\"\\\\\\\\\", stdout);\n")
		b.WriteString("\t\telse if (c == '\\n') fputs(\"\\\\n\", stdout);\n")
		b.WriteString("\t\telse if (c == '\\r') fputs(\"\\\\r\", stdout);\n")
		b.WriteString("\t\telse if (c == '\\t') fputs(\"\\\\t\", stdout);\n")
		b.WriteString("\t\telse if (c < 0x20) printf(\"\\\\u%04x\", c);\n")
		b.WriteString("\t\telse putchar(c);\n")
		b.WriteString("\t}\n\tputchar('\"');\n}\n\n")
	} else {
		b.WriteString("#include <stdio.h>\n#include <string.h>\n#include <math.h>\n\n")
		b.WriteString("static void quote(const char *s) {\n")
		b.WriteString("\tputchar('\"');\n")
		b.WriteString("\tfor (const char *p = s; *p; p++) {\n")
		b.WriteString("\t\tunsigned char c = (unsigned char) *p;\n")
		b.WriteString("\t\tif (c == '\"') fputs(\"\\\\\\\"\", stdout);\n")
		b.WriteString("\t\telse if (c == '\\\\') fputs(\"\\\\\\\\\", stdout);\n")
		b.WriteString("\t\telse if (c == '\\n') fputs(\"\\\\n\", stdout);\n")
		b.WriteString("\t\telse if (c < 0x20) printf(\"\\\\u%04x\", c);\n")
		b.WriteString("\t\telse putchar(c);\n")
		b.WriteString("\t}\n\tputchar('\"');\n}\n\n")
	}

	b.WriteString(cRetryPrelude())

	// Emitters, one per return kind: the caller knows what the function returns from the plan's type.
	b.WriteString("static void emit_int(const char *fn, const char *args, long v) {\n")
	b.WriteString("\tif (!record_wanted) return;\n")
	b.WriteString("\tprintf(\"{\\\"fn\\\":\\\"%s\\\",\\\"args\\\":%s,\\\"ok\\\":%ld}\\n\", fn, args, v);\n\tfflush(stdout);\n}\n")
	mathPrefix := ""
	if cpp {
		mathPrefix = "std::"
	}
	b.WriteString("static void emit_float(const char *fn, const char *args, double v) {\n")
	b.WriteString("\tif (!record_wanted) return;\n")
	b.WriteString("\tif (" + mathPrefix + "isnan(v)) printf(\"{\\\"fn\\\":\\\"%s\\\",\\\"args\\\":%s,\\\"ok\\\":{\\\"$number\\\":\\\"NaN\\\"}}\\n\", fn, args);\n")
	b.WriteString("\telse if (" + mathPrefix + "isinf(v)) printf(\"{\\\"fn\\\":\\\"%s\\\",\\\"args\\\":%s,\\\"ok\\\":{\\\"$number\\\":\\\"%s\\\"}}\\n\", fn, args, v > 0 ? \"Infinity\" : \"-Infinity\");\n")
	b.WriteString("\telse if (v == 0 && " + mathPrefix + "signbit(v)) printf(\"{\\\"fn\\\":\\\"%s\\\",\\\"args\\\":%s,\\\"ok\\\":{\\\"$number\\\":\\\"-0\\\"}}\\n\", fn, args);\n")
	b.WriteString("\telse if (v == (long long) v && fabs(v) < 1e15) printf(\"{\\\"fn\\\":\\\"%s\\\",\\\"args\\\":%s,\\\"ok\\\":%lld}\\n\", fn, args, (long long) v);\n")
	b.WriteString("\telse printf(\"{\\\"fn\\\":\\\"%s\\\",\\\"args\\\":%s,\\\"ok\\\":%.17g}\\n\", fn, args, v);\n\tfflush(stdout);\n}\n")
	b.WriteString("static void emit_str(const char *fn, const char *args, const char *v) {\n")
	b.WriteString("\tif (!record_wanted) return;\n")
	b.WriteString("\tprintf(\"{\\\"fn\\\":\\\"%s\\\",\\\"args\\\":%s,\\\"ok\\\":\", fn, args);\n\tquote(v ? v : \"\");\n\tprintf(\"}\\n\");\n\tfflush(stdout);\n}\n")
	if cpp {
		// C++ returns std::string for a "String" function; the C emitter takes const char *, and
		// `emit_str(..., std::string)` had no matching overload ("no matching function for call to emit_str").
		b.WriteString("static void emit_str(const char *fn, const char *args, const std::string &v) { emit_str(fn, args, v.c_str()); }\n")
	}
	b.WriteString("static void emit_bool(const char *fn, const char *args, int v) {\n")
	b.WriteString("\tif (!record_wanted) return;\n")
	b.WriteString("\tprintf(\"{\\\"fn\\\":\\\"%s\\\",\\\"args\\\":%s,\\\"ok\\\":%s}\\n\", fn, args, v ? \"true\" : \"false\");\n\tfflush(stdout);\n}\n")
	b.WriteString("static void emit_error(const char *fn, const char *args, const char *kind, const char *msg) {\n")
	b.WriteString("\tif (!record_wanted) return;\n")
	b.WriteString("\tprintf(\"{\\\"fn\\\":\\\"%s\\\",\\\"args\\\":%s,\\\"error\\\":\\\"%s: %s\\\"}\\n\", fn, args, kind, msg ? msg : \"\");\n\tfflush(stdout);\n}\n\n")

	b.WriteString("int main(void) {\n")
	for name, entry := range plan {
		if len(only) > 0 && !only[name] {
			continue
		}
		calls := planCalls(entry.Types)
		for _, args := range calls {
			lits := make([]string, len(args))
			for i, v := range args {
				lits[i] = CLiteral(v, entry.Types[i])
			}
			call := fmt.Sprintf("%s(%s)", name, strings.Join(lits, ", "))
			argsJSON := cArgsLiteral(args, entry.Types)
			if cpp {
				b.WriteString("\tif (start_record_case(" + cString(name) + ")) {\n")
				b.WriteString("\ttry { emit_" + emitterFor(entry.Returns) + "(" + cString(name) + ", " + argsJSON + ", " + call + "); }\n")
				b.WriteString("\tcatch (const std::exception &e) { emit_error(" + cString(name) + ", " + argsJSON +
					", \"Error\", e.what()); }\n")
				b.WriteString("\tcatch (const char *e) { emit_error(" + cString(name) + ", " + argsJSON + ", \"Error\", e); }\n")
				b.WriteString("\tcatch (...) { emit_error(" + cString(name) + ", " + argsJSON + ", \"Error\", \"unknown\"); }\n")
				b.WriteString("\t}\n")
			} else {
				b.WriteString("\tif (start_record_case(" + cString(name) + "))\n")
				b.WriteString("\temit_" + emitterFor(entry.Returns) + "(" + cString(name) + ", " + argsJSON + ", " + call + ");\n")
			}
		}
	}
	// Calls from --inputs: written into the generated source like the plan calls, since the harness cannot read
	// a file at run time. Unlike the generated table values, these came straight from JSON: validate each
	// against the declared C/C++ dialect and use the converted value on the wire too. A bad argument skips
	// its call with a note instead of making clang reject the whole recording.
	for _, list := range extras {
		for _, c := range list {
			entry, ok := plan[c.Fn]
			if !ok || (len(only) > 0 && !only[c.Fn]) || len(c.Args) != len(entry.Types) {
				continue
			}
			wire := make([]any, len(c.Args))
			lits := make([]string, len(c.Args))
			valid := true
			for i, v := range c.Args {
				w, lit, ok := cInputLiteral(v, entry.Types[i])
				if !ok {
					fmt.Fprintf(os.Stderr, "golang-anything: note: %s argument %d has no C/C++ literal for declared type %s\n",
						c.Fn, i, entry.Types[i])
					valid = false
					break
				}
				wire[i], lits[i] = w, lit
			}
			if !valid {
				continue
			}
			call := fmt.Sprintf("%s(%s)", c.Fn, strings.Join(lits, ", "))
			argsJSON := cArgsLiteral(wire, entry.Types)
			if cpp {
				b.WriteString("\tif (start_record_case(" + cString(c.Fn) + ")) {\n")
				b.WriteString("\ttry { emit_" + emitterFor(entry.Returns) + "(" + cString(c.Fn) + ", " + argsJSON + ", " + call + "); }\n")
				b.WriteString("\tcatch (const std::exception &e) { emit_error(" + cString(c.Fn) + ", " + argsJSON +
					", \"Error\", e.what()); }\n")
				b.WriteString("\tcatch (...) { emit_error(" + cString(c.Fn) + ", " + argsJSON + ", \"Error\", \"unknown\"); }\n")
				b.WriteString("\t}\n")
			} else {
				b.WriteString("\tif (start_record_case(" + cString(c.Fn) + "))\n")
				b.WriteString("\temit_" + emitterFor(entry.Returns) + "(" + cString(c.Fn) + ", " + argsJSON + ", " + call + ");\n")
			}
		}
	}
	b.WriteString("\treturn 0;\n}\n")
	return b.String()
}

// emitterFor picks the printer for a return type.
func emitterFor(dialect string) string {
	switch dialect {
	case "int":
		return "int"
	case "float":
		return "float"
	case "String":
		return "str"
	case "boolean":
		return "bool"
	}
	// An unknown return type is printed as a number: the recording shows what it was, and a port that
	// disagrees fails gate.
	return "int"
}

// cInputLiteral validates one JSON-decoded --inputs argument against the C/C++ dialect the analyzer
// recorded and returns both the value for the wire and the expression that passes it. The analyzer
// collapses C and C++ numeric types to int and float, so this checks kinds and the widest integer range,
// not the source declaration's exact width; narrowing a float to the source's float type is likewise not
// possible from the dialect alone. Generated table calls keep using CLiteral.
func cInputLiteral(v any, dialect string) (any, string, bool) {
	switch dialect {
	case "int":
		n, ok := cInputSigned(v)
		if !ok {
			return nil, "", false
		}
		return n, cIntLiteral(n), true
	case "float":
		f, ok := cInputFloat(v)
		if !ok {
			return nil, "", false
		}
		return f, cFloatLiteral(f), true
	case "boolean":
		b, ok := v.(bool)
		if !ok {
			return nil, "", false
		}
		if b {
			return b, "1", true
		}
		return b, "0", true
	case "String":
		s, ok := v.(string)
		if !ok {
			return nil, "", false
		}
		return s, cString(s), true
	case "char":
		s, ok := v.(string)
		if !ok {
			return nil, "", false
		}
		runes := []rune(s)
		// A C char is one byte. cChar used to take the first rune of any string, so "" panicked,
		// "ab" silently called with 'a', and an emoji was narrowed to an implementation-defined value.
		if len(runes) != 1 || runes[0] > 0xff {
			return nil, "", false
		}
		return s, cChar(s), true
	}
	return nil, "", false
}

// cInputSigned accepts integral JSON numbers (float64 after decoding) and integers supplied directly by a
// test. Fractions, non-numbers, NaN, infinities and values outside int64 are not integer arguments.
func cInputSigned(v any) (int64, bool) {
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

// cInputFloat accepts JSON numbers and numeric values supplied directly by a test. C and C++ both have
// NaN and infinity initializers, which JSON itself carries through the $number wire markers.
func cInputFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int64:
		return float64(x), true
	case int:
		return float64(x), true
	}
	return 0, false
}

// cIntLiteral writes a signed 64-bit argument. MinInt64 has no positive signed literal to negate, so it
// is spelled as an arithmetic constant instead of an out-of-range decimal literal.
func cIntLiteral(n int64) string {
	if n == math.MinInt64 {
		return "(-9223372036854775807L - 1L)"
	}
	return strconv.FormatInt(n, 10) + "L"
}

// cFloatLiteral keeps a floating argument floating in C++ overload resolution, preserves negative zero,
// and uses the language's NAN/INFINITY macros instead of strconv's spellings.
func cFloatLiteral(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NAN"
	case math.IsInf(f, 1):
		return "INFINITY"
	case math.IsInf(f, -1):
		return "-INFINITY"
	}
	lit := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(lit, ".eE") {
		lit += ".0"
	}
	return lit
}

// CLiteral writes one Go value as a C or C++ expression.
func CLiteral(v any, dialect string) string {
	switch x := v.(type) {
	case int64:
		return fmt.Sprintf("%dL", x)
	case float64:
		// --inputs numbers decode as float64: an integer parameter still needs an integer literal. Writing
		// "%v" produced 1.23456789e+08 / -9.87654321e+08, and a negative double converted to uLong is
		// undefined in C; under -O1 clang treated the call as unreachable and dropped every later emit
		// (2754 calls emitted only 454 cases).
		switch dialect {
		case "int", "long", "short", "byte", "sbyte", "uint", "ulong", "ushort", "size_t", "ssize_t":
			return fmt.Sprintf("%dL", int64(x))
		}
		switch {
		case x != x:
			return "NAN"
		case x > 1e308:
			return "INFINITY"
		case x < -1e308:
			return "-INFINITY"
		}
		return fmt.Sprintf("%v", x)
	case bool:
		if x {
			return "1"
		}
		return "0"
	case string:
		if dialect == "char" {
			return cChar(x)
		}
		return cString(x)
	}
	return "0"
}

// cChar writes a one-rune string as a C char literal.
func cChar(s string) string {
	r := []rune(s)[0]
	switch r {
	case '\'':
		return `'\''`
	case '\\':
		return `'\\'`
	case '\n':
		return `'\n'`
	}
	if r < 0x20 || r > 0x7e {
		return fmt.Sprintf("(char)%d", r)
	}
	return "'" + string(r) + "'"
}

// cString writes a C string literal, escaping what would end it.
func cString(s string) string {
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
		case '?':
			// Trigraph sequences start with ?, and a literal "??!" in a string is one.
			b.WriteString(`\?`)
		default:
			if r < 0x20 || r > 0x7e {
				// UTF-8 bytes, which is what the original's runtime passes around.
				for _, by := range []byte(string(r)) {
					fmt.Fprintf(&b, `\%03o`, by)
				}
				continue
			}
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// cArgsLiteral writes the arguments as a C string literal holding the JSON the case file needs.
func cArgsLiteral(args []any, types []string) string {
	parts := make([]string, len(args))
	for i, v := range args {
		parts[i] = wireJSON(v, types[i])
	}
	return cString("[" + strings.Join(parts, ",") + "]")
}
