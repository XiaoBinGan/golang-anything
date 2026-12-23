//go:build cgo

package obligations

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func scanTS(t *testing.T, source string) tsScan {
	t.Helper()
	scan, ok := scanTSSurface("app.ts", source)
	if !ok {
		t.Fatal("the TypeScript parser is not available")
	}
	return scan
}

func tsEnvNames(scan tsScan) []string {
	var out []string
	for _, f := range scan.Found {
		if f.Family == FamilyEnv {
			out = append(out, f.Name)
		}
	}
	sort.Strings(out)
	return out
}

func tsEnvReasons(scan tsScan) []string {
	var out []string
	for _, u := range scan.Unresolved {
		if u.Family == FamilyEnv {
			out = append(out, u.Reason)
		}
	}
	sort.Strings(out)
	return out
}

func tsFamilyFound(scan tsScan, family Family) []Found {
	var out []Found
	for _, f := range scan.Found {
		if f.Family == family {
			out = append(out, f)
		}
	}
	return out
}

func tsFamilyNames(scan tsScan, family Family) []string {
	var out []string
	for _, f := range tsFamilyFound(scan, family) {
		out = append(out, f.Name)
	}
	sort.Strings(out)
	return out
}

func tsFamilyReasons(scan tsScan, family Family) []string {
	var out []string
	for _, u := range scan.Unresolved {
		if u.Family == family {
			out = append(out, u.Reason)
		}
	}
	sort.Strings(out)
	return out
}

func tsFamilyRecognised(scan tsScan, family Family) []string {
	var out []string
	for _, r := range scan.Recognised {
		if r.Family == family {
			out = append(out, r.Name)
		}
	}
	sort.Strings(out)
	return out
}

type tsSite struct {
	line   uint32
	reason string
}

func tsFamilySites(scan tsScan, family Family) []tsSite {
	var out []tsSite
	for _, u := range scan.Unresolved {
		if u.Family == family {
			out = append(out, tsSite{line: u.Line, reason: u.Reason})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].line != out[j].line {
			return out[i].line < out[j].line
		}
		return out[i].reason < out[j].reason
	})
	return out
}

func tsNoCommandOrFlagSites(t *testing.T, scan tsScan, source string) {
	t.Helper()
	for _, family := range []Family{FamilyCommand, FamilyFlag} {
		if got := tsFamilyReasons(scan, family); len(got) != 0 {
			t.Errorf("%s sites for %s = %v", family, source, got)
		}
	}
}

func TestTSEnvReadsInEveryBoundedForm(t *testing.T) {
	scan := scanTS(t, `
const a = process.env.PORT;
const b = process.env["HOST"];
const c = process.env?.TOKEN;
const d = Bun.env.BUN_VAR;
const e = import.meta.env.VITE_URL;
const f = Deno.env.get("DENO_VAR");
const g = (process.env as any).CAST;
const h = process.env!.BANG;
if ("PRESENT" in process.env) {}
const i = Deno.env.has("DENO_HAS");
`)
	want := []string{"BANG", "BUN_VAR", "CAST", "DENO_HAS", "DENO_VAR", "HOST", "PORT", "PRESENT", "TOKEN", "VITE_URL"}
	if got := tsEnvNames(scan); !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
	if got := tsEnvReasons(scan); len(got) != 0 {
		t.Fatalf("unexpected env sites: %v", got)
	}
}

