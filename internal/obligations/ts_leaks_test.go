//go:build cgo

package obligations

import (
	"reflect"
	"slices"
	"testing"
)

func TestTSExportedEnvironmentAliasesAreSites(t *testing.T) {
	exported := []string{
		"export const env = process.env;",
		"const e = process.env; export { e };",
		"const e = process.env; export { e as config };",
		"const { env } = process; export { env };",
		"export const env = import.meta.env;",
		"module.exports.env = process.env;",
		"exports.env = process.env;",
		"export { env } from 'node:process';",
		"import { env } from 'node:process'; export { env };",
	}
	for _, source := range exported {
		scan := scanTS(t, source)
		if got := tsEnvReasons(scan); len(got) != 1 {
			t.Errorf("%s: env reasons = %v", source, got)
		}
		if got := tsEnvNames(scan); len(got) != 0 {
			t.Errorf("%s: env names = %v", source, got)
		}
	}
	for _, source := range []string{
		"export const env = process.env;",
		"const e = process.env; export { e };",
		"import { env } from 'node:process'; export { env };",
		"export { env as config } from 'node:process';",
	} {
		if got := tsEnvReasons(scanTS(t, source)); !slices.Contains(got, tsEnvExported) {
			t.Errorf("%s: exported env reasons = %v", source, got)
		}
	}
	// A name imported from a project module is not known to be the environment.
	local := scanTS(t, "import { env } from './config.js';\nexport const x = env.CROSS_FILE;")
	if len(local.Found) != 0 || len(local.Unresolved) != 0 {
		t.Errorf("project env import produced sites: %+v", local)
	}
}

func TestTSExportedEnvironmentReadsAreNotLeaks(t *testing.T) {
	scan := scanTS(t, "export const PORT = process.env.PORT; export const { HOST } = process.env;")
	if got := tsEnvNames(scan); !reflect.DeepEqual(got, []string{"HOST", "PORT"}) {
		t.Fatalf("env names = %v", got)
	}
	if got := tsEnvReasons(scan); len(got) != 0 {
		t.Fatalf("exported env reads left sites: %v", got)
	}
}

func TestTSProcessLeaksAreSitesInEnvCommandAndFlag(t *testing.T) {
	for _, source := range []string{
		"configure(process);",
		"export default process;",
		"const p = process; export { p };",
		"module.exports = { process };",
		"const { ...all } = process;",
		"const { [key]: v } = process;",
		"export function f() { return process; }",
		"export const f = () => globalThis.process;",
		"const x = process || {};",
		"const v = process[name];",
		"store.proc = process;",
		"new Worker(require('process'));",
		"const list = [process];",
		"export async function f() { const p = await import('process'); return p; }",
	} {
		scan := scanTS(t, source)
		for _, family := range []Family{FamilyEnv, FamilyCommand, FamilyFlag} {
			if got := tsFamilyReasons(scan, family); !slices.Contains(got, tsProcessLeak) {
				t.Errorf("%s: %s reasons = %v", source, family, got)
			}
		}
	}
}

func TestTSProcessConsumedFormsAreNotLeaks(t *testing.T) {
	scan := scanTS(t, `
if (typeof process !== "undefined" && process.version) {}
if (process) {}
const isNode = !!process;
process.exit(1);
process.on("exit", () => {});
const { stdout, platform } = process;
const cwd = process.cwd();
const p = process;
p.stdout.write("x");
`)
	for _, family := range []Family{FamilyEnv, FamilyCommand, FamilyFlag} {
		if got := tsFamilyReasons(scan, family); len(got) != 0 {
			t.Errorf("%s consumed process left sites: %v", family, got)
		}
	}
	// A local binding named process is not the global object.
	local := scanTS(t, "const process = spawn('ls'); watch(process); export { process };")
	for _, family := range []Family{FamilyEnv, FamilyCommand, FamilyFlag} {
		if got := tsFamilyReasons(local, family); len(got) != 0 {
			t.Errorf("local process %s sites = %v", family, got)
		}
	}
}

