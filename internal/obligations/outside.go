package obligations

import (
	"sort"
	"strings"
)

// This file ports the pure effect and call-graph helpers of upstream
// src/obligations/outside.rs. The language readers that populate FileFacts.Calls are a separate
// slice: callers can already build Call values from a parser and use these helpers to follow
// helper-to-helper names and classify observed filesystem, network and process effects.

// Effect is what a call does beyond the value it returns.
type Effect uint8

const (
	// EffectFile changes a file.
	EffectFile Effect = iota
	// EffectNetwork uses the network.
	EffectNetwork
	// EffectProcess starts or signals a program.
	EffectProcess
)

// Words describes an effect in a sentence, with singular and plural forms for the number of
// calls, as upstream Effect::words does.
func (e Effect) Words(calls int) string {
	singular := calls == 1
	switch e {
	case EffectFile:
		if singular {
			return "changes a file"
		}
		return "change files"
	case EffectNetwork:
		if singular {
			return "uses the network"
		}
		return "use the network"
	case EffectProcess:
		if singular {
			return "starts or signals a program"
		}
		return "start or signal programs"
	default:
		return ""
	}
}

// Writes reports whether a call mode permits writing: a literal mode containing w, a, x or +, or
// a computed mode whose value cannot be read. An absent or read-only mode does not write.
func (m CallMode) Writes() bool {
	switch m.Kind {
	case CallModeWritten:
		return strings.ContainsAny(m.Written, "wax+")
	case CallModeComputed:
		return true
	default:
		return false
	}
}

// Outside is one reached call with a file, network or process effect.
type Outside struct {
	Owner  string
	Line   uint32
	Effect Effect
	Call   string
}

// Reached returns every owner reachable from from through the helper names calls mention. It is
// upstream outside::reached: a call's Names are the functions it may invoke, and reachability
// follows those names transitively. The result always contains the starting owners.
func Reached(calls []Call, from []string) map[string]bool {
	edges := make(map[string]map[string]bool, len(calls))
	for _, call := range calls {
		names := edges[call.Owner]
		if names == nil {
			names = make(map[string]bool)
			edges[call.Owner] = names
		}
		for _, name := range call.Names {
			names[name] = true
		}
	}
	out := make(map[string]bool, len(from))
	queue := make([]string, 0, len(from))
	for _, owner := range from {
		if out[owner] {
			continue
		}
		out[owner] = true
		queue = append(queue, owner)
	}
	for len(queue) > 0 {
		owner := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		for name := range edges[owner] {
			if out[name] {
				continue
			}
			out[name] = true
			queue = append(queue, name)
		}
	}
	return out
}

// OutsideEffects collects the reached calls whose effect classifier reports one. The effect
// function's bool reports whether the call has an effect; a false leaves it out. Results are
// ordered by owner, line, effect and call, and duplicates are removed, as upstream found.
func OutsideEffects(calls []Call, reached map[string]bool, effect func(Call) (Effect, bool)) []Outside {
	seen := make(map[Outside]bool)
	out := make([]Outside, 0)
	for _, call := range calls {
		if !reached[call.Owner] || effect == nil {
			continue
		}
		kind, ok := effect(call)
		if !ok {
			continue
		}
		target := ""
		if call.Target != nil {
			target = *call.Target
		}
		item := Outside{Owner: call.Owner, Line: call.Line, Effect: kind, Call: target}
		if seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		left, right := out[i], out[j]
		if left.Owner != right.Owner {
			return left.Owner < right.Owner
		}
		if left.Line != right.Line {
			return left.Line < right.Line
		}
		if left.Effect != right.Effect {
			return left.Effect < right.Effect
		}
		return left.Call < right.Call
	})
	return out
}

// TSEffect classifies a TypeScript/JavaScript call target. It follows upstream ts_effect:
// resolved module names carry no node: import prefix, default and promises segments are skipped,
// Sync suffixes are folded into their async spelling, and open calls count only with write modes.
func TSEffect(call Call) (Effect, bool) {
	if call.Target == nil {
		return 0, false
	}
	target := *call.Target
	module, member, _ := cutLast(target, '.')
	module = strings.TrimSuffix(module, ".default")
	module = strings.TrimSuffix(module, ".promises")
	member = strings.TrimSuffix(member, "Sync")
	starts := func(heads ...string) bool { return startsWithAny(member, heads...) }

	switch module {
	case "fs", "fs/promises", "fs-extra", "graceful-fs":
		writes := starts(
			"write", "append", "rm", "unlink", "mkdir", "mkdtemp", "rename", "copyFile", "cp",
			"truncate", "ftruncate", "chmod", "fchmod", "lchmod", "chown", "fchown", "lchown",
			"symlink", "link", "utimes", "futimes", "lutimes", "createWriteStream", "output",
			"ensure", "remove", "move", "emptyDir",
		) || member == "copy" || (member == "open" && call.Mode.Writes())
		if writes {
			return EffectFile, true
		}
	case "child_process":
		if starts("exec", "spawn", "fork") {
			return EffectProcess, true
		}
	case "execa", "cross-spawn":
		return EffectProcess, true
	case "http", "https", "http2":
		if oneOf(member, "get", "request", "connect", "createServer") {
			return EffectNetwork, true
		}
	case "net", "tls":
		if oneOf(member, "connect", "createConnection", "createServer") {
			return EffectNetwork, true
		}
	case "dgram":
		if member == "createSocket" {
			return EffectNetwork, true
		}
	case "axios", "node-fetch", "got", "undici":
		return EffectNetwork, true
	case "Bun":
		switch member {
		case "write":
			return EffectFile, true
		case "spawn":
			return EffectProcess, true
		}
	case "Deno":
		if starts(
			"write", "remove", "mkdir", "rename", "copyFile", "truncate", "makeTemp", "create",
			"symlink", "link", "chmod", "chown", "utime",
		) || (oneOf(member, "open", "openSync") && call.Mode.Writes()) {
			return EffectFile, true
		} else if starts("connect", "listen", "serve") {
			return EffectNetwork, true
		} else if oneOf(member, "Command", "run", "kill") {
			return EffectProcess, true
		}
	case "process":
		if member == "kill" {
			return EffectProcess, true
		}
	case "navigator":
		if member == "sendBeacon" {
			return EffectNetwork, true
		}
	default:
		switch target {
		case "fetch", "XMLHttpRequest", "WebSocket", "EventSource", "axios", "node-fetch", "got", "undici":
			return EffectNetwork, true
		case "execa", "cross-spawn":
			return EffectProcess, true
		}
	}
	return 0, false
}

