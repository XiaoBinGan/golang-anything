//go:build !cgo

package ts

import (
	"regexp"
	"strings"
)

// This build has no tree-sitter AST. The fallbacks below preserve the earlier source scanners;
// the cgo build uses exports_ast.go for the full upstream-compatible walk.

func exportedFunctionsImpl(path, source string) []ExportedFn {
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

func declaredFunctionsImpl(path, source string) []ExportedFn { return nil }

func exportedClassesImpl(path, source string) []ExportedClass {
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

func reexportsImpl(path, source string) []ReExport {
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

func localTypesImpl(path, source string) []LocalType {
	var out []LocalType
	for _, m := range typeAliasRE.FindAllStringSubmatch(source, -1) {
		out = append(out, LocalType{Name: m[1], Text: strings.TrimSpace(m[2]), Alias: true})
	}
	for _, m := range interfaceRE.FindAllStringSubmatch(source, -1) {
		out = append(out, LocalType{Name: m[1], Text: "{" + m[2] + "}"})
	}
	return out
}

var commonJSAssignRE = regexp.MustCompile(`(?m)(?:^|[^\w.$])(?:module\s*\.\s*exports|exports)\s*(?:\.\s*[\w$]+|\[[^\]]+\])?\s*=`)

func isCommonJSImpl(path, source string) bool {
	// assignment to `exports` or `module.exports`; a bare require(), an ESM export, and
	// `foo.exports` are not CommonJS exports.
	return strings.Contains(source, "exports") && commonJSAssignRE.MatchString(source)
}

var cjsExportAssignRE = regexp.MustCompile(`(?m)(?:module\.)?exports\.([A-Za-z_$][A-Za-z0-9_$]*)\s*=\s*([A-Za-z_$][A-Za-z0-9_$]*)`)
var cjsExportsObjectRE = regexp.MustCompile(`(?s)module\.exports\s*=\s*\{([^}]*)\}`)

func commonJSLocalsImpl(path, source string) [][2]string {
	var out [][2]string
	seen := map[string]bool{}
	add := func(name, local string) {
		key := name + "\x00" + local
		if !seen[key] {
			seen[key] = true
			out = append(out, [2]string{name, local})
		}
	}
	objects := cjsExportsObjectRE.FindAllStringSubmatch(source, -1)
	if len(objects) > 0 {
		// A whole-module object literal replaces earlier named exports. The fallback only
		// reads simple key:value entries; the AST path handles methods and spreads.
		for _, part := range strings.Split(objects[len(objects)-1][1], ",") {
			k, v, ok := strings.Cut(part, ":")
			if !ok {
				continue
			}
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			if k != "" && v != "" && jsIdentifierRE.MatchString(k) && jsIdentifierRE.MatchString(v) {
				add(k, v)
			}
		}
		return out
	}
	for _, m := range cjsExportAssignRE.FindAllStringSubmatch(source, -1) {
		add(m[1], m[2])
	}
	return out
}

var esmExportListRE = regexp.MustCompile(`(?m)export\s*\{([^}]*)\}\s*(?:;|$)`)
var esmExportAliasRE = regexp.MustCompile(`\bexport\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*(?:\(|=)`)

func exportLocalsImpl(path, source string) [][2]string {
	out := commonJSLocalsImpl(path, source)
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
	for _, fn := range exportedFunctionsImpl(path, source) {
		add(fn.Name, fn.Name)
	}
	return out
}
