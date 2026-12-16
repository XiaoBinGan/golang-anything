package bench

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSwiftBenchSourceUsesLabelsAndTiming(t *testing.T) {
	plan := map[string]swiftExportPlan{
		"twice": {Path: "twice", Types: []string{"int"}, Labels: []string{"_"}},
		"pad":   {Path: "pad", Types: []string{"String", "int"}, Labels: []string{"text", "width"}},
	}
	src := swiftBenchSource(plan)
	for _, want := range []string{
		`row("twice"`,
		`String(describing: pad(text: `,
		`repeatCount`,
		`DispatchTime.now()`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("source does not contain %q:\n%s", want, src)
		}
	}
}

func TestSwiftBenchPlanReadsParamsAndFiltersByManifest(t *testing.T) {
	dir := t.TempDir()
	crate := filepath.Join(dir, "go-ports", "s-go")
	work := filepath.Join(crate, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	params := map[string]map[string]any{
		"twice": {"path": "twice", "types": []string{"int"}, "labels": []string{"_"}},
		"pad":   {"path": "pad", "types": []string{"String", "int"}, "labels": []string{"text", "width"}},
	}
	raw, _ := json.Marshal(params)
	if err := os.WriteFile(filepath.Join(work, "params.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := `{"schema":"golang-anything/port@1","exports":[{"name":"twice"}]}`
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	plan := swiftBenchPlan(work)
	if _, ok := plan["twice"]; !ok {
		t.Errorf("twice missing from plan: %v", plan)
	}
	if _, ok := plan["pad"]; ok {
		t.Errorf("pad is not in the manifest's exports but is in the plan")
	}
}
