package wire

import (
	"fmt"
	"strings"
	"unicode"
)

// TyParam is one source-language port parameter with its wire type.
type TyParam struct {
	Name string
	Ty   Ty
}

// PortParam is one parameter of the generated Rust port function: its Rust name and type.
type PortParam struct {
	Name string
	Rust string
}

// derefTy turns a pointer Ty into its value form, so callers may pass either spelling. A nil
// pointer stays nil, which every helper treats as an unsupported type (keeping the JSON bridge).
func derefTy(t Ty) Ty {
	switch x := t.(type) {
	case *TyI64:
		if x == nil {
			return nil
		}
		return *x
	case *TyF64:
		if x == nil {
			return nil
		}
		return *x
	case *TyBool:
		if x == nil {
			return nil
		}
		return *x
	case *TyStr:
		if x == nil {
			return nil
		}
		return *x
	case *TyList:
		if x == nil {
			return nil
		}
		return *x
	case *TyMap:
		if x == nil {
			return nil
		}
		return *x
	case *TyStruct:
		if x == nil {
			return nil
		}
		return *x
	case *TyOpt:
		if x == nil {
			return nil
		}
		return *x
	case *TyTuple:
		if x == nil {
			return nil
		}
		return *x
	case *TyNum:
		if x == nil {
			return nil
		}
		return *x
	case *TyStr16:
		if x == nil {
			return nil
		}
		return *x
	case *TyOptJs:
		if x == nil {
			return nil
		}
		return *x
	case *TyObj:
		if x == nil {
			return nil
		}
		return *x
	case *TyMap16:
		if x == nil {
			return nil
		}
		return *x
	case *TyDyn:
		if x == nil {
			return nil
		}
		return *x
	default:
		return t
	}
}

func isDynTy(t Ty) bool {
	_, ok := derefTy(t).(TyDyn)
	return ok
}

// genericArg strips head (or std::collections::head) from rust and returns the single generic
// argument inside its angle brackets.
func genericArg(rust, head string) (string, bool) {
	rust = strings.TrimSpace(rust)
	rest, ok := strings.CutPrefix(rust, head)
	if !ok {
		rest, ok = strings.CutPrefix(rust, "std::collections::"+head)
	}
	if !ok {
		return "", false
	}
	if !strings.HasPrefix(rest, "<") || !strings.HasSuffix(rest, ">") {
		return "", false
	}
	return strings.TrimSpace(rest[1 : len(rest)-1]), true
}

// mapValue returns the value type of a String-keyed Rust HashMap, BTreeMap or IndexMap.
func mapValue(rust string) (string, bool) {
	for _, head := range []string{"HashMap", "BTreeMap", "IndexMap"} {
		if args, ok := genericArg(rust, head); ok {
			key, value, found := strings.Cut(args, ",")
			if !found {
				return "", false
			}
			if strings.TrimSpace(key) != "String" {
				return "", false
			}
			return strings.TrimSpace(value), true
		}
	}
	return "", false
}

func isValue(rust string) bool {
	rust = strings.TrimSpace(rust)
	return rust == "serde_json::Value" || rust == "Value"
}

func containsValueIdent(rust string) bool {
	start := -1
	for i, r := range rust {
		ident := unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_'
		if ident && start < 0 {
			start = i
		}
		if !ident && start >= 0 {
			if rust[start:i] == "Value" {
				return true
			}
			start = -1
		}
	}
	return start >= 0 && rust[start:] == "Value"
}

// dynFloat returns the standard Rust float named by rust. Canonical paths count; a type whose
// last segment merely reads f64 (my_mod::f64) is a different type.
func dynFloat(rust string) (string, bool) {
	switch strings.TrimSpace(rust) {
	case "f64", "std::primitive::f64", "core::primitive::f64":
		return "f64", true
	case "f32", "std::primitive::f32", "core::primitive::f32":
		return "f32", true
	default:
		return "", false
	}
}

// body turns a reading expression into a closure body: r.f64() stays as is, anything else is
// wrapped in Ok(...).
func body(read string) string {
	if call, ok := strings.CutSuffix(read, "?"); ok && !strings.Contains(call, "?") {
		return call
	}
	return "Ok(" + read + ")"
}

// SchemaRef spells a schema as an argument: &S for a static, S.inner() (already a reference) as
// is. It ports schema_ref from src/wire.rs.
func SchemaRef(schema string) string {
	if strings.HasSuffix(schema, ")") {
		return schema
	}
	return "&" + schema
}

