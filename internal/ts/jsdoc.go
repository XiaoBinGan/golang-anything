package ts

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unicode"
)

// ParamTag is one @param entry from JSDoc.
type ParamTag struct {
	Name     string `json:"name"`
	TSType   string `json:"ts_type,omitempty"`
	Optional bool   `json:"optional,omitempty"`
}

// JsDoc is the parsed @param/@returns subset.
type JsDoc struct {
	Params  []ParamTag `json:"params"`
	Returns string     `json:"returns,omitempty"`
}

// Param returns the named @param tag.
func (d JsDoc) Param(name string) *ParamTag {
	for i := range d.Params {
		if d.Params[i].Name == name {
			return &d.Params[i]
		}
	}
	return nil
}

// LeadingJSDoc reads the /** ... */ comment immediately before offset.
func LeadingJSDoc(source string, offset int) *JsDoc {
	if offset > len(source) {
		offset = len(source)
	}
	before := strings.TrimRightFunc(source[:offset], unicode.IsSpace)
	if !strings.HasSuffix(before, "*/") {
		return nil
	}
	bodyEnd := len(before) - 2
	start := strings.LastIndex(before[:bodyEnd], "/**")
	if start < 0 {
		return nil
	}
	body := before[start+3 : bodyEnd]
	if strings.Contains(body, "*/") {
		return nil
	}
	d := ParseJSDoc(body)
	return &d
}

// ParseJSDoc parses @param/@arg/@argument and @returns/@return tags.
func ParseJSDoc(body string) JsDoc {
	var chunks []string
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimLeftFunc(line, unicode.IsSpace), "*"))
		if strings.HasPrefix(line, "@") {
			chunks = append(chunks, strings.TrimPrefix(line, "@"))
		} else if len(chunks) > 0 && line != "" {
			chunks[len(chunks)-1] += "\n" + line
		}
	}
	var doc JsDoc
	type nestedField struct {
		parent, field, typ string
		opt                bool
	}
	var nested []nestedField
	for _, chunk := range chunks {
		tag, rest := chunk, ""
		if i := strings.IndexFunc(chunk, unicode.IsSpace); i >= 0 {
			tag, rest = chunk[:i], strings.TrimLeftFunc(chunk[i:], unicode.IsSpace)
		}
		rawType := ""
		if t, after, ok := braced(rest); ok {
			rawType, rest = t, strings.TrimLeftFunc(after, unicode.IsSpace)
		}
		switch tag {
		case "param", "arg", "argument":
			name, bracketed, ok := jsdocParamName(rest)
			if !ok {
				continue
			}
			typ, opt := "", false
			if rawType != "" {
				if t, o, ok := JSDocToTS(rawType); ok {
					typ, opt = t, o
				}
			}
			optional := bracketed || opt
			if i := strings.IndexByte(name, '.'); i > 0 {
				nested = append(nested, nestedField{name[:i], name[i+1:], typ, optional})
			} else {
				doc.Params = append(doc.Params, ParamTag{Name: name, TSType: typ, Optional: optional})
			}
		case "returns", "return":
			if t, _, ok := JSDocToTS(rawType); ok {
				doc.Returns = t
			}
		}
	}
	for i := range doc.Params {
		p := &doc.Params[i]
		var fields []nestedField
		for _, f := range nested {
			if f.parent == p.Name {
				fields = append(fields, f)
			}
		}
		if len(fields) == 0 || (p.TSType != "object" && p.TSType != "Object") {
			continue
		}
		bad := false
		for _, f := range fields {
			if strings.Contains(f.field, ".") || f.typ == "" {
				bad = true
			}
		}
		if bad {
			p.TSType = ""
			continue
		}
		parts := make([]string, 0, len(fields))
		for _, f := range fields {
			mark := ""
			if f.opt {
				mark = "?"
			}
			parts = append(parts, f.field+mark+": "+f.typ)
		}
		p.TSType = "{ " + strings.Join(parts, "; ") + " }"
	}
	return doc
}

func braced(text string) (string, string, bool) {
	if !strings.HasPrefix(text, "{") {
		return "", "", false
	}
	depth := 1
	for i, r := range text[1:] {
		if r == '{' {
			depth++
		} else if r == '}' {
			depth--
			if depth == 0 {
				j := i + 1
				return text[1:j], text[j+1:], true
			}
		}
	}
	return "", "", false
}

func jsdocParamName(text string) (string, bool, bool) {
	if strings.HasPrefix(text, "[") {
		end := strings.IndexByte(text, ']')
		if end < 0 {
			return "", false, false
		}
		name := strings.SplitN(text[1:end], "=", 2)[0]
		name = strings.TrimSpace(name)
		if !validJSDocName(name) {
			return "", false, false
		}
		return name, true, true
	}
	name := strings.Fields(text)
	if len(name) == 0 {
		return "", false, false
	}
	n := strings.TrimRight(name[0], "-, ")
	if !validJSDocName(n) {
		return "", false, false
	}
	return n, false, true
}
func validJSDocName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '$' || r == '.') {
			return false
		}
	}
	return true
}

