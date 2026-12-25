package profile

import (
	"encoding/json"
	"math"
	"net/url"
	"path/filepath"
	"runtime"
	"testing"
)

// nodeFrameJSON builds a V8 callFrame node with one-based line, hit count and child ids.
func nodeFrameJSON(id int, name, url string, line, hits int, children ...int) map[string]any {
	return map[string]any{
		"id":        id,
		"hitCount":  hits,
		"children":  children,
		"callFrame": map[string]any{"functionName": name, "url": url, "lineNumber": line - 1},
	}
}

func nodeProfileFromJSON(t *testing.T, nodes []map[string]any, samples []int, durationMS float64) nodeCPUProfile {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"nodes": nodes, "samples": samples, "startTime": 0, "endTime": durationMS * 1000,
	})
	if err != nil {
		t.Fatal(err)
	}
	var prof nodeCPUProfile
	if err := json.Unmarshal(raw, &prof); err != nil {
		t.Fatal(err)
	}
	return prof
}

func hotByFunction(t *testing.T, hot []Hot, function string) Hot {
	t.Helper()
	for _, h := range hot {
		if h.Function == function {
			return h
		}
	}
	t.Fatalf("no %q row in %+v", function, hot)
	return Hot{}
}

func near(got, want float64) bool { return math.Abs(got-want) < 1e-9 }

func TestNodeCallGraphReportsInclusiveTimeAndNamedCallers(t *testing.T) {
	root := t.TempDir()
	file := "file://" + filepath.ToSlash(filepath.Join(root, "src", "search.ts"))
	nodes := []map[string]any{
		nodeFrameJSON(1, "(root)", "", 1, 0, 2),
		nodeFrameJSON(2, "matched", file, 9, 1, 3),
		nodeFrameJSON(3, "", file, 10, 1, 4),
		nodeFrameJSON(4, "fuzzyScore", file, 2, 5, 5),
		nodeFrameJSON(5, "fuzzyScore", file, 2, 3),
	}
	// One sample per millisecond; recursion is a second node at the same source line.
	samples := []int{2, 3, 4, 4, 4, 4, 4, 5, 5, 5}
	hot, total, _, childPct := summariseMappedDetail(nodeProfileFromJSON(t, nodes, samples, 10), root)
	if total != 10 || childPct != 0 {
		t.Fatalf("total=%d childPct=%v", total, childPct)
	}
	fuzzy := hotByFunction(t, hot, "fuzzyScore")
	if !near(fuzzy.SelfMS, 8) || !near(fuzzy.TotalMS, 8) || !near(fuzzy.Share, 80) || !near(fuzzy.TotalPct, 80) {
		t.Fatalf("recursive fuzzyScore = %+v", fuzzy)
	}
	if len(fuzzy.Callers) != 1 || fuzzy.Callers[0].Function != "matched" || !near(fuzzy.Callers[0].TotalMS, 8) {
		t.Fatalf("fuzzyScore callers = %+v; the unnamed callback and the recursion must be skipped", fuzzy.Callers)
	}
	matched := hotByFunction(t, hot, "matched")
	if !near(matched.SelfMS, 1) || !near(matched.TotalMS, 10) || !near(matched.TotalPct, 100) || len(matched.Callers) != 0 {
		t.Fatalf("matched = %+v", matched)
	}
	callback := hotByFunction(t, hot, "(top level)")
	if callback.Line != 10 || !near(callback.TotalMS, 9) || len(callback.Callers) != 1 ||
		!near(callback.Callers[0].TotalMS, 9) || callback.Callers[0].Function != "matched" {
		t.Fatalf("callback = %+v", callback)
	}
	for _, h := range hot {
		if h.Function == "fuzzyScore" {
			for _, c := range h.Callers {
				if c.Function == "fuzzyScore" {
					t.Fatalf("recursion created a self caller: %+v", h.Callers)
				}
			}
		}
	}
}