// RustRead returns Rust code reading a value of t into the port type rust from reader r. The
// second result is false when the port type does not fit the wire type; the caller then keeps the
// JSON bridge. It ports rust_read from src/wire.rs.
func RustRead(t Ty, rust, schema string) (string, bool) {
	if isValue(rust) {
		return fmt.Sprintf("wire::read_value(r, %s)?", SchemaRef(schema)), true
	}
	rust = strings.TrimSpace(rust)
	if isDynTy(t) {
		switch strings.Join(strings.Fields(rust), "") {
		case "Option<Value>", "Option<serde_json::Value>":
			return "wire::read_dyn_opt(r)?", true
		}
		if scalar, ok := dynFloat(rust); ok {
			if scalar == "f32" {
				return "wire::read_dyn_f32(r)?", true
			}
			return "wire::read_dyn_f64(r)?", true
		}
		// A JS number into a scalar float port reads tag 4's bits directly, so NaN, the
		// infinities and -0 reach it. Any other value keeps serde's own message.
		return `serde_json::from_value(wire::read_dyn(r)?).map_err(|e| format!("TypeError: {e}"))?`, true
	}
	structural, ok := rustReadStructural(t, rust, schema)
	if !ok && containsValueIdent(rust) {
		return fmt.Sprintf(
			`serde_json::from_value(wire::read_value(r, %s)?).map_err(|e| format!("TypeError: {e}"))?`,
			SchemaRef(schema),
		), true
	}
	return structural, ok
}

func rustReadStructural(t Ty, rust, schema string) (string, bool) {
	switch x := derefTy(t).(type) {
	case TyI64:
		if rust == "i64" {
			return "r.i64()?", true
		}
	case TyF64:
		if rust == "f64" {
			return "r.f64()?", true
		}
	case TyBool:
		if rust == "bool" {
			return "r.bool()?", true
		}
	case TyStr:
		if rust == "String" {
			return "r.string()?", true
		}
	case TyOpt:
		innerSchema := schema + ".inner()"
		if innerRust, ok := genericArg(rust, "Option"); ok {
			read, ok := RustRead(x.Inner, innerRust, innerSchema)
			if !ok {
				return "", false
			}
			return "r.opt(|r| " + body(read) + ")?", true
		}
		read, ok := RustRead(x.Inner, rust, innerSchema)
		if !ok {
			return "", false
		}
		return "r.required(|r| " + body(read) + ")?", true
	case TyList:
		itemRust, ok := genericArg(rust, "Vec")
		if !ok {
			return "", false
		}
		read, ok := RustRead(x.Item, itemRust, schema+".inner()")
		if !ok {
			return "", false
		}
		return "r.list(|r| " + body(read) + ")?", true
	case TyMap:
		valueRust, ok := mapValue(rust)
		if !ok {
			return "", false
		}
		read, ok := RustRead(x.Value, valueRust, schema+".inner()")
		if !ok {
			return "", false
		}
		return "r.map(|r| " + body(read) + ")?.into_iter().collect()", true
	case TyNum:
		if rust == "f64" {
			return "r.f64()?", true
		}
	case TyStr16:
		switch rust {
		case "String":
			return "r.string16()?", true
		case "Vec<u16>":
			return "r.units()?", true
		}
	case TyOptJs:
		innerSchema := schema + ".inner()"
		if innerRust, ok := genericArg(rust, "Option"); ok {
			read, ok := RustRead(x.Inner, innerRust, innerSchema)
			if !ok {
				return "", false
			}
			return "r.opt_js(|r| " + body(read) + ")?", true
		}
		read, ok := RustRead(x.Inner, rust, innerSchema)
		if !ok {
			return "", false
		}
		return "r.required_js(|r| " + body(read) + ")?", true
	case TyMap16:
		valueRust, ok := mapValue(rust)
		if !ok {
			return "", false
		}
		read, ok := RustRead(x.Value, valueRust, schema+".inner()")
		if !ok {
			return "", false
		}
		return "r.map16(|r| " + body(read) + ")?.into_iter().collect()", true
	}
	return "", false
}

// RustWrite returns Rust statements writing expr (a reference to the port type rust) as t into
// writer w. The second result is false when the port type does not fit the wire type. It ports
// rust_write from src/wire.rs.
func RustWrite(t Ty, rust, expr, schema string, depth int) (string, bool) {
	if isValue(rust) {
		return fmt.Sprintf("wire::write_value(w, %s, %s)?;", expr, SchemaRef(schema)), true
	}
	if isDynTy(t) {
		if scalar, ok := dynFloat(rust); ok {
			if scalar == "f32" {
				return fmt.Sprintf("w.tag(4); w.f64(f64::from(*%s));", expr), true
			}
			return fmt.Sprintf("w.tag(4); w.f64(*%s);", expr), true
		}
		return fmt.Sprintf(
			"wire::write_dyn(w, &serde_json::to_value(%s).map_err(|e| e.to_string())?);",
			expr,
		), true
	}
	if containsValueIdent(rust) {
		if code, ok := rustWriteStructural(t, rust, expr, schema, depth); ok {
			return code, true
		}
		return fmt.Sprintf(
			"wire::write_value(w, &serde_json::to_value(%s).map_err(|e| e.to_string())?, %s)?;",
			expr, SchemaRef(schema),
		), true
	}
	return rustWriteStructural(t, rust, expr, schema, depth)
}

