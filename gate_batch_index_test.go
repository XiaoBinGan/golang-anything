package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeBatchGateCrate(t *testing.T, batches, port, cases string) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"golang-anything.json": `{"schema":"golang-anything/port@1","crate":"example.com/port","exports":[{"name":"sum"}],"batches":[` + batches + `]}`,
		"go.mod":               "module example.com/port\n\ngo 1.24\n",
		"port.go":              port,
		"cases.jsonl":          cases,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestGateBatchIndexCheckPassesAndFailsPerIndex(t *testing.T) {
	passingPort := `package port

func sum(items []any) []any { return items }

type SumIndex struct{}

func (SumIndex) Run(items []any) []any {
	out := make([]any, len(items))
	for i, item := range items {
		if n, ok := item.(float64); ok {
			out[i] = n * 2
		}
	}
	return out
}
`
	dir := writeBatchGateCrate(t, `{"function":"sum","param":"items"}`, passingPort, `{"fn":"sum","args":[2],"ok":4}`+"\n")
	checks := runGateBatchIndex(dir, 1e-9, true)
	if len(checks) != 1 || checks[0].Name != "batch index" || !checks[0].Passed {
		t.Fatalf("passing gate batch index checks = %+v", checks)
	}
	if !strings.Contains(checks[0].Detail, "Batch SumIndex (sum): 1/1 cases match") {
		t.Fatalf("passing detail = %q", checks[0].Detail)
	}

	failingPort := strings.Replace(passingPort, "out[i] = n * 2", "out[i] = n", 1)
	dir = writeBatchGateCrate(t, `{"function":"sum","param":"items"}`, failingPort, `{"fn":"sum","args":[2],"ok":4}`+"\n")
	checks = runGateBatchIndex(dir, 1e-9, true)
	if len(checks) != 1 || checks[0].Passed || checks[0].Fix == "" {
		t.Fatalf("failing gate batch index checks = %+v", checks)
	}
	if !strings.Contains(checks[0].Detail, "(1 failed)") || !strings.Contains(checks[0].Detail, "first:") {
		t.Fatalf("failing detail = %q", checks[0].Detail)
	}
}

func TestGateBatchIndexCheckIsAbsentWithoutACustomIndex(t *testing.T) {
	port := `package port

func sum(items []any) []any { return items }
`
	dir := writeBatchGateCrate(t, `{"function":"sum","param":"items"}`, port, `{"fn":"sum","args":[2],"ok":2}`+"\n")
	if checks := runGateBatchIndex(dir, 1e-9, true); len(checks) != 0 {
		t.Fatalf("a bridge-only batch changed gate checks: %+v", checks)
	}

	dir = writeBatchGateCrate(t, ``, port, `{"fn":"sum","args":[2],"ok":2}`+"\n")
	if checks := runGateBatchIndex(dir, 1e-9, true); len(checks) != 0 {
		t.Fatalf("a crate without batches changed gate checks: %+v", checks)
	}
}