func TestNodeCallGraphAttributesBlockingChildWaits(t *testing.T) {
	root := t.TempDir()
	writeProfileFixture(t, filepath.Join(root, "lib.js"), "// fixture\n")
	file := "file://" + filepath.ToSlash(filepath.Join(root, "lib.js"))
	cp := "node:child_process"
	// main -> runAll -> anonymous callback -> execSync -> spawnSync (6 ms waiting);
	// main -> crunch (3 ms CPU); main -> spawn (async, only its 1 ms startup is sampled).
	nodes := []map[string]any{
		nodeFrameJSON(1, "(root)", "", 1, 0, 2),
		nodeFrameJSON(2, "main", file, 1, 0, 3, 6, 7),
		nodeFrameJSON(3, "runAll", file, 3, 0, 4),
		nodeFrameJSON(4, "", file, 4, 0, 8),
		nodeFrameJSON(8, "execSync", cp, 945, 0, 5),
		nodeFrameJSON(5, "spawnSync", cp, 823, 6),
		nodeFrameJSON(6, "crunch", file, 11, 3),
		nodeFrameJSON(7, "spawn", cp, 700, 1),
	}
	samples := []int{5, 5, 5, 5, 5, 5, 6, 6, 6, 7}
	hot, _, _, reportPct := summariseMappedDetail(nodeProfileFromJSON(t, nodes, samples, 10), root)
	if !near(reportPct, 60) {
		t.Fatalf("report child_pct = %v, want 60", reportPct)
	}
	runAll := hotByFunction(t, hot, "runAll")
	if !near(runAll.TotalMS, 6) || runAll.ChildPct == nil || !near(*runAll.ChildPct, 100) {
		t.Fatalf("runAll = %+v, want 6 ms and 100%% child wait", runAll)
	}
	if len(runAll.Callers) != 1 || runAll.Callers[0].Function != "main" || !near(runAll.Callers[0].TotalMS, 6) {
		t.Fatalf("runAll callers = %+v", runAll.Callers)
	}
	main := hotByFunction(t, hot, "main")
	if !near(main.TotalMS, 10) || main.ChildPct == nil || !near(*main.ChildPct, 60) {
		t.Fatalf("main = %+v, want the wait inside its inclusive time but only its own subtree's waits (60%%)", main)
	}
	crunch := hotByFunction(t, hot, "crunch")
	if crunch.ChildPct != nil || !near(crunch.TotalMS, 3) {
		t.Fatalf("crunch = %+v, want no child wait", crunch)
	}
	callback := hotByFunction(t, hot, "(top level)")
	if !near(callback.TotalMS, 6) || !near(callback.SelfMS, 0) || callback.ChildPct == nil || !near(*callback.ChildPct, 100) {
		t.Fatalf("callback = %+v; a callback owns no spawn but still waits under runAll", callback)
	}
	if len(callback.Callers) != 1 || callback.Callers[0].Function != "runAll" {
		t.Fatalf("callback callers = %+v", callback.Callers)
	}
	for _, h := range hot {
		if h.Function == "execSync" || h.Function == "spawnSync" {
			t.Fatalf("runtime child-process frame became a user row: %+v", h)
		}
	}
}

func TestNodeCallGraphCountsUnownedChildWaitInRunShareOnly(t *testing.T) {
	root := t.TempDir()
	writeProfileFixture(t, filepath.Join(root, "lib.js"), "// fixture\n")
	file := "file://" + filepath.ToSlash(filepath.Join(root, "lib.js"))
	nodes := []map[string]any{
		nodeFrameJSON(1, "(root)", "", 1, 0, 2, 3),
		nodeFrameJSON(2, "main", file, 1, 2),
		nodeFrameJSON(3, "execFileSync", "node:child_process", 10, 0, 4),
		nodeFrameJSON(4, "spawnSync", "node:child_process", 11, 8),
	}
	samples := []int{2, 2, 4, 4, 4, 4, 4, 4, 4, 4}
	hot, _, _, reportPct := summariseMappedDetail(nodeProfileFromJSON(t, nodes, samples, 10), root)
	if !near(reportPct, 80) {
		t.Fatalf("report child_pct = %v, want 80 for the unowned wait", reportPct)
	}
	if len(hot) != 1 || hot[0].Function != "main" || hot[0].ChildPct != nil || !near(hot[0].TotalMS, 2) {
		t.Fatalf("hot = %+v; an unowned wait must not be attributed to an unrelated function", hot)
	}
}