func TestTSParserObjectLeaksAreCommandAndFlagSites(t *testing.T) {
	for _, source := range []string{
		"import { Command } from 'commander'; export const program = new Command(); program.option('--root-flag');",
		"import { Command } from 'commander'; const program = new Command(); register(program);",
		"import { Command } from 'commander'; const program = new Command(); export default program;",
		"import { Command } from 'commander'; const program = new Command(); export { program };",
		"import { Command } from 'commander'; const program = new Command(); module.exports = program;",
		"import { Command } from 'commander'; export function make() { return new Command().option('-x'); }",
		"import { Command } from 'commander'; export const make = () => new Command();",
		"import { program } from 'commander'; setup(program.option('-v'));",
		"import yargs from 'yargs'; const y = yargs(process.argv.slice(2)).option('a', {}); export default y;",
		"import { Command } from 'commander'; const holder = {}; holder.cli = new Command();",
		"import { Command } from 'commander'; const program = new Command(); module.exports = { program };",
		"import { Command } from 'commander'; let p; p = new Command(); export { p };",
	} {
		scan := scanTS(t, source)
		for _, family := range []Family{FamilyCommand, FamilyFlag} {
			if got := tsFamilyReasons(scan, family); !slices.Contains(got, tsParserLeak) {
				t.Errorf("%s: %s reasons = %v", source, family, got)
			}
		}
	}
}

func TestTSParserConsumedInFileIsNotLeak(t *testing.T) {
	scan := scanTS(t, `
import { Command } from "commander";
const program = new Command();
const sub = new Command("sub");
sub.option("--deep");
program.addCommand(sub);
program.command("run").option("-f").action(() => {});
const opts = program.parse().opts();
export const verbose = opts.verbose;
`)
	for _, family := range []Family{FamilyCommand, FamilyFlag} {
		if got := tsFamilyReasons(scan, family); slices.Contains(got, tsParserLeak) {
			t.Errorf("consumed commander parser left a leak: %v", got)
		}
	}
	yargs := scanTS(t, `
import yargs from 'yargs';
const argv = yargs(process.argv.slice(2)).option('port', {}).strict().parse();
run(argv);
`)
	for _, family := range []Family{FamilyCommand, FamilyFlag} {
		if got := tsFamilyReasons(yargs, family); slices.Contains(got, tsParserLeak) {
			t.Errorf("strict yargs parse result left a leak: %v", got)
		}
	}
	if got := tsFamilyNames(yargs, FamilyFlag); !reflect.DeepEqual(got, []string{"--port"}) {
		t.Errorf("yargs flags = %v", got)
	}
}

func TestTSProcessReexportsAreSites(t *testing.T) {
	argv := scanTS(t, "export { argv } from 'node:process';")
	for _, family := range []Family{FamilyCommand, FamilyFlag} {
		if got := tsFamilyReasons(argv, family); !slices.Contains(got, tsArgvExported) {
			t.Errorf("exported argv %s reasons = %v", family, got)
		}
	}
	imported := scanTS(t, "import { argv } from 'node:process'; export { argv };")
	for _, family := range []Family{FamilyCommand, FamilyFlag} {
		if got := tsFamilyReasons(imported, family); !slices.Contains(got, tsArgvExported) {
			t.Errorf("re-exported argv %s reasons = %v", family, got)
		}
	}
	def := scanTS(t, "export { default } from 'node:process';")
	for _, family := range []Family{FamilyEnv, FamilyCommand, FamilyFlag} {
		if got := tsFamilyReasons(def, family); !slices.Contains(got, tsProcessLeak) {
			t.Errorf("default process re-export %s reasons = %v", family, got)
		}
	}
	// An awaited dynamic import is the process object, and it is consumed like any other read.
	awaited := scanTS(t, "const p = await import('node:process'); const a = p.env.A;")
	if got := tsEnvNames(awaited); !reflect.DeepEqual(got, []string{"A"}) {
		t.Errorf("awaited process env = %v", got)
	}
	if got := tsFamilyReasons(awaited, FamilyEnv); slices.Contains(got, tsProcessLeak) {
		t.Errorf("awaited import left a process leak: %v", got)
	}
}
