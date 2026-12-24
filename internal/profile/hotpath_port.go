package profile

import (
	"strings"
	"unicode"
)

// hotpathPort is the part of a generated src/port.rs that the replay harness needs:
// synchronous functions, constructors and methods with the names and Rust types recorded in
// their signatures. It mirrors upstream codegen::PortApi, not the whole bridge analysis.
type hotpathPort struct {
	Functions []hotpathPortFn
	Classes   []hotpathPortClass
}

type hotpathPortFn struct {
	JSName   string
	RustName string
	Params   []hotpathPortParam
	Ret      string
	Fallible bool
	Async    bool
}

type hotpathPortParam struct {
	Name string
	Type string
}

type hotpathPortClass struct {
	JSName      string
	RustName    string
	Constructor hotpathPortFn
	Methods     []hotpathPortFn
}

// parseHotpathPort reads the public functions and documented classes of a generated port. The
// line rules are upstream codegen::parse_port: a doc comment names the JS export, signatures may
// span lines, and an impl block ends at its column-zero closing brace.
func parseHotpathPort(source string) hotpathPort {
	lines := rustLines(source)
	functions := hotpathFunctionsIn(lines, "")
	api := hotpathPort{Functions: make([]hotpathPortFn, 0, len(functions))}
	for _, f := range functions {
		api.Functions = append(api.Functions, f)
	}

	for i, line := range lines {
		rest, ok := strings.CutPrefix(line, "pub struct ")
		if !ok {
			continue
		}
		rustName := takeHotpathIdent(rest)
		if rustName == "" {
			continue
		}
		jsName, ok := hotpathDocName(lines[:i], "Port of class `")
		if !ok {
			continue
		}
		start := -1
		for j, candidate := range lines {
			if strings.TrimRightFunc(candidate, unicode.IsSpace) == "impl "+rustName+" {" {
				start = j
				break
			}
		}
		if start < 0 {
			continue
		}
		end := len(lines)
		for j := start; j < len(lines); j++ {
			if lines[j] == "}" {
				end = j
				break
			}
		}
		if end <= start+1 {
			continue
		}
		block := lines[start+1 : end]
		class := hotpathPortClass{JSName: jsName, RustName: rustName}
		for _, f := range hotpathFunctionsIn(block, "    ") {
			if f.RustName == "new" {
				class.Constructor = f
			} else {
				class.Methods = append(class.Methods, f)
			}
		}
		if class.Constructor.RustName == "" {
			continue
		}
		api.Classes = append(api.Classes, class)
	}
	return api
}