func TestNodeCallGraphPlacesMappedFramesBeforeCallerAttribution(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture uses POSIX file URLs")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeProfileFixture(t, filepath.Join(root, "dist", "bundle.js"), "function f() {}\nfunction g() {}\n//# sourceMappingURL=bundle.js.map\n")
	// Line 1 maps to src/a.ts line 1, line 2 to src/a.ts line 2.
	writeProfileFixture(t, filepath.Join(root, "dist", "bundle.js.map"), `{"version":3,"sources":["../src/a.ts"],"mappings":"AAAA;AACA"}`)
	writeProfileFixture(t, filepath.Join(root, "src", "a.ts"), "export function f() {}\nexport function g() {}\n")
	url := "file://" + filepath.ToSlash(filepath.Join(root, "dist", "bundle.js"))
	nodes := []map[string]any{
		nodeFrameJSON(1, "f", url, 1, 0, 2),
		nodeFrameJSON(2, "g", url, 2, 2),
	}
	hot, _, maps, _ := summariseMappedDetail(nodeProfileFromJSON(t, nodes, []int{2, 2}, 2), root)
	g := hotByFunction(t, hot, "g")
	if g.File != "src/a.ts" || g.Line != 2 || len(g.Callers) != 1 {
		t.Fatalf("g = %+v", g)
	}
	caller := g.Callers[0]
	if caller.Function != "f" || caller.File != "src/a.ts" || caller.Line != 1 || !near(caller.TotalMS, 2) {
		t.Fatalf("mapped caller = %+v", caller)
	}
	if len(maps) != 1 || maps[0].Script != "dist/bundle.js" || len(maps[0].Sources) != 1 || maps[0].Sources[0] != "src/a.ts" {
		t.Fatalf("source maps = %+v", maps)
	}
}

func TestNodeCallGraphReportsChildWaitSites(t *testing.T) {
	root := t.TempDir()
	writeProfileFixture(t, filepath.Join(root, "lib.js"), "// fixture\n")
	file := "file://" + filepath.ToSlash(filepath.Join(root, "lib.js"))
	cp := "node:child_process"
	nodes := []map[string]any{
		nodeFrameJSON(1, "(root)", "", 1, 0, 2),
		nodeFrameJSON(2, "main", file, 1, 0, 3, 6),
		nodeFrameJSON(3, "runAll", file, 3, 0, 8),
		nodeFrameJSON(8, "execSync", cp, 945, 0, 5),
		nodeFrameJSON(5, "spawnSync", cp, 823, 6),
		nodeFrameJSON(6, "crunch", file, 11, 4),
	}
	samples := []int{5, 5, 5, 5, 5, 5, 6, 6, 6, 6}
	_, _, _, reportPct, sites := summariseMappedDetails(nodeProfileFromJSON(t, nodes, samples, 10), root)
	if !near(reportPct, 60) || len(sites) != 1 {
		t.Fatalf("child pct/sites = %v / %+v", reportPct, sites)
	}
	site := sites[0]
	if site.Function != "runAll" || site.File != "lib.js" || site.Line != 3 || !near(site.MS, 6) || !near(site.Share, 60) || site.Command != "" {
		t.Fatalf("child site = %+v", site)
	}
	rep := Report{ChildPct: reportPct, ChildProcesses: sites}
	if got, want := rep.ChildSummary(), "60% of the run waits on child processes (from `runAll` at `lib.js:3`)."; got != want {
		t.Fatalf("summary = %q, want %q", got, want)
	}
}

func TestNodeCallGraphNamesChildProcessCallSite(t *testing.T) {
	root := t.TempDir()
	writeProfileFixture(t, filepath.Join(root, "lib.js"), `import { execSync } from "node:child_process";
export function runAll(xs) {
  return xs.map((x) => execSync(`+"`sleep ${x}`"+`));
}
`)
	file := "file://" + filepath.ToSlash(filepath.Join(root, "lib.js"))
	cp := "node:child_process"
	nodes := []map[string]any{
		nodeFrameJSON(1, "(root)", "", 1, 0, 2),
		nodeFrameJSON(2, "runAll", file, 2, 0, 3),
		nodeFrameJSON(3, "", file, 3, 0, 4),
		nodeFrameJSON(4, "execSync", cp, 1, 0, 5),
		nodeFrameJSON(5, "spawnSync", cp, 2, 8),
	}
	samples := []int{5, 5, 5, 5, 5, 5, 5, 5, 5, 5}
	_, _, _, reportPct, sites := summariseMappedDetails(nodeProfileFromJSON(t, nodes, samples, 10), root)
	if !near(reportPct, 80) || len(sites) != 1 {
		t.Fatalf("child pct/sites = %v / %+v", reportPct, sites)
	}
	site := sites[0]
	if site.Function != "runAll" || site.File != "lib.js" || site.Line != 3 || site.Command != "sleep" ||
		!near(site.MS, 8) || !near(site.Share, 80) {
		t.Fatalf("child site = %+v", site)
	}
	rep := Report{ChildPct: reportPct, ChildProcesses: sites}
	if got, want := rep.ChildSummary(), "80% of the run waits on child processes (`sleep` from `lib.js:3`)."; got != want {
		t.Fatalf("summary = %q, want %q", got, want)
	}
}

