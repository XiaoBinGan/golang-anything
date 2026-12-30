//go:build !cgo

package ts

import (
	"regexp"
	"strings"
	"sync"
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

var reexportAllREOnce sync.Once
var reexportAllRECache *regexp.Regexp

func reexportAllRE() *regexp.Regexp {
	reexportAllREOnce.Do(func() { reexportAllRECache = regexp.MustCompile(`(?m)export\s+\*\s+from\s+["']([^"']+)["']`) })
	return reexportAllRECache
}

var reexportNamedREOnce sync.Once
var reexportNamedRECache *regexp.Regexp

func reexportNamedRE() *regexp.Regexp {
	reexportNamedREOnce.Do(func() {
		reexportNamedRECache = regexp.MustCompile(`(?m)export\s*\{([^}]*)\}\s*from\s+["']([^"']+)["']`)
	})
	return reexportNamedRECache
}

func reexportsImpl(path, source string) []ReExport {
	var out []ReExport
	for _, m := range reexportAllRE().FindAllStringSubmatch(source, -1) {
		out = append(out, ReExport{Kind: "all", From: m[1]})
	}
	for _, m := range reexportNamedRE().FindAllStringSubmatch(source, -1) {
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

var typeAliasREOnce sync.Once
var typeAliasRECache *regexp.Regexp

func typeAliasRE() *regexp.Regexp {
	typeAliasREOnce.Do(func() {
		typeAliasRECache = regexp.MustCompile(`(?m)^\s*(?:export\s+)?type\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*=\s*(.+)$`)
	})
	return typeAliasRECache
}

var interfaceREOnce sync.Once
var interfaceRECache *regexp.Regexp

func interfaceRE() *regexp.Regexp {
	interfaceREOnce.Do(func() {
		interfaceRECache = regexp.MustCompile(`(?m)^\s*(?:export\s+)?interface\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*\{([^}]*)\}`)
	})
	return interfaceRECache
}

func localTypesImpl(path, source string) []LocalType {
	var out []LocalType
	for _, m := range typeAliasRE().FindAllStringSubmatch(source, -1) {
		out = append(out, LocalType{Name: m[1], Text: strings.TrimSpace(m[2]), Alias: true})
	}
	for _, m := range interfaceRE().FindAllStringSubmatch(source, -1) {
		out = append(out, LocalType{Name: m[1], Text: "{" + m[2] + "}"})
	}
	return out
}

var commonJSAssignREOnce sync.Once
var commonJSAssignRECache *regexp.Regexp

func commonJSAssignRE() *regexp.Regexp {
	commonJSAssignREOnce.Do(func() {
		commonJSAssignRECache = regexp.MustCompile(`(?m)(?:^|[^\w.$])(?:module\s*\.\s*exports|exports)\s*(?:\.\s*[\w$]+|\[[^\]]+\])?\s*=`)
	})
	return commonJSAssignRECache
}

func isCommonJSImpl(path, source string) bool {
	// assignment to `exports` or `module.exports`; a bare require(), an ESM export, and
	// `foo.exports` are not CommonJS exports.
	return strings.Contains(source, "exports") && commonJSAssignRE().MatchString(source)
}

var cjsExportAssignREOnce sync.Once
var cjsExportAssignRECache *regexp.Regexp

func cjsExportAssignRE() *regexp.Regexp {
	cjsExportAssignREOnce.Do(func() {
		cjsExportAssignRECache = regexp.MustCompile(`(?m)(?:module\.)?exports\.([A-Za-z_$][A-Za-z0-9_$]*)\s*=\s*([A-Za-z_$][A-Za-z0-9_$]*)`)
	})
	return cjsExportAssignRECache
}

var cjsExportsObjectREOnce sync.Once
var cjsExportsObjectRECache *regexp.Regexp

func cjsExportsObjectRE() *regexp.Regexp {
	cjsExportsObjectREOnce.Do(func() { cjsExportsObjectRECache = regexp.MustCompile(`(?s)module\.exports\s*=\s*\{([^}]*)\}`) })
	return cjsExportsObjectRECache
}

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
	objects := cjsExportsObjectRE().FindAllStringSubmatch(source, -1)
	if len(objects) > 0 {
		// A whole-module object literal replaces earlier named exports. The fallback only
		// reads simple key:value entries; the AST path handles methods and spreads.
		for _, part := range strings.Split(objects[len(objects)-1][1], ",") {
			k, v, ok := strings.Cut(part, ":")
			if !ok {
				continue
			}
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			if k != "" && v != "" && jsIdentifierRE().MatchString(k) && jsIdentifierRE().MatchString(v) {
				add(k, v)
			}
		}
		return out
	}
	for _, m := range cjsExportAssignRE().FindAllStringSubmatch(source, -1) {
		add(m[1], m[2])
	}
	return out
}

var esmExportListREOnce sync.Once
var esmExportListRECache *regexp.Regexp

func esmExportListRE() *regexp.Regexp {
	esmExportListREOnce.Do(func() { esmExportListRECache = regexp.MustCompile(`(?m)export\s*\{([^}]*)\}\s*(?:;|$)`) })
	return esmExportListRECache
}

var esmExportAliasREOnce sync.Once
var esmExportAliasRECache *regexp.Regexp

func esmExportAliasRE() *regexp.Regexp {
	esmExportAliasREOnce.Do(func() { esmExportAliasRECache = regexp.MustCompile(`\bexport\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*(?:\(|=)`) })
	return esmExportAliasRECache
}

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
	for _, m := range esmExportListRE().FindAllStringSubmatch(source, -1) {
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
	for _, m := range esmExportAliasRE().FindAllStringSubmatch(source, -1) {
		add(m[1], m[1])
	}
	for _, fn := range exportedFunctionsImpl(path, source) {
		add(fn.Name, fn.Name)
	}
	return out
}
