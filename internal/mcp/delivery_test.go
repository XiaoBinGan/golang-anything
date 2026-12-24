//go:build cgo

package mcp

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/delivery"
)

func isolateResultCache(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv(delivery.BudgetEnv, "")
}

func analyzeRepo(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("..", "..", "testdata", "waves"))
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

func TestAnalyzeSummaryIsCompactAndResultRetrievesAFilteredList(t *testing.T) {
	isolateResultCache(t)
	repo := analyzeRepo(t)
	replies := run(t, frame(t, 1, "tools/call", map[string]any{
		"name": "analyze", "arguments": map[string]any{"repo": repo, "detail": "summary"},
	}))
	result := resultAt(t, replies, 0)
	if result["isError"] == true {
		t.Fatalf("analyze failed: %+v", result)
	}
	summary, ok := result["structuredContent"].(map[string]any)
	if !ok {
		t.Fatalf("analyze has no structured content: %+v", result)
	}
	if summary["schema"] != "golang-anything/analyze-summary@1" {
		t.Fatalf("schema = %v", summary["schema"])
	}
	units, ok := summary["units"].([]any)
	if !ok || len(units) == 0 {
		t.Fatalf("summary units = %+v", summary["units"])
	}
	text := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if strings.Contains(text, "\n") {
		t.Fatalf("budgeted analyze text is not compact JSON: %q", text[:min(len(text), 120)])
	}
	if len(text) > delivery.DefaultBudgetBytes {
		t.Fatalf("summary text is %d bytes", len(text))
	}
	facts := summary["delivery"].(map[string]any)
	id, _ := facts["result_id"].(string)
	if len(id) != 64 {
		t.Fatalf("delivery facts have no result id: %+v", facts)
	}
	unitID := units[0].(map[string]any)["id"].(string)

	replies = run(t, frame(t, 2, "tools/call", map[string]any{
		"name": "result",
		"arguments": map[string]any{
			"id": id, "pointer": "/units", "match": map[string]any{"id": unitID},
		},
	}))
	page := resultAt(t, replies, 0)["structuredContent"].(map[string]any)
	if page["id"] != id || page["pointer"] != "/units" {
		t.Fatalf("page = %+v", page)
	}
	items := page["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("filtered items = %+v", items)
	}
	entry := items[0].(map[string]any)
	if entry["value"].(map[string]any)["id"] != unitID {
		t.Fatalf("filtered value = %+v", entry)
	}
	if page["next_offset"] != nil {
		t.Fatalf("single filtered item has next_offset = %v", page["next_offset"])
	}
}

func TestAnalyzeAutoBudgetKeepsCompleteAndResultPagesIt(t *testing.T) {
	isolateResultCache(t)
	t.Setenv(delivery.BudgetEnv, "1")
	repo := analyzeRepo(t)
	replies := run(t, frame(t, 1, "tools/call", map[string]any{
		"name": "analyze", "arguments": map[string]any{"repo": repo},
	}))
	result := resultAt(t, replies, 0)
	summary, ok := result["structuredContent"].(map[string]any)
	if !ok {
		t.Fatalf("budgeted analyze has no structured content: %+v", result)
	}
	facts, ok := summary["delivery"].(map[string]any)
	if !ok || facts["complete"] != false {
		t.Fatalf("summary = %+v", summary)
	}
	id, _ := facts["result_id"].(string)
	if len(id) != 64 {
		t.Fatalf("result id = %q; summary = %+v", id, summary)
	}
	if len(summary) != 2 {
		t.Fatalf("a 1-byte budget should leave only schema and delivery facts: %+v", summary)
	}

	replies = run(t, frame(t, 2, "tools/call", map[string]any{
		"name": "result", "arguments": map[string]any{"id": id, "pointer": "/units", "limit": 1},
	}))
	page := resultAt(t, replies, 0)["structuredContent"].(map[string]any)
	if len(page["items"].([]any)) != 1 || page["total"] == nil {
		t.Fatalf("page = %+v", page)
	}
}

func TestResultRejectsUnsafeIDAsInvalidArguments(t *testing.T) {
	isolateResultCache(t)
	replies := run(t, frame(t, 1, "tools/call", map[string]any{
		"name": "result", "arguments": map[string]any{"id": "../secret"},
	}))
	result := resultAt(t, replies, 0)
	if result["isError"] != true {
		t.Fatalf("result accepted an unsafe id: %+v", result)
	}
	structured := result["structuredContent"].(map[string]any)
	if structured["code"] != "invalid_arguments" {
		t.Fatalf("code = %v; result = %+v", structured["code"], result)
	}
}

func TestResultSchemaIsAdvertised(t *testing.T) {
	spec, ok := toolNamed("result")
	if !ok {
		t.Fatal("result tool is missing from tools/list")
	}
	props := spec.InputSchema["properties"].(map[string]any)
	for _, field := range []string{"id", "pointer", "match", "offset", "limit"} {
		if props[field] == nil {
			t.Errorf("result schema omits %s", field)
		}
	}
	analyze, _ := toolNamed("analyze")
	detail := analyze.InputSchema["properties"].(map[string]any)["detail"].(map[string]any)
	if detail["type"] != "string" || fmt.Sprint(detail["enum"]) != "[auto summary complete]" {
		t.Errorf("analyze.detail schema = %+v", detail)
	}
}