func TestTSEnvDestructuringAliasesAndProcessImports(t *testing.T) {
	sources := []string{
		`const { A, B: b, C = "x", D = 'y' } = process.env;`,
		`({ A, B: b } = process.env);`,
		`const { env } = process; const a = env.A;`,
		`const { env: e } = process; const a = e.A;`,
		`import { env } from 'node:process'; const a = env.A;`,
		`import { env as pe } from 'process'; const a = pe.A;`,
		`import proc from 'process'; const a = proc.env.A;`,
		`import * as proc from 'node:process'; const a = proc.env.A;`,
		`const p = require('process'); const a = p.env.A;`,
		`const { env } = require('node:process'); const a = env.A;`,
		`const a = globalThis.process.env.A;`,
		`const e = process.env; const a = e.A;`,
		`const e = import.meta.env; const a = e.A;`,
		`function f() { return env.A; } const env = process.env;`,
	}
	for _, source := range sources {
		scan := scanTS(t, source)
		if got := tsEnvNames(scan); len(got) == 0 {
			t.Errorf("no env found for %s", source)
		}
		for _, name := range tsEnvNames(scan) {
			if name != "A" && name != "B" && name != "C" && name != "D" {
				t.Errorf("unexpected env %q for %s", name, source)
			}
		}
		if got := tsEnvReasons(scan); len(got) != 0 {
			t.Errorf("unexpected env sites %v for %s", got, source)
		}
	}
	scan := scanTS(t, `const { A, B: b, C = "x" } = process.env;`)
	if got := tsEnvNames(scan); !reflect.DeepEqual(got, []string{"A", "B", "C"}) {
		t.Fatalf("destructured env = %v", got)
	}
	for _, f := range scan.Found {
		if f.Name == "C" && (f.Detail == nil || *f.Detail != `default "x"`) {
			t.Fatalf("C detail = %v", f.Detail)
		}
	}
}

func TestTSEnvComputedWholeAndWrites(t *testing.T) {
	computed := scanTS(t, `const v = process.env[name]; const w = Deno.env.get(key);`)
	if got := tsEnvNames(computed); len(got) != 0 {
		t.Fatalf("dynamic names were enumerated: %v", got)
	}
	if got := tsEnvReasons(computed); !reflect.DeepEqual(got, []string{tsComputedEnvName, tsComputedEnvName}) {
		t.Fatalf("dynamic sites = %v", got)
	}
	for _, source := range []string{
		`const c = { ...process.env, X: 1 };`,
		`Object.keys(process.env);`,
		`for (const k in process.env) {}`,
		`JSON.stringify(process.env);`,
		`Deno.env.toObject();`,
		`const { ...all } = process.env;`,
		`const { A, ...all } = process.env;`,
		`log(import.meta.env);`,
		`process.env.hasOwnProperty("X");`,
		`const config = { env: process.env };`,
		`log({ env: process.env });`,
		`import { spawn } from 'child_process'; spawn('ls', { stdio: process.env });`,
		`other.env = { ...process.env };`,
	} {
		scan := scanTS(t, source)
		if got := tsEnvReasons(scan); len(got) != 1 {
			t.Errorf("whole-environment sites for %q = %v, want 1", source, got)
		}
	}
	writes := scanTS(t, `
process.env.WRITTEN = "1";
process.env["ALSO"] = "2";
delete process.env.GONE;
process.env.NODE_ENV ||= "development";
`)
	if got, want := tsEnvNames(writes), []string{"NODE_ENV"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("writes = %v, want %v", got, want)
	}
	if got := tsEnvReasons(writes); len(got) != 0 {
		t.Fatalf("writes left sites: %v", got)
	}
}

func TestTSEnvForwardingToProcessLaunchers(t *testing.T) {
	scan := scanTS(t, `
import { spawn, execSync } from "node:child_process";
spawn("ls", [], { env: process.env });
execSync("ls", { env: { ...process.env, EXTRA: "1" } });
`)
	if got := tsEnvNames(scan); len(got) != 0 {
		t.Fatalf("forwarded env was enumerated: %v", got)
	}
	if got := tsEnvReasons(scan); len(got) != 0 {
		t.Fatalf("forwarded env left sites: %v", got)
	}
	other := scanTS(t, `import cp from "node:child_process"; cp.spawn("ls", { env: process.env });`)
	if got := tsEnvReasons(other); len(got) != 0 {
		t.Fatalf("namespace child_process forwarding left sites: %v", got)
	}
}

func TestTSEnvAliasAmbiguityAndViteConstants(t *testing.T) {
	scan := scanTS(t, `const e = import.meta.env; const a = [e.DEV, e.PROD, e.MODE, e.BASE_URL, e.SSR, e.VITE_X];`)
	if got := tsEnvNames(scan); !reflect.DeepEqual(got, []string{"VITE_X"}) {
		t.Fatalf("vite env = %v", got)
	}
	scan = scanTS(t, `const e = process.env; const a = e.DEV;`)
	if got := tsEnvNames(scan); !reflect.DeepEqual(got, []string{"DEV"}) {
		t.Fatalf("process env = %v", got)
	}
	ambiguous := scanTS(t, `const env = process.env; const a = env.PORT; function f(env) { return env.OTHER; }`)
	if got := tsEnvNames(ambiguous); len(got) != 0 {
		t.Fatalf("ambiguous alias was enumerated: %v", got)
	}
	if got := tsEnvReasons(ambiguous); !reflect.DeepEqual(got, []string{tsAmbiguousAlias, tsAmbiguousAlias}) {
		t.Fatalf("ambiguous alias sites = %v", got)
	}
}

