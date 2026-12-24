package analyze

import (
	"reflect"
	"strings"
	"testing"
)

func TestPlanWholeAppDependenciesGroupByCrateRowAndSort(t *testing.T) {
	root := t.TempDir()
	writeWholeAppFile(t, root, "package.json", `{
		"name": "demo",
		"dependencies": {"yaml": "^2", "js-yaml": "^4", "zod": "^3", "commander": "^12", "json5": "^2"},
		"peerDependencies": {"yaml": "^2"},
		"optionalDependencies": {"mystery-declared": "^1"},
		"devDependencies": {"typescript": "^5", "vitest": "^2", "electron": "^30"}
	}`)
	writeWholeAppFile(t, root, "a.ts", strings.Join([]string{
		`import yaml from "yaml"`,
		`import jsyaml from "js-yaml"`,
		`import { z } from "zod"`,
		`import type { T } from "typescript"`,
		`import fs from "node:fs"`,
		`import fp from "lodash/fp"`,
		`import jiti from "jiti"`,
		`import missing from "mystery-lib"`,
		`import declared from "mystery-declared"`,
		`import local from "./local"`,
		`export function a(): number { return [yaml, jsyaml, z, fs, fp, jiti, missing, declared, local].length }`,
	}, "\n"))
	writeWholeAppFile(t, root, "b.ts", strings.Join([]string{
		`import yaml from "yaml"`,
		`import json5 from "json5"`,
		`import jiti from "jiti"`,
		`export function b(): number { return [yaml, json5, jiti].length }`,
	}, "\n"))
	report := &Report{
		Root: root, Language: "typescript",
		Units: []Unit{
			{ID: "a.ts", Files: []string{"a.ts"}, Status: "ready"},
			{ID: "b.ts", Files: []string{"b.ts"}, Status: "ready"},
		},
	}
	plan := PlanWholeApp(root, report)
	gotNames := make([]string, len(plan.Dependencies))
	for i, dep := range plan.Dependencies {
		gotNames[i] = dep.Name
	}
	wantNames := []string{
		"jiti", "mystery-declared", "mystery-lib",
		"js-yaml", "lodash", "zod", "commander",
		"json5",
	}
	if !reflect.DeepEqual(gotNames, wantNames) {
		t.Fatalf("dependencies = %v, want %v\nfull: %+v", gotNames, wantNames, plan.Dependencies)
	}
	byName := map[string]Dependency{}
	for _, dep := range plan.Dependencies {
		byName[dep.Name] = dep
	}
	yaml := byName["js-yaml"]
	if !reflect.DeepEqual(yaml.Names, []string{"js-yaml", "yaml"}) || !yaml.Declared ||
		yaml.UsedBy != 2 || yaml.Fit != "partial" || yaml.Crates != "saphyr, serde_yaml_ng" {
		t.Errorf("grouped yaml dependency = %+v", yaml)
	}
	if jiti := byName["jiti"]; jiti.Fit != "none" || jiti.Crates != "-" || jiti.UsedBy != 2 || !strings.Contains(jiti.Note, "runtime") {
		t.Errorf("jiti dependency = %+v", jiti)
	}
	if unknown := byName["mystery-lib"]; unknown.Fit != "unknown" || unknown.Crates != "" || unknown.Note != "" || unknown.Declared || unknown.UsedBy != 1 {
		t.Errorf("unknown dependency = %+v", unknown)
	}
	if declared := byName["mystery-declared"]; declared.Fit != "unknown" || !declared.Declared || declared.UsedBy != 1 {
		t.Errorf("declared unknown dependency = %+v", declared)
	}
	if commander := byName["commander"]; !commander.Declared || commander.UsedBy != 0 || commander.Fit != "partial" {
		t.Errorf("declared-only dependency = %+v", commander)
	}
	if json5 := byName["json5"]; json5.Fit != "good" || json5.UsedBy != 1 || !json5.Declared {
		t.Errorf("good dependency = %+v", json5)
	}
	for _, absent := range []string{"typescript", "vitest", "node:fs", "./local", "electron"} {
		if _, ok := byName[absent]; ok {
			t.Errorf("non-runtime or non-dependency %q was reported: %+v", absent, byName[absent])
		}
	}

	topics := make([]string, len(plan.Decisions))
	for i, decision := range plan.Decisions {
		topics[i] = decision.Topic
	}
	wantTopics := []string{
		"shape", "desktop shell",
		"dependency jiti", "dependency mystery-declared", "dependency mystery-lib",
		"dependency js-yaml", "dependency lodash", "dependency zod", "dependency commander",
	}
	if !reflect.DeepEqual(topics, wantTopics) {
		t.Fatalf("decision topics = %v, want %v", topics, wantTopics)
	}
	decisions := map[string]Decision{}
	for _, decision := range plan.Decisions {
		decisions[decision.Topic] = decision
	}
	if q := decisions["dependency mystery-lib"].Question; !strings.Contains(q, "used by 1 unit") || !strings.Contains(q, "Which Go package replaces") {
		t.Errorf("unknown dependency question = %q", q)
	}
	if rec := decisions["dependency mystery-declared"].Recommendation; !strings.Contains(rec, "go/research/mystery-declared.md") {
		t.Errorf("unknown dependency recommendation = %q", rec)
	}
	if q := decisions["dependency js-yaml"].Question; !strings.Contains(q, "used by 2 units") || !strings.Contains(q, "partial upstream coverage") || !strings.Contains(q, "saphyr, serde_yaml_ng") {
		t.Errorf("partial dependency question = %q", q)
	}
	if rec := decisions["dependency commander"].Recommendation; !strings.Contains(rec, "closest Go package") || !strings.Contains(rec, "clap") {
		t.Errorf("partial dependency recommendation = %q", rec)
	}
	if q := decisions["dependency jiti"].Question; !strings.Contains(q, "used by 2 units") || !strings.Contains(q, "No port-ready package") || !strings.Contains(q, "upstream:") {
		t.Errorf("none dependency question = %q", q)
	}
	desktop := decisions["desktop shell"]
	if !strings.Contains(desktop.Question, "Electron") || !strings.Contains(desktop.Recommendation, "Wails") {
		t.Errorf("desktop shell decision = %+v", desktop)
	}
	if report.WholeApp != nil {
		t.Fatal("PlanWholeApp mutated the report")
	}
}

