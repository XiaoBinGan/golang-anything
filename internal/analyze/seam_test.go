package analyze

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func seamReason(s string) *string { return &s }

func writeSeamFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, source := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestSeamReexportsCountsAndReasons(t *testing.T) {
	root := writeSeamFiles(t, map[string]string{
		"packages/lib/src/index.ts": `export { slugify as slug, slugify as slug2 } from './text'
export * from './math'
export * from './events'
export { hidden } from './private'
export * from './nowhere'
export * from './cycle-a'
export { total as totalAlias } from './math'
`,
		"packages/lib/src/text.ts": `export function slugify(x: string): string {
  return x
}
`,
		"packages/lib/src/math.ts": `export function total(x: number): number { return x } export function extra(): number { return 1 }
export default function main(): number { return 0 }
`,
		"packages/lib/src/events.ts": `export function onChange(fn: () => void): void {}
`,
		"packages/lib/src/private.ts": `export function hidden(): number { return 1 }
`,
		"packages/lib/src/second.ts": `export function total(): number { return 2 }
export function own(): number { return 3 }
`,
		"packages/lib/src/lonely.ts": `export function orphan(): void {}
`,
		"packages/lib/src/cycle-a.ts": `export * from './cycle-b'
`,
		"packages/lib/src/cycle-b.ts": `export * from './cycle-a'
export function c(): void {}
`,
		"packages/extra/src/index.ts": `export { default } from './impl'
export * from './impl'
`,
		"packages/extra/src/impl.ts": `export default function main(): void {}
export function other(): void {}
export function quiet(): void {}
`,
	})

	defs := map[string][]Def{
		"packages/lib/src/text.ts": {
			{Name: "slugify", Kind: "function", Line: 1},
		},
		"packages/lib/src/math.ts": {
			{Name: "total", Kind: "function", Line: 1},
			{Name: "extra", Kind: "function", Line: 1},
			{Name: "default", Kind: "function", Line: 2},
		},
		"packages/lib/src/events.ts": {
			{Name: "onChange", Kind: "function", Line: 1, Reason: seamReason("takes a function")},
		},
		"packages/lib/src/private.ts": {
			{Name: "hidden", Kind: "function", Line: 1},
		},
		"packages/lib/src/second.ts": {
			{Name: "total", Kind: "function", Line: 1},
			{Name: "own", Kind: "function", Line: 2},
		},
		"packages/lib/src/lonely.ts": {
			{Name: "orphan", Kind: "function", Line: 1},
		},
		"packages/lib/src/cycle-b.ts": {
			{Name: "c", Kind: "function", Line: 2},
		},
		"packages/extra/src/impl.ts": {
			{Name: "default", Kind: "function", Line: 1},
			{Name: "other", Kind: "function", Line: 2},
			{Name: "quiet", Kind: "function", Line: 3, Reason: seamReason("")},
		},
	}

	input := Input{
		Entries: []PackageEntries{
			{Package: "@x/lib", Entries: []string{
				"packages/lib/src/index.ts",
				"packages/lib/src/second.ts",
				"packages/lib/src/lonely.ts",
			}},
			{Package: "@x/extra", Entries: []string{"packages/extra/src/index.ts"}},
		},
		Imports: map[string]map[string]string{
			"packages/lib/src/index.ts": {
				"./text":    "packages/lib/src/text.ts",
				"./math":    "packages/lib/src/math.ts",
				"./events":  "packages/lib/src/events.ts",
				"./private": "packages/lib/src/private.ts",
				"./cycle-a": "packages/lib/src/cycle-a.ts",
			},
			"packages/lib/src/cycle-a.ts": {"./cycle-b": "packages/lib/src/cycle-b.ts"},
			"packages/lib/src/cycle-b.ts": {"./cycle-a": "packages/lib/src/cycle-a.ts"},
			"packages/extra/src/index.ts": {"./impl": "packages/extra/src/impl.ts"},
		},
	}
	unitOf := map[string]string{
		"packages/lib/src/text.ts":    "text",
		"packages/lib/src/math.ts":    "math",
		"packages/lib/src/events.ts":  "events",
		"packages/lib/src/private.ts": "private",
		"packages/lib/src/second.ts":  "second",
		"packages/lib/src/cycle-b.ts": "cycle",
		"packages/extra/src/impl.ts":  "extra",
	}
	gotDefs := func(file string) []Def { return defs[file] }

	items, counts := Items(root, input, unitOf, gotDefs)

	type wantItem struct {
		packageName string
		name        string
		at          string
		unit        string // empty means no unit
		bridgeable  bool
		reason      string // only checked when reasonSet
		reasonSet   bool
	}
	want := []wantItem{
		{"@x/extra", "default", "packages/extra/src/impl.ts:1", "extra", true, "", false},
		{"@x/extra", "other", "packages/extra/src/impl.ts:2", "extra", true, "", false},
		{"@x/extra", "quiet", "packages/extra/src/impl.ts:3", "extra", false, "", true},
		{"@x/lib", "c", "packages/lib/src/cycle-b.ts:2", "cycle", true, "", false},
		{"@x/lib", "extra", "packages/lib/src/math.ts:1", "math", true, "", false},
		{"@x/lib", "hidden", "packages/lib/src/private.ts:1", "private", true, "", false},
		{"@x/lib", "onChange", "packages/lib/src/events.ts:1", "events", false, "takes a function", true},
		{"@x/lib", "orphan", "packages/lib/src/lonely.ts:1", "", true, "", false},
		{"@x/lib", "own", "packages/lib/src/second.ts:2", "second", true, "", false},
		{"@x/lib", "slug", "packages/lib/src/text.ts:1", "text", true, "", false},
		{"@x/lib", "slug2", "packages/lib/src/text.ts:1", "text", true, "", false},
		{"@x/lib", "total", "packages/lib/src/math.ts:1", "math", true, "", false},
		{"@x/lib", "totalAlias", "packages/lib/src/math.ts:1", "math", true, "", false},
	}
	if len(items) != len(want) {
		t.Fatalf("got %d items, want %d:\n%+v", len(items), len(want), items)
	}
	for i, w := range want {
		item := items[i]
		if item.Package != w.packageName || item.Name != w.name || item.At != w.at || item.Kind != "function" {
			t.Errorf("item %d = %+v, want package=%s name=%s at=%s", i, item, w.packageName, w.name, w.at)
		}
		unit := ""
		if item.Unit != nil {
			unit = *item.Unit
		}
		if unit != w.unit {
			t.Errorf("%s unit = %q, want %q", w.name, unit, w.unit)
		}
		if item.Bridgeable != w.bridgeable {
			t.Errorf("%s bridgeable = %v, want %v", w.name, item.Bridgeable, w.bridgeable)
		}
		if w.reasonSet {
			if item.Reason == nil || *item.Reason != w.reason {
				t.Errorf("%s reason = %v, want %q", w.name, item.Reason, w.reason)
			}
		} else if item.Reason != nil {
			t.Errorf("%s reason = %q, want none", w.name, *item.Reason)
		}
	}

	wantCounts := map[string]int{
		"text":    1, // two aliases of one definition
		"math":    2, // total and extra share a line; default is not re-exported by *
		"private": 1,
		"second":  1, // total lost to the first entry; own remains
		"cycle":   1,
		"extra":   2, // default and other; quiet has a reason
	}
	if len(counts) != len(wantCounts) {
		t.Fatalf("counts = %v, want %v", counts, wantCounts)
	}
	for unit, wantCount := range wantCounts {
		if counts[unit] != wantCount {
			t.Errorf("count[%s] = %d, want %d", unit, counts[unit], wantCount)
		}
	}
	for _, unit := range []string{"events", "lonely"} {
		if _, ok := counts[unit]; ok {
			t.Errorf("%s has no bridgeable definition and must not count: %v", unit, counts)
		}
	}

	byName := map[string]SeamItem{}
	for _, item := range items {
		byName[item.Name] = item
	}
	plain, err := json.Marshal(byName["slug"])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plain), `"reason"`) || strings.Contains(string(plain), `"unit":null`) {
		t.Errorf("bridgeable item JSON = %s", plain)
	}
	blocked, err := json.Marshal(byName["quiet"])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(blocked), `"reason":""`) || !strings.Contains(string(blocked), `"bridgeable":false`) {
		t.Errorf("blocked item JSON = %s", blocked)
	}
}

