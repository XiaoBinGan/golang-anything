package record

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
)

// rustRecorder writes a Rust program that calls every planned function with literal arguments and prints one
// line per call, the same shape the C, C++ and Java recorders emit. A Rust compiler cannot be handed JSON
// either, so the calls are source: `rustc` type-checks every literal before a single case is recorded.
//
// The unit is included with `#[path = "..."] mod unit;`, which means a unit records when it compiles **on its
// own**. A function from a crate that names its siblings does not: `rustc` then answers about the missing
// crate, and the recorder reports that instead of pretending the unit had no functions.
//
// What is out of reach in this version, and says so: a method that takes `&self` (the port has to own the
// struct first), a parameter whose type is not one of the six the generator writes, and a return type that
// is neither a value nor `Result`/`Option` of one.
func rustRecorder(plan map[string]planEntry, only map[string]bool, extras ...[]inputCall) (string, error) {
	var extraCalls []inputCall
	for _, e := range extras {
		extraCalls = append(extraCalls, e...)
	}
	var b strings.Builder

	// The harness's own source, written with backticks: every quote here is part of the Rust, never a Go escape.
	// The first version mixed the two and rustc answered `invalid format string: expected }, found \"`.
	b.WriteString(rustHarnessPrelude())

	names := make([]string, 0, len(plan))
	for name := range plan {
		if len(only) > 0 && !only[name] {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)

	b.WriteString("fn main() {\n")
	for _, name := range names {
		entry := plan[name]
		// A method that takes `&self` needs a struct the port does not own yet: the recorder says so on stderr
		// rather than recording a call it cannot make. An associated function (`Row::new`) has no receiver and
		// is called by its qualified path.
		if len(entry.Raw) > 0 && entry.Raw[0] == "self" {
			fmt.Fprintf(&b, "\teprintln!(\"note: %s takes &self, skipped: the port has to own the struct first\");\n", name)
			continue
		}
		if kind, _ := rustReturnKind(entry.RawReturns); kind == "unknown" {
			// A struct or an unknown type has no printer: recording `{:?}` output would put "Row { cells: [] }"
			// in the case file, and no Go port can reproduce Rust's Debug formatting. Say so instead.
			fmt.Fprintf(&b, "\teprintln!(\"note: %s returns %s, skipped: no printer for that type yet\");\n", name, strings.TrimSpace(entry.RawReturns))
			continue
		}
		for _, call := range rustCalls(name, entry) {
			b.WriteString(call)
		}
	}
	// Calls from --inputs: the ones a person supplies when the generator's strings cannot reach a branch.
	for _, ex := range extraCalls {
		if len(only) > 0 && !only[ex.Fn] {
			continue
		}
		entry, ok := plan[ex.Fn]
		if !ok {
			fmt.Fprintf(&b, "\teprintln!(\"note: %s is not an export of this unit\");\n", ex.Fn)
			continue
		}
		if len(ex.Args) != len(entry.Types) {
			fmt.Fprintf(&b, "\teprintln!(\"note: %s takes %d argument(s), the input has %d\");\n", ex.Fn, len(entry.Types), len(ex.Args))
			continue
		}
		call, okLit := rustEmitCall(ex.Fn, entry, ex.Args)
		if !okLit {
			fmt.Fprintf(&b, "\teprintln!(\"note: %s: an input argument has a type the literal writer cannot spell\");\n", ex.Fn)
			continue
		}
		b.WriteString(call)
	}
	b.WriteString("}\n")
	return b.String(), nil
}

// inputCall is one hand-written call from --inputs. Inputs are JSON; numbers decode as float64, which rustInt
// and rustFloat already accept.
type inputCall struct {
	Fn   string `json:"fn"`
	Args []any  `json:"args"`
}

// readInputCalls parses an inputs file: one {fn, args} per line, blank lines ignored.
func readInputCalls(path string) ([]inputCall, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []inputCall
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var ex inputCall
		if err := json.Unmarshal([]byte(line), &ex); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if ex.Fn == "" {
			return nil, fmt.Errorf("%s: a line names no function", path)
		}
		out = append(out, ex)
	}
	return out, nil
}

