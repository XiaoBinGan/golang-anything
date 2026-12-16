package switched

import (
	"fmt"
	"strings"
)

type rustParamSpec struct {
	Name string
	Type string
	Text string
}

// rustDeclaration reads the parameter list and return type of a Rust fn declaration. It refuses self receivers,
// patterns and default-ish or generic shapes the wrapper cannot spell.
func rustDeclaration(text, fn string) ([]rustParamSpec, string, bool) {
	marker := "fn " + fn + "("
	i := strings.Index(text, marker)
	if i < 0 {
		return nil, "", false
	}
	open := i + len("fn "+fn)
	depth := 0
	closeAt := -1
	for j := open; j < len(text); j++ {
		switch text[j] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				closeAt = j
			}
		}
		if closeAt >= 0 {
			break
		}
	}
	if closeAt < 0 {
		return nil, "", false
	}
	paramsText := text[open+1 : closeAt]
	rest := strings.TrimSpace(text[closeAt+1:])
	ret := "()"
	if strings.HasPrefix(rest, "->") {
		rest = strings.TrimPrefix(rest, "->")
		end := strings.IndexAny(rest, "{;")
		if end < 0 {
			return nil, "", false
		}
		ret = strings.TrimSpace(rest[:end])
		if strings.Contains(ret, "where") {
			ret = strings.TrimSpace(ret[:strings.Index(ret, "where")])
		}
	}
	if strings.Contains(paramsText, "self") && strings.Contains(" "+paramsText+" ", " self") {
		return nil, "", false
	}
	parts := rustSplitCommas(paramsText)
	params := make([]rustParamSpec, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		colon := strings.Index(part, ":")
		if colon < 0 {
			return nil, "", false
		}
		name := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(part[:colon]), "mut "))
		typ := strings.TrimSpace(part[colon+1:])
		if name == "" || typ == "" || strings.ContainsAny(name, "()[]{}") {
			return nil, "", false
		}
		params = append(params, rustParamSpec{Name: name, Type: typ, Text: part})
	}
	return params, ret, true
}

