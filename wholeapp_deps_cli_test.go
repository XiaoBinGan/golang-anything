package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

func TestAnalyzeWholeAppReportsDependenciesInJSONAndText(t *testing.T) {
	root := t.TempDir()
	writeWholeAppCLIFile(t, root, "package.json", `{"name":"demo","dependencies":{"json5":"^2"}}`)
	writeWholeAppCLIFile(t, root, "src/decode.ts", strings.Join([]string{
		`import JSON5 from "json5"`,
		`import { z } from "zod"`,
		`export function decode(text: string): unknown { return z.unknown().parse(JSON5.parse(text)) }`,
	}, "\n"))

	out, errOut := runWith(t, "analyze", root, "--json", "--whole-app")
	if strings.TrimSpace(errOut) != "" {
		t.Fatalf("analyze stderr = %q", errOut)
	}
	var got struct {
		WholeApp *analyze.WholeApp `json:"whole_app"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("analyze JSON = %q: %v", out, err)
	}
	if got.WholeApp == nil || len(got.WholeApp.Dependencies) != 2 {
		t.Fatalf("whole_app dependencies = %+v (JSON %s)", got.WholeApp, out)
	}
	byName := map[string]analyze.Dependency{}
	for _, dep := range got.WholeApp.Dependencies {
		byName[dep.Name] = dep
	}
	json5, zod := byName["json5"], byName["zod"]
	if json5.Name != "json5" || json5.Fit != "good" || !json5.Declared || json5.UsedBy != 1 {
		t.Errorf("json5 dependency = %+v", json5)
	}
	if zod.Name != "zod" || zod.Fit != "partial" || zod.Declared || zod.UsedBy != 1 || zod.Crates != "serde, garde" {
		t.Errorf("zod dependency = %+v", zod)
	}

	text, errOut := runWith(t, "analyze", root, "--whole-app")
	if strings.TrimSpace(errOut) != "" {
		t.Fatalf("analyze stderr = %q", errOut)
	}
	for _, want := range []string{
		"| `json5` | yes | 1 | good |",
		"| `zod` | no | 1 | partial |",
		"**D2** (dependency zod):",
		"partial upstream coverage",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("whole-app text lacks %q:\n%s", want, text)
		}
	}
}
