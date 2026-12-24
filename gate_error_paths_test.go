package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/diff"
)

func writeGatePort(t *testing.T, src string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "port.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestStaticPanicCheckFindsPanicReachedFromAFailingExport(t *testing.T) {
	dir := writeGatePort(t, `package port

func Parse(s string) (int, error) {
	return helper(s)
}

func helper(s string) (int, error) {
	panic("boom " + s)
}

func Fine(x int) int { return x }
`)
	check := staticPanicCheck(dir, map[string]int{"Parse": 1}, diff.Outcome{})
	if check.Passed || check.Name != "static panics" {
		t.Fatalf("check = %+v", check)
	}
	for _, part := range []string{"port.go:", "`panic(` in helper", "called from Parse", "INFALLIBLE: <why>"} {
		if !strings.Contains(check.Detail, part) {
			t.Errorf("detail missing %q: %s", part, check.Detail)
		}
	}
}

func TestStaticPanicCheckUsesRecordedFailingCasesToo(t *testing.T) {
	dir := writeGatePort(t, `package port

func Parse() error {
	panic("direct")
}
`)
	check := staticPanicCheck(dir, nil, diff.Outcome{ErrorCases: map[string]int{"Parse": 1}})
	if check.Passed {
		t.Fatalf("a recorded failing case did not put Parse in the scan: %+v", check)
	}
}

func TestStaticPanicCheckExcusesAReasonedMarker(t *testing.T) {
	dir := writeGatePort(t, `package port

func Parse(s string) (int, error) {
	if s == "" {
		panic("caller checked") // INFALLIBLE: the caller checked s is not empty
	}
	return 1, nil
}
`)
	if check := staticPanicCheck(dir, map[string]int{"Parse": 1}, diff.Outcome{}); !check.Passed {
		t.Fatalf("reasoned marker not excused: %+v", check)
	}
	bare := writeGatePort(t, `package port

func Parse() error {
	panic("x") // INFALLIBLE:
}
`)
	if check := staticPanicCheck(bare, map[string]int{"Parse": 1}, diff.Outcome{}); check.Passed {
		t.Fatalf("bare marker excused the panic: %+v", check)
	}
}

func TestStaticPanicCheckIgnoresPanicsNoFailingExportReaches(t *testing.T) {
	dir := writeGatePort(t, `package port

func Parse() error { return nil }

func Fine() int { panic("not an error path") }
`)
	if check := staticPanicCheck(dir, map[string]int{"Parse": 1}, diff.Outcome{}); !check.Passed {
		t.Fatalf("unreachable panic flagged: %+v", check)
	}
	if check := staticPanicCheck(dir, nil, diff.Outcome{}); !check.Passed || check.Detail != "no original error path reaches a panic" {
		t.Fatalf("no failing export = %+v", check)
	}
}
