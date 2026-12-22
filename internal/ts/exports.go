package ts

import (
	"regexp"
	"strings"
)

// ReExport is a top-level export declaration that forwards another module.
type ReExport struct {
	Kind  string      `json:"kind"` // "all" or "named"
	From  string      `json:"from"`
	Names [][2]string `json:"names,omitempty"`
}

var jsIdentifierRE = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)
var reservedModuleName = map[string]bool{
	"break": true, "case": true, "catch": true, "class": true, "const": true, "continue": true, "debugger": true, "default": true, "delete": true, "do": true, "else": true, "export": true, "extends": true, "finally": true, "for": true, "function": true, "if": true, "import": true, "in": true, "instanceof": true, "new": true, "return": true, "super": true, "switch": true, "this": true, "throw": true, "try": true, "typeof": true, "var": true, "void": true, "while": true, "with": true, "yield": true, "let": true, "static": true, "enum": true, "await": true, "implements": true, "package": true, "protected": true, "interface": true, "private": true, "public": true, "null": true, "true": true, "false": true,
}

// ValidModuleBinding reports whether name is a legal ESM module binding.
func ValidModuleBinding(name string) bool {
	if !jsIdentifierRE.MatchString(name) || reservedModuleName[name] || name == "eval" || name == "arguments" {
		return false
	}
	return true
}

// ExportedFn is an exported TS/JS function with source-level metadata.
type ExportedFn struct {
	Name        string   `json:"name"`
	File        string   `json:"file"`
	Line        uint32   `json:"line"`
	Params      []Param  `json:"params"`
	Returns     string   `json:"returns"`
	IsAsync     bool     `json:"is_async,omitempty"`
	IsGenerator bool     `json:"is_generator,omitempty"`
	Blocker     string   `json:"blocker,omitempty"`
	Warnings    []string `json:"-"`
}

// ExportedFunctions returns the top-level exported functions from source using the Go parser.
func ExportedFunctions(path, source string) []ExportedFn {
	parsed, err := ParseSource([]byte(source), "", path)
	if err != nil {
		return nil
	}
	out := make([]ExportedFn, 0, len(parsed.Fns))
	for _, fn := range parsed.Fns {
		out = append(out, ExportedFn{Name: fn.Name, File: path, Line: uint32(fn.Line), Params: fn.Params, Returns: fn.Returns, IsAsync: fn.Async, IsGenerator: fn.Generator, Blocker: fn.Blocked})
	}
	return out
}

// ExportedClass groups exported methods by their receiver.
type ExportedClass struct {
	Name    string       `json:"name"`
	File    string       `json:"file"`
	Methods []ExportedFn `json:"methods"`
	Blocker string       `json:"blocker,omitempty"`
}

// ExportedClasses returns methods visible in source grouped by class receiver.
func ExportedClasses(path, source string) []ExportedClass {
	parsed, err := ParseSource([]byte(source), "", path)
	if err != nil {
		return nil
	}
	byName := map[string]int{}
	var out []ExportedClass
	for _, fn := range parsed.Fns {
		if fn.Receiver == "" {
			continue
		}
		i, ok := byName[fn.Receiver]
		if !ok {
			i = len(out)
			byName[fn.Receiver] = i
			out = append(out, ExportedClass{Name: fn.Receiver, File: path})
		}
		out[i].Methods = append(out[i].Methods, ExportedFn{Name: fn.Name, File: path, Line: uint32(fn.Line), Params: fn.Params, Returns: fn.Returns, IsAsync: fn.Async, IsGenerator: fn.Generator, Blocker: fn.Blocked})
	}
	return out
}

var reexportAllRE = regexp.MustCompile(`(?m)export\s+\*\s+from\s+["']([^"']+)["']`)
var reexportNamedRE = regexp.MustCompile(`(?m)export\s*\{([^}]*)\}\s*from\s+["']([^"']+)["']`)

