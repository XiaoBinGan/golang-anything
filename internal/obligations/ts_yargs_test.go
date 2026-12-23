//go:build cgo

package obligations

import (
	"reflect"
	"sort"
	"testing"
)

func tsYargsItems(scan tsScan, family Family) []string {
	var out []string
	for _, f := range tsFamilyFound(scan, family) {
		if f.Scope != nil {
			out = append(out, *f.Scope+"/"+f.Name)
		} else {
			out = append(out, f.Name)
		}
	}
	sort.Strings(out)
	return out
}

func tsYargsDetail(scan tsScan, family Family, name string, scope *string) string {
	for _, f := range tsFamilyFound(scan, family) {
		if f.Name == name && tsScopeEqual(f.Scope, scope) && f.Detail != nil {
			return *f.Detail
		}
	}
	return ""
}

func TestTSYargsCommandsOptionsAndKeyMethods(t *testing.T) {
	scan := scanTS(t, `
import yargs from "yargs";
import { hideBin } from "yargs/helpers";
const argv = yargs(hideBin(process.argv))
  .option("port", { alias: "p", type: "number" })
  .options({ verbose: { type: "boolean", alias: "v" } })
  .boolean("debug")
  .string(["name", "title"])
  .alias("q", "quiet")
  .default({ retries: 3 })
  .command("serve <dir>", "desc", (y) => y.positional("extra", {}).option("host", { alias: "H", type: "string" }))
  .parse();
`)
	if got, want := tsYargsItems(scan, FamilyCommand), []string{"serve"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
	if got, want := tsYargsItems(scan, FamilyFlag), []string{
		"--debug", "--name", "--port", "--retries", "--title", "--verbose", "-q",
		"serve/--host", "serve/<dir>", "serve/<extra>",
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("flags = %v, want %v", got, want)
	}
	for _, family := range []Family{FamilyCommand, FamilyFlag} {
		if got := tsFamilyReasons(scan, family); len(got) != 0 {
			t.Fatalf("%s sites = %v", family, got)
		}
		if got := tsFamilyRecognised(scan, family); !reflect.DeepEqual(got, []string{"yargs"}) {
			t.Fatalf("%s recognised = %v", family, got)
		}
	}
	if got := tsYargsDetail(scan, FamilyCommand, "serve", nil); got != "<dir>" {
		t.Fatalf("serve detail = %q", got)
	}
	if got := tsYargsDetail(scan, FamilyFlag, "--port", nil); got != "-p (number)" {
		t.Fatalf("--port detail = %q", got)
	}
	if got := tsYargsDetail(scan, FamilyFlag, "--verbose", nil); got != "-v (boolean)" {
		t.Fatalf("--verbose detail = %q", got)
	}
	if got := tsYargsDetail(scan, FamilyFlag, "-q", nil); got != "--quiet" {
		t.Fatalf("-q detail = %q", got)
	}
	if got := tsYargsDetail(scan, FamilyFlag, "--host", ptrString("serve")); got != "-H (string)" {
		t.Fatalf("serve/--host detail = %q", got)
	}
}

func TestTSYargsArgvIsAllowedOnlyWhenPassed(t *testing.T) {
	allowed := scanTS(t, `
import yargs from "yargs";
const parsed = yargs().parse(process.argv.slice(2));
`)
	tsNoCommandOrFlagSites(t, allowed, "yargs parse(process.argv.slice(2))")
	direct := scanTS(t, `
const yargs = require("yargs");
yargs(process.argv.slice(2));
const a = process.argv.slice(2);
`)
	for _, family := range []Family{FamilyFlag, FamilyCommand} {
		if got := tsFamilyReasons(direct, family); !reflect.DeepEqual(got, []string{"process.argv is read directly"}) {
			t.Fatalf("%s sites = %v", family, got)
		}
	}
}

func TestTSYargsObjectFormDefaultCommandAndObjectBuilder(t *testing.T) {
	scan := scanTS(t, `
import yargs from "yargs";
yargs.command({ command: "build <target>", aliases: ["b"], builder: { out: { alias: "o", type: "string" } } });
yargs.command("$0 <file>", "desc", (y) => y.option("json", { type: "boolean" }));
yargs.command("sync <remote>", "desc", { force: { type: "boolean" } }, (argv) => {});
`)
	if got, want := tsYargsItems(scan, FamilyCommand), []string{"build", "sync"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
	if got, want := tsYargsItems(scan, FamilyFlag), []string{
		"--json", "<file>", "build/--out", "build/<target>",
		"sync/--force", "sync/<remote>",
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("flags = %v, want %v", got, want)
	}
	for _, family := range []Family{FamilyCommand, FamilyFlag} {
		if got := tsFamilyReasons(scan, family); len(got) != 0 {
			t.Fatalf("%s sites = %v", family, got)
		}
	}
	if got := tsYargsDetail(scan, FamilyCommand, "build", nil); got != "<target>; alias b" {
		t.Fatalf("build detail = %q", got)
	}
	if got := tsYargsDetail(scan, FamilyFlag, "--out", ptrString("build")); got != "-o (string)" {
		t.Fatalf("build/--out detail = %q", got)
	}
}

func TestTSYargsFunctionBuilderScopesAndNestedCommands(t *testing.T) {
	scan := scanTS(t, `
import yargs from "yargs";
yargs.command("remote", "desc", (y) => {
  y.command("add <name>", "desc", (a) => a.option("fetch", { type: "boolean" }));
  return y.option("global-opt", { type: "string" });
});
`)
	if got, want := tsYargsItems(scan, FamilyCommand), []string{"remote", "remote add"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
	if got, want := tsYargsItems(scan, FamilyFlag), []string{
		"remote add/--fetch", "remote add/<name>", "remote/--global-opt",
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("flags = %v, want %v", got, want)
	}
	for _, family := range []Family{FamilyCommand, FamilyFlag} {
		if got := tsFamilyReasons(scan, family); len(got) != 0 {
			t.Fatalf("%s sites = %v", family, got)
		}
	}
	if got := tsYargsDetail(scan, FamilyFlag, "--fetch", ptrString("remote add")); got != "(boolean)" {
		t.Fatalf("remote add/--fetch detail = %q", got)
	}
}

func TestTSYargsUndeclaredAndDynamicSurfaceSites(t *testing.T) {
	scan := scanTS(t, `
import yargs from "yargs";
yargs().strict(false);
yargs().strictCommands(false);
yargs().parserConfiguration({});
yargs().env("APP_");
yargs().commandDir("./commands");
yargs().command(require("./serve"));
`)
	wantFlag := []string{
		tsYargsModuleCommand,
		tsYargsCommandDir,
		"the parser accepts arguments it does not declare, so they are read by hand",
		tsYargsParserConfiguration,
	}
	if got := tsFamilyReasons(scan, FamilyFlag); !reflect.DeepEqual(got, wantFlag) {
		t.Fatalf("flag sites = %v, want %v", got, wantFlag)
	}
	wantCommand := []string{
		tsYargsModuleCommand,
		tsYargsCommandDir,
		tsYargsStrictCommands,
	}
	if got := tsFamilyReasons(scan, FamilyCommand); !reflect.DeepEqual(got, wantCommand) {
		t.Fatalf("command sites = %v, want %v", got, wantCommand)
	}
	if got := tsFamilyReasons(scan, FamilyEnv); !reflect.DeepEqual(got, []string{tsYargsEnvPrefix}) {
		t.Fatalf("env sites = %v", got)
	}
}

func TestTSYargsPreservesEnvAndRoutesAndIgnoresOtherObjects(t *testing.T) {
	scan := scanTS(t, `
import yargs from "yargs";
import express from "express";
const app = express();
const port = process.env.PORT;
app.get("/health", (req, res) => res.send("ok"));
const other = { option(name) { return name; } };
other.option("not-a-flag");
yargs().option("real", { alias: "r" }).parse();
`)
	if got, want := tsEnvNames(scan), []string{"PORT"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
	if got, want := tsYargsItems(scan, FamilyFlag), []string{"--real"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("flags = %v, want %v", got, want)
	}
	if got := tsFamilyReasons(scan, FamilyFlag); len(got) != 0 {
		t.Fatalf("flag sites = %v", got)
	}
	hasRoute := false
	for _, r := range scan.Recognised {
		if r.Family == FamilyRoute {
			hasRoute = true
		}
	}
	if !hasRoute {
		t.Fatal("express route recognition was lost next to yargs")
	}
}

func TestTSYargsIgnoreTypeOnlyImportAndRequireForms(t *testing.T) {
	typeOnly := scanTS(t, "import type yargs from 'yargs';\nconst a = process.argv;")
	for _, family := range []Family{FamilyFlag, FamilyCommand} {
		if got := tsFamilyReasons(typeOnly, family); !reflect.DeepEqual(got, []string{"process.argv is read directly"}) {
			t.Fatalf("%s sites = %v", family, got)
		}
	}
	required := scanTS(t, `
const yargs = require("yargs/yargs");
yargs().option("port", { type: "number" }).parse();
`)
	if got, want := tsYargsItems(required, FamilyFlag), []string{"--port"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("required flags = %v, want %v", got, want)
	}
	if got := tsFamilyReasons(required, FamilyFlag); len(got) != 0 {
		t.Fatalf("required flag sites = %v", got)
	}
}

func ptrString(s string) *string { return &s }

func TestTSYargsUpstreamCommandsAndFlagsParity(t *testing.T) {
	scan := scanTS(t, `
import yargs from "yargs/yargs";
import { hideBin } from "yargs/helpers";
yargs(hideBin(process.argv))
  .option("verbose", { alias: "v", type: "boolean" })
  .options({ out: { alias: ["o"] }, q: {} })
  .boolean("quiet")
  .string(["name", "title"])
  .number("n")
  .count("level")
  .positional("skip", {})
  .command("serve [port]", "serve", (y) => y.option("port", { type: "number" }).boolean("tls"), () => {})
  .command(["build", "b"], "build")
  .command({ command: "lint <file>", aliases: ["l"], builder: { fix: { type: "boolean" } }, handler() {} })
  .command("$0", "default")
  .parse();
`)
	if got, want := tsYargsItems(scan, FamilyCommand), []string{"build", "lint", "serve"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
	if got, want := tsYargsItems(scan, FamilyFlag), []string{
		"--level", "--name", "--out", "--quiet", "--title", "--verbose", "-n", "-q", "<skip>",
		"lint/--fix", "lint/<file>", "serve/--tls", "serve/[port]",
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("flags = %v, want %v", got, want)
	}
	if got := tsYargsDetail(scan, FamilyFlag, "--verbose", nil); got != "-v (boolean)" {
		t.Fatalf("--verbose detail = %q", got)
	}
	if got := tsYargsDetail(scan, FamilyCommand, "build", nil); got != "alias b" {
		t.Fatalf("build detail = %q", got)
	}
	if got := tsYargsDetail(scan, FamilyCommand, "lint", nil); got != "<file>; alias l" {
		t.Fatalf("lint detail = %q", got)
	}
	for _, family := range []Family{FamilyCommand, FamilyFlag} {
		if got := tsFamilyReasons(scan, family); len(got) != 0 {
			t.Fatalf("%s sites = %v", family, got)
		}
	}
}

func TestTSYargsUpstreamDefaultCommandAndPropertyBuilder(t *testing.T) {
	scan := scanTS(t, `
import yargs from "yargs";
yargs(process.argv.slice(2))
  .command("$0 [file]", "default", (y) => y.option("watch", { type: "boolean" }))
  .command(["serve", "s", "$0"], "serve", { port: {} })
  .command("*", "catch-all")
  .parse();
`)
	if got, want := tsYargsItems(scan, FamilyCommand), []string{"serve"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
	if got := tsYargsDetail(scan, FamilyCommand, "serve", nil); got != "alias s; default command" {
		t.Fatalf("serve detail = %q", got)
	}
	if got, want := tsYargsItems(scan, FamilyFlag), []string{"--watch", "[file]", "serve/--port"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("flags = %v, want %v", got, want)
	}
	for _, family := range []Family{FamilyCommand, FamilyFlag} {
		if got := tsFamilyReasons(scan, family); len(got) != 0 {
			t.Fatalf("%s sites = %v", family, got)
		}
	}

	property := scanTS(t, `
const yargs = require("yargs");
yargs.command({ command: "run", builder: (y) => y.option("fast", {}), handler: () => {} }).option("global", {});
`)
	if got, want := tsYargsItems(property, FamilyFlag), []string{"--global", "run/--fast"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("property builder flags = %v, want %v", got, want)
	}
	if got := tsFamilyReasons(property, FamilyFlag); len(got) != 0 {
		t.Fatalf("property builder sites = %v", got)
	}
}

func TestTSYargsBuilderParameterMayShadowTheFactoryName(t *testing.T) {
	scan := scanTS(t, `
import yargs from "yargs";
yargs().command("serve", "start", (yargs) => yargs.option("watch", { type: "boolean" })).parse();
`)
	if got, want := tsYargsItems(scan, FamilyCommand), []string{"serve"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
	if got, want := tsYargsItems(scan, FamilyFlag), []string{"serve/--watch"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("flags = %v, want %v", got, want)
	}
	if got := tsFamilyReasons(scan, FamilyFlag); len(got) != 0 {
		t.Fatalf("flag sites = %v", got)
	}
}
