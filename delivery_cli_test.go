package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/delivery"
)

func isolateCLIResultCache(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv(delivery.BudgetEnv, "")
}

func decodeCLIResult(t *testing.T, out string) map[string]any {
	t.Helper()
	var value map[string]any
	if err := json.Unmarshal([]byte(out), &value); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	return value
}

func TestCLIAnalyzeSummaryAndRetainedResult(t *testing.T) {
	isolateCLIResultCache(t)
	repo, err := filepath.Abs(filepath.Join("testdata", "waves"))
	if err != nil {
		t.Fatal(err)
	}
	out, errOut := runWith(t, "analyze", "--json", "--detail", "summary", repo)
	if errOut != "" {
		t.Fatalf("analyze wrote stderr: %s", errOut)
	}
	summary := decodeCLIResult(t, out)
	if summary["schema"] != "golang-anything/analyze-summary@1" {
		t.Fatalf("schema = %v", summary["schema"])
	}
	facts := summary["delivery"].(map[string]any)
	id, _ := facts["result_id"].(string)
	if len(id) != 64 {
		t.Fatalf("delivery = %+v", facts)
	}
	units, ok := summary["units"].([]any)
	if !ok || len(units) == 0 {
		t.Fatalf("summary units = %+v", summary["units"])
	}
	unitID := units[0].(map[string]any)["id"].(string)

	out, errOut = runWith(t, "result", id, "--pointer", "/units", "--limit", "1")
	if errOut != "" {
		t.Fatalf("result wrote stderr: %s", errOut)
	}
	page := decodeCLIResult(t, out)
	items := page["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["at"] != "/units/0" {
		t.Fatalf("page = %+v", page)
	}
	if page["next_offset"] == nil {
		t.Fatalf("first unit page has no next_offset: %+v", page)
	}

	out, errOut = runWith(t, "result", id, "--pointer", "/units", "--match", "id="+unitID)
	if errOut != "" {
		t.Fatalf("filtered result wrote stderr: %s", errOut)
	}
	page = decodeCLIResult(t, out)
	items = page["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["value"].(map[string]any)["id"] != unitID {
		t.Fatalf("filtered page = %+v", page)
	}
	if page["next_offset"] != nil {
		t.Fatalf("filtered page next_offset = %v", page["next_offset"])
	}
}

func TestCLIObligationsSummaryUsesDeliveryBudget(t *testing.T) {
	isolateCLIResultCache(t)
	repo, err := filepath.Abs(filepath.Join("testdata", "waves"))
	if err != nil {
		t.Fatal(err)
	}
	out, errOut := runWith(t, "obligations", "--json", "--detail", "summary", repo)
	if errOut != "" {
		t.Fatalf("obligations wrote stderr: %s", errOut)
	}
	summary := decodeCLIResult(t, out)
	if summary["schema"] != "golang-anything/obligations-summary@1" {
		t.Fatalf("schema = %v", summary["schema"])
	}
	facts := summary["delivery"].(map[string]any)
	if facts["complete"] != false {
		t.Fatalf("delivery = %+v", facts)
	}
	id, _ := facts["result_id"].(string)
	if len(id) != 64 {
		t.Fatalf("result id = %q", id)
	}
	out, errOut = runWith(t, "result", id, "--pointer", "/units", "--limit", "1")
	if errOut != "" {
		t.Fatalf("result wrote stderr: %s", errOut)
	}
	page := decodeCLIResult(t, out)
	if len(page["items"].([]any)) != 1 || page["total"] == nil {
		t.Fatalf("page = %+v", page)
	}
}

func TestCLIResultKeepsLegacyLocalFileBehavior(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "r.json"), []byte(`{"items":[{"x":1},{"x":2},{"x":3}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errOut := runWith(t, "result", "r", "--dir", dir, "--pointer", "/items", "--offset", "1", "--limit", "1")
	if errOut != "" {
		t.Fatalf("result wrote stderr: %s", errOut)
	}
	var items []any
	if err := json.Unmarshal([]byte(out), &items); err != nil {
		t.Fatalf("legacy output is not JSON: %v\n%s", err, out)
	}
	if len(items) != 1 || items[0].(map[string]any)["x"] != float64(2) {
		t.Fatalf("legacy slice = %+v", items)
	}
	out, errOut = runWith(t, "result", "r", "--dir", dir, "--pointer", "/items", "--limit", "0")
	if errOut != "" {
		t.Fatalf("result --limit 0 wrote stderr: %s", errOut)
	}
	var all []any
	if err := json.Unmarshal([]byte(out), &all); err != nil {
		t.Fatalf("legacy output is not JSON: %v\n%s", err, out)
	}
	if len(all) != 3 {
		t.Fatalf("legacy limit 0 should return every item: %+v", all)
	}
}