func TestNodeCallGraphFallsBackToFunctionLineForMixedPrograms(t *testing.T) {
	root := t.TempDir()
	writeProfileFixture(t, filepath.Join(root, "lib.js"), `export function mixed() {
  execSync("make");
  execSync("git status");
}
`)
	file := "file://" + filepath.ToSlash(filepath.Join(root, "lib.js"))
	cp := "node:child_process"
	nodes := []map[string]any{
		nodeFrameJSON(1, "(root)", "", 1, 0, 2),
		nodeFrameJSON(2, "mixed", file, 1, 0, 3, 5),
		nodeFrameJSON(3, "execSync", cp, 1, 0, 4),
		nodeFrameJSON(4, "spawnSync", cp, 2, 3),
		nodeFrameJSON(5, "execSync", cp, 1, 0, 6),
		nodeFrameJSON(6, "spawnSync", cp, 2, 3),
	}
	samples := []int{4, 4, 4, 6, 6, 6, 2, 2, 2, 2}
	_, _, _, reportPct, sites := summariseMappedDetails(nodeProfileFromJSON(t, nodes, samples, 10), root)
	if !near(reportPct, 60) || len(sites) != 1 {
		t.Fatalf("child pct/sites = %v / %+v", reportPct, sites)
	}
	site := sites[0]
	if site.Function != "mixed" || site.Line != 1 || site.Command != "" {
		t.Fatalf("mixed-program site = %+v; different programs must keep the function line and no command", site)
	}
}

func TestNodeCallGraphDecodesEncodedFileURLs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture uses POSIX file URLs")
	}
	root := t.TempDir()
	relative := "work area/step#one%.mjs"
	writeProfileFixture(t, filepath.Join(root, filepath.FromSlash(relative)), "export function hot() {}\n")
	encoded := (&url.URL{Scheme: "file", Path: filepath.Join(root, filepath.FromSlash(relative))}).String()
	nodes := []map[string]any{nodeFrameJSON(1, "hot", encoded, 1, 1)}
	hot, total, _, _ := summariseMappedDetail(nodeProfileFromJSON(t, nodes, []int{1}, 1), root)
	if total != 1 || len(hot) != 1 || hot[0].Function != "hot" || hot[0].File != relative || hot[0].Line != 1 {
		t.Fatalf("hot = %+v, total = %d; encoded local file URL was not decoded", hot, total)
	}
}

func TestNodeCallGraphUsesHitCountsWhenSamplesAreAbsent(t *testing.T) {
	root := t.TempDir()
	nodes := []map[string]any{
		nodeFrameJSON(1, "(root)", "", 1, 0, 2),
		nodeFrameJSON(2, "hot", filepath.ToSlash(filepath.Join(root, "src", "hot.ts")), 1, 4),
	}
	hot, total, _, childPct := summariseMappedDetail(nodeProfileFromJSON(t, nodes, nil, 10), root)
	if total != 1 || childPct != 0 || len(hot) != 1 {
		t.Fatalf("hot/total/childPct = %+v/%d/%v", hot, total, childPct)
	}
	// With no samples, upstream treats the profile as one sampling unit: hitCount 4 over a 10 ms
	// run is 40 ms, exactly as merge_cpuprofile_mapped computes it.
	if !near(hot[0].SelfMS, 40) || !near(hot[0].TotalMS, 40) || !near(hot[0].TotalPct, 400) {
		t.Fatalf("hit-only hot row = %+v", hot[0])
	}
}
