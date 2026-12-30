//go:build !cgo

package ts

import (
	"regexp"
	"strings"
	"sync"
)

// scanSource without cgo keeps the facts ParseSource can report. Type-only imports, re-exports,
// browser/platform globals and the precise risk rules need the AST, which this build does not have.
func scanSource(path, source string) FileFacts {
	parsed, err := ParseSource([]byte(source), "", path)
	if err != nil {
		return FileFacts{ParseErrors: 1}
	}
	f := FileFacts{LOC: tsLoc(source), ParseErrors: 0, Loops: countLoops(source), Decoded: decodedParams(source, parsed.Fns)}
	if !parsed.ParseOK {
		f.ParseErrors = 1
	}
	for _, imp := range parsed.Imports {
		f.Imports = append(f.Imports, Import{Specifier: imp.Specifier, TypeOnly: imp.TypeOnly, Dynamic: imp.Dynamic, Line: imp.Line})
		if !imp.TypeOnly {
			if p, ok := PlatformOf(imp.Specifier); ok {
				f.Platforms = appendPlatform(f.Platforms, p)
			}
		}
	}
	if len(parsed.Risks) > 0 {
		f.Risks = map[string][]uint32{}
		for _, r := range parsed.Risks {
			kind := fallbackRiskKind(r.Kind)
			f.Risks[kind] = append(f.Risks[kind], uint32(r.Line))
		}
	}
	f.Platforms = sortPlatforms(f.Platforms)
	return f
}

var fallbackRiskKinds = map[string]string{
	"String offsets and slicing":                         riskStringOffsets,
	"Regex features the `regexp` package lacks":          riskRegexSyntax,
	"Regexes built at runtime":                           riskDynamicRegex,
	"Dynamic code (eval, new Function, computed import)": riskDynamicCode,
	"Insertion-ordered maps and object keys":             riskOrderedCollections,
	"Number semantics":                                   riskNumberSemantics,
	"Async and promises":                                 riskAsync,
	"Exceptions":                                         riskExceptions,
	"Class inheritance":                                  riskClassInheritance,
	"Reflection and prototypes":                          riskReflection,
	"JSON round-trips":                                   riskJson,
	"Clock and random numbers":                           riskClockAndRandom,
}

// fallbackRiskKind translates the older sentence-shaped risk names to scan.rs's fact keys.
func fallbackRiskKind(kind string) string {
	if key, ok := fallbackRiskKinds[kind]; ok {
		return key
	}
	return strings.ToLower(strings.ReplaceAll(kind, " ", "-"))
}

func countLoops(source string) int {
	re := regexp.MustCompile(`\b(for|while)\s*\(|\bdo\s*\{`)
	return len(re.FindAllStringIndex(source, -1))
}

var decodeAliasREOnce sync.Once
var decodeAliasRECache *regexp.Regexp

func decodeAliasRE() *regexp.Regexp {
	decodeAliasREOnce.Do(func() {
		decodeAliasRECache = regexp.MustCompile(`(?:const|let|var)\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*=\s*(?:JSON\.parse|atob|decodeURIComponent|Buffer\.from)\s*\(\s*([A-Za-z_$][A-Za-z0-9_$]*)`)
	})
	return decodeAliasRECache
}

var decodeCallREOnce sync.Once
var decodeCallRECache *regexp.Regexp

func decodeCallRE() *regexp.Regexp {
	decodeCallREOnce.Do(func() {
		decodeCallRECache = regexp.MustCompile(`(?:JSON\.parse|atob|decodeURIComponent|new\s+URLSearchParams)\(\s*([A-Za-z_$][A-Za-z0-9_$]*)\s*\)|Buffer\.from\(\s*([A-Za-z_$][A-Za-z0-9_$]*)\s*,\s*['"](?:base64|base64url|hex)['"]`)
	})
	return decodeCallRECache
}

func decodedParams(source string, fns []Fn) []Decoded {
	lines := strings.Split(source, "\n")
	var out []Decoded
	seen := map[string]bool{}
	for _, fn := range fns {
		params := map[string]bool{}
		for _, p := range fn.Params {
			if p.Name != "" {
				params[p.Name] = true
			}
		}
		start, end := fn.Line-1, fn.EndLine
		if end > len(lines) {
			end = len(lines)
		}
		for i := start; i < end; i++ {
			for _, m := range decodeAliasRE().FindAllStringSubmatch(lines[i], -1) {
				if params[m[2]] {
					params[m[1]] = true
				}
			}
		}
		if start < 0 {
			start = 0
		}
		for i := start; i < end; i++ {
			for _, m := range decodeCallRE().FindAllStringSubmatch(lines[i], -1) {
				name := m[1]
				if name == "" {
					name = m[2]
				}
				if !params[name] || seen[fn.Name+"|"+name] {
					continue
				}
				seen[fn.Name+"|"+name] = true
				out = append(out, Decoded{Function: fn.Name, Param: name, Call: strings.TrimSpace(lines[i]), Line: uint32(i + 1)})
			}
		}
	}
	return out
}