// PythonEffect classifies a Python call target. It follows upstream py_effect: only the last
// dotted segment selects the member, open calls count only with write modes, and library names
// are matched as they resolved from imports.
func PythonEffect(call Call) (Effect, bool) {
	if call.Target == nil {
		return 0, false
	}
	target := *call.Target
	module, member := "", target
	if i := strings.LastIndexByte(target, '.'); i >= 0 {
		module, member = target[:i], target[i+1:]
	}
	starts := func(heads ...string) bool { return startsWithAny(member, heads...) }

	switch module {
	case "", "io", "codecs", "gzip", "bz2", "lzma":
		if member == "open" && call.Mode.Writes() {
			return EffectFile, true
		}
	case "pathlib":
		if member == "open" {
			if call.Mode.Writes() {
				return EffectFile, true
			}
		} else if pythonPathWrites[member] || pythonPathOnly[member] {
			return EffectFile, true
		}
	case "os":
		if pythonOSWrites[member] {
			return EffectFile, true
		}
		if oneOf(member, "system", "popen", "fork", "kill", "killpg") || starts("exec", "spawn", "posix_spawn") {
			return EffectProcess, true
		}
	case "shutil":
		if starts("copy") || oneOf(member, "move", "rmtree", "chown", "make_archive", "unpack_archive") {
			return EffectFile, true
		}
	case "tempfile":
		if oneOf(member, "NamedTemporaryFile", "mkstemp", "mkdtemp", "TemporaryFile", "TemporaryDirectory") {
			return EffectFile, true
		}
	case "subprocess":
		if oneOf(member, "run", "call", "check_call", "check_output", "Popen", "getoutput", "getstatusoutput") {
			return EffectProcess, true
		}
	case "requests", "httpx", "aiohttp":
		if oneOf(
			member,
			"get", "post", "put", "patch", "delete", "head", "options", "request", "stream",
			"Session", "session", "Client", "AsyncClient", "ClientSession",
		) {
			return EffectNetwork, true
		}
	case "urllib.request":
		if oneOf(member, "urlopen", "urlretrieve") {
			return EffectNetwork, true
		}
	case "urllib3":
		if oneOf(member, "PoolManager", "request") {
			return EffectNetwork, true
		}
	case "http.client":
		if starts("HTTP") {
			return EffectNetwork, true
		}
	case "socket":
		if oneOf(member, "socket", "create_connection", "create_server") {
			return EffectNetwork, true
		}
	case "smtplib":
		if starts("SMTP") {
			return EffectNetwork, true
		}
	case "ftplib":
		if starts("FTP") {
			return EffectNetwork, true
		}
	}
	return 0, false
}

var pythonPathWrites = map[string]bool{"write_text": true, "write_bytes": true}

var pythonPathOnly = map[string]bool{
	"open":       true,
	"touch":      true,
	"unlink":     true,
	"mkdir":      true,
	"rmdir":      true,
	"rename":     true,
	"replace":    true,
	"chmod":      true,
	"symlink_to": true,
}

var pythonOSWrites = map[string]bool{
	"remove":     true,
	"unlink":     true,
	"rename":     true,
	"renames":    true,
	"replace":    true,
	"mkdir":      true,
	"makedirs":   true,
	"rmdir":      true,
	"removedirs": true,
	"symlink":    true,
	"link":       true,
	"truncate":   true,
	"chmod":      true,
	"chown":      true,
	"utime":      true,
	"mkfifo":     true,
}

func startsWithAny(value string, prefixes ...string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(value, prefix) {
			return true
		}
	}
	return false
}

func oneOf(value string, choices ...string) bool {
	for _, choice := range choices {
		if value == choice {
			return true
		}
	}
	return false
}

func cutLast(value string, sep byte) (before, after string, found bool) {
	if i := strings.LastIndexByte(value, sep); i >= 0 {
		return value[:i], value[i+1:], true
	}
	return value, "", false
}