func TestTSEnvLibrariesAtUseOnlyAndNonEnvSyntaxIgnored(t *testing.T) {
	for _, source := range []string{
		`import lib from "config"; export const c = lib.get("X");`,
		`const c = require("config").get("X");`,
		`import { ConfigService } from "@nestjs/config"; class A { constructor(private c: ConfigService) {} }`,
	} {
		scan := scanTS(t, source)
		reasons := tsEnvReasons(scan)
		if len(reasons) == 0 || !strings.Contains(reasons[0], "which has no detector") {
			t.Errorf("library use sites for %q = %v", source, reasons)
		}
	}
	imported := scanTS(t, `import lib from "config"; import "dotenv/config";`)
	if got := tsEnvReasons(imported); len(got) != 0 {
		t.Fatalf("an unused import became a site: %v", got)
	}
	dotenv := scanTS(t, `import 'dotenv/config'; import dotenv from 'dotenv'; dotenv.config(); const a = process.env.A;`)
	if got := tsEnvNames(dotenv); !reflect.DeepEqual(got, []string{"A"}) {
		t.Fatalf("dotenv env = %v", got)
	}
	if got := tsEnvReasons(dotenv); len(got) != 0 {
		t.Fatalf("dotenv left sites: %v", got)
	}
	text := scanTS(t, "// process.env.COMMENTED\n/* process.env.BLOCK */\nconst text = \"process.env.STRING\"; const tpl = `process.env.TEMPLATE`;")
	if len(text.Found) != 0 || len(tsEnvReasons(text)) != 0 {
		t.Fatalf("strings/comments matched: %+v", text)
	}
}

func TestTSParseArgsOptionsBecomeFlags(t *testing.T) {
	scan := scanTS(t, `
import { parseArgs } from "node:util";
const { values } = parseArgs({
  args: process.argv.slice(2),
  options: { verbose: { type: "boolean", short: "v" }, out: { type: "string" } },
});
`)
	if got, want := tsFamilyNames(scan, FamilyFlag), []string{"--out", "--verbose"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("flags = %v, want %v", got, want)
	}
	for _, f := range tsFamilyFound(scan, FamilyFlag) {
		if f.Name == "--verbose" && (f.Detail == nil || *f.Detail != "-v (boolean)") {
			t.Fatalf("--verbose detail = %v", f.Detail)
		}
	}
	tsNoCommandOrFlagSites(t, scan, "parseArgs options")
	if got := tsFamilyRecognised(scan, FamilyFlag); !reflect.DeepEqual(got, []string{"parseArgs"}) {
		t.Fatalf("flag recognitions = %v", got)
	}
	// strict parseArgs defaults to no positionals, so it declares no subcommand.
	if got := tsFamilyRecognised(scan, FamilyCommand); !reflect.DeepEqual(got, []string{"parseArgs"}) {
		t.Fatalf("command recognitions = %v", got)
	}
}

func TestTSParseArgsModuleDynamicOptionsAndKeyDetails(t *testing.T) {
	scan := scanTS(t, `
const util = require("util");
util.parseArgs({ options });
util.parseArgs({ options: { ...base, a: {} } });
util.parseArgs({ allowPositionals: false, options: { v: { alias: "verbose", type: "boolean" }, n: { short: ["n", "N"], type: "string" } } });
`)
	if got, want := tsFamilyNames(scan, FamilyFlag), []string{"--a", "--n", "--v"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("flags = %v, want %v", got, want)
	}
	if got, want := tsFamilyReasons(scan, FamilyFlag), []string{
		"options object contains a spread, so its flags cannot be listed",
		"parseArgs options is not an object literal",
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("flag sites = %v, want %v", got, want)
	}
	if got := tsFamilyReasons(scan, FamilyCommand); len(got) != 0 {
		t.Fatalf("command sites = %v", got)
	}
	details := map[string]string{}
	for _, f := range tsFamilyFound(scan, FamilyFlag) {
		if f.Detail != nil {
			details[f.Name] = *f.Detail
		}
	}
	if details["--v"] != "--verbose (boolean)" {
		t.Errorf("--v detail = %q", details["--v"])
	}
	if details["--n"] != "-n -N (string)" {
		t.Errorf("--n detail = %q", details["--n"])
	}
}

