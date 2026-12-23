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

func TestTSSurfaceMarksUnportedFamiliesUnresolved(t *testing.T) {
	scan := scanTS(t, `const port = process.env.PORT;`)
	for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyRoute} {
		count := 0
		for _, u := range scan.Unresolved {
			if u.Family == family {
				count++
			}
		}
		if count == 0 {
			t.Errorf("%s has no fail-closed site; empty results would look finished", family)
		}
	}
	if got := tsEnvNames(scan); !reflect.DeepEqual(got, []string{"PORT"}) {
		t.Fatalf("env = %v", got)
	}
}

func TestBuildAssemblesTSEnvironmentAndKeepsOtherFamiliesOpen(t *testing.T) {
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
	for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyRoute} {
		if reports[family].Completeness != Unknown {
			t.Errorf("%s completeness = %s, want unknown while its detector is unported", family, reports[family].Completeness)
		}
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
