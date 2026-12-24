package obligations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeEvidenceFixture(t *testing.T, root, rel, text string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestEvidenceAggregateBindsCommandsFlagsRoutesAndPort(t *testing.T) {
	root := t.TempDir()
	writeEvidenceFixture(t, root, "rust/app-cases/serve.toml", `args = ["serve", "--port", "8080"]
[env.add]
PORT = "8080"
status = "success"
`)
	writeEvidenceFixture(t, root, "rust/app-cases/http/get.toml", `[request]
method = "GET"
path = "/items?q=1"
[response]
status = 200
`)
	writeEvidenceFixture(t, root, "src/a.ts", `#!/usr/bin/env node
console.log("serve")
`)
	ledger := Ledger{
		Schema: Schema, Language: LangTS, Shape: "cli",
		Obligations: []Obligation{
			{ID: "command:src/a.ts#serve", Family: FamilyCommand, Name: "serve", Site: "src/a.ts:1"},
			{ID: "flag:src/a.ts#serve/--port", Family: FamilyFlag, Name: "--port", Site: "src/a.ts:1"},
			{ID: "route:src/a.ts#GET /items", Family: FamilyRoute, Name: "GET /items", Site: "src/a.ts:1"},
			{ID: "env:PORT", Family: FamilyEnv, Name: "PORT", Site: "src/a.ts:1"},
			{ID: "env:MODE", Family: FamilyEnv, Name: "MODE", Site: "src/a.ts:1"},
		},
	}
	evidence, err := EvidenceFor(root, &ledger)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]EvidenceLink{
		"command:src/a.ts#serve":     EvidenceMatched,
		"flag:src/a.ts#serve/--port": EvidenceMatched,
		"route:src/a.ts#GET /items":  EvidenceMatched,
		"env:PORT":                   EvidenceMatched,
		"env:MODE":                   EvidenceUncovered,
	}
	for _, entry := range evidence.Entries {
		if entry.State != want[entry.ID] {
			t.Errorf("%s state = %s, want %s (note %v candidate %v)", entry.ID, entry.State, want[entry.ID], entry.Note, entry.Candidate)
		}
		if entry.State == EvidenceMatched && entry.Rule == nil {
			t.Errorf("%s matched without a rule", entry.ID)
		}
	}
	if evidence.Schema != EvidenceSchema || evidence.Sources.CLICases != 1 || evidence.Sources.HTTPCases != 1 {
		t.Fatalf("sources = %+v schema %s", evidence.Sources, evidence.Schema)
	}
	text := EvidenceText(evidence)
	for _, needle := range []string{"1 CLI, 1 HTTP, 0 unit crates", "env:MODE"} {
		if !strings.Contains(text, needle) {
			t.Errorf("text lacks %q:\n%s", needle, text)
		}
	}
	if !strings.Contains(text, "1 of 5 obligations has no recorded case") {
		t.Errorf("summary missing:\n%s", text)
	}
}

func TestEvidenceUnitCasesMatchBridgedExport(t *testing.T) {
	root := t.TempDir()
	writeEvidenceFixture(t, root, "src/a.ts", "export function f(): number { return 1 }\n")
	writeEvidenceFixture(t, root, "rust/u/rust-anything.json", `{
  "schema": "rust-anything/bridge@1",
  "root": "../..",
  "unit": "src/a.ts",
  "language": "ts",
  "kind": "node",
  "crate_name": "u",
  "exports": [{"name":"f","file":"src/a.ts","line":1,"params":[],"returns":"number"}]
}`)
	writeEvidenceFixture(t, root, "rust/u/cases.jsonl", `{"fn":"f","args":[],"ok":1}`+"\n")
	ledger := Ledger{
		Schema: Schema, Language: LangTS,
		Obligations: []Obligation{
			{ID: "export:src/a.ts#f", Family: FamilyExport, Name: "f", Site: "src/a.ts:1"},
		},
	}
	evidence, err := EvidenceFor(root, &ledger)
	if err != nil {
		t.Fatal(err)
	}
	if len(evidence.Sources.Units) != 1 || evidence.Sources.Units[0].Unit != "src/a.ts" || evidence.Sources.Units[0].Cases != 1 {
		t.Fatalf("units = %+v", evidence.Sources.Units)
	}
	entry := evidence.Entries[0]
	if entry.State != EvidenceMatched || entry.Rule == nil || *entry.Rule != "unit-fn" {
		t.Fatalf("entry = %+v", entry)
	}
	if len(entry.Cases) != 1 || entry.Cases[0] != "unit:rust/u:1" {
		t.Fatalf("cases = %v", entry.Cases)
	}
}