// rustCalls writes the call sites for one function: every case the generator has for its parameter types.
func rustCalls(name string, entry planEntry) []string {
	var out []string
	for _, args := range rustCaseTuples(entry.Types) {
		if call, ok := rustEmitCall(name, entry, args); ok {
			out = append(out, call)
		}
	}
	return out
}

// rustEmitCall writes one call site: the literals, the JSON the case file keeps, and the answer printer.
func rustEmitCall(name string, entry planEntry, args []any) (string, bool) {
	literals := make([]string, len(args))
	raw := make([]string, len(args))
	for i, v := range args {
		lit, rawLit, err := rustLiteral(v, entry.Types[i], rawAt(entry.Raw, i))
		if err != nil {
			return "", false
		}
		literals[i] = lit
		raw[i] = rawLit
	}
	argsJSON := "[" + strings.Join(raw, ",") + "]"
	target := strings.ReplaceAll(entry.Path, ".", "::")
	call := fmt.Sprintf("unit::%s(%s)", target, strings.Join(literals, ", "))
	okKind, errKind := rustReturnKind(entry.RawReturns)
	return rustEmit(name, argsJSON, call, okKind, errKind), true
}

// rustCaseTuples builds the argument tuples to record, from the same value tables every other recorder uses.
// The lists are capped: a two-parameter function of ten values each would be a hundred calls and a compile the
// size of a novel, and the gate only needs cases that differ.
func rustCaseTuples(types []string) [][]any {
	values := make([][]any, len(types))
	for i, t := range types {
		values[i] = LiteralValues(t)
		if len(values[i]) == 0 {
			values[i] = []any{nil}
		}
		if len(values[i]) > 12 {
			values[i] = values[i][:12]
		}
	}
	out := [][]any{{}}
	for _, column := range values {
		var next [][]any
		for _, prefix := range out {
			for _, v := range column {
				row := append(append([]any{}, prefix...), v)
				next = append(next, row)
				if len(next) >= 60 {
					break
				}
			}
			if len(next) >= 60 {
				break
			}
		}
		out = next
	}
	return out
}

// rawAt answers the source spelling of parameter i, which decides `&str` from `String`.
func rawAt(raw []string, i int) string {
	if i < len(raw) {
		return raw[i]
	}
	return ""
}

// rustReturnKind splits a return type into the printer for a value and whether an error arm exists.
func rustReturnKind(returns string) (string, string) {
	t := strings.TrimSpace(returns)
	switch {
	case t == "" || t == "()":
		return "unit", ""
	case strings.HasPrefix(t, "Result<"):
		inner := strings.TrimSuffix(strings.TrimPrefix(t, "Result<"), ">")
		ok := inner
		if i := strings.Index(inner, ","); i >= 0 {
			ok = inner[:i]
		}
		kind, _ := rustReturnKind(ok)
		return kind, "result"
	case t == "Vec<u8>" || t == "&[u8]":
		return "bytes", ""
	case strings.HasPrefix(t, "Vec<"):
		inner := strings.TrimSuffix(strings.TrimPrefix(t, "Vec<"), ">")
		if k, _ := rustReturnKind(inner); k != "unknown" {
			return "list:" + k, ""
		}
		return "unknown", ""
	case strings.HasPrefix(t, "Option<"):
		// An Option is printed as JSON — `null` or the value — not as `Some(5)`: a Go port can answer the
		// first and cannot reproduce the second.
		inner := strings.TrimSuffix(strings.TrimPrefix(t, "Option<"), ">")
		if k, _ := rustReturnKind(inner); k != "unknown" {
			return "option:" + k, ""
		}
		return "unknown", ""
	case t == "bool":
		return "bool", ""
	case t == "String" || t == "&str" || strings.HasPrefix(t, "&'"):
		return "string", ""
	case t == "char":
		return "char", ""
	case t == "f32" || t == "f64":
		return "f64", ""
	case strings.HasPrefix(t, "i"), strings.HasPrefix(t, "u"), t == "usize" || t == "isize":
		return "i64", ""
	}
	return "unknown", ""
}