func rustWriteStructural(t Ty, rust, expr, schema string, depth int) (string, bool) {
	rust = strings.TrimSpace(rust)
	x := fmt.Sprintf("x%d", depth)
	// A method receiver: out as is, &out in parentheses.
	r := expr
	if strings.HasPrefix(expr, "&") {
		r = "(" + expr + ")"
	}
	switch v := derefTy(t).(type) {
	case TyI64:
		if rust == "i64" {
			return fmt.Sprintf("w.i64(*%s);", expr), true
		}
	case TyF64:
		if rust == "f64" {
			return fmt.Sprintf("w.f64(*%s);", expr), true
		}
	case TyBool:
		if rust == "bool" {
			return fmt.Sprintf("w.bool(*%s);", expr), true
		}
	case TyStr:
		if rust == "String" {
			return fmt.Sprintf("w.string(%s);", expr), true
		}
	case TyOpt:
		innerSchema := schema + ".inner()"
		if innerRust, ok := genericArg(rust, "Option"); ok {
			write, ok := RustWrite(v.Inner, innerRust, x, innerSchema, depth+1)
			if !ok {
				return "", false
			}
			return fmt.Sprintf("match %s { Some(%s) => { w.tag(1); %s } None => w.tag(0) }", expr, x, write), true
		}
		write, ok := RustWrite(v.Inner, rust, expr, innerSchema, depth+1)
		if !ok {
			return "", false
		}
		return fmt.Sprintf("w.tag(1); %s", write), true
	case TyList:
		itemRust, ok := genericArg(rust, "Vec")
		if !ok {
			return "", false
		}
		write, ok := RustWrite(v.Item, itemRust, x, schema+".inner()", depth+1)
		if !ok {
			return "", false
		}
		return fmt.Sprintf("w.tag(1); w.count(%s.len()); for %s in %s.iter() { %s }", r, x, r, write), true
	case TyMap:
		valueRust, ok := mapValue(rust)
		if !ok {
			return "", false
		}
		write, ok := RustWrite(v.Value, valueRust, x, schema+".inner()", depth+1)
		if !ok {
			return "", false
		}
		return fmt.Sprintf(
			"w.tag(1); w.count(%s.len()); for (k%d, %s) in %s.iter() { w.string(k%d); %s }",
			r, depth, x, r, depth, write,
		), true
	case TyNum:
		if rust == "f64" {
			return fmt.Sprintf("w.f64(*%s);", expr), true
		}
	case TyStr16:
		switch rust {
		case "String":
			return fmt.Sprintf("w.string16(%s);", expr), true
		case "Vec<u16>":
			return fmt.Sprintf("w.units(%s);", expr), true
		}
	case TyOptJs:
		innerSchema := schema + ".inner()"
		// None is undefined, or null for a T | null that cannot be undefined.
		none := 2
		if v.Undefinable {
			none = 0
		}
		if innerRust, ok := genericArg(rust, "Option"); ok {
			write, ok := RustWrite(v.Inner, innerRust, x, innerSchema, depth+1)
			if !ok {
				return "", false
			}
			return fmt.Sprintf(
				"match %s { Some(%s) => { w.tag(1); %s } None => w.tag(%d) }",
				expr, x, write, none,
			), true
		}
		write, ok := RustWrite(v.Inner, rust, expr, innerSchema, depth+1)
		if !ok {
			return "", false
		}
		return fmt.Sprintf("w.tag(1); %s", write), true
	case TyMap16:
		valueRust, ok := mapValue(rust)
		if !ok {
			return "", false
		}
		write, ok := RustWrite(v.Value, valueRust, x, schema+".inner()", depth+1)
		if !ok {
			return "", false
		}
		return fmt.Sprintf(
			"w.tag(1); w.count(%s.len()); for (k%d, %s) in %s.iter() { w.string16(k%d); %s }",
			r, depth, x, r, depth, write,
		), true
	}
	return "", false
}

// RustReadArgs returns Rust statements reading every argument of a port function from r, and
// writes the static Schema declarations they refer to into statics. It zips params with
// portParams and stops at the shorter. The second result is false when a wire type does not fit
// its port type. It ports rust_read_args from src/wire.rs.
func RustReadArgs(params []TyParam, portParams []PortParam, schemaPrefix string, statics *strings.Builder) (string, bool) {
	var out strings.Builder
	for i := 0; i < len(params) && i < len(portParams); i++ {
		param := params[i]
		port := portParams[i]
		schema := fmt.Sprintf("%s_%d", schemaPrefix, i)
		read, ok := RustRead(param.Ty, port.Rust, schema)
		if !ok {
			return "", false
		}
		if strings.Contains(read, schema) && statics != nil {
			fmt.Fprintf(statics, "static %s: wire::Schema = %s;\n", schema, SchemaExpr(param.Ty))
		}
		fmt.Fprintf(&out, "        let %s: %s = %s;\n", port.Name, port.Rust, read)
	}
	return out.String(), true
}