func TestSourceDeclarationStrictAndReads(t *testing.T) {
	root := t.TempDir()
	writeEvidenceFixture(t, root, "reference/run", "#!/usr/bin/env python3\n")
	writeEvidenceFixture(t, root, SourceFile, `lang = "python"
entry = ["reference/run"]
commands = ["status", "commit"]
flags = ["--verbose", "commit --message"]
`)
	source, err := ReadSource(root)
	if err != nil {
		t.Fatal(err)
	}
	if source.Lang == nil || *source.Lang != LangPython || len(source.Entries) != 1 || len(source.Commands) != 2 || len(source.Flags) != 2 {
		t.Fatalf("source = %+v", source)
	}
	if source.Flags[0][0] != nil || source.Flags[1][0] == nil || *source.Flags[1][1] != "--message" {
		t.Fatalf("flags = %+v", source.Flags)
	}
	writeEvidenceFixture(t, root, SourceFile, "lang = \"cobol\"\nentry = [\"missing\"]\nflags = [\"verbose\"]\nextra = 1\n")
	_, err = ReadSource(root)
	if err == nil {
		t.Fatal("invalid source declaration accepted")
	}
	for _, needle := range []string{"cobol", "missing", "verbose", "extra"} {
		if !strings.Contains(err.Error(), needle) {
			t.Errorf("error lacks %q: %v", needle, err)
		}
	}
}

func TestBuildAddsDeclaredSourceSurfaceAndSites(t *testing.T) {
	root := t.TempDir()
	writeEvidenceFixture(t, root, "script.py", "print('x')\n")
	writeEvidenceFixture(t, root, SourceFile, `lang = "python"
entry = ["script.py"]
commands = ["serve"]
flags = ["serve --port", "--verbose"]
`)
	ledger, err := Build(root)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, o := range ledger.Obligations {
		ids[o.ID] = true
	}
	for _, want := range []string{"command:script.py#serve", "flag:script.py#serve/--port", "flag:script.py#--verbose"} {
		if !ids[want] {
			t.Errorf("missing %s in %+v", want, ids)
		}
	}
}

func TestWildcardScanFindsCLIAndHTTPExpectedFiles(t *testing.T) {
	root := t.TempDir()
	writeEvidenceFixture(t, root, "rust/app-cases/run.toml", `args = ["run"]`+"\nstdout = \"a\\n...\\nb\\n\"\n")
	writeEvidenceFixture(t, root, "rust/app-cases/run.effects", "plain\n...\n")
	writeEvidenceFixture(t, root, "rust/app-cases/http/get.toml", "[request]\nmethod = \"GET\"\npath = \"/\"\n[response]\nstatus = 200\n")
	writeEvidenceFixture(t, root, "rust/app-cases/http/get.body", "x\n...\n")
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	sources, err := evidenceReadSources(root, evidenceProductionReaders())
	if err != nil {
		t.Fatal(err)
	}
	found := scanWildcards(root, sources)
	ids := map[string]WildcardFinding{}
	for _, w := range found {
		ids[w.ID] = w
	}
	if len(found) != 3 {
		t.Fatalf("findings = %+v", found)
	}
	for _, field := range []string{"stdout", "effects", "body"} {
		matched := false
		for _, w := range found {
			if w.Field == field {
				matched = true
			}
		}
		if !matched {
			t.Errorf("no finding for %s: %+v", field, found)
		}
	}
}