func TestTSParseArgsWithoutUtilImportIsIgnored(t *testing.T) {
	scan := scanTS(t, `parseArgs({ options: { x: {} } });`)
	if got := tsFamilyNames(scan, FamilyFlag); len(got) != 0 {
		t.Fatalf("flags without a util import = %v", got)
	}
	tsNoCommandOrFlagSites(t, scan, "parseArgs without util")
	typ := scanTS(t, `import type { parseArgs } from "util"; parseArgs({ options: { x: {} } });`)
	if got := tsFamilyNames(typ, FamilyFlag); len(got) != 0 {
		t.Fatalf("a type-only util import declared flags: %v", got)
	}
	tsNoCommandOrFlagSites(t, typ, "type-only util import")
}

func TestTSParseArgsPositionalsOutcome(t *testing.T) {
	recognised := []string{
		`import { parseArgs } from "node:util"; parseArgs({ options: { a: { type: "boolean" } } });`,
		`import { parseArgs } from "node:util"; parseArgs({ allowPositionals: false, options: {} });`,
		`import { parseArgs } from "node:util"; parseArgs();`,
	}
	for _, source := range recognised {
		scan := scanTS(t, source)
		tsNoCommandOrFlagSites(t, scan, source)
		if got := tsFamilyRecognised(scan, FamilyCommand); !reflect.DeepEqual(got, []string{"parseArgs"}) {
			t.Errorf("command recognitions for %q = %v", source, got)
		}
	}
	unresolved := []string{
		`import { parseArgs } from "node:util"; parseArgs({ allowPositionals: true, options: {} });`,
		`import { parseArgs } from "node:util"; parseArgs({ allowPositionals: flag, options: {} });`,
		`import { parseArgs } from "node:util"; parseArgs({ ...base, options: {} });`,
		`import { parseArgs } from "node:util"; parseArgs(config);`,
	}
	for _, source := range unresolved {
		scan := scanTS(t, source)
		if got := tsFamilyReasons(scan, FamilyCommand); !reflect.DeepEqual(got, []string{tsParseArgsPositionals}) {
			t.Errorf("command sites for %q = %v", source, got)
		}
		if got := tsFamilyRecognised(scan, FamilyFlag); !reflect.DeepEqual(got, []string{"parseArgs"}) {
			t.Errorf("flag recognitions for %q = %v", source, got)
		}
	}
	scan := scanTS(t, `import { parseArgs } from "node:util"; parseArgs(config);`)
	if got, want := tsFamilyReasons(scan, FamilyFlag), []string{"parseArgs configuration is not an object literal"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("flag sites = %v, want %v", got, want)
	}
	if got := tsFamilyRecognised(scan, FamilyCommand); len(got) != 0 {
		t.Fatalf("command recognitions with an unread config = %v", got)
	}
}

func TestTSParseArgsStrictTokensAndKeys(t *testing.T) {
	scan := scanTS(t, `import { parseArgs } from "node:util"; parseArgs({ strict: false, options: { a: {} } });`)
	if got := tsFamilyNames(scan, FamilyFlag); !reflect.DeepEqual(got, []string{"--a"}) {
		t.Fatalf("flags = %v", got)
	}
	if got := tsFamilyReasons(scan, FamilyFlag); !reflect.DeepEqual(got, []string{tsUndeclaredArgs}) {
		t.Fatalf("strict:false flag sites = %v", got)
	}
	if got := tsFamilyReasons(scan, FamilyCommand); !reflect.DeepEqual(got, []string{tsParseArgsPositionals}) {
		t.Fatalf("strict:false command sites = %v", got)
	}

	tokens := scanTS(t, `import { parseArgs } from "node:util"; parseArgs({ tokens: true, options: {} });`)
	if got, want := tsFamilyReasons(tokens, FamilyFlag), []string{"parseArgs tokens are read by hand"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tokens:true sites = %v, want %v", got, want)
	}
	noTokens := scanTS(t, `import { parseArgs } from "node:util"; parseArgs({ tokens: false, options: {} });`)
	tsNoCommandOrFlagSites(t, noTokens, "tokens:false")

	keys := scanTS(t, `import { parseArgs } from "node:util"; parseArgs({ options: { [key]: {}, b: { type: "boolean", short: ["b", "B"] } } });`)
	if got := tsFamilyNames(keys, FamilyFlag); !reflect.DeepEqual(got, []string{"--b"}) {
		t.Fatalf("flags with a computed key = %v", got)
	}
	if got, want := tsFamilyReasons(keys, FamilyFlag), []string{tsNotLiteralName}; !reflect.DeepEqual(got, want) {
		t.Fatalf("computed key sites = %v, want %v", got, want)
	}
	for _, f := range tsFamilyFound(keys, FamilyFlag) {
		if f.Name == "--b" && (f.Detail == nil || *f.Detail != "-b -B (boolean)") {
			t.Fatalf("--b detail = %v", f.Detail)
		}
	}
}

