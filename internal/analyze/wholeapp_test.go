package analyze

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeWholeAppFile(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func wholeAppEntryKinds(entries []EntryPoint) []string {
	out := make([]string, len(entries))
	for i, entry := range entries {
		out[i] = entry.Kind + ":" + entry.Path
	}
	return out
}

func TestPlanWholeAppFindsGoCommandAndDeduplicatesCodeEntry(t *testing.T) {
	root := t.TempDir()
	writeWholeAppFile(t, root, "cmd/tool/main.go", "package main\n\nfunc main() {}\n")
	writeWholeAppFile(t, root, "cmd/internal/helper.go", "package internal\n\nfunc Helper() {}\n")
	writeWholeAppFile(t, root, "cmd/docs/notes.md", "package main\n")
	report := &Report{
		Root: root, Language: "go",
		Units: []Unit{
			{ID: "cmd/tool", Files: []string{"cmd/tool/main.go"}, Loc: 3, Status: "ready"},
			{ID: "cmd/internal", Files: []string{"cmd/internal/helper.go"}, Loc: 3, Status: "ready"},
		},
	}
	plan := PlanWholeApp(root, report)
	if plan.Shape != WholeAppCLI {
		t.Fatalf("shape = %q, want cli: %+v", plan.Shape, plan.EntryPoints)
	}
	if got, want := wholeAppEntryKinds(plan.EntryPoints), []string{"cli:cmd/tool"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %v, want %v (covered cmd/tool/main.go must not repeat)", got, want)
	}
	if plan.EntryPoints[0].Name != "tool" || !strings.Contains(plan.EntryPoints[0].Evidence, "cmd/") {
		t.Errorf("command entry = %+v", plan.EntryPoints[0])
	}
	if plan.NothingToReport() {
		t.Fatal("an app with an entry and units must be reportable")
	}
}

func TestPlanWholeAppScansGoMainEvenWithoutAnalyzedUnits(t *testing.T) {
	root := t.TempDir()
	writeWholeAppFile(t, root, "main.go", "package main\n\nfunc main() {}\n")
	plan := PlanWholeApp(root, &Report{Root: root, Language: "go"})
	if plan.Shape != WholeAppCLI {
		t.Fatalf("shape = %q, want cli: %+v", plan.Shape, plan.EntryPoints)
	}
	if got, want := wholeAppEntryKinds(plan.EntryPoints), []string{"cli:main.go"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %v, want %v", got, want)
	}
	if len(plan.Pieces) != 0 {
		t.Errorf("a report with no units grew pieces: %+v", plan.Pieces)
	}
}

func TestPlanWholeAppFindsGoServerAndLetsItOutrankMain(t *testing.T) {
	root := t.TempDir()
	writeWholeAppFile(t, root, "main.go", "package main\n\nimport \"net/http\"\n\nfunc main() {\n\t_ = http.ListenAndServe(\":8080\", nil)\n}\n")
	report := &Report{
		Root: root, Language: "go",
		Units: []Unit{{ID: ".", Files: []string{"main.go"}, Loc: 7, Status: "ready"}},
	}
	plan := PlanWholeApp(root, report)
	if plan.Shape != WholeAppServer {
		t.Fatalf("shape = %q, want server: %+v", plan.Shape, plan.EntryPoints)
	}
	if got, want := wholeAppEntryKinds(plan.EntryPoints), []string{"server:main.go"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %v, want %v", got, want)
	}
	if evidence := plan.EntryPoints[0].Evidence; !strings.Contains(evidence, "ListenAndServe") || !strings.Contains(evidence, "main.go:6") {
		t.Errorf("evidence = %q, want ListenAndServe at main.go:6", evidence)
	}
}

func TestPlanWholeAppIgnoresGoEntryPointDecoys(t *testing.T) {
	root := t.TempDir()
	writeWholeAppFile(t, root, "decoy.go", "package main\n\n// func main() {}\nvar docs = \"http.ListenAndServe(':8080', nil)\"\n\nfunc Exported() {}\n")
	report := &Report{
		Root: root, Language: "go",
		Units: []Unit{{ID: ".", Files: []string{"decoy.go"}, Loc: 6, Status: "ready"}},
	}
	plan := PlanWholeApp(root, report)
	if plan.Shape != WholeAppLibrary {
		t.Fatalf("shape = %q, want library: %+v", plan.Shape, plan.EntryPoints)
	}
	if got, want := wholeAppEntryKinds(plan.EntryPoints), []string{"library:."}; !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %v, want %v", got, want)
	}
}

