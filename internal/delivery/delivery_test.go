package delivery

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/result"
)

func budgetOf(bytes int) Budget {
	return Budget{Bytes: intPtr(bytes), Source: "test"}
}

func mustMarshal(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func sameJSON(t *testing.T, a, b any) bool {
	t.Helper()
	return bytes.Equal(mustMarshal(t, a), mustMarshal(t, b))
}

func keepValue(t *testing.T, dir string, value any) string {
	t.Helper()
	kept, err := Retain(dir, mustMarshal(t, value))
	if err != nil {
		t.Fatal(err)
	}
	return kept.ID
}

func ledger(n int) map[string]any {
	obligations := make([]any, 0, n+2)
	for i := 0; i < n; i++ {
		obligations = append(obligations, map[string]any{
			"id": fmt.Sprintf("export:src/m%d.ts#f%d", i, i), "family": "export",
			"name": fmt.Sprintf("f%d", i), "site": fmt.Sprintf("src/m%d.ts:1", i),
			"unit": nil, "detail": nil,
		})
	}
	obligations = append(obligations,
		map[string]any{"id": "flag:--fast", "family": "flag", "name": "--fast", "site": "src/cli.ts:3", "unit": nil, "detail": nil},
		map[string]any{"id": "flag:--slow", "family": "flag", "name": "--slow", "site": "src/cli.ts:4", "unit": nil, "detail": nil},
	)
	return map[string]any{
		"schema": "rust-anything/obligations@1", "language": "ts", "shape": "cli",
		"families":    []any{map[string]any{"family": "export", "count": n}, map[string]any{"family": "flag", "count": 2}},
		"obligations": obligations, "unresolved": []any{},
	}
}

// The detail value is part of the CLI and MCP contract: an unknown value is a usage error with
// this exact sentence, not a silently complete or silently summary result.
func TestParseDetailRejectsUnknownValue(t *testing.T) {
	for _, value := range []string{"", "full", "AUTO", "auto "} {
		if _, err := ParseDetail(value); err == nil {
			t.Errorf("ParseDetail(%q) succeeded", value)
		} else if !strings.Contains(err.Error(), "`detail` must be auto, summary or complete") {
			t.Errorf("ParseDetail(%q) error = %v, want the stable usage sentence", value, err)
		}
	}
	for _, value := range []string{"auto", "summary", "complete"} {
		if got, err := ParseDetail(value); err != nil || string(got) != value {
			t.Errorf("ParseDetail(%q) = %q, %v", value, got, err)
		}
	}
}

func TestBudgetFromSeed(t *testing.T) {
	defaults := BudgetFromSeed(nil)
	if defaults.Bytes == nil || *defaults.Bytes != DefaultBudgetBytes || defaults.Source != "default" {
		t.Fatalf("nil seed = %+v", defaults)
	}
	empty := ""
	if got := BudgetFromSeed(&empty); got.Bytes == nil || *got.Bytes != DefaultBudgetBytes {
		t.Fatalf("empty seed = %+v", got)
	}
	spaces := " 4096 "
	if got := BudgetFromSeed(&spaces); got.Bytes == nil || *got.Bytes != 4096 || got.Source != BudgetEnv {
		t.Fatalf("4096 seed = %+v", got)
	}
	zero := "0"
	if got := BudgetFromSeed(&zero); got.Bytes != nil || !strings.Contains(got.Source, "off") {
		t.Fatalf("zero seed = %+v", got)
	}
	bad := "32k"
	if got := BudgetFromSeed(&bad); got.Bytes != nil || !strings.Contains(got.Source, "not a whole number") {
		t.Fatalf("bad seed = %+v", got)
	}
}

func TestFitsCompleteAndNothingKept(t *testing.T) {
	complete := ledger(3)
	dir := t.TempDir()
	got, err := deliver("obligations", complete, DetailAuto, budgetOf(DefaultBudgetBytes), func() (string, error) { return dir, nil })
	if err != nil {
		t.Fatal(err)
	}
	if !sameJSON(t, got, complete) {
		t.Fatalf("fits changed the result: %v", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("fits retained %d files", len(entries))
	}
}

func TestToolWithoutSummaryIsAlwaysComplete(t *testing.T) {
	big := map[string]any{"passed": true, "checks": make([]any, 1000)}
	complete := big
	got, err := deliver("gate", complete, DetailSummary, budgetOf(100), func() (string, error) {
		t.Fatal("a tool without a summary view asked for a cache")
		return "", nil
	})
	if err != nil || !sameJSON(t, got, complete) {
		t.Fatalf("got=%v err=%v", got, err)
	}
	if HasSummary("gate") || !HasSummary("analyze") || !HasSummary("obligations") {
		t.Fatal("summary tool set is wrong")
	}
}

func TestOversizedResultBecomesSummaryWithEveryFamily(t *testing.T) {
	complete := ledger(5000)
	dir := t.TempDir()
	got, err := deliver("obligations", complete, DetailAuto, budgetOf(8192), func() (string, error) { return dir, nil })
	if err != nil {
		t.Fatal(err)
	}
	view := got.(map[string]any)
	if len(mustMarshal(t, view)) > 8192 {
		t.Fatalf("summary is %d bytes", len(mustMarshal(t, view)))
	}
	if view["schema"] != "rust-anything/obligations-summary@1" {
		t.Fatalf("schema = %v", view["schema"])
	}
	facts := view["delivery"].(map[string]any)
	if facts["complete"] != false || jsonInt(facts["complete_bytes"]) != len(mustMarshal(t, complete)) {
		t.Fatalf("delivery facts = %+v", facts)
	}
	listed := view["obligations"].([]any)
	flags := 0
	for _, value := range listed {
		row := value.(map[string]any)
		if row["family"] == "flag" {
			flags++
		}
		at := row["at"].(string)
		originalValue, err := result.Pointer(complete, at)
		if err != nil {
			t.Fatal(err)
		}
		rowWithoutAt := cloneObject(t, row)
		delete(rowWithoutAt, "at")
		if !sameJSON(t, rowWithoutAt, originalValue) {
			t.Fatalf("row at %s does not match the complete result", at)
		}
	}
	if flags != 2 {
		t.Fatalf("summary listed %d flag rows, want every flag family row", flags)
	}
	foundOmitted := false
	for _, value := range facts["omitted"].([]any) {
		row := value.(map[string]any)
		if row["at"] == "/obligations" && jsonInt(row["total"]) == 5002 && jsonInt(row["listed"]) < 5002 {
			foundOmitted = true
		}
	}
	if !foundOmitted {
		t.Fatalf("omitted = %+v", facts["omitted"])
	}
	id := facts["result_id"].(string)
	kept, err := os.ReadFile(filepath.Join(dir, id+".json"))
	if err != nil || !bytes.Equal(kept, mustMarshal(t, complete)) {
		t.Fatalf("kept bytes differ: err=%v", err)
	}
	next := facts["next"].(map[string]any)
	arguments := next["arguments"].(map[string]any)
	if next["tool"] != "result" || arguments["pointer"] != "/obligations" || arguments["id"] != id {
		t.Fatalf("next = %+v", next)
	}
}

func cloneObject(t *testing.T, object map[string]any) map[string]any {
	t.Helper()
	decoded, err := decodeJSON(mustMarshal(t, object))
	if err != nil {
		t.Fatal(err)
	}
	return decoded.(map[string]any)
}

func TestCompleteNeverSummarizesAndSummaryAlwaysDoes(t *testing.T) {
	complete := ledger(5000)
	got, err := deliver("obligations", complete, DetailComplete, budgetOf(10), func() (string, error) {
		t.Fatal("complete asked for a cache")
		return "", nil
	})
	if err != nil || !sameJSON(t, got, complete) {
		t.Fatalf("complete=%v err=%v", got, err)
	}
	got, err = deliver("obligations", ledger(1), DetailSummary, budgetOf(DefaultBudgetBytes), func() (string, error) { return t.TempDir(), nil })
	if err != nil {
		t.Fatal(err)
	}
	view := got.(map[string]any)
	if view["schema"] != "rust-anything/obligations-summary@1" {
		t.Fatalf("schema = %v", view["schema"])
	}
	if !strings.Contains(view["delivery"].(map[string]any)["note"].(string), "asked for") {
		t.Fatalf("note = %v", view["delivery"].(map[string]any)["note"])
	}
}

func TestTinyBudgetGivesFactsOnly(t *testing.T) {
	got, err := deliver("obligations", ledger(500), DetailAuto, budgetOf(64), func() (string, error) { return t.TempDir(), nil })
	if err != nil {
		t.Fatal(err)
	}
	view := got.(map[string]any)
	if len(view) != 2 || view["delivery"].(map[string]any)["result_id"] == nil {
		t.Fatalf("facts-only = %+v", view)
	}
}

func TestRetentionFailureSaysHowToGetItWhole(t *testing.T) {
	got, err := deliver("obligations", ledger(5000), DetailAuto, budgetOf(8192), func() (string, error) {
		return "", fmt.Errorf("no cache here")
	})
	if err != nil {
		t.Fatal(err)
	}
	facts := got.(map[string]any)["delivery"].(map[string]any)
	if facts["result_id"] != nil || !strings.Contains(facts["retention_failure"].(string), "no cache here") {
		t.Fatalf("facts = %+v", facts)
	}
	if facts["rerun"].(map[string]any)["detail"] != "complete" {
		t.Fatalf("rerun = %+v", facts["rerun"])
	}
}

func TestAnalyzeUnitsAreCompactedStartHereFirst(t *testing.T) {
	unit := func(id string, priority int, status string) map[string]any {
		return map[string]any{
			"id": id, "package": "p", "files": []any{"a.ts", "b.ts"}, "loc": 10, "wave": 1,
			"readiness": 50, "status": status, "bridge": "napi-rs", "platforms": []any{},
			"risks":         []any{map[string]any{"kind": "regex-syntax", "weight": 6, "lines": []any{"a.ts:1"}}},
			"internal_deps": []any{}, "workspace_deps": []any{}, "external_deps": []any{},
			"direct_tests": 0, "fan_in": 0, "density": 0.0, "priority": priority,
			"exports": []any{map[string]any{"name": "f"}}, "bridgeable": 1, "parse_errors": false,
			"notes": []any{"why it is what it is"},
		}
	}
	complete := map[string]any{
		"schema": "rust-anything/analyze@1", "language": "ts", "summary": map[string]any{"units": 3},
		"packages":   []any{map[string]any{"name": "p", "units": []any{"low", "high", "start"}}},
		"units":      []any{unit("low", 1, "ready"), unit("high", 90, "ready"), unit("start", 5, "blocked")},
		"start_here": []any{"start"}, "dependencies": []any{},
	}
	got, omitted, err := summary("analyze", mustMarshal(t, complete), "rust-anything/analyze-summary@1", 50)
	if err != nil {
		t.Fatal(err)
	}
	view := got.(map[string]any)
	units := view["units"].([]any)
	ids := make([]string, 0, len(units))
	for _, value := range units {
		ids = append(ids, value.(map[string]any)["id"].(string))
	}
	if fmt.Sprint(ids) != "[start high low]" {
		t.Fatalf("unit order = %v", ids)
	}
	start := units[0].(map[string]any)
	if start["at"] != "/units/2" || jsonInt(start["file_count"]) != 2 || jsonInt(start["exports"]) != 1 {
		t.Fatalf("start row = %+v", start)
	}
	risk := start["risks"].([]any)[0].(map[string]any)
	if _, hasLines := risk["lines"]; hasLines || jsonInt(risk["count"]) != 1 {
		t.Fatalf("risk = %+v", risk)
	}
	if start["notes"].([]any)[0] != "why it is what it is" {
		t.Fatalf("blocked unit lost its notes: %+v", start)
	}
	if jsonInt(units[1].(map[string]any)["note_count"]) != 1 {
		t.Fatalf("ready unit kept notes instead of a count: %+v", units[1])
	}
	pkg := view["packages"].([]any)[0].(map[string]any)
	if jsonInt(pkg["unit_count"]) != 3 {
		t.Fatalf("package = %+v", pkg)
	}
	if _, hasUnits := pkg["units"]; hasUnits {
		t.Fatalf("package kept its full unit list: %+v", pkg)
	}
	if len(omitted) != 0 {
		t.Fatalf("omitted = %v", omitted)
	}
}

func TestSelectPreservesPointerSpaces(t *testing.T) {
	dir := t.TempDir()
	complete := map[string]any{
		"name": "ordinary", "name ": "trailing", " name": "leading", " ": "space", "": "empty",
	}
	id := keepValue(t, dir, complete)
	for pointer, expected := range map[string]string{
		"/name": "ordinary", "/name ": "trailing", "/ name": "leading", "/ ": "space", "/": "empty",
	} {
		got, err := SelectFrom(dir, Select{ID: id, Pointer: pointer}, budgetOf(DefaultBudgetBytes))
		if err != nil {
			t.Fatalf("%q: %v", pointer, err)
		}
		page := got.(map[string]any)
		if page["value"] != expected || page["pointer"] != pointer {
			t.Fatalf("%q = %+v", pointer, page)
		}
	}
	got, err := SelectFrom(dir, Select{ID: id}, budgetOf(DefaultBudgetBytes))
	if err != nil || !sameJSON(t, got.(map[string]any)["value"], complete) {
		t.Fatalf("whole = %v err=%v", got, err)
	}
	for _, pointer := range []string{" /name", "\t/name", " ", "name"} {
		if _, err := SelectFrom(dir, Select{ID: id, Pointer: pointer}, budgetOf(DefaultBudgetBytes)); err == nil ||
			!strings.HasPrefix(err.Error(), "`pointer` must be") {
			t.Fatalf("pointer %q err = %v", pointer, err)
		}
	}
	if _, err := SelectFrom(dir, Select{ID: id, Pointer: "/name  "}, budgetOf(DefaultBudgetBytes)); err == nil ||
		!strings.Contains(err.Error(), "is not in the result") {
		t.Fatalf("missing pointer err = %v", err)
	}
}

func TestSelectPagesJoinIntoLedger(t *testing.T) {
	dir := t.TempDir()
	complete := ledger(2000)
	id := keepValue(t, dir, complete)
	offset := 0
	var joined []any
	calls := 0
	for {
		got, err := SelectFrom(dir, Select{ID: id, Pointer: "/obligations", Offset: offset}, budgetOf(4096))
		if err != nil {
			t.Fatal(err)
		}
		page := got.(map[string]any)
		if size := len(mustMarshal(t, page)); size > 4096 {
			t.Fatalf("page is %d bytes", size)
		}
		for _, value := range page["items"].([]any) {
			entry := value.(map[string]any)
			original, err := result.Pointer(complete, entry["at"].(string))
			if err != nil {
				t.Fatal(err)
			}
			if !sameJSON(t, entry["value"], original) {
				t.Fatalf("page item at %s differs", entry["at"])
			}
			joined = append(joined, entry["value"])
		}
		calls++
		if page["next_offset"] == nil {
			break
		}
		offset = jsonInt(page["next_offset"])
	}
	if calls <= 1 {
		t.Fatalf("pages = %d, want more than one", calls)
	}
	if !sameJSON(t, joined, complete["obligations"]) {
		t.Fatal("joined pages do not equal the original list")
	}
}

func TestSelectBudgetCountsEscapedPointerAndFilter(t *testing.T) {
	dir := t.TempDir()
	for _, wideKey := range []bool{false, true} {
		key, tag := "rows", strings.Repeat("é\n", 350)
		if wideKey {
			key, tag = strings.Repeat("~/\"", 230), "yes"
		}
		items := []any{
			map[string]any{"tag": "skip"},
			map[string]any{"tag": tag, "i": 1},
			map[string]any{"tag": "skip"},
			map[string]any{"tag": tag, "i": 3},
			map[string]any{"tag": tag, "i": 4},
		}
		original := map[string]any{key: items}
		id := keepValue(t, dir, original)
		pointer := "/" + escapePointer(key)
		match, err := ParseMatch("tag=" + string(mustMarshal(t, tag)))
		if err != nil {
			t.Fatal(err)
		}
		for offset, index := range []int{1, 3, 4} {
			page, err := SelectFrom(dir, Select{ID: id, Pointer: pointer, Matches: []Match{match}, Offset: offset}, budgetOf(4096))
			if err != nil {
				t.Fatal(err)
			}
			got := page.(map[string]any)
			if size := len(mustMarshal(t, got)); size > 4096 {
				t.Fatalf("wide=%v offset=%d page is %d bytes", wideKey, offset, size)
			}
			if jsonInt(got["total"]) != 3 || jsonInt(got["listed"]) != 1 {
				t.Fatalf("wide=%v page = %+v", wideKey, got)
			}
			entry := got["items"].([]any)[0].(map[string]any)
			if jsonInt(entry["value"].(map[string]any)["i"]) != index || entry["at"] != fmt.Sprintf("%s/%d", pointer, index) {
				t.Fatalf("wide=%v entry = %+v", wideKey, entry)
			}
			if offset < 2 {
				if jsonInt(got["next_offset"]) != offset+1 {
					t.Fatalf("wide=%v next = %v", wideKey, got["next_offset"])
				}
			} else if got["next_offset"] != nil {
				t.Fatalf("wide=%v last next = %v", wideKey, got["next_offset"])
			}
		}
	}
}

func TestRetainRepairsSameLengthCorruption(t *testing.T) {
	dir := t.TempDir()
	text := []byte(`{"count":1}`)
	first, err := Retain(dir, text)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(first.Path, []byte(`{"count":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	again, err := Retain(dir, text)
	if err != nil || again.ID != first.ID {
		t.Fatalf("again=%+v err=%v", again, err)
	}
	if raw, err := os.ReadFile(again.Path); err != nil || !bytes.Equal(raw, text) {
		t.Fatalf("kept bytes = %q err=%v", raw, err)
	}
}

func TestSelectFiltersListFields(t *testing.T) {
	dir := t.TempDir()
	id := keepValue(t, dir, ledger(500))
	match, err := ParseMatch("family=flag")
	if err != nil {
		t.Fatal(err)
	}
	got, err := SelectFrom(dir, Select{ID: id, Pointer: "/obligations", Matches: []Match{match}}, budgetOf(DefaultBudgetBytes))
	if err != nil {
		t.Fatal(err)
	}
	page := got.(map[string]any)
	if jsonInt(page["total"]) != 2 || page["next_offset"] != nil {
		t.Fatalf("page = %+v", page)
	}
	items := page["items"].([]any)
	if items[0].(map[string]any)["at"] != "/obligations/500" || items[1].(map[string]any)["value"].(map[string]any)["name"] != "--slow" {
		t.Fatalf("items = %+v", items)
	}
	if page["match"].(map[string]any)["family"] != "flag" {
		t.Fatalf("match echo = %+v", page["match"])
	}
}

func TestSelectOutlinesLargeObjectAndReturnsSmallParts(t *testing.T) {
	dir := t.TempDir()
	complete := ledger(2000)
	id := keepValue(t, dir, complete)
	got, err := SelectFrom(dir, Select{ID: id}, budgetOf(4096))
	if err != nil {
		t.Fatal(err)
	}
	page := got.(map[string]any)
	foundKey := false
	for _, value := range page["outline"].([]any) {
		if value.(map[string]any)["key"] == "obligations" {
			foundKey = true
		}
	}
	if !foundKey {
		t.Fatalf("outline = %+v", page)
	}
	got, err = SelectFrom(dir, Select{ID: id, Pointer: "/families"}, budgetOf(4096))
	if err != nil {
		t.Fatal(err)
	}
	if got.(map[string]any)["items"].([]any)[1].(map[string]any)["value"].(map[string]any)["family"] != "flag" {
		t.Fatalf("/families = %+v", got)
	}
	got, err = SelectFrom(dir, Select{ID: id, Pointer: "/obligations/2000"}, budgetOf(4096))
	if err != nil || got.(map[string]any)["value"].(map[string]any)["name"] != "--fast" {
		t.Fatalf("row = %+v err=%v", got, err)
	}
}

func TestSelectRefusesBadMissingAndEdited(t *testing.T) {
	dir := t.TempDir()
	budget := budgetOf(DefaultBudgetBytes)
	if _, err := SelectFrom(dir, Select{ID: "../../etc/passwd"}, budget); err == nil ||
		!strings.HasPrefix(err.Error(), "`id` must be") {
		t.Fatalf("bad id err = %v", err)
	}
	if _, err := SelectFrom(dir, Select{ID: strings.Repeat("a", 64)}, budget); err == nil ||
		!strings.HasPrefix(err.Error(), "no kept result") {
		t.Fatalf("missing id err = %v", err)
	}
	id := keepValue(t, dir, ledger(3))
	if err := os.WriteFile(filepath.Join(dir, id+".json"), []byte(`{"edited":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := SelectFrom(dir, Select{ID: id}, budget); err == nil || !strings.Contains(err.Error(), "was changed") {
		t.Fatalf("edited err = %v", err)
	}
}

func TestSelectSaysWherePointerStopsMatching(t *testing.T) {
	dir := t.TempDir()
	id := keepValue(t, dir, ledger(3))
	_, err := SelectFrom(dir, Select{ID: id, Pointer: "/obligations/99"}, budgetOf(DefaultBudgetBytes))
	if err == nil || !strings.Contains(err.Error(), "/obligations is a list of 5 items") {
		t.Fatalf("err = %v", err)
	}
}

func TestRetainReplacesPlantedLinkAndKeepsPrivateDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink and Unix mode cases")
	}
	dir := t.TempDir()
	outside := filepath.Join(filepath.Dir(dir), "delivery-outside-"+fmt.Sprint(os.Getpid()))
	if err := os.WriteFile(outside, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(outside)
	text := mustMarshal(t, ledger(2))
	id := sha256Hex(text)
	if err := os.Symlink(outside, filepath.Join(dir, id+".json")); err != nil {
		t.Fatal(err)
	}
	kept, err := Retain(dir, text)
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(outside); err != nil || string(raw) != "keep me" {
		t.Fatalf("outside changed: %q err=%v", raw, err)
	}
	info, err := os.Lstat(kept.Path)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("kept path is not a regular file: %+v err=%v", info, err)
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm()&0o777 != 0o700 {
		t.Fatalf("results dir mode = %v err=%v", info.Mode().Perm(), err)
	}
	linkDir := dir + ".link"
	if err := os.Symlink(dir, linkDir); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(linkDir)
	if err := privateDir(linkDir); err == nil || !strings.Contains(err.Error(), "not a folder") {
		t.Fatalf("symlink dir err = %v", err)
	}
}

func TestPruneOldResultsKeepsNewOne(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, strings.Repeat("b", 64)+".json")
	if err := os.WriteFile(old, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().Add(-KeepFor - time.Minute)
	if err := os.Chtimes(old, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	id := keepValue(t, dir, ledger(1))
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old file still exists: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, id+".json")); err != nil {
		t.Fatalf("new file missing: %v", err)
	}
}

func TestObjectOutlinePagesLongPointers(t *testing.T) {
	dir := t.TempDir()
	key := strings.Repeat("k", 1500)
	id := keepValue(t, dir, map[string]any{key: map[string]any{"a": strings.Repeat("x", 3000), "b": 2, "c": 3}})
	sel := Select{ID: id, Pointer: "/" + key}
	for i, want := range []string{"a", "b", "c"} {
		got, err := SelectFrom(dir, sel, budgetOf(4096))
		if err != nil {
			t.Fatal(err)
		}
		page := got.(map[string]any)
		if size := len(mustMarshal(t, page)); size > 4096 {
			t.Fatalf("page is %d bytes", size)
		}
		if page["outline"].([]any)[0].(map[string]any)["key"] != want {
			t.Fatalf("outline = %+v", page["outline"])
		}
		if i < 2 {
			if jsonInt(page["next_offset"]) != i+1 {
				t.Fatalf("next = %v", page["next_offset"])
			}
		} else if page["next_offset"] != nil {
			t.Fatalf("last next = %v", page["next_offset"])
		}
		sel.Offset++
	}
}

func TestLongPointerOutlineCountsAgainstBudget(t *testing.T) {
	dir := t.TempDir()
	key := strings.Repeat("k", 1500)
	id := keepValue(t, dir, map[string]any{key: map[string]any{"payload": strings.Repeat("x", 2500)}})
	got, err := SelectFrom(dir, Select{ID: id, Pointer: "/" + key}, budgetOf(4096))
	if err != nil {
		t.Fatal(err)
	}
	page := got.(map[string]any)
	if size := len(mustMarshal(t, page)); size > 4096 {
		t.Fatalf("page is %d bytes", size)
	}
	if _, ok := page["outline"].([]any); !ok {
		t.Fatalf("page = %+v", page)
	}
}

func TestOversizedFirstItemBecomesOutline(t *testing.T) {
	dir := t.TempDir()
	id := keepValue(t, dir, map[string]any{"items": []any{
		map[string]any{"blob": strings.Repeat("x", 3000)},
	}})
	got, err := SelectFrom(dir, Select{ID: id, Pointer: "/items"}, budgetOf(1024))
	if err != nil {
		t.Fatal(err)
	}
	page := got.(map[string]any)
	if size := len(mustMarshal(t, page)); size > 1024 {
		t.Fatalf("page is %d bytes", size)
	}
	item := page["items"].([]any)[0].(map[string]any)
	if _, hasOutline := item["outline"]; !hasOutline {
		t.Fatalf("item = %+v", item)
	}
	if jsonInt(page["listed"]) != 1 || page["next_offset"] != nil {
		t.Fatalf("page metadata = %+v", page)
	}
}
