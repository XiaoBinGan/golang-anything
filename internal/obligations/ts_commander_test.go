//go:build cgo

package obligations

import (
	"reflect"
	"sort"
	"testing"
)

func tsCommanderItems(scan tsScan, family Family) []string {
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

func tsCommanderDetail(scan tsScan, family Family, name string) string {
	for _, f := range tsFamilyFound(scan, family) {
		if f.Name == name && f.Detail != nil {
			return *f.Detail
		}
	}
	return ""
}

func TestTSCommanderCommandsAndScopedFlags(t *testing.T) {
	scan := scanTS(t, `
import { Command, Option } from "commander";
const program = new Command();
program.option("-v, --verbose", "chatty").option("--no-color");
program
  .command("serve <dir> [mode]")
  .alias("s")
  .description("serve")
  .option("-p, --port <number>", "port", "80")
  .requiredOption("-H, --host <name>")
  .addOption(new Option("-t, --token <t>").env("TOKEN").default("x"))
  .action(() => {});
const show = program.command("show");
show.option("-x");
show.option("--long [value]");
program.command("clone", "executable subcommand");
program.version("1.2.3");
program.parse(process.argv);
`)
	if got, want := tsCommanderItems(scan, FamilyCommand), []string{"clone", "serve", "show"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
	if got, want := tsCommanderItems(scan, FamilyFlag), []string{
		"--no-color", "--verbose", "--version",
		"serve/--host", "serve/--port", "serve/--token", "serve/<dir>", "serve/[mode]",
		"show/--long", "show/-x",
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("flags = %v, want %v", got, want)
	}
	if got, want := tsEnvNames(scan), []string{"TOKEN"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
	if got, want := tsFamilyReasons(scan, FamilyFlag), []string{"flags of executable subcommand clone are read by another executable"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("flag sites = %v, want %v", got, want)
	}
	if got := tsFamilyReasons(scan, FamilyCommand); len(got) != 0 {
		t.Fatalf("command sites = %v", got)
	}
	if got := tsCommanderDetail(scan, FamilyCommand, "serve"); got != "<dir> [mode]; alias s" {
		t.Fatalf("serve detail = %q", got)
	}
	if got := tsCommanderDetail(scan, FamilyFlag, "--port"); got != "-p <number>" {
		t.Fatalf("--port detail = %q", got)
	}
	if got := tsCommanderDetail(scan, FamilyFlag, "--version"); got != "-V" {
		t.Fatalf("--version detail = %q", got)
	}
	for _, family := range []Family{FamilyCommand, FamilyFlag} {
		if got := tsFamilyRecognised(scan, family); !reflect.DeepEqual(got, []string{"commander"}) {
			t.Fatalf("%s recognised = %v", family, got)
		}
	}
}

func TestTSCommanderParseOfArgvIsAllowed(t *testing.T) {
	scan := scanTS(t, "import { program } from 'commander'; program.parse(process.argv);")
	tsNoCommandOrFlagSites(t, scan, "commander parse(process.argv)")
	direct := scanTS(t, "import { program } from 'commander'; program.parse(process.argv); const a = process.argv.slice(2);")
	for _, family := range []Family{FamilyFlag, FamilyCommand} {
		if got := tsFamilyReasons(direct, family); !reflect.DeepEqual(got, []string{"process.argv is read directly"}) {
			t.Fatalf("%s sites = %v", family, got)
		}
	}
}

func TestTSCommanderRequireAndAddCommand(t *testing.T) {
	scan := scanTS(t, `
const { Command } = require("commander");
const p = new Command();
p.command("init").option("-f, --force");
`)
	if got, want := tsCommanderItems(scan, FamilyCommand), []string{"init"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %v", got)
	}
	if got, want := tsCommanderItems(scan, FamilyFlag), []string{"init/--force"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("flags = %v", got)
	}

	added := scanTS(t, `
import { Command } from "commander";
const program = new Command("tool");
const build = new Command("build");
build.option("-w, --watch");
program.addCommand(build);
program.addCommand(imported);
`)
	if got, want := tsCommanderItems(added, FamilyCommand), []string{"build"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("added commands = %v", got)
	}
	if got, want := tsCommanderItems(added, FamilyFlag), []string{"build/--watch"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("added flags = %v", got)
	}
	if got, want := tsFamilyReasons(added, FamilyCommand), []string{"command is added from a value or under a parent whose name is unknown"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("added sites = %v", got)
	}
}

func TestTSCommanderDynamicSitesAreUnresolved(t *testing.T) {
	scan := scanTS(t, `
import { program } from "commander";
program.command(name);
program.command(`+"`x-${y}`"+`).option("-a");
program.option(flags);
program.option(`+"`--${long}`"+`);
`)
	if got := tsCommanderItems(scan, FamilyCommand); len(got) != 0 {
		t.Fatalf("commands = %v", got)
	}
	if got := tsCommanderItems(scan, FamilyFlag); len(got) != 0 {
		t.Fatalf("flags = %v", got)
	}
	if got := len(tsFamilyReasons(scan, FamilyCommand)); got != 2 {
		t.Fatalf("command sites = %d, want 2: %v", got, tsFamilyReasons(scan, FamilyCommand))
	}
	if got := len(tsFamilyReasons(scan, FamilyFlag)); got != 3 {
		t.Fatalf("flag sites = %d, want 3: %v", got, tsFamilyReasons(scan, FamilyFlag))
	}
}

func TestTSCommanderOptionVariablesAndShortOnlyFlags(t *testing.T) {
	scan := scanTS(t, `
import { Command, Option } from "commander";
const program = new Command();
const port = new Option("-p, --port <n>");
program.addOption(port);
program.addOption(makeOption());
`)
	if got, want := tsCommanderItems(scan, FamilyFlag), []string{"--port"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("flags = %v", got)
	}
	if got, want := tsFamilyReasons(scan, FamilyFlag), []string{"option is not built inline with `new Option(\"...\")`"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("sites = %v", got)
	}
	short := scanTS(t, "import { program } from 'commander'; program.option('-q');")
	if got, want := tsCommanderItems(short, FamilyFlag), []string{"-q"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("short flags = %v", got)
	}
}

func TestTSCommanderPositionals(t *testing.T) {
	scan := scanTS(t, `
import { program } from "commander";
program.argument("<file>", "input").argument("[dir]");
program.arguments("<a> [b]");
program.command("add <name> [dir]").argument("<items...>");
program.command("rm <id>");
`)
	if got, want := tsCommanderItems(scan, FamilyCommand), []string{"add", "rm"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %v", got)
	}
	if got, want := tsCommanderItems(scan, FamilyFlag), []string{
		"<a>", "<file>", "[b]", "[dir]",
		"add/<items...>", "add/<name>", "add/[dir]", "rm/<id>",
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("positionals = %v", got)
	}
	if got := tsFamilyReasons(scan, FamilyFlag); len(got) != 0 {
		t.Fatalf("sites = %v", got)
	}
}

func TestTSCommanderNestedAndAlias(t *testing.T) {
	scan := scanTS(t, `
import { Command } from "commander";
const program = new Command();
program.command("remote").command("add <name>").alias("a").option("--force");
`)
	if got, want := tsCommanderItems(scan, FamilyCommand), []string{"remote", "remote add"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %v", got)
	}
	if got, want := tsCommanderItems(scan, FamilyFlag), []string{"remote add/--force", "remote add/<name>"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("flags = %v", got)
	}
	if got := tsCommanderDetail(scan, FamilyCommand, "remote add"); got != "<name>; alias a" {
		t.Fatalf("detail = %q", got)
	}
}

func TestTSCommanderUndeclaredArgumentsAreSites(t *testing.T) {
	scan := scanTS(t, `
import { program } from "commander";
program.allowUnknownOption();
program.allowExcessArguments(false);
program.parseOptions(process.argv);
const rest = program.args;
const raw = program.rawArgs;
program.on("command:*", () => {});
`)
	if got := len(tsFamilyReasons(scan, FamilyFlag)); got != 5 {
		t.Fatalf("flag sites = %d, want 5: %v", got, tsFamilyReasons(scan, FamilyFlag))
	}
	if got := len(tsFamilyReasons(scan, FamilyCommand)); got != 5 {
		t.Fatalf("command sites = %d, want 5: %v", got, tsFamilyReasons(scan, FamilyCommand))
	}
}

func TestTSCommanderTypeOnlyImportIsIgnored(t *testing.T) {
	scan := scanTS(t, "import type { Command } from 'commander';\nimport { type Option, type A } from '@commander-js/extra-typings';\nfunction f(c: Command) {}")
	tsNoCommandOrFlagSites(t, scan, "type-only commander imports")
	if len(tsFamilyFound(scan, FamilyCommand)) != 0 || len(tsFamilyFound(scan, FamilyFlag)) != 0 {
		t.Fatalf("type-only commander imports declared a surface")
	}
}

func TestTSCommanderWithoutImportIsIgnored(t *testing.T) {
	scan := scanTS(t, `const x = list.command('a'); list.option('-p'); const y = other.alias('b');`)
	if len(tsFamilyFound(scan, FamilyCommand)) != 0 || len(tsFamilyFound(scan, FamilyFlag)) != 0 {
		t.Fatalf("unexpected commander surface without import")
	}
	tsNoCommandOrFlagSites(t, scan, "method calls without commander import")
}
