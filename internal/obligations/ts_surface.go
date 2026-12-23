package obligations

// This file starts the bounded port of upstream src/obligations/ts.rs. It reads
// TypeScript/JavaScript environment variables through process.env, Bun.env, import.meta.env,
// the process module (including aliases and destructuring) and Deno.env.get/has; it reads the
// command and flag surface declared through node:util parseArgs, reporting argv read by hand
// and argument parsers without a detector as unresolved sites; and it reads a bounded route
// surface for express, koa-router/@koa/router, fastify and hono, including literal in-file
// mounts and raw HTTP servers as fail-closed sites. Commander commands, options, positionals
// and Option environment variables have a bounded detector, and yargs has a bounded detector
// for literal commands, inline builders, options and key methods. The reader never reports an
// empty complete surface for work it did not do.

import "strings"

// Environment libraries that read variables behind names this bounded reader cannot see. They
// are reported only when a local binding is actually used, not when it is merely imported.
var tsUnsupportedEnv = []string{
	"env-var", "envalid", "convict", "config", "nconf", "@nestjs/config", "@t3-oss/env-core",
	"@t3-oss/env-nextjs", "znv", "dotenv-safe", "dotenv-flow",
}

// Argument parsers this bounded reader does not follow. They are unresolved like the parsers
// upstream never reads. Every runtime import of one of these packages is reported once, at its
// first import.
var tsUnsupportedParsers = []string{
	"minimist", "meow", "cac", "arg", "command-line-args", "oclif", "@oclif/core",
	"clipanion", "citty", "sade", "mri", "caporal", "@caporal/core", "yargs-parser",
	"optionator", "nopt", "getopts",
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

// tsPackageUse is one runtime loaded package specifier in a TS/JS file. It is kept as written
// (before stripping a subpath) so a repository-owned tsconfig alias can be resolved later.
type tsPackageUse struct {
	PackageName   string
	Specifier     string
	Line          uint32
	Bare          bool
	BuiltinPrefix bool
}

// tsScan is the surface one TS/JS file declares. HasCLI records that the file reads arguments
// or imports an argument parser, and HasServer records that it imports a route framework or
// serves raw HTTP, so an empty surface is not read as an absent entry point.
type tsScan struct {
	Found       []Found
	Unresolved  []pythonUnresolved
	Recognised  []Recognition
	PackageUses []tsPackageUse
	HasCLI      bool
	HasServer   bool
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

func tsIsUnsupportedParser(pkg string) bool {
	for _, known := range tsUnsupportedParsers {
		if known == pkg {
			return true
		}
	}
	return false
}

func tsIsEnvLibrary(pkg string) bool {
	for _, known := range tsUnsupportedEnv {
		if known == pkg {
			return true
		}
	}
	return false
}