func TestApplySeamStoresItemsAndPerUnitCounts(t *testing.T) {
	root := writeSeamFiles(t, map[string]string{
		"src/index.ts": "export { a as b } from './one'\n",
		"src/one.ts":   "export function a(): number { return 1 }\n",
	})
	report := &Report{
		Root: root,
		Units: []Unit{
			{ID: "src/", Files: []string{"src/one.ts"}},
			{ID: "unrelated/", Files: []string{"src/other.ts"}},
		},
	}
	input := Input{
		Entries: []PackageEntries{{Package: "pkg", Entries: []string{"src/index.ts"}}},
		Imports: map[string]map[string]string{
			"src/index.ts": {"./one": "src/one.ts"},
		},
	}
	defs := map[string][]Def{
		"src/one.ts": {{Name: "a", Kind: "function", Line: 1}},
	}
	items := ApplySeam(report, root, input, func(file string) []Def { return defs[file] })
	if len(items) != 1 || report.Seam == nil || len(report.Seam) != 1 {
		t.Fatalf("items=%v report.Seam=%v", items, report.Seam)
	}
	if report.Seam[0].Name != "b" || report.Seam[0].Unit == nil || *report.Seam[0].Unit != "src/" {
		t.Fatalf("item = %+v", report.Seam[0])
	}
	if report.Units[0].Seam != 1 || report.Units[1].Seam != 0 {
		t.Fatalf("unit seams = %d, %d; want 1, 0", report.Units[0].Seam, report.Units[1].Seam)
	}

	plain, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(plain), `"seam":1`) || !strings.Contains(string(plain), `"seam":[`) {
		t.Errorf("report JSON lacks seam fields: %s", plain)
	}
}