// Reexports finds top-level ESM re-exports in source.
func Reexports(path, source string) []ReExport {
	var out []ReExport
	for _, m := range reexportAllRE.FindAllStringSubmatch(source, -1) {
		out = append(out, ReExport{Kind: "all", From: m[1]})
	}
	for _, m := range reexportNamedRE.FindAllStringSubmatch(source, -1) {
		var names [][2]string
		for _, part := range strings.Split(m[1], ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			orig, alias, ok := strings.Cut(part, " as ")
			if !ok {
				orig, alias = part, part
			}
			names = append(names, [2]string{strings.TrimSpace(orig), strings.TrimSpace(alias)})
		}
		out = append(out, ReExport{Kind: "named", From: m[2], Names: names})
	}
	return out
}

var typeAliasRE = regexp.MustCompile(`(?m)^\s*(?:export\s+)?type\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*=\s*(.+)$`)
var interfaceRE = regexp.MustCompile(`(?m)^\s*(?:export\s+)?interface\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*\{([^}]*)\}`)

// LocalTypes scans top-level type aliases and interfaces into LocalType entries.
func LocalTypes(path, source string) []LocalType {
	var out []LocalType
	for _, m := range typeAliasRE.FindAllStringSubmatch(source, -1) {
		out = append(out, LocalType{Name: m[1], Text: strings.TrimSpace(m[2]), Alias: true})
	}
	for _, m := range interfaceRE.FindAllStringSubmatch(source, -1) {
		out = append(out, LocalType{Name: m[1], Text: "{" + m[2] + "}"})
	}
	return out
}

// IsCommonJS reports whether source uses CommonJS module bindings.
func IsCommonJS(path, source string) bool {
	if strings.HasSuffix(path, ".mjs") || strings.HasSuffix(path, ".mts") {
		return false
	}
	if strings.HasPrefix(strings.TrimSpace(source), "export ") {
		return false
	}
	return regexp.MustCompile(`\bmodule\.exports\b|\bexports\.\w+\s*=|\brequire\s*\(`).MatchString(source)
}

var cjsExportAssignRE = regexp.MustCompile(`(?m)(?:module\.)?exports\.([A-Za-z_$][A-Za-z0-9_$]*)\s*=\s*([A-Za-z_$][A-Za-z0-9_$]*)`)
var cjsExportsObjectRE = regexp.MustCompile(`(?s)module\.exports\s*=\s*\{([^}]*)\}`)

// CommonJSLocals returns exported names and their local identifiers for simple CommonJS exports.
func CommonJSLocals(path, source string) [][2]string {
	var out [][2]string
	seen := map[string]bool{}
	add := func(name, local string) {
		key := name + "\x00" + local
		if !seen[key] {
			seen[key] = true
			out = append(out, [2]string{name, local})
		}
	}
	for _, m := range cjsExportAssignRE.FindAllStringSubmatch(source, -1) {
		add(m[1], m[2])
	}
	for _, m := range cjsExportsObjectRE.FindAllStringSubmatch(source, -1) {
		for _, part := range strings.Split(m[1], ",") {
			k, v, ok := strings.Cut(part, ":")
			if !ok {
				continue
			}
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			if k != "" && v != "" && jsIdentifierRE.MatchString(k) && jsIdentifierRE.MatchString(v) {
				add(k, v)
			}
		}
	}
	return out
}

var esmExportListRE = regexp.MustCompile(`(?m)export\s*\{([^}]*)\}\s*(?:;|$)`)
var esmExportAliasRE = regexp.MustCompile(`\bexport\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*(?:\(|=)`)

// ExportLocals returns exported names paired with their local binding names.
func ExportLocals(path, source string) [][2]string {
	out := CommonJSLocals(path, source)
	seen := map[string]bool{}
	for _, p := range out {
		seen[p[0]+"\x00"+p[1]] = true
	}
	add := func(name, local string) {
		if name == "" || local == "" {
			return
		}
		k := name + "\x00" + local
		if !seen[k] {
			seen[k] = true
			out = append(out, [2]string{name, local})
		}
	}
	for _, m := range esmExportListRE.FindAllStringSubmatch(source, -1) {
		for _, part := range strings.Split(m[1], ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			local, name, ok := strings.Cut(part, " as ")
			if !ok {
				local, name = part, part
			}
			add(strings.TrimSpace(name), strings.TrimSpace(local))
		}
	}
	for _, m := range esmExportAliasRE.FindAllStringSubmatch(source, -1) {
		add(m[1], m[1])
	}
	for _, fn := range ExportedFunctions(path, source) {
		add(fn.Name, fn.Name)
	}
	return out
}
