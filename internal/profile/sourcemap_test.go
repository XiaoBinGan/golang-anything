package profile

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestSummariseMapsGeneratedFrameThroughSourceMap(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	ts := filepath.Join(dir, "src", "a.ts")
	if err := os.WriteFile(ts, []byte("export function f() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	js := filepath.Join(dir, "dist.js")
	// mappings: line 1 col 0 -> src/a.ts line 0 col 0
	if err := os.WriteFile(js, []byte("//# sourceMappingURL=data:application/json;base64,eyJ2ZXJzaW9uIjozLCJzb3VyY2VzIjpbInNyYy9hLnRzIl0sIm1hcHBpbmdzIjoiQUFBQSJ9"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw := `{"nodes":[{"id":1,"callFrame":{"functionName":"f","url":` + `"` + filepath.ToSlash(js) + `"` + `,"lineNumber":0}}],"samples":[1]}`
	var prof cpuProfile
	if err := json.Unmarshal([]byte(raw), &prof); err != nil {
		t.Fatal(err)
	}
	hot, total := summarise(prof, dir)
	if total != 1 || len(hot) != 1 || hot[0].File != "src/a.ts" || hot[0].Line != 1 {
		t.Fatalf("hot=%+v total=%d", hot, total)
	}
}

func writeProfileFixture(t *testing.T, file, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// addCPUFrame appends a V8 node at a one-based line and records its samples.
func addCPUFrame(nodes *[]map[string]any, samples *[]int, id int, name, url string, line, column, hits int) {
	*nodes = append(*nodes, map[string]any{
		"id": id,
		"callFrame": map[string]any{
			"functionName": name,
			"url":          url,
			"lineNumber":   line - 1,
			"columnNumber": column,
		},
		"hitCount": hits,
	})
	for i := 0; i < hits; i++ {
		*samples = append(*samples, id)
	}
}

func readCPUProfile(t *testing.T, nodes []map[string]any, samples []int) cpuProfile {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"nodes": nodes, "samples": samples})
	if err != nil {
		t.Fatal(err)
	}
	var prof cpuProfile
	if err := json.Unmarshal(raw, &prof); err != nil {
		t.Fatal(err)
	}
	return prof
}

func TestSummariseMappedReportsCompiledFramesAndScriptMaps(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture uses POSIX file URLs")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeProfileFixture(t, filepath.Join(root, "dist", "a.js"), "\"use strict\";\nfunction f() {}\n//# sourceMappingURL=a.js.map\n")
	writeProfileFixture(t, filepath.Join(root, "dist", "a.js.map"), `{"version":3,"sources":["../src/a.ts"],"sourcesContent":["// as built\n"],"mappings":";AAEA"}`)
	writeProfileFixture(t, filepath.Join(root, "src", "a.ts"), "// edited since\n\nexport function f() {}\n")
	writeProfileFixture(t, filepath.Join(root, "dist", "bundle.js"), "function own() {}\nfunction lib() {}\n//# sourceMappingURL=bundle.js.map\n")
	writeProfileFixture(t, filepath.Join(root, "dist", "bundle.js.map"), `{"version":3,"sources":["../src/b.ts","../vendor/lib.js"],"ignoreList":[1],"mappings":"AAAA;ACAA"}`)
	writeProfileFixture(t, filepath.Join(root, "src", "b.ts"), "export function own() {}\n")
	writeProfileFixture(t, filepath.Join(root, "vendor", "lib.js"), "function lib() {}\n")
	writeProfileFixture(t, filepath.Join(root, "dist", "c.js"), "function c() {}\n//# sourceMappingURL=gone.map\n")

	url := func(file string) string { return "file://" + filepath.ToSlash(filepath.Join(root, file)) }
	var nodes []map[string]any
	var samples []int
	// dist/a.js line 1 is its top level; line 2 maps to src/a.ts line 3. Only one source, so
	// V8's top-level frame (which maps to no source) belongs to it too.
	addCPUFrame(&nodes, &samples, 1, "", url("dist/a.js"), 1, 0, 1)
	addCPUFrame(&nodes, &samples, 2, "f", url("dist/a.js"), 2, 0, 2)
	// The bundle maps its own source and a library listed on ignoreList.
	addCPUFrame(&nodes, &samples, 3, "own", url("dist/bundle.js"), 1, 0, 1)
	addCPUFrame(&nodes, &samples, 4, "lib", url("dist/bundle.js"), 2, 0, 1)
	// The map is missing: this frame stays at the compiled file.
	addCPUFrame(&nodes, &samples, 5, "c", url("dist/c.js"), 1, 0, 1)
	// A script with no source map is ordinary JavaScript and is not reported in source_maps.
	addCPUFrame(&nodes, &samples, 6, "plain", url("dist/plain.js"), 1, 0, 1)
	writeProfileFixture(t, filepath.Join(root, "dist", "plain.js"), "function plain() {}\n")

	hot, total, maps := summariseMapped(readCPUProfile(t, nodes, samples), root)
	if total != 7 {
		t.Fatalf("total samples = %d, want 7", total)
	}
	type frameKey struct {
		file, name string
		line       int
	}
	got := map[frameKey]float64{}
	for _, h := range hot {
		got[frameKey{h.File, h.Function, h.Line}] = h.Share
	}
	want := map[frameKey]float64{
		{"dist/c.js", "c", 1}:          100.0 / 7,
		{"dist/plain.js", "plain", 1}:  100.0 / 7,
		{"src/a.ts", "(top level)", 1}: 100.0 / 7,
		{"src/a.ts", "f", 3}:           200.0 / 7,
		{"src/b.ts", "own", 1}:         100.0 / 7,
	}
	if len(got) != len(want) {
		t.Fatalf("hot frames = %v, want %v", got, want)
	}
	for key, share := range want {
		if math.Abs(got[key]-share) > 1e-9 {
			t.Errorf("share for %+v = %v, want %v", key, got[key], share)
		}
	}
	if _, used := got[frameKey{"src/b.ts", "lib", 1}]; used {
		t.Error("a source on ignoreList was counted as repository code")
	}

	if len(maps) != 3 {
		t.Fatalf("script maps = %+v, want dist/a.js, dist/bundle.js, dist/c.js", maps)
	}
	wantMaps := []ScriptMap{
		{Script: "dist/a.js", Sources: []string{"src/a.ts"}, ChangedSinceBuild: []string{"src/a.ts"}},
		{Script: "dist/bundle.js", Sources: []string{"src/b.ts"}},
	}
	for i, wantMap := range wantMaps {
		if !reflect.DeepEqual(maps[i], wantMap) {
			t.Errorf("source map %d = %+v, want %+v", i, maps[i], wantMap)
		}
	}
	missing := maps[2]
	if missing.Script != "dist/c.js" || len(missing.Sources) != 0 || !strings.Contains(missing.Unmapped, "gone.map") || !strings.Contains(missing.Unmapped, "cannot be read") {
		t.Errorf("missing source map = %+v", missing)
	}
	notes := strings.Join(sourceMapNotes(maps), "\n")
	for _, wantNote := range []string{"`dist/a.js` -> `src/a.ts`", "`src/a.ts` changed since `dist/a.js` was built", "`dist/c.js` names a source map that was not used"} {
		if !strings.Contains(notes, wantNote) {
			t.Errorf("notes do not contain %q:\n%s", wantNote, notes)
		}
	}
}

func TestSummariseMappedUsesGeneratedColumnAndReportsMissingSource(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture uses POSIX file URLs")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeProfileFixture(t, filepath.Join(root, "dist", "cols.js"), "function left() {} function right() {}\n//# sourceMappingURL=cols.js.map\n")
	// Column 0 maps to src/a.ts line 1, column 1 maps to line 2 (both 0-based).
	writeProfileFixture(t, filepath.Join(root, "dist", "cols.js.map"), `{"version":3,"sources":["../src/a.ts"],"mappings":"AAAA,CACA"}`)
	writeProfileFixture(t, filepath.Join(root, "src", "a.ts"), "left()\nright()\n")
	writeProfileFixture(t, filepath.Join(root, "dist", "missing.js"), "function gone() {}\n//# sourceMappingURL=missing.js.map\n")
	writeProfileFixture(t, filepath.Join(root, "dist", "missing.js.map"), `{"version":3,"sources":["../src/not-there.ts"],"mappings":"AAAA"}`)
	url := func(file string) string { return "file://" + filepath.ToSlash(filepath.Join(root, file)) }

	var nodes []map[string]any
	var samples []int
	addCPUFrame(&nodes, &samples, 1, "left", url("dist/cols.js"), 1, 0, 1)
	addCPUFrame(&nodes, &samples, 2, "right", url("dist/cols.js"), 1, 1, 1)
	addCPUFrame(&nodes, &samples, 3, "gone", url("dist/missing.js"), 1, 0, 1)

	hot, total, maps := summariseMapped(readCPUProfile(t, nodes, samples), root)
	if total != 3 {
		t.Fatalf("total samples = %d, want 3", total)
	}
	lines := map[string]int{}
	for _, h := range hot {
		lines[h.Function] = h.Line
	}
	if lines["left"] != 1 || lines["right"] != 2 {
		t.Errorf("generated columns were not mapped independently: %+v", lines)
	}
	if lines["gone"] != 1 {
		t.Errorf("missing mapped source should leave the frame at the compiled file: %+v", lines)
	}
	if len(maps) != 2 {
		t.Fatalf("script maps = %+v", maps)
	}
	if maps[0].Script != "dist/cols.js" || !reflect.DeepEqual(maps[0].Sources, []string{"src/a.ts"}) || maps[0].Unmapped != "" {
		t.Errorf("columns map = %+v", maps[0])
	}
	missing := maps[1]
	if missing.Script != "dist/missing.js" || len(missing.Sources) != 0 || !strings.Contains(missing.Unmapped, "not-there.ts") || !strings.Contains(missing.Unmapped, "not on this machine") {
		t.Errorf("missing source map = %+v", missing)
	}
}
