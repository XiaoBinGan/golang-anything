package ts

import (
	"strings"
)

// Platform is a runtime a TS/JS file depends on.
type Platform string

const (
	PlatformNode    Platform = "node"
	PlatformBrowser Platform = "browser"
	PlatformEditor  Platform = "editor"
	PlatformUI      Platform = "ui"
)

// Risk keys match scan.rs's Risk enum serialized with rename_all = "kebab-case".
const (
	riskStringOffsets      = "string-offsets"
	riskRegexSyntax        = "regex-syntax"
	riskDynamicRegex       = "dynamic-regex"
	riskDynamicCode        = "dynamic-code"
	riskDynamicTyping      = "dynamic-typing"
	riskOrderedCollections = "ordered-collections"
	riskExceptions         = "exceptions"
	riskAsync              = "async"
	riskGenerators         = "generators"
	riskClassInheritance   = "class-inheritance"
	riskReflection         = "reflection"
	riskCallbacks          = "callbacks"
	riskNumberSemantics    = "number-semantics"
	riskJson               = "json"
	riskClockAndRandom     = "clock-and-random"
	riskSharedState        = "shared-state"
	riskIntl               = "intl"
	riskDateParsing        = "date-parsing"
	riskWebApis            = "web-apis"
)

// Decoded describes an exported parameter passed to a decoder.
type Decoded struct {
	Function string `json:"function"`
	Param    string `json:"param"`
	Call     string `json:"call"`
	Line     uint32 `json:"line"`
}

// FileFacts is the per-file scan result shape from rust-anything's src/ts/scan.rs.
type FileFacts struct {
	LOC         int                 `json:"loc"`
	Imports     []Import            `json:"imports"`
	Risks       map[string][]uint32 `json:"risks,omitempty"`
	Platforms   []Platform          `json:"platforms,omitempty"`
	Loops       int                 `json:"loops"`
	ParseErrors int                 `json:"parse_errors"`
	Decoded     []Decoded           `json:"decoded,omitempty"`
}

// DecodedInputAdvice is the warning shown when generated strings bypass decoding paths.
const DecodedInputAdvice = "generated strings may miss cases that depend on the decoded content. Record real payloads with `--inputs`."

var nodeBuiltins = map[string]bool{"assert": true, "async_hooks": true, "buffer": true, "child_process": true, "cluster": true, "console": true, "constants": true, "crypto": true, "dgram": true, "diagnostics_channel": true, "dns": true, "domain": true, "events": true, "fs": true, "http": true, "http2": true, "https": true, "inspector": true, "module": true, "net": true, "os": true, "path": true, "perf_hooks": true, "process": true, "punycode": true, "querystring": true, "readline": true, "repl": true, "stream": true, "string_decoder": true, "sys": true, "timers": true, "tls": true, "trace_events": true, "tty": true, "url": true, "util": true, "v8": true, "vm": true, "wasi": true, "worker_threads": true, "zlib": true}
var uiPackages = map[string]bool{"vue": true, "react": true, "react-dom": true, "preact": true, "solid-js": true, "svelte": true, "nuxt": true, "#app": true, "#imports": true, "vue-router": true}

// PlatformOf reports the runtime an import specifier pins a file to.
func PlatformOf(specifier string) (Platform, bool) {
	root := strings.SplitN(specifier, "/", 2)[0]
	if strings.HasPrefix(specifier, "node:") || nodeBuiltins[root] {
		return PlatformNode, true
	}
	if specifier == "vscode" {
		return PlatformEditor, true
	}
	if uiPackages[specifier] {
		return PlatformUI, true
	}
	return "", false
}

// tsLoc counts code lines the way lang::syntax::loc does for TS: nonblank lines that do not
// start a line comment or sit in a line-leading block comment.
func tsLoc(source string) int {
	inBlock := false
	count := 0
	for _, raw := range strings.Split(source, "\n") {
		line := strings.TrimSpace(raw)
		for {
			if inBlock {
				end := strings.Index(line, "*/")
				if end < 0 {
					line = ""
					break
				}
				inBlock = false
				line = strings.TrimSpace(line[end+2:])
			} else if strings.HasPrefix(line, "/*") {
				inBlock = true
				line = line[2:]
			} else {
				break
			}
		}
		if line != "" && !strings.HasPrefix(line, "//") {
			count++
		}
	}
	return count
}

// Scan parses one TS/JS source and collects per-file imports, platforms, risks, loops,
// decoded parameters and parse errors.
func Scan(path, source string) FileFacts {
	parsePath := path
	if IsComponent(path) {
		source = ScriptOf(path, source)
		if i := strings.LastIndexByte(parsePath, '.'); i >= 0 {
			parsePath = parsePath[:i] + ".ts"
		}
	}
	return scanSource(parsePath, source)
}

// appendPlatform adds p unless the slice already has it.
func appendPlatform(list []Platform, p Platform) []Platform {
	for _, have := range list {
		if have == p {
			return list
		}
	}
	return append(list, p)
}

// sortPlatforms orders platforms as scan.rs's BTreeSet does: node, browser, editor, ui.
func sortPlatforms(list []Platform) []Platform {
	rank := map[Platform]int{PlatformNode: 0, PlatformBrowser: 1, PlatformEditor: 2, PlatformUI: 3}
	out := append([]Platform(nil), list...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && rank[out[j]] < rank[out[j-1]]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