func TestPlanWholeAppFindsManifestAndCodeEntriesWithoutRepeating(t *testing.T) {
	root := t.TempDir()
	writeWholeAppFile(t, root, "package.json", `{"name":"@me/tool","bin":{"tool":"././bin/tool.js"}}`)
	writeWholeAppFile(t, root, "bin/tool.js", "#!/usr/bin/env node\nconsole.log('ok')\n")
	report := &Report{
		Root: root, Language: "typescript",
		Units: []Unit{{ID: "bin/tool.js", Files: []string{"bin/tool.js"}, Loc: 2, Status: "ready"}},
	}
	plan := PlanWholeApp(root, report)
	if plan.Shape != WholeAppCLI {
		t.Fatalf("shape = %q, want cli: %+v", plan.Shape, plan.EntryPoints)
	}
	if got, want := wholeAppEntryKinds(plan.EntryPoints), []string{"cli:bin/tool.js"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %v, want %v", got, want)
	}
	if plan.EntryPoints[0].Name != "tool" || plan.EntryPoints[0].Evidence != "package.json `bin`" {
		t.Errorf("manifest entry = %+v", plan.EntryPoints[0])
	}
}

func TestPlanWholeAppIgnoresDecoysInOtherLanguagesAndFindsRealEntries(t *testing.T) {
	t.Run("typescript decoys", func(t *testing.T) {
		root := t.TempDir()
		writeWholeAppFile(t, root, "src/index.ts", "// app.listen(3000)\nexport const note = \"http.createServer(() => {})\"\nexport const value = 1\n")
		report := &Report{
			Root: root, Language: "typescript",
			Units: []Unit{{ID: "src/index.ts", Files: []string{"src/index.ts"}, Loc: 3, Status: "ready"}},
		}
		plan := PlanWholeApp(root, report)
		if plan.Shape != WholeAppLibrary {
			t.Fatalf("shape = %q, want library: %+v", plan.Shape, plan.EntryPoints)
		}
		for _, entry := range plan.EntryPoints {
			if entry.Kind == WholeAppServer || entry.Kind == WholeAppCLI {
				t.Errorf("a decoy became an entry point: %+v", entry)
			}
		}
	})

	t.Run("javascript server", func(t *testing.T) {
		root := t.TempDir()
		writeWholeAppFile(t, root, "src/server.js", "const app = express()\napp.listen(3000, () => {})\n")
		report := &Report{
			Root: root, Language: "javascript",
			Units: []Unit{{ID: "src/server.js", Files: []string{"src/server.js"}, Loc: 2, Status: "ready"}},
		}
		plan := PlanWholeApp(root, report)
		if plan.Shape != WholeAppServer {
			t.Fatalf("shape = %q, want server: %+v", plan.Shape, plan.EntryPoints)
		}
		if got, want := wholeAppEntryKinds(plan.EntryPoints), []string{"server:src/server.js"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("entries = %v, want %v", got, want)
		}
	})

	t.Run("python main guard", func(t *testing.T) {
		root := t.TempDir()
		writeWholeAppFile(t, root, "app.py", "# if __name__ == \"__main__\":\ndef run():\n    pass\nif __name__ == \"__main__\":\n    run()\n")
		report := &Report{
			Root: root, Language: "python",
			Units: []Unit{{ID: "app.py", Files: []string{"app.py"}, Loc: 5, Status: "ready"}},
		}
		plan := PlanWholeApp(root, report)
		if got, want := wholeAppEntryKinds(plan.EntryPoints), []string{"cli:app.py"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("entries = %v, want %v", got, want)
		}
		if evidence := plan.EntryPoints[0].Evidence; !strings.Contains(evidence, "app.py:4") {
			t.Errorf("evidence = %q, want the real guard on line 4", evidence)
		}
	})
}

func TestPlanWholeAppGroupsTangledUnitsAndOrdersDecisions(t *testing.T) {
	report := &Report{
		Root: filepath.Join("/tmp", "demo"), Language: "typescript",
		Units: []Unit{
			{ID: "a.ts", Status: "ready", Loc: 10, Wave: 0, InternalDeps: []string{"b.ts"}},
			{ID: "b.ts", Status: "ready", Loc: 20, Wave: 0, InternalDeps: []string{"a.ts"}},
			{ID: "c.ts", Status: "ready", Loc: 5, Wave: 1, InternalDeps: []string{"b.ts"}},
			{ID: "keep.ts", Status: "keep", Loc: 7},
			{ID: "blocked.ts", Status: "blocked", Loc: 8, Notes: []string{"needs an object bridge."}},
		},
	}
	plan := PlanWholeApp("", report)
	if plan.Shape != WholeAppLibrary {
		t.Fatalf("shape = %q", plan.Shape)
	}
	if got, want := wholeAppEntryKinds(plan.EntryPoints), []string{"library:."}; !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %v, want %v", got, want)
	}
	wantPieces := []Piece{
		{Wave: 0, Units: []string{"a.ts", "b.ts"}, Loc: 30, Tangled: true},
		{Wave: 0, Units: []string{"blocked.ts"}, Loc: 8},
		{Wave: 1, Units: []string{"c.ts"}, Loc: 5},
	}
	if !reflect.DeepEqual(plan.Pieces, wantPieces) {
		t.Fatalf("pieces = %+v, want %+v", plan.Pieces, wantPieces)
	}
	topics := make([]string, len(plan.Decisions))
	for i, decision := range plan.Decisions {
		topics[i] = decision.Topic
		if wantID := fmt.Sprintf("D%d", i+1); decision.ID != wantID {
			t.Errorf("decision %d id = %q, want %q", i, decision.ID, wantID)
		}
	}
	wantTopics := []string{"shape", "keep keep.ts", "blocked blocked.ts", "tangled units"}
	if !reflect.DeepEqual(topics, wantTopics) {
		t.Fatalf("decision topics = %v, want %v", topics, wantTopics)
	}
	if !strings.Contains(plan.Decisions[1].Question, "no Go equivalent") {
		t.Errorf("keep question = %q", plan.Decisions[1].Question)
	}
	if !strings.Contains(plan.Decisions[2].Question, "needs an object bridge") {
		t.Errorf("blocked question = %q", plan.Decisions[2].Question)
	}
	if rec := plan.Decisions[3].Recommendation; !strings.Contains(rec, "wave 0") {
		t.Errorf("tangled recommendation = %q, want wave 0", rec)
	}
	if report.WholeApp != nil {
		t.Fatal("PlanWholeApp mutated the report")
	}
}

