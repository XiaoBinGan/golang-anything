package recording

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestImportedClosureFollowsTypeScriptImportsOnceAcrossCycles(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "src", "a.ts"),
		"import { b } from './b.js'\nimport type { T } from './types'\nexport const a: T = b\n")
	writeTestFile(t, filepath.Join(root, "src", "b.ts"),
		"import { c } from './lib'\nexport const b = c\n")
	writeTestFile(t, filepath.Join(root, "src", "lib.ts"),
		"import { a } from './a'\nexport const c = 1\n")
	writeTestFile(t, filepath.Join(root, "src", "types.ts"), "export type T = number\n")
	writeTestFile(t, filepath.Join(root, "src", "node_modules", "dep", "index.ts"), "export const d = 1\n")

	got := ImportedClosure(root, []string{"src/a.ts"}, LangTS)
	want := []string{"src/a.ts", "src/b.ts", "src/lib.ts"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ImportedClosure = %#v, want %#v", got, want)
	}
}

func TestImportedClosureResolvesAliasesAndWorkspacePackages(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "tsconfig.json"),
		`{"compilerOptions":{"baseUrl":".","paths":{"@/*":["src/*"]}}}`)
	writeTestFile(t, filepath.Join(root, "src", "a.ts"),
		"import { u } from '@/util'\nimport { l } from 'lib'\nexport const a = u + l\n")
	writeTestFile(t, filepath.Join(root, "src", "util.ts"), "export const u = 1\n")
	writeTestFile(t, filepath.Join(root, "packages", "lib", "package.json"), `{"name":"lib"}`)
	writeTestFile(t, filepath.Join(root, "packages", "lib", "src", "index.ts"), "export const l = 1\n")

	got := ImportedClosure(root, []string{"src/a.ts"}, LangTS)
	want := []string{"packages/lib/src/index.ts", "src/a.ts", "src/util.ts"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ImportedClosure = %#v, want %#v", got, want)
	}
}

func TestImportedClosureFollowsPythonModulesAndPackages(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "main.py"),
		"from . import pkg\nfrom pkg import tool\nimport helper, other\n")
	writeTestFile(t, filepath.Join(root, "helper.py"), "import main\n")
	writeTestFile(t, filepath.Join(root, "other.py"), "x = 1\n")
	writeTestFile(t, filepath.Join(root, "pkg", "__init__.py"), "")
	writeTestFile(t, filepath.Join(root, "pkg", "tool.py"), "from .. import helper\n")

	got := ImportedClosure(root, []string{"main.py"}, LangPython)
	want := []string{"helper.py", "main.py", "other.py", "pkg/__init__.py", "pkg/tool.py"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ImportedClosure = %#v, want %#v", got, want)
	}
}

func TestImportedClosureFollowsRubyRequireRelative(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "main.rb"), "require_relative 'lib/helper'\n")
	writeTestFile(t, filepath.Join(root, "lib", "helper.rb"), "require_relative '../extra'\n")
	writeTestFile(t, filepath.Join(root, "extra.rb"), "X = 1\n")

	got := ImportedClosure(root, []string{"main.rb"}, LangRuby)
	want := []string{"extra.rb", "lib/helper.rb", "main.rb"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ImportedClosure = %#v, want %#v", got, want)
	}
}

func TestVerifyFingerprintsStaticallyImportedFiles(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "src", "a.ts"),
		"import { u } from '../util'\nexport function f(x: number) { return u(x) }\n")
	writeTestFile(t, filepath.Join(root, "util.ts"), "export function u(x: number) { return x }\n")
	crate := filepath.Join(root, "rust", "demo")
	writeTestFile(t, filepath.Join(crate, CasesFile), verifyCases)
	manifest := VerifyManifest{
		InspectionManifest: InspectionManifest{Language: LangTS, Exports: []string{"f"}},
		Root:               root,
		Unit:               "src",
		Files:              []string{"src/a.ts"},
	}
	snapshot, err := SnapshotOf(root, manifest.Files, manifest.Language)
	if err != nil {
		t.Fatalf("SnapshotOf: %v", err)
	}
	if snapshot.Files != 2 || snapshot.Digests["util.ts"] == "" {
		t.Fatalf("static import closure was not fingerprinted: %#v", snapshot)
	}
	writeSaved(t, crate, map[string]any{
		"fingerprint":    snapshot.Hash,
		"files":          snapshot.Files,
		FileDigestsField: stringDigests(snapshot.Digests),
		closureField:     closureVersion,
		"time_zone":      TimeZone(crate),
		"cases":          len(rustLines(verifyCases)),
		"cases_hash":     casesHashOf(verifyCases, len(rustLines(verifyCases))),
		"generated":      5,
		"dropped":        0,
	})
	if v := Verify(crate, manifest, VerifyOptions{}); !v.OK() {
		t.Fatalf("fresh recording with an import failed: %v", v.Problems)
	}

	before, ok := OriginalDigests(crate, manifest)
	if !ok || before["util.ts"] == "" {
		t.Fatalf("OriginalDigests omitted the imported file: %#v", before)
	}
	writeTestFile(t, filepath.Join(root, "util.ts"), "export function u(x: number) { return x * 2 }\n")
	if v := Verify(crate, manifest, VerifyOptions{}); v.OK() ||
		!strings.Contains(v.Refusal(), "changed since it was recorded (changed: util.ts (imported))") {
		t.Fatalf("change to an imported file was not reported: %#v", v)
	}
	after, ok := OriginalDigests(crate, manifest)
	if !ok || after["util.ts"] == before["util.ts"] {
		t.Fatalf("OriginalDigests did not change with the imported file: before=%#v after=%#v", before, after)
	}
}
