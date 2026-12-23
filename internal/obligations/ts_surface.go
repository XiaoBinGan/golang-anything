package obligations

// This file starts the bounded port of upstream src/obligations/ts.rs. The first chunk reads
// TypeScript/JavaScript environment variables through process.env, Bun.env, import.meta.env,
// the process module (including aliases and destructuring) and Deno.env.get/has. Commands, flags
// and routes are deliberately left as unresolved sites until their detectors are ported; the
// reader never reports an empty complete surface for work it did not do.

import "strings"

// Environment libraries that read variables behind names this bounded reader cannot see. They
// are reported only when a local binding is actually used, not when it is merely imported.
var tsUnsupportedEnv = []string{
	"env-var", "envalid", "convict", "config", "nconf", "@nestjs/config", "@t3-oss/env-core",
	"@t3-oss/env-nextjs", "znv", "dotenv-safe", "dotenv-flow",
}

// The methods of Object.prototype: a read of one of these properties uses the whole object,
// not a variable with that name.
var tsObjectMethods = map[string]bool{
	"hasOwnProperty": true, "isPrototypeOf": true, "propertyIsEnumerable": true,
	"toLocaleString": true, "toString": true, "valueOf": true, "constructor": true,
}

// The constants Vite defines in import.meta.env; they are not environment variables.
var tsViteConstants = map[string]bool{
	"DEV": true, "PROD": true, "MODE": true, "BASE_URL": true, "SSR": true,
}

// Process launchers whose `{ env: process.env }` option passes the whole environment to a child.
var tsChildProcessLaunchers = map[string]bool{
	"spawn": true, "spawnSync": true, "exec": true, "execSync": true,
	"execFile": true, "execFileSync": true, "fork": true,
}

const (
	tsComputedEnvName = "environment variable name is not a string literal"
	tsWholeEnv        = "the whole environment object is used (spread, iterated, copied or passed on), so the variable names cannot be listed"
	tsAmbiguousAlias  = "environment alias is bound more than once in the file, so what it reads cannot be told"
	tsProcessLeak     = "the process object is passed on, exported or taken apart, so the environment variables and arguments read through it cannot be listed"
)

// tsScan is the surface one TS/JS file declares. Commands, flags and routes have no detector in
// this chunk and are represented by unresolved sites instead of an empty answer.
type tsScan struct {
	Found      []Found
	Unresolved []pythonUnresolved
	Recognised []Recognition
}

func addTSScan(inv *Inventory, file string, scan tsScan) {
	for _, f := range scan.Found {
		id := SurfaceID(f, file)
		if id == "" {
			continue
		}
		inv.Surface = append(inv.Surface, NewDraft(f.Family, id, f.Name, file, f.Line, f.Scope, f.Detail))
	}
	for _, u := range scan.Unresolved {
		inv.Sites = append(inv.Sites, Site{Family: u.Family, File: file, Line: u.Line, Reason: u.Reason})
	}
	for _, r := range scan.Recognised {
		inv.Recognised = append(inv.Recognised, r)
	}
}

func tsModuleHead(module string) string {
	module = strings.TrimPrefix(module, "node:")
	if strings.HasPrefix(module, "@") {
		parts := strings.Split(module, "/")
		if len(parts) >= 2 {
			return parts[0] + "/" + parts[1]
		}
	}
	if i := strings.IndexByte(module, '/'); i >= 0 {
		return module[:i]
	}
	return module
}

func tsIsEnvLibrary(pkg string) bool {
	for _, known := range tsUnsupportedEnv {
		if known == pkg {
			return true
		}
	}
	return false
}