func TestPlanWholeAppErrorTextDecisionsFollowShape(t *testing.T) {
	t.Run("server", func(t *testing.T) {
		root := t.TempDir()
		writeWholeAppFile(t, root, "main.go", "package main\n\nimport \"net/http\"\n\nfunc main() {\n\t_ = http.ListenAndServe(\":8080\", nil)\n}\n")
		plan := PlanWholeApp(root, &Report{Root: root, Language: "go"})
		if plan.Shape != WholeAppServer || len(plan.Decisions) < 2 {
			t.Fatalf("plan = %+v", plan)
		}
		d := plan.Decisions[1]
		if d.Topic != "error text" || !strings.Contains(d.Question, "error bodies") ||
			!strings.Contains(d.Recommendation, "--error-bodies status-only") {
			t.Errorf("server error-text decision = %+v", d)
		}
	})
	t.Run("cli", func(t *testing.T) {
		root := t.TempDir()
		writeWholeAppFile(t, root, "main.go", "package main\n\nfunc main() {}\n")
		plan := PlanWholeApp(root, &Report{Root: root, Language: "go"})
		if plan.Shape != WholeAppCLI || len(plan.Decisions) < 2 {
			t.Fatalf("plan = %+v", plan)
		}
		d := plan.Decisions[1]
		if d.Topic != "error text" || !strings.Contains(d.Question, "standard error") ||
			!strings.Contains(d.Recommendation, "--stderr status-only") {
			t.Errorf("cli error-text decision = %+v", d)
		}
	})
	t.Run("library", func(t *testing.T) {
		root := t.TempDir()
		writeWholeAppFile(t, root, "lib.ts", "export function add(a: number, b: number): number { return a + b }\n")
		plan := PlanWholeApp(root, &Report{
			Root: root, Language: "typescript",
			Units: []Unit{{ID: "lib.ts", Files: []string{"lib.ts"}, Status: "ready"}},
		})
		for _, d := range plan.Decisions {
			if d.Topic == "error text" || d.Topic == "desktop shell" {
				t.Errorf("library with no Electron dependency got %+v", d)
			}
		}
	})
}

func TestWholeAppTSCrateTableCoversUpstreamRows(t *testing.T) {
	if len(wholeAppTSCrates) != 62 {
		t.Fatalf("crate rows = %d, want upstream's 62", len(wholeAppTSCrates))
	}
	for _, tc := range []struct {
		name, crates, fit string
	}{
		{"json5", "json5", "good"},
		{"yaml", "saphyr, serde_yaml_ng", "partial"},
		{"@babel/parser", "oxc", "good"},
		{"jiti", "-", "none"},
		{"svelte", "-", "none"},
		{"@prisma/client", "sqlx, diesel, sea-orm", "partial"},
	} {
		row, ok := wholeAppTSCrateFor(tc.name)
		if !ok || row.crates != tc.crates || row.fit != tc.fit {
			t.Errorf("lookup(%q) = %+v, %v; want crates %q fit %q", tc.name, row, ok, tc.crates, tc.fit)
		}
	}
	if _, ok := wholeAppTSCrateFor("left-pad-but-new"); ok {
		t.Error("an unknown package matched a crate row")
	}
}

func TestPlanWholeAppDeclaresDependenciesFromEveryWorkspacePackage(t *testing.T) {
	root := t.TempDir()
	writeWholeAppFile(t, root, "package.json", `{
		"name": "app",
		"dependencies": {"@acme/lib": "workspace:*", "commander": "^12", "zod": "^3"},
		"devDependencies": {"vitest": "^2"}
	}`)
	writeWholeAppFile(t, root, "packages/lib/package.json", `{
		"name": "@acme/lib",
		"dependencies": {"lodash": "^4", "zod": "^3"},
		"devDependencies": {"typescript": "^5"}
	}`)
	report := &Report{Root: root, Language: "typescript"}
	plan := PlanWholeApp(root, report)

	declared := map[string]bool{}
	for _, dep := range plan.Dependencies {
		if dep.Declared {
			declared[dep.Name] = true
		}
	}
	for _, want := range []string{"commander", "lodash", "zod"} {
		if !declared[want] {
			t.Errorf("workspace runtime dependency %q is missing: %+v", want, plan.Dependencies)
		}
	}
	for _, absent := range []string{"@acme/lib", "typescript", "vitest"} {
		if declared[absent] {
			t.Errorf("%q must not be declared as an external dependency: %+v", absent, plan.Dependencies)
		}
	}
}
