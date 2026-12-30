package ts

import (
	"regexp"
	"strings"
	"sync"
)

// PowerShell has no grammar in the tree-sitter binding this project depends on (the module exists, but it is
// not vendored here and the network was not available to add it). Rather than claim the language and then
// panic, a .ps1 file is read by a small scanner: it finds `function Verb-Noun { param(...) ... }` and reads
// the parameters' declared types. It is not a parser, and the plan says so through the usual channels — the
// exports it finds are the ones the scanner can see.
//
// The two shapes it reads are the ones PowerShell code actually uses for a callable unit:
//
//	function Get-Thing { param([string]$Name, [int]$Limit) ... }
//	function Get-Thing([string]$Name) { ... }
var psFunctionOnce sync.Once
var psFunctionCache *regexp.Regexp

func psFunction() *regexp.Regexp {
	psFunctionOnce.Do(func() {
		psFunctionCache = regexp.MustCompile(`(?m)^\s*function\s+([A-Za-z][\w-]*)\s*(?:\(([^)]*)\))?\s*\{`)
	})
	return psFunctionCache
}

var psParamOnce sync.Once
var psParamCache *regexp.Regexp

func psParam() *regexp.Regexp {
	psParamOnce.Do(func() { psParamCache = regexp.MustCompile(`\[([\w\.\[\]]+)\]\s*\$(\w+)`) })
	return psParamCache
}

var psBareParamOnce sync.Once
var psBareParamCache *regexp.Regexp

func psBareParam() *regexp.Regexp {
	psBareParamOnce.Do(func() { psBareParamCache = regexp.MustCompile(`\$(\w+)`) })
	return psBareParamCache
}

var psThrowOnce sync.Once
var psThrowCache *regexp.Regexp

func psThrow() *regexp.Regexp {
	psThrowOnce.Do(func() { psThrowCache = regexp.MustCompile(`(?m)\bthrow\b`) })
	return psThrowCache
}

var psPipelineOnce sync.Once
var psPipelineCache *regexp.Regexp

func psPipeline() *regexp.Regexp {
	psPipelineOnce.Do(func() {
		psPipelineCache = regexp.MustCompile(`(?is)\[Parameter\s*\([^)]*ValueFromPipeline[^)]*\)\][^,;)]*?\$(\w+)`)
	})
	return psPipelineCache
}

// ScanPowerShell reads the functions of a PowerShell file.
func ScanPowerShell(src []byte, path string) *File {
	text := string(src)
	out := &File{Path: path, ParseOK: true}
	out.Loc = 1 + strings.Count(strings.TrimRight(text, "\n"), "\n")
	matches := psFunction().FindAllStringSubmatchIndex(text, -1)
	for i, m := range matches {
		name := text[m[2]:m[3]]
		if strings.HasPrefix(name, "_") {
			continue
		}
		start := m[1]
		end := len(text)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		body := text[start:end]
		fn := Fn{Name: name, Line: 1 + strings.Count(text[:m[0]], "\n"),
			EndLine: 1 + strings.Count(text[:end], "\n"), Params: []Param{}}

		// Parameters: the parenthesised list, or the param() block inside the body.
		list := ""
		if m[4] >= 0 {
			list = text[m[4]:m[5]]
		} else if at := strings.Index(body, "param"); at >= 0 {
			if open := strings.Index(body[at:], "("); open >= 0 {
				depth, j := 0, at+open
				for ; j < len(body); j++ {
					switch body[j] {
					case '(':
						depth++
					case ')':
						depth--
						if depth == 0 {
							list = body[at+open+1 : j]
							j = len(body)
						}
					}
				}
			}
		}
		seen := map[string]bool{}
		for _, p := range psParam().FindAllStringSubmatch(list, -1) {
			fn.Params = append(fn.Params, Param{Name: p[2], Type: psDialect(p[1])})
			seen[p[2]] = true
		}
		// A pipeline parameter, a script block and a .NET object do not cross the stdio bridge as
		// arguments: the recorder would call a process block directly and answer something the
		// original never does. Keep the export in PowerShell and say why, as the other languages do.
		for _, p := range psParam().FindAllStringSubmatch(list, -1) {
			switch strings.ToLower(p[1]) {
			case "scriptblock", "system.management.automation.scriptblock":
				if fn.Blocked == "" {
					fn.Blocked = "takes a script block `$" + p[2] + "`"
				}
			case "datetime", "system.datetime":
				if fn.Blocked == "" {
					fn.Blocked = "takes a .NET object `$" + p[2] + "` (`[" + p[1] + "]`)"
				}
			}
		}
		if pipeline := psPipeline().FindStringSubmatch(list); pipeline != nil && fn.Blocked == "" {
			fn.Blocked = "takes pipeline input `$" + pipeline[1] + "`"
		}
		for _, p := range psBareParam().FindAllStringSubmatch(list, -1) {
			if seen[p[1]] {
				continue
			}
			seen[p[1]] = true
			// No declared type is `any`, the same word the rest of the tool uses for "nothing to go on".
			fn.Params = append(fn.Params, Param{Name: p[1], Type: "any"})
		}
		for _, t := range psThrow().FindAllStringIndex(body, -1) {
			fn.ThrowLines = append(fn.ThrowLines, 1+strings.Count(text[:start+t[0]], "\n"))
		}
		out.Fns = append(out.Fns, fn)
	}
	return out
}

// psDialect narrows a PowerShell type accelerator.
func psDialect(t string) string {
	switch strings.ToLower(t) {
	case "int", "int32", "int64", "long":
		return "int"
	case "double", "float", "decimal", "single":
		return "float"
	case "bool", "boolean", "switch":
		return "boolean"
	case "string":
		return "String"
	case "char":
		return "char"
	}
	return "any"
}