func rustSplitCommas(s string) []string {
	var out []string
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(', '[', '{', '<':
			depth++
		case ')', ']', '}', '>':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, s[start:])
	return out
}

// rustDisplayType reports whether a Rust parameter type implements Display (format!("{}", x)).
func rustDisplayType(t string) bool {
	t = strings.TrimSpace(t)
	t = strings.TrimPrefix(t, "&")
	t = strings.TrimPrefix(t, "mut ")
	switch t {
	case "i8", "i16", "i32", "i64", "i128", "isize", "u8", "u16", "u32", "u64", "u128", "usize",
		"f32", "f64", "bool", "String", "str", "char":
		return true
	}
	return false
}

// rustReturnExpr turns the tab reply into the declared return type.
func rustReturnExpr(ret string) (string, bool) {
	switch strings.TrimSpace(ret) {
	case "()":
		return "", true
	case "String":
		return "s", true
	case "bool":
		return `s == "true"`, true
	case "char":
		return "s.chars().next().unwrap()", true
	case "i8", "i16", "i32", "i64", "i128", "isize", "u8", "u16", "u32", "u64", "u128", "usize",
		"f32", "f64":
		t := strings.TrimSpace(ret)
		return "s.parse::<" + t + ">().unwrap()", true
	}
	return "", false
}

// rustCheck verifies a Rust function can be wrapped before its declaration is renamed.
func rustCheck(text, fn string) error {
	params, ret, ok := rustDeclaration(text, fn)
	if !ok {
		return fmt.Errorf("enable cannot wrap Rust function %s: unsupported signature", fn)
	}
	if _, ok := rustReturnExpr(ret); !ok {
		return fmt.Errorf("enable cannot convert the Rust return type %q of %s", ret, fn)
	}
	for _, p := range params {
		if !rustDisplayType(p.Type) {
			return fmt.Errorf("enable cannot format the Rust parameter type %q of %s", p.Type, fn)
		}
	}
	return nil
}

const rustPortModule = `mod __go_anything_port {
    use std::io::{BufRead, BufReader, Write};
    use std::process::{Child, ChildStdin, ChildStdout, Command, Stdio};
    use std::sync::Mutex;

    struct Port {
        stdin: ChildStdin,
        out: BufReader<ChildStdout>,
        _child: Child,
    }

    static LOCK: Mutex<Option<Port>> = Mutex::new(None);

    pub fn call(name: &str, args: &[String]) -> String {
        let mut guard = LOCK.lock().unwrap();
        if guard.is_none() {
            let bin = std::env::var("GOLANG_ANYTHING_PORTCTL").unwrap_or_else(|_| "portctl".to_string());
            let mut child = Command::new(bin).arg("--tab")
                .stdin(Stdio::piped()).stdout(Stdio::piped()).stderr(Stdio::null())
                .spawn().expect("golang-anything: cannot start portctl");
            let stdin = child.stdin.take().unwrap();
            let out = BufReader::new(child.stdout.take().unwrap());
            *guard = Some(Port { stdin: stdin, out: out, _child: child });
        }
        let port = guard.as_mut().unwrap();
        let mut line = name.to_string();
        for a in args {
            line.push('\t');
            line.push_str(a);
        }
        line.push('\n');
        port.stdin.write_all(line.as_bytes()).unwrap();
        port.stdin.flush().unwrap();
        let mut reply = String::new();
        port.out.read_line(&mut reply).unwrap();
        let reply = reply.trim_end_matches('\n').trim_end_matches('\r').to_string();
        if let Some(rest) = reply.strip_prefix("ok\t") { return rest.to_string(); }
        if let Some(rest) = reply.strip_prefix("err\t") { panic!("golang-anything: {}", rest); }
        panic!("golang-anything: {}", reply);
    }
}
`

// renderRust writes the takeover block for top-level Rust functions: one inline std-only port module and a
// wrapper per renamed declaration.
func renderRust(opts Options, names []string, rel, text, name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "// >>> golang-anything: %s is on. `golang-anything disable` removes this block.\n", name)
	wrap := make([]string, 0, len(names))
	for _, fn := range names {
		if strings.Contains(text, "fn __go_anything_original_"+fn+"(") {
			wrap = append(wrap, fn)
		}
	}
	fmt.Fprintf(&b, "// golang-anything renamed: %s\n", strings.Join(sortedCopy(wrap), " "))
	b.WriteString(rustPortModule)
	b.WriteString("\n")
	for _, fn := range sortedCopy(wrap) {
		params, ret, ok := rustDeclaration(text, "__go_anything_original_"+fn)
		if !ok {
			continue
		}
		convert, ok := rustReturnExpr(ret)
		if !ok {
			continue
		}
		decl := make([]string, len(params))
		args := make([]string, len(params))
		for i, p := range params {
			decl[i] = p.Text
			args[i] = `format!("{}", ` + p.Name + `)`
		}
		visibility := ""
		if strings.Contains(text, "pub fn __go_anything_original_"+fn+"(") ||
			strings.Contains(text, "pub(crate) fn __go_anything_original_"+fn+"(") {
			if strings.Contains(text, "pub(crate) fn __go_anything_original_"+fn+"(") {
				visibility = "pub(crate) "
			} else {
				visibility = "pub "
			}
		}
		sig := visibility + "fn " + fn + "(" + strings.Join(decl, ", ") + ")"
		call := "__go_anything_port::call(\"" + fn + "\", &[" + strings.Join(args, ", ") + "])"
		if ret == "()" {
			fmt.Fprintf(&b, "%s {\n    let _ = %s;\n}\n", sig, call)
		} else {
			fmt.Fprintf(&b, "%s -> %s {\n    let s = %s;\n    %s\n}\n", sig, ret, call, "return "+convert+";")
		}
	}
	fmt.Fprintf(&b, "// <<< golang-anything: %s\n", name)
	return b.String()
}