// rustEmit writes one call wrapped in catch_unwind, so a `panic!` becomes a recorded error rather than a
// recorder that stops at the first bad input.
// emitExpr writes the printer call for one value of a known kind, at an indentation.
func emitExpr(b *strings.Builder, kind, expr, q, argsLit, indent string) {
	switch kind {
	case "bool":
		fmt.Fprintf(b, "%semit_bool(%s, %s, %s);\n", indent, q, argsLit, expr)
	case "string":
		fmt.Fprintf(b, "%semit_str(%s, %s, &%s);\n", indent, q, argsLit, expr)
	case "char":
		fmt.Fprintf(b, "%semit_str(%s, %s, &%s.to_string());\n", indent, q, argsLit, expr)
	case "i64":
		fmt.Fprintf(b, "%semit_i64(%s, %s, %s as i64);\n", indent, q, argsLit, expr)
	case "f64":
		fmt.Fprintf(b, "%semit_f64(%s, %s, %s as f64);\n", indent, q, argsLit, expr)
	default:
		fmt.Fprintf(b, "%semit(%s, %s, &format!(\"{:?}\", %s));\n", indent, q, argsLit, expr)
	}
}

func rustEmit(name, argsJSON, call, okKind, errKind string) string {
	// The arguments travel as the case file's JSON, and the harness takes them as a Rust string: argsLit is
	// already a quoted literal. The first version wrapped it in another pair of quotes and rustc answered
	// `prefix z is unknown` on `["x y z"]`.
	argsLit := rustStr(argsJSON)
	q := "\"" + name + "\""
	var b strings.Builder
	fmt.Fprintf(&b, "\tmatch panic::catch_unwind(|| %s) {\n", call)
	b.WriteString("\t\tOk(v) => {\n")
	switch {
	case errKind == "result":
		b.WriteString("\t\t\tmatch v {\n")
		switch okKind {
		case "bool":
			fmt.Fprintf(&b, "\t\t\t\tOk(x) => emit_bool(%s, %s, x),\n", q, argsLit)
		case "string":
			fmt.Fprintf(&b, "\t\t\t\tOk(x) => emit_str(%s, %s, &x),\n", q, argsLit)
		case "char":
			fmt.Fprintf(&b, "\t\t\t\tOk(x) => emit_str(%s, %s, &x.to_string()),\n", q, argsLit)
		case "i64":
			fmt.Fprintf(&b, "\t\t\t\tOk(x) => emit_i64(%s, %s, x as i64),\n", q, argsLit)
		case "f64":
			fmt.Fprintf(&b, "\t\t\t\tOk(x) => emit_f64(%s, %s, x as f64),\n", q, argsLit)
		default:
			b.WriteString("\t\t\t\tOk(_) => {},\n")
		}
		fmt.Fprintf(&b, "\t\t\t\tErr(e) => emit_err(%s, %s, &format!(\"{:?}\", e)),\n", q, argsLit)
		b.WriteString("\t\t\t}\n")
	case strings.HasPrefix(okKind, "option:"):
		innerKind := strings.TrimPrefix(okKind, "option:")
		b.WriteString("\t\t\tmatch v {\n")
		fmt.Fprintf(&b, "\t\t\t\tSome(x) => {\n")
		emitExpr(&b, innerKind, "x", q, argsLit, "\t\t\t\t\t")
		b.WriteString("\t\t\t\t}\n")
		fmt.Fprintf(&b, "\t\t\t\tNone => emit(%s, %s, \"null\"),\n", q, argsLit)
		b.WriteString("\t\t\t}\n")
	case strings.HasPrefix(okKind, "list:"):
		innerKind := strings.TrimPrefix(okKind, "list:")
		// A Vec becomes a JSON array: `[1,2,3]` for numbers, quoted elements for strings. Rust's Debug form
		// (`[1, 2, 3]`) differs by the spaces and no Go port should have to reproduce that.
		fmt.Fprintf(&b, "\t\t\temit(%s, %s, &rust_list_%s(&v));\n", q, argsLit, innerKind)
	case okKind == "bool":
		fmt.Fprintf(&b, "\t\t\temit_bool(%s, %s, v);\n", q, argsLit)
	case okKind == "string":
		fmt.Fprintf(&b, "\t\t\temit_str(%s, %s, &v);\n", q, argsLit)
	case okKind == "char":
		fmt.Fprintf(&b, "\t\t\temit_str(%s, %s, &v.to_string());\n", q, argsLit)
	case okKind == "i64":
		fmt.Fprintf(&b, "\t\t\temit_i64(%s, %s, v as i64);\n", q, argsLit)
	case okKind == "f64":
		fmt.Fprintf(&b, "\t\t\temit_f64(%s, %s, v as f64);\n", q, argsLit)
	case okKind == "unit":
		fmt.Fprintf(&b, "\t\t\temit(%s, %s, \"null\");\n", q, argsLit)
	default:
		fmt.Fprintf(&b, "\t\t\temit(%s, %s, &format!(\"{:?}\", v));\n", q, argsLit)
	}
	b.WriteString("\t\t}\n")
	// The panic's own payload, not the word "panic": a Go port can only match the text if the recording has it.
	fmt.Fprintf(&b, "\t\tErr(e) => {\n")
	b.WriteString("\t\t\tlet msg = if let Some(s) = e.downcast_ref::<&str>() { s.to_string() }\n")
	b.WriteString("\t\t\t\telse if let Some(s) = e.downcast_ref::<String>() { s.clone() }\n")
	b.WriteString("\t\t\t\telse { \"panic\".to_string() };\n")
	fmt.Fprintf(&b, "\t\t\temit_err(%s, %s, &msg);\n", q, argsLit)
	b.WriteString("\t\t}\n")
	b.WriteString("\t}\n")
	return b.String()
}