func TestTSRawArgvIsUnresolved(t *testing.T) {
	cases := []struct {
		source string
		reason string
	}{
		{"const [, , cmd] = process.argv;", "process.argv is read directly"},
		{"const first = process.argv[2];", "process.argv is read directly"},
		{"const args = process.argv.slice(2);", "process.argv is read directly"},
		{"for (const x of process.argv) {}", "process.argv is read directly"},
		{"run(process.argv);", "process.argv is read directly"},
		{"const a = process.argv.indexOf('x');", "process.argv is read directly"},
		{"const { argv } = process;", "process.argv is read directly"},
		{"const { argv: args } = process;", "process.argv is read directly"},
		{"import { argv } from 'node:process'; const a = argv.slice(2);", "process.argv is read directly"},
		{"const a = Deno.args;", "Deno.args is read directly"},
		{"const a = Deno.args[0];", "Deno.args is read directly"},
		{"const b = Bun.argv;", "Bun.argv is read directly"},
	}
	for _, tc := range cases {
		scan := scanTS(t, tc.source)
		for _, family := range []Family{FamilyFlag, FamilyCommand} {
			if got := tsFamilyReasons(scan, family); !reflect.DeepEqual(got, []string{tc.reason}) {
				t.Errorf("%s sites for %q = %v, want %s", family, tc.source, got, tc.reason)
			}
		}
	}
}

func TestTSArgvInStringsCommentsAndPassedFormsAreNotSites(t *testing.T) {
	for _, source := range []string{
		"// process.argv\nconst t = 'process.argv'; const u = `process.argv`;",
		"const exe = process.argv[0]; const script = process.argv[1];",
		"import { parseArgs } from 'util'; parseArgs({ args: process.argv.slice(2), options: {} });",
		"import { parseArgs } from 'util'; parseArgs({ args: process.argv, options: {} });",
		"import { parseArgs } from 'util'; parseArgs({ args: process.argv.slice(2), allowPositionals: false, options: { a: { type: 'boolean' } } });",
	} {
		scan := scanTS(t, source)
		tsNoCommandOrFlagSites(t, scan, source)
	}
}

func TestTSArgvNextToAParserIsStillReported(t *testing.T) {
	for _, tc := range []struct {
		source string
		reason string
	}{
		{"import { parseArgs } from 'node:util'; if (process.argv.includes('--x')) {} parseArgs({});", "process.argv is read directly"},
		{"import { parseArgs } from 'node:util'; const n = Bun.argv[2]; parseArgs({});", "Bun.argv is read directly"},
		{"import { parseArgs } from 'node:util'; const n = Deno.args[0]; parseArgs({});", "Deno.args is read directly"},
		{"import { parseArgs } from 'node:util'; const args = process.argv.slice(2); parseArgs({ args, options: {} });", "process.argv is read directly"},
	} {
		scan := scanTS(t, tc.source)
		for _, family := range []Family{FamilyFlag, FamilyCommand} {
			if got := tsFamilyReasons(scan, family); !reflect.DeepEqual(got, []string{tc.reason}) {
				t.Errorf("%s sites for %q = %v, want %s", family, tc.source, got, tc.reason)
			}
		}
	}
}