func takeHotpathIdent(text string) string {
	var b strings.Builder
	for _, r := range text {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

// hotpathDocName reads the name out of a "/// Port of `name`" or "/// Port of class `Name`"
// line adjacent to an item, skipping other attributes and doc lines as upstream doc_name does.
func hotpathDocName(before []string, prefix string) (string, bool) {
	for i := len(before) - 1; i >= 0; i-- {
		line := strings.TrimLeftFunc(before[i], unicode.IsSpace)
		if !strings.HasPrefix(line, "///") && !strings.HasPrefix(line, "#[") {
			break
		}
		doc, ok := strings.CutPrefix(line, "///")
		if !ok {
			continue
		}
		rest, ok := strings.CutPrefix(strings.TrimSpace(doc), prefix)
		if !ok {
			continue
		}
		name, _, _ := strings.Cut(rest, "`")
		if name == "" {
			continue
		}
		return name, true
	}
	return "", false
}

// hotpathFunctionsIn finds public functions at one exact indentation level, joining a signature
// that runs over several lines until its opening brace.
func hotpathFunctionsIn(lines []string, indent string) []hotpathPortFn {
	var out []hotpathPortFn
	for i := 0; i < len(lines); i++ {
		line, ok := strings.CutPrefix(lines[i], indent)
		if !ok {
			continue
		}
		async := false
		rest, ok := strings.CutPrefix(line, "pub async fn ")
		if ok {
			async = true
		} else if rest, ok = strings.CutPrefix(line, "pub fn "); !ok {
			continue
		}
		signature := rest
		j := i
		for !hotpathBalancedOpenBrace(signature) && j+1 < len(lines) {
			j++
			signature += " " + strings.TrimSpace(lines[j])
		}
		jsName, _ := hotpathDocName(lines[:i], "Port of `")
		if dot := strings.LastIndexByte(jsName, '.'); dot >= 0 {
			jsName = jsName[dot+1:]
		}
		f, ok := parseHotpathSignature(signature, async, jsName)
		if ok {
			out = append(out, f)
		}
		i = j
	}
	return out
}

// hotpathBalancedOpenBrace reports whether a signature reaches its body's { outside parentheses,
// angle brackets and square brackets. The arrow's > is not a closing bracket.
func hotpathBalancedOpenBrace(text string) bool {
	depth := 0
	previous := byte(0)
	for i := 0; i < len(text); i++ {
		c := text[i]
		arrow := c == '>' && previous == '-'
		previous = c
		switch c {
		case '(', '<', '[':
			depth++
		case '>':
			if !arrow {
				depth--
			}
		case ')', ']':
			depth--
		case '{':
			if depth == 0 {
				return true
			}
		}
	}
	return false
}

func parseHotpathSignature(signature string, async bool, jsName string) (hotpathPortFn, bool) {
	open := strings.IndexByte(signature, '(')
	if open < 0 {
		return hotpathPortFn{}, false
	}
	depth := 0
	closeAt := -1
	for i := open; i < len(signature); i++ {
		switch signature[i] {
		case '(', '<', '[':
			depth++
		case ')', '>', ']':
			depth--
			if depth == 0 && signature[i] == ')' {
				closeAt = i
			}
		}
		if closeAt >= 0 {
			break
		}
	}
	if closeAt < 0 {
		return hotpathPortFn{}, false
	}
	f := hotpathPortFn{
		RustName: strings.TrimSpace(signature[:open]),
		JSName:   jsName,
		Async:    async,
	}
	if f.JSName == "" {
		f.JSName = hotpathCamelCase(f.RustName)
	}
	for _, raw := range hotpathSplitTop(signature[open+1 : closeAt]) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		name, ty, ok := strings.Cut(raw, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		name = strings.TrimPrefix(name, "mut ")
		f.Params = append(f.Params, hotpathPortParam{Name: name, Type: strings.TrimSpace(ty)})
	}
	after := signature[closeAt+1:]
	body := strings.IndexByte(after, '{')
	if body < 0 {
		body = len(after)
	}
	ret := strings.TrimSpace(after[:body])
	if rest, ok := strings.CutPrefix(ret, "->"); ok {
		ret = strings.TrimSpace(rest)
	} else {
		ret = "()"
	}
	if inner, ok := strings.CutPrefix(ret, "Result<"); ok {
		if inner, ok = strings.CutSuffix(inner, ">"); ok {
			parts := hotpathSplitTop(inner)
			if len(parts) > 0 {
				f.Ret = strings.TrimSpace(parts[0])
			} else {
				f.Ret = "()"
			}
			f.Fallible = true
		} else {
			f.Ret = ret
		}
	} else {
		f.Ret = ret
	}
	return f, true
}

// hotpathSplitTop splits commas outside (), <>, and [] as upstream codegen::split_top does.
func hotpathSplitTop(text string) []string {
	var out []string
	depth := 0
	start := 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '(', '<', '[':
			depth++
		case ')', '>', ']':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, text[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, text[start:])
	return out
}

// hotpathCamelCase mirrors codegen::camel_case, used when a generated function has no
// "/// Port of" line.
func hotpathCamelCase(name string) string {
	name = strings.TrimPrefix(name, "r#")
	var b strings.Builder
	upper := false
	for _, r := range name {
		if r == '_' {
			upper = true
			continue
		}
		if upper {
			b.WriteString(strings.ToUpper(string(r)))
			upper = false
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

type hotpathWireKind uint8

const (
	hotpathWireNative hotpathWireKind = iota
	hotpathWireJSON
	hotpathWireUnits
)

// hotpathWire mirrors codegen::wire after whitespace is removed.
func hotpathWire(ty string) hotpathWireKind {
	compact := strings.Join(strings.Fields(ty), "")
	compact = strings.TrimPrefix(compact, "&mut")
	switch compact {
	case "String", "f64", "i64", "bool", "()", "Vec<String>", "Vec<f64>", "Vec<i64>",
		"Option<String>", "Option<f64>", "Option<i64>", "Option<bool>":
		return hotpathWireNative
	case "Vec<u16>":
		return hotpathWireUnits
	default:
		return hotpathWireJSON
	}
}

var hotpathDirectTypes = map[string]bool{
	"Vec": true, "Option": true, "HashMap": true, "std": true, "collections": true,
	"String": true, "f64": true, "i64": true, "bool": true, "serde_json": true,
	"Value": true, "Num": true, "crate": true, "pynum": true, "path": true, "PathBuf": true,
}

// hotpathPythonDirect mirrors codegen_py::direct: the pyconv serializer converts these types
// directly, so a Python recording keeps its own marker handling for them.
func hotpathPythonDirect(ty string) bool {
	compact := strings.Join(strings.Fields(ty), "")
	compact = strings.ReplaceAll(compact, "Vec<u8>", "String")
	words := strings.FieldsFunc(compact, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_'
	})
	for _, word := range words {
		if !hotpathDirectTypes[word] {
			return false
		}
	}
	return true
}