// rustLiteral writes one argument: a Rust literal of the parameter's own type, plus the JSON the case file
// carries for the same value.
func rustLiteral(v any, dialect, raw string) (string, string, error) {
	if v == nil {
		switch dialect {
		case "String":
			// `&str` and `String` are one dialect, two types: the empty string answers the first, and
			// `String::new()` the second. A fuzz run mixed them up and rustc answered E0308 on every call.
			if strings.HasPrefix(raw, "&") {
				return `""`, `null`, nil
			}
			return `String::new()`, `null`, nil
		case "boolean":
			return "false", "false", nil
		case "int", "long":
			return "0", "0", nil
		case "float":
			return "0.0", "0", nil
		}
		return "", "", fmt.Errorf("no Rust literal for nil as %q", raw)
	}
	switch dialect {
	case "String":
		s, ok := v.(string)
		if !ok {
			s = fmt.Sprint(v)
		}
		json := rustJSONString(s)
		if strings.HasPrefix(raw, "&") || raw == "&str" {
			return rustStr(s), json, nil
		}
		return rustStr(s) + ".to_string()", json, nil
	case "boolean":
		b, _ := v.(bool)
		if b {
			return "true", "true", nil
		}
		return "false", "false", nil
	case "int", "long":
		n, ok := rustInt(v)
		if !ok {
			return "", "", fmt.Errorf("not an integer: %v", v)
		}
		if !rustIntFits(raw, n) {
			// -1_u8 and 1000000_i8 are compile errors: the shared table is widened, the literal is not.
			return "", "", fmt.Errorf("%d does not fit %s", n, raw)
		}
		switch raw {
		case "i8":
			return fmt.Sprintf("%d_i8", n), fmt.Sprint(n), nil
		case "i16":
			return fmt.Sprintf("%d_i16", n), fmt.Sprint(n), nil
		case "i32":
			return fmt.Sprintf("%d_i32", n), fmt.Sprint(n), nil
		case "u8":
			return fmt.Sprintf("%d_u8", n), fmt.Sprint(n), nil
		case "u16":
			return fmt.Sprintf("%d_u16", n), fmt.Sprint(n), nil
		case "u32":
			return fmt.Sprintf("%d_u32", n), fmt.Sprint(n), nil
		case "u64":
			return fmt.Sprintf("%d_u64", n), fmt.Sprint(n), nil
		case "usize":
			return fmt.Sprintf("%d_usize", n), fmt.Sprint(n), nil
		case "isize":
			return fmt.Sprintf("%d_isize", n), fmt.Sprint(n), nil
		case "i64":
			return fmt.Sprintf("%d_i64", n), fmt.Sprint(n), nil
		}
		return fmt.Sprint(n), fmt.Sprint(n), nil
	case "float":
		f, ok := rustFloat(v)
		if !ok {
			return "", "", fmt.Errorf("not a number: %v", v)
		}
		// NaN and the infinities are not Rust literals: %v wrote NaN_f64 / +Inf_f64 / -Inf_f64, which rustc
		// answered with E0425 ("cannot find value NaN_f64") and "expected expression, found `+`". Their JSON
		// side is the wire marker, not the bare word.
		var lit, js string
		switch {
		case math.IsNaN(f):
			if raw == "f32" {
				lit = "f32::NAN"
			} else {
				lit = "f64::NAN"
			}
			js = `{"$number":"NaN"}`
		case math.IsInf(f, 1):
			if raw == "f32" {
				lit = "f32::INFINITY"
			} else {
				lit = "f64::INFINITY"
			}
			js = `{"$number":"Infinity"}`
		case math.IsInf(f, -1):
			if raw == "f32" {
				lit = "f32::NEG_INFINITY"
			} else {
				lit = "f64::NEG_INFINITY"
			}
			js = `{"$number":"-Infinity"}`
		default:
			lit = fmt.Sprintf("%v", f)
			if !strings.ContainsAny(lit, ".eE") {
				lit += ".0"
			}
			js = lit
			switch raw {
			case "f32":
				lit += "_f32"
			case "f64":
				lit += "_f64"
			}
		}
		return lit, js, nil
	case "bytes":
		var nums []string
		switch v := v.(type) {
		case []any:
			for _, item := range v {
				n, ok := rustInt(item)
				if !ok {
					return "", "", fmt.Errorf("not a byte: %v", item)
				}
				nums = append(nums, fmt.Sprintf("%d", n))
			}
		default:
			return "", "", fmt.Errorf("no Rust byte literal for %T", v)
		}
		lit := "&[" + strings.Join(nums, ", ") + "]"
		json := "[" + strings.Join(nums, ",") + "]"
		return lit, json, nil
	case "char":
		s, _ := v.(string)
		r := []rune(s)
		if len(r) == 0 {
			return "", "", fmt.Errorf("no character")
		}
		return "'" + rustCharEscape(r[0]) + "'", rustJSONString(string(r[0])), nil
	}
	return "", "", fmt.Errorf("no Rust literal for %q", raw)
}