func TestObligationsToolSummarizesLedgerAndResultRetrievesIt(t *testing.T) {
	isolateResultCache(t)
	repo := analyzeRepo(t)
	replies := run(t, frame(t, 1, "tools/call", map[string]any{
		"name": "obligations", "arguments": map[string]any{"repo": repo, "detail": "summary"},
	}))
	result := resultAt(t, replies, 0)
	if result["isError"] == true {
		t.Fatalf("obligations failed: %+v", result)
	}
	summary, ok := result["structuredContent"].(map[string]any)
	if !ok {
		t.Fatalf("obligations has no structured content: %+v", result)
	}
	if summary["schema"] != "golang-anything/obligations-summary@1" {
		t.Fatalf("schema = %v; summary = %+v", summary["schema"], summary)
	}
	if summary["language"] == nil || summary["families"] == nil {
		t.Fatalf("summary lost the ledger's shape: %+v", summary)
	}
	text := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if strings.Contains(text, "\n") {
		t.Fatalf("budgeted obligations text is not compact JSON: %q", text[:min(len(text), 120)])
	}
	if len(text) > delivery.DefaultBudgetBytes {
		t.Fatalf("summary text is %d bytes", len(text))
	}
	facts := summary["delivery"].(map[string]any)
	if facts["complete"] != false {
		t.Fatalf("delivery = %+v", facts)
	}
	id, _ := facts["result_id"].(string)
	if len(id) != 64 {
		t.Fatalf("delivery facts have no result id: %+v", facts)
	}

	replies = run(t, frame(t, 2, "tools/call", map[string]any{
		"name": "result", "arguments": map[string]any{"id": id, "pointer": "/obligations", "limit": 1},
	}))
	page := resultAt(t, replies, 0)["structuredContent"].(map[string]any)
	if page["id"] != id || page["pointer"] != "/obligations" {
		t.Fatalf("page = %+v", page)
	}
	items := page["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("items = %+v", items)
	}
	if page["total"].(float64) < 1 {
		t.Fatalf("the sample repository has no obligations to retrieve: %+v", page)
	}
	item := items[0].(map[string]any)
	if item["at"] != "/obligations/0" {
		t.Fatalf("item pointer = %v", item["at"])
	}
}

func TestObligationsAutoBudgetLeavesFactsOnlyAndCanRetrieveCompleteLedger(t *testing.T) {
	isolateResultCache(t)
	t.Setenv(delivery.BudgetEnv, "1")
	repo := analyzeRepo(t)
	replies := run(t, frame(t, 1, "tools/call", map[string]any{
		"name": "obligations", "arguments": map[string]any{"repo": repo},
	}))
	result := resultAt(t, replies, 0)
	if result["isError"] == true {
		t.Fatalf("obligations failed: %+v", result)
	}
	summary := result["structuredContent"].(map[string]any)
	facts, ok := summary["delivery"].(map[string]any)
	if !ok || facts["complete"] != false {
		t.Fatalf("summary = %+v", summary)
	}
	if len(summary) != 2 {
		t.Fatalf("a 1-byte budget should leave only schema and delivery facts: %+v", summary)
	}
	id, _ := facts["result_id"].(string)
	if len(id) != 64 {
		t.Fatalf("result id = %q; summary = %+v", id, summary)
	}

	replies = run(t, frame(t, 2, "tools/call", map[string]any{
		"name": "result", "arguments": map[string]any{"id": id, "pointer": "/families", "limit": 1},
	}))
	page := resultAt(t, replies, 0)["structuredContent"].(map[string]any)
	if len(page["items"].([]any)) != 1 || page["total"] == nil {
		t.Fatalf("page = %+v", page)
	}
}

func TestObligationsToolAdvertisesItsSchemaAndRejectsBadDetail(t *testing.T) {
	spec, ok := toolNamed("obligations")
	if !ok {
		t.Fatal("obligations tool is missing from tools/list")
	}
	props := spec.InputSchema["properties"].(map[string]any)
	for _, field := range []string{"repo", "detail"} {
		if props[field] == nil {
			t.Errorf("obligations schema omits %s", field)
		}
	}
	detail := props["detail"].(map[string]any)
	if detail["type"] != "string" || fmt.Sprint(detail["enum"]) != "[auto summary complete]" {
		t.Errorf("obligations.detail schema = %+v", detail)
	}
	if spec.Annotations.ReadOnlyHint != true || spec.Annotations.OpenWorldHint != false {
		t.Errorf("obligations annotations = %+v", spec.Annotations)
	}

	replies := run(t, frame(t, 1, "tools/call", map[string]any{
		"name": "obligations", "arguments": map[string]any{"repo": analyzeRepo(t), "detail": "everything"},
	}))
	result := resultAt(t, replies, 0)
	if result["isError"] != true {
		t.Fatalf("obligations accepted an unknown detail: %+v", result)
	}
	structured := result["structuredContent"].(map[string]any)
	if structured["code"] != "invalid_arguments" {
		t.Fatalf("code = %v; result = %+v", structured["code"], result)
	}
}