var funcTypeREOnce sync.Once
var funcTypeRECache *regexp.Regexp

func funcTypeRE() *regexp.Regexp {
	funcTypeREOnce.Do(func() { funcTypeRECache = regexp.MustCompile(`function\s*\(|=>`) })
	return funcTypeRECache
}

// JSDocToTS converts a JSDoc type expression to the TS subset.
func JSDocToTS(jsdoc string) (string, bool, bool) {
	t := strings.TrimSpace(jsdoc)
	optional := strings.HasSuffix(t, "=")
	t = strings.TrimRight(strings.TrimSuffix(t, "="), " =")
	rest := strings.HasPrefix(t, "...")
	t = strings.TrimSpace(strings.TrimPrefix(t, "..."))
	if funcTypeRE().MatchString(t) {
		return "", false, false
	}
	ts := ""
	switch t {
	case "", "*", "?":
		ts = "unknown"
	default:
		nullable := false
		if strings.HasPrefix(t, "?") {
			nullable, t = true, t[1:]
		} else if strings.HasPrefix(t, "!") {
			t = t[1:]
		}
		inner := normalizeJSDoc(t)
		if nullable {
			ts = "(" + inner + ") | null"
		} else {
			ts = inner
		}
	}
	if rest {
		ts = "(" + ts + ")[]"
	}
	if !isJSDocType(ts) {
		return "", false, false
	}
	return ts, optional, true
}

func normalizeJSDoc(t string) string {
	t = strings.ReplaceAll(t, "Object.<", "Record<")
	t = strings.ReplaceAll(t, ".<", "<")
	var out, word strings.Builder
	flush := func(next rune) {
		w := word.String()
		switch w {
		case "String":
			w = "string"
		case "Number":
			w = "number"
		case "Boolean":
			w = "boolean"
		case "Object":
			if next == '<' {
				w = "Record"
			} else {
				w = "object"
			}
		}
		out.WriteString(w)
		word.Reset()
	}
	for _, r := range t {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '$' {
			word.WriteRune(r)
		} else {
			flush(r)
			out.WriteRune(r)
		}
	}
	flush(0)
	return out.String()
}

func isJSDocType(s string) bool {
	if s == "" {
		return false
	}
	depth := 0
	for _, r := range s {
		switch r {
		case '<', '{', '[', '(':
			depth++
		case '>', '}', ']', ')':
			depth--
			if depth < 0 {
				return false
			}
		}
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(" _.$|&<>{}[](),:?;'\"\\*+=-/", r)) {
			return false
		}
	}
	return depth == 0
}

// DeclarationFile finds the matching .d.ts/.d.mts/.d.cts file for a TS/JS source.
func DeclarationFile(root, file string) string {
	ext := filepath.Ext(file)
	stem := strings.TrimSuffix(file, ext)
	var own string
	switch ext {
	case ".mjs":
		own = "d.mts"
	case ".cjs":
		own = "d.cts"
	case ".js", ".jsx":
		own = "d.ts"
	default:
		return ""
	}
	for _, suffix := range []string{own, "d.ts", "d.mts", "d.cts"} {
		candidate := stem + "." + suffix
		if _, err := os.Stat(filepath.Join(root, candidate)); err == nil {
			return candidate
		}
	}
	return ""
}

// ApplyDeclarations fills untyped JavaScript signatures from a sibling .d.ts,
// .d.mts or .d.cts file. Only an unambiguous declaration with the same name is
// used; a differing rest marker stops that parameter list, and an unknown
// declared type never overwrites metadata already read from JSDoc.
func ApplyDeclarations(root, file string, fns []ExportedFn) {
	declFile := DeclarationFile(root, file)
	if declFile == "" {
		return
	}
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(declFile)))
	if err != nil {
		return
	}
	declared := DeclaredFunctions(declFile, string(raw))
	for i := range fns {
		f := &fns[i]
		var match *ExportedFn
		for j := range declared {
			if declared[j].Name != f.Name {
				continue
			}
			if match != nil {
				match = nil
				break
			}
			match = &declared[j]
		}
		if match == nil {
			continue
		}
		for p := range f.Params {
			if p >= len(match.Params) {
				break
			}
			dp := match.Params[p]
			if dp.Rest != f.Params[p].Rest {
				break
			}
			if dp.Type != "" && dp.Type != "unknown" {
				f.Params[p].Type = dp.Type
			}
			f.Params[p].Optional = f.Params[p].Optional || dp.Optional
		}
		if match.Returns != "" && match.Returns != "unknown" {
			f.Returns = match.Returns
		}
	}
}