func TestPlanWholeAppEmptyReportSerializesArraysAndSaysNothingToReport(t *testing.T) {
	root := t.TempDir()
	for _, report := range []*Report{nil, {Root: root}} {
		plan := PlanWholeApp(root, report)
		if !plan.NothingToReport() {
			t.Fatalf("NothingToReport = false for %+v", plan)
		}
		raw, err := json.Marshal(plan)
		if err != nil {
			t.Fatal(err)
		}
		for _, field := range []string{`"entry_points":[]`, `"dependencies":[]`, `"pieces":[]`} {
			if !strings.Contains(string(raw), field) {
				t.Errorf("JSON %s lacks %s", raw, field)
			}
		}
		if !strings.Contains(string(raw), `"shape":"library"`) {
			t.Errorf("JSON %s has no library shape", raw)
		}
	}
	if !strings.Contains(NothingToPort, "## Whole app") || strings.Contains(NothingToPort, "| ---") {
		t.Fatalf("NothingToPort = %q", NothingToPort)
	}
}

func TestPlanWholeAppPrefersServerEntriesButKeepsCLICandidates(t *testing.T) {
	root := t.TempDir()
	writeWholeAppFile(t, root, "package.json", `{"name":"demo","bin":{"demo":"./cli.js"}}`)
	writeWholeAppFile(t, root, "cli.js", "#!/usr/bin/env node\n")
	writeWholeAppFile(t, root, "server.js", "require('http').createServer(() => {}).listen(3000)\n")
	report := &Report{
		Root: root, Language: "javascript",
		Units: []Unit{{ID: "cli.js", Files: []string{"cli.js"}, Loc: 1, Status: "ready"}, {ID: "server.js", Files: []string{"server.js"}, Loc: 1, Status: "ready"}},
	}
	plan := PlanWholeApp(root, report)
	if plan.Shape != WholeAppServer {
		t.Fatalf("shape = %q, want server", plan.Shape)
	}
	if got, want := wholeAppEntryKinds(plan.EntryPoints), []string{"cli:cli.js", "server:server.js"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %v, want %v", got, want)
	}
}

func TestPlanWholeAppLibraryEntriesFollowWorkspacePackages(t *testing.T) {
	root := t.TempDir()
	writeWholeAppFile(t, root, "package.json", `{"name":"@acme/app"}`)
	writeWholeAppFile(t, root, "src/index.ts", "export const app = (n: number): number => n\n")
	writeWholeAppFile(t, root, "packages/lib/package.json", `{"name":"@acme/lib"}`)
	writeWholeAppFile(t, root, "packages/lib/index.ts", "export const lib = (n: number): number => n + 1\n")
	report := &Report{
		Root: root, Language: "typescript",
		Units: []Unit{
			{ID: "src/index.ts", Files: []string{"src/index.ts"}, Loc: 1, Status: "ready"},
			{ID: "packages/lib/index.ts", Files: []string{"packages/lib/index.ts"}, Loc: 1, Status: "ready"},
		},
	}
	plan := PlanWholeApp(root, report)
	if plan.Shape != WholeAppLibrary {
		t.Fatalf("shape = %q, want library", plan.Shape)
	}
	got := wholeAppEntryKinds(plan.EntryPoints)
	want := []string{"library:.", "library:packages/lib"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("library entries = %v, want %v", got, want)
	}
	if plan.EntryPoints[0].Name != "@acme/app" || plan.EntryPoints[1].Name != "@acme/lib" {
		t.Fatalf("library names = %q, %q", plan.EntryPoints[0].Name, plan.EntryPoints[1].Name)
	}
}