func TestTSUnsupportedParserImportsAreReportedOnce(t *testing.T) {
	scan := scanTS(t, "import minimist from 'minimist';\nimport type { X } from 'minimist';\nconst a = minimist(process.argv.slice(2));")
	reason := "arguments are parsed by minimist, which has no detector"
	want := []tsSite{{line: 1, reason: reason}, {line: 3, reason: "process.argv is read directly"}}
	for _, family := range []Family{FamilyFlag, FamilyCommand} {
		if got := tsFamilySites(scan, family); !reflect.DeepEqual(got, want) {
			t.Errorf("%s sites = %v, want %v", family, got, want)
		}
	}
	typeOnly := scanTS(t, "import type lib from 'minimist';\nimport { type A, type B } from 'commander';")
	tsNoCommandOrFlagSites(t, typeOnly, "type-only parser imports")

	for _, pkg := range []string{
		"commander", "@commander-js/extra-typings", "yargs", "meow", "cac", "arg",
		"command-line-args", "oclif", "@oclif/core", "clipanion", "citty", "sade",
		"mri", "caporal", "@caporal/core", "yargs-parser", "optionator", "nopt", "getopts",
	} {
		source := "import lib from '" + pkg + "';"
		scan := scanTS(t, source)
		want := []string{"arguments are parsed by " + pkg + ", which has no detector"}
		for _, family := range []Family{FamilyFlag, FamilyCommand} {
			if got := tsFamilyReasons(scan, family); !reflect.DeepEqual(got, want) {
				t.Errorf("%s sites for %s = %v, want %v", family, pkg, got, want)
			}
		}
	}

	required := scanTS(t, "const minimist = require('minimist');\nminimist(process.argv.slice(2));")
	wantReq := []tsSite{
		{line: 1, reason: "arguments are parsed by minimist, which has no detector"},
		{line: 2, reason: "process.argv is read directly"},
	}
	if got := tsFamilySites(required, FamilyFlag); !reflect.DeepEqual(got, wantReq) {
		t.Fatalf("required parser sites = %v, want %v", got, wantReq)
	}
	inline := scanTS(t, "require('meow')(process.argv.slice(2));")
	wantInline := []tsSite{
		{line: 1, reason: "arguments are parsed by meow, which has no detector"},
		{line: 1, reason: "process.argv is read directly"},
	}
	if got := tsFamilySites(inline, FamilyFlag); !reflect.DeepEqual(got, wantInline) {
		t.Fatalf("inline parser sites = %v, want %v", got, wantInline)
	}
}

func TestTSEnvStillReadNextToCLISurface(t *testing.T) {
	scan := scanTS(t, `
import { parseArgs } from "node:util";
const { values } = parseArgs({ options: { verbose: { type: "boolean", short: "v" } } });
const port = process.env.PORT;
`)
	if got := tsEnvNames(scan); !reflect.DeepEqual(got, []string{"PORT"}) {
		t.Fatalf("env = %v", got)
	}
	if got := tsEnvReasons(scan); len(got) != 0 {
		t.Fatalf("env sites = %v", got)
	}
	if got := tsFamilyNames(scan, FamilyFlag); !reflect.DeepEqual(got, []string{"--verbose"}) {
		t.Fatalf("flags = %v", got)
	}
	tsNoCommandOrFlagSites(t, scan, "env next to parseArgs")
}

func TestTSSurfaceLeavesNoRouteSitesWithoutServerAndReadsCLISurface(t *testing.T) {
	scan := scanTS(t, `const port = process.env.PORT;`)
	if got := tsFamilyReasons(scan, FamilyRoute); len(got) != 0 {
		t.Fatalf("an env-only file left route sites: %v", got)
	}
	if scan.HasServer {
		t.Fatal("an env-only file was marked as a server")
	}
	if got := tsFamilyReasons(scan, FamilyCommand); len(got) != 0 {
		t.Fatalf("an env-only file has command sites: %v", got)
	}
	if got := tsFamilyReasons(scan, FamilyFlag); len(got) != 0 {
		t.Fatalf("an env-only file has flag sites: %v", got)
	}
	cli := scanTS(t, `import { parseArgs } from "node:util"; parseArgs({ options: { verbose: { type: "boolean" } } });`)
	if got := tsFamilyReasons(cli, FamilyCommand); len(got) != 0 {
		t.Fatalf("parseArgs declared no positionals but left command sites: %v", got)
	}
	if got := tsFamilyReasons(cli, FamilyFlag); len(got) != 0 {
		t.Fatalf("parseArgs left flag sites: %v", got)
	}
	if got := tsEnvNames(scan); !reflect.DeepEqual(got, []string{"PORT"}) {
		t.Fatalf("env = %v", got)
	}
}

