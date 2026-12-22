package ts

import (
	"regexp"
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

// Scan parses one TS/JS source and collects the FileFacts subset available from the Go parser.
func Scan(path, source string) FileFacts {
	parsePath := path
	if IsComponent(path) {
		source = ScriptOf(path, source)
		if i := strings.LastIndexByte(parsePath, '.'); i >= 0 {
			parsePath = parsePath[:i] + ".ts"
		}
	}
	parsed, err := ParseSource([]byte(source), "", parsePath)
	if err != nil {
		return FileFacts{ParseErrors: 1}
	}
	f := FileFacts{LOC: parsed.Loc, ParseErrors: 0, Loops: countLoops(source), Decoded: decodedParams(source, parsed.Fns)}
	if !parsed.ParseOK {
		f.ParseErrors = 1
	}
	for _, imp := range parsed.Imports {
		f.Imports = append(f.Imports, Import{Specifier: imp.Specifier, Dynamic: imp.Dynamic, Line: imp.Line})
		if p, ok := PlatformOf(imp.Specifier); ok {
			seen := false
			for _, have := range f.Platforms {
				if have == p {
					seen = true
					break
				}
			}
			if !seen {
				f.Platforms = append(f.Platforms, p)
			}
		}
	}
	if len(parsed.Risks) > 0 {
		f.Risks = map[string][]uint32{}
		for _, r := range parsed.Risks {
			f.Risks[r.Kind] = append(f.Risks[r.Kind], uint32(r.Line))
		}
	}
	return f
}

func countLoops(source string) int {
	re := regexp.MustCompile(`\b(for|while)\s*\(|\bdo\s*\{`)
	return len(re.FindAllStringIndex(source, -1))
}

var decodeAliasRE = regexp.MustCompile(`(?:const|let|var)\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*=\s*(?:JSON\.parse|atob|decodeURIComponent|Buffer\.from)\s*\(\s*([A-Za-z_$][A-Za-z0-9_$]*)`)

var decodeCallRE = regexp.MustCompile(`(?:JSON\.parse|atob|decodeURIComponent|new\s+URLSearchParams)\(\s*([A-Za-z_$][A-Za-z0-9_$]*)\s*\)|Buffer\.from\(\s*([A-Za-z_$][A-Za-z0-9_$]*)\s*,\s*['"](?:base64|base64url|hex)['"]`)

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
			for _, m := range decodeAliasRE.FindAllStringSubmatch(lines[i], -1) {
				if params[m[2]] {
					params[m[1]] = true
				}
			}
		}
		if start < 0 {
			start = 0
		}
		if end > len(lines) {
			end = len(lines)
		}
		for i := start; i < end; i++ {
			for _, m := range decodeCallRE.FindAllStringSubmatch(lines[i], -1) {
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