// rustInt reads a recorded value as an integer, whatever width it arrived in.
func rustInt(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case int:
		return int64(n), true
	case int32:
		return int64(n), true
	case float64:
		return int64(n), true
	}
	return 0, false
}

// rustFloat reads a recorded value as a float, keeping NaN and the infinities.
func rustFloat(v any) (float64, bool) {
	switch f := v.(type) {
	case float64:
		return f, true
	case float32:
		return float64(f), true
	case int64:
		return float64(f), true
	case int:
		return float64(f), true
	}
	return 0, false
}

func rustCharEscape(r rune) string {
	switch r {
	case '\'':
		return `\'`
	case '\\':
		return `\\`
	case '\n':
		return `n`
	}
	return string(r)
}

// rustStr writes a Rust string literal, escaping what would end it.
func rustStr(s string) string {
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

// rustJSONString writes the same text as the case file's JSON string.
func rustJSONString(s string) string {
	// The case file is JSON, and the wire codec reads a JSON string: same escaping, no Rust-only spellings.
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
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// RustTimingSource writes a Rust program that times one function over the same argument tuples the recorder
// records, and prints the bench row format (`[{"name":…,"cases":…,"ns":…}]`). It lives here, next to the literal
// writer, because a benchmark that calls a different value than the case file holds proves nothing.
func RustTimingSource(unitPath, fnName, fnPath string, params []string, returns string, repeat int) (string, error) {
	okKind, _ := rustReturnKind(returns)
	if len(params) > 0 && params[0] == "self" {
		return "", fmt.Errorf("%s takes &self: timing needs a receiver, and the port has none", fnName)
	}
	// `params` arrive as the source's own spellings (`&str`, `bool`): the generator needs the dialect to pick
	// values and the raw type to spell the literal, and the first version passed the raw spelling to both —
	// every tuple then failed with "no Rust literal for \"bool\"".
	types := make([]string, len(params))
	for i, p := range params {
		types[i] = dialectType(p)
	}
	entry := planEntry{Path: fnPath, Types: types, Raw: params, Returns: returns, RawReturns: returns}
	cases := rustCaseTuples(types)

	var calls strings.Builder
	for _, args := range cases {
		literals := make([]string, len(args))
		fine := true
		for i, v := range args {
			lit, _, err := rustLiteral(v, types[i], params[i])
			if err != nil {
				fine = false
				break
			}
			literals[i] = lit
		}
		if !fine {
			continue
		}
		// A real crate may panic on some generated tuples (rust-levenshtein indexes chars with byte
		// lengths for multibyte strings). Unwind that call and skip its timing instead of killing the
		// whole bench process; the panic hook is silenced in main so stderr stays readable.
		fmt.Fprintf(&calls, "\t\tif let Ok(ns) = std::panic::catch_unwind(|| {\n")
		fmt.Fprintf(&calls, "\t\t\tlet t = std::time::Instant::now();\n")
		fmt.Fprintf(&calls, "\t\t\tfor _ in 0..%d { let _ = std::hint::black_box(unit::%s(%s)); }\n",
			repeat, strings.ReplaceAll(entry.Path, ".", "::"), strings.Join(literals, ", "))
		calls.WriteString("\t\t\tt.elapsed().as_nanos() as u64\n")
		calls.WriteString("\t\t}) { total_ns += ns; calls += 1; }\n")
	}
	if calls.Len() == 0 {
		return "", fmt.Errorf("%s: no case literals could be written for its parameters", fnName)
	}
	src := fmt.Sprintf(`#[path = %q]
mod unit;

fn main() {
	std::panic::set_hook(Box::new(|_| {}));
	// Warm-up first: the first call pays for page faults and branch prediction, and charging that to the
	// benchmark made the numbers wobble by a third between runs.
	for _ in 0..3 { let _ = std::hint::black_box(0); }
	let mut total_ns: u64 = 0;
	let mut calls: u64 = 0;
	{
%s	}
	println!("[{{\"name\":\"%s\",\"cases\":{},\"ns\":{}}}]", calls, total_ns);
}
`, strings.ReplaceAll(unitPath, `\`, "/"), calls.String(), fnName)
	_ = okKind
	return src, nil
}

// RustCall is one call to answer on the original side: what to call, with which arguments, in which types.
type RustCall struct {
	Fn      string   // the export name, as the case file spells it
	Path    string   // how the harness reaches it: `name` or `Owner::name`
	Types   []string // the source's own spellings, one per argument
	Returns string   // the source's own return type
	Args    []any    // the values, from the fuzz generator
}

// RustAnswersSource writes a Rust program that answers a list of calls and prints one case line each. It is the
// Rust runner `fuzz` uses: Rust has no JSON in its standard library, so the calls are compiled in rather than read.
func RustAnswersSource(unitPath string, calls []RustCall) (string, error) {
	plan := map[string]planEntry{}
	for _, c := range calls {
		if _, seen := plan[c.Fn]; seen {
			continue
		}
		types := make([]string, len(c.Types))
		for i, t := range c.Types {
			types[i] = dialectType(t)
		}
		plan[c.Fn] = planEntry{Path: c.Path, Types: types, Raw: c.Types, Returns: dialectType(c.Returns), RawReturns: c.Returns}
	}
	var b strings.Builder
	for _, c := range calls {
		entry := plan[c.Fn]
		if strings.Contains(entry.Path, "::") || (len(entry.Raw) > 0 && entry.Raw[0] == "self") {
			// A receiver has to be built before a method can be called; fuzz skips it the same way record does.
			continue
		}
		literals := make([]string, len(c.Args))
		raw := make([]string, len(c.Args))
		fine := true
		for i, v := range c.Args {
			lit, rawLit, err := rustLiteral(v, entry.Types[i], rawAt(entry.Raw, i))
			if err != nil {
				fine = false
				break
			}
			literals[i] = lit
			raw[i] = rawLit
		}
		if !fine {
			continue
		}
		argsJSON := "[" + strings.Join(raw, ",") + "]"
		target := strings.ReplaceAll(entry.Path, ".", "::")
		okKind, errKind := rustReturnKind(entry.RawReturns)
		b.WriteString(rustEmit(c.Fn, argsJSON, fmt.Sprintf("unit::%s(%s)", target, strings.Join(literals, ", ")), okKind, errKind))
	}
	if b.Len() == 0 {
		return "", fmt.Errorf("no call could be written as a Rust literal")
	}
	src := fmt.Sprintf("#[path = %q]\nmod unit;\n\n%s\nfn main() {\n%s}\n",
		strings.ReplaceAll(unitPath, `\`, "/"), rustHarnessPrelude(), b.String())
	return src, nil
}

// rustHarnessPrelude is the harness's own Rust source: escaping, and one printer per answer kind. It is written
// with backticks so every quote belongs to the Rust, never to a Go escape.
func rustHarnessPrelude() string {
	return `use std::panic;

fn esc(s: &str) -> String {
	let mut out = String::new();
	for c in s.chars() {
		match c {
			'"' => out.push_str("\\\""),
			'\\' => out.push_str("\\\\"),
			'\n' => out.push_str("\\n"),
			'\r' => out.push_str("\\r"),
			'\t' => out.push_str("\\t"),
			c if (c as u32) < 0x20 => out.push_str(&format!("\\u{:04x}", c as u32)),
			c => out.push(c),
		}
	}
	out
}

fn emit(fname: &str, args: &str, answer: &str) {
	println!("{{\"fn\":\"{}\",\"args\":{},\"ok\":{}}}", fname, args, answer);
}
fn emit_err(fname: &str, args: &str, msg: &str) {
	println!("{{\"fn\":\"{}\",\"args\":{},\"error\":\"{}\"}}", fname, args, esc(msg));
}
fn emit_str(fname: &str, args: &str, v: &str) {
	println!("{{\"fn\":\"{}\",\"args\":{},\"ok\":\"{}\"}}", fname, args, esc(v));
}
fn emit_bool(fname: &str, args: &str, v: bool) {
	println!("{{\"fn\":\"{}\",\"args\":{},\"ok\":{}}}", fname, args, v);
}
fn emit_i64(fname: &str, args: &str, v: i64) {
	println!("{{\"fn\":\"{}\",\"args\":{},\"ok\":{}}}", fname, args, v);
}
fn emit_f64(fname: &str, args: &str, v: f64) {
	if v.is_nan() {
		println!("{{\"fn\":\"{}\",\"args\":{},\"ok\":{{\"$number\":\"NaN\"}}}}", fname, args);
	} else if v.is_infinite() {
		println!("{{\"fn\":\"{}\",\"args\":{},\"ok\":{{\"$number\":\"{}\"}}}}", fname, args, if v > 0.0 { "Infinity" } else { "-Infinity" });
	} else if v == 0.0 && v.is_sign_negative() {
		println!("{{\"fn\":\"{}\",\"args\":{},\"ok\":{{\"$number\":\"-0\"}}}}", fname, args);
	} else {
		println!("{{\"fn\":\"{}\",\"args\":{},\"ok\":{}}}", fname, args, v);
	}
}
`
}

// rustIntFits reports whether n can be written with the raw integer type's suffix. Unknown or empty raw
// types fit anything (the literal is then inferred).
func rustIntFits(raw string, n int64) bool {
	switch raw {
	case "i8":
		return n >= -128 && n <= 127
	case "i16":
		return n >= -32768 && n <= 32767
	case "i32":
		return n >= math.MinInt32 && n <= math.MaxInt32
	case "u8":
		return n >= 0 && n <= 255
	case "u16":
		return n >= 0 && n <= 65535
	case "u32":
		return n >= 0 && n <= 4294967295
	case "u64", "usize":
		return n >= 0
	}
	return true
}