func TestBuildAssemblesTSEnvironmentAndReportsAbsentCLI(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"fixture","type":"module"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	source := `import { env as procEnv } from "node:process";
export const port = Number(process.env.PORT ?? 3000);
const { TOKEN, MODE = "safe" } = procEnv;
`
	if err := os.WriteFile(filepath.Join(dir, "app.ts"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	ledger, err := Build(dir)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]Obligation{}
	for _, o := range ledger.Obligations {
		ids[o.ID] = o
	}
	for _, id := range []string{"env:PORT", "env:TOKEN", "env:MODE"} {
		if _, ok := ids[id]; !ok {
			t.Errorf("missing %s: %v", id, ids)
		}
	}
	reports := map[Family]FamilyReport{}
	for _, r := range ledger.Families {
		reports[r.Family] = r
	}
	if reports[FamilyEnv].Completeness != Enumerated {
		t.Fatalf("env completeness = %s (%v), want enumerated", reports[FamilyEnv].Completeness, reports[FamilyEnv].Reason)
	}
	for _, family := range []Family{FamilyCommand, FamilyFlag} {
		if reports[family].Completeness != NoneFound {
			t.Errorf("%s completeness = %s (%v), want none-found: this file has no CLI surface", family, reports[family].Completeness, reports[family].Reason)
		}
	}
	if reports[FamilyRoute].Completeness != NoneFound {
		t.Errorf("route completeness = %s (%v), want none-found: this file imports no server and declares no route", reports[FamilyRoute].Completeness, reports[FamilyRoute].Reason)
	}
	foundReader := false
	for _, d := range reports[FamilyEnv].Detectors {
		if d == "ts-surface" {
			foundReader = true
		}
	}
	if !foundReader {
		t.Errorf("env detectors = %v, want ts-surface", reports[FamilyEnv].Detectors)
	}
}

func TestBuildAssemblesTSParseArgsFlags(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"fixture","type":"module"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	source := `import { parseArgs } from "node:util";
export const { values } = parseArgs({ allowPositionals: false, options: { verbose: { type: "boolean", short: "v" } } });
`
	if err := os.WriteFile(filepath.Join(dir, "cli.ts"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	ledger, err := Build(dir)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, o := range ledger.Obligations {
		if o.ID == "flag:cli.ts#--verbose" && o.Name == "--verbose" {
			found = true
			if o.Detail == nil || *o.Detail != "-v (boolean)" {
				t.Errorf("flag detail = %v", o.Detail)
			}
		}
	}
	if !found {
		t.Fatalf("missing flag obligation: %v", ledger.Obligations)
	}
	reports := map[Family]FamilyReport{}
	for _, r := range ledger.Families {
		reports[r.Family] = r
	}
	if reports[FamilyFlag].Completeness != Enumerated {
		t.Errorf("flag completeness = %s (%v), want enumerated", reports[FamilyFlag].Completeness, reports[FamilyFlag].Reason)
	}
	if reports[FamilyCommand].Completeness != NoneFound {
		t.Errorf("command completeness = %s (%v), want none-found", reports[FamilyCommand].Completeness, reports[FamilyCommand].Reason)
	}
	detectors := strings.Join(reports[FamilyFlag].Detectors, ",")
	if !strings.Contains(detectors, "ts-surface") || !strings.Contains(detectors, "parseArgs") {
		t.Errorf("flag detectors = %v, want ts-surface and parseArgs", reports[FamilyFlag].Detectors)
	}
}

func TestTSSurfaceSyntaxErrorFailsClosed(t *testing.T) {
	scan := scanTS(t, `const x = process.env.PORT; const = ;`)
	for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyRoute, FamilyEnv} {
		found := false
		for _, u := range scan.Unresolved {
			if u.Family == family {
				found = true
			}
		}
		if !found {
			t.Errorf("%s has no syntax-error site", family)
		}
	}
	if len(scan.Found) != 0 {
		t.Fatalf("syntax error still enumerated %v", scan.Found)
	}
}
