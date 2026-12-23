package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/bench"
)

func writeGateBudgetFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func writeGateSettings(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, gateSettingsFile), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadGateSettingsAcceptsBOMAndRejectsUnknownOrInvalidValues(t *testing.T) {
	dir := t.TempDir()
	settings, err := loadGateSettings(dir)
	if err != nil || settings != nil {
		t.Fatalf("missing settings = %+v, %v; want nil, nil", settings, err)
	}

	const valid = `{"budgets":{"slow":{"max_ms":5}},"block_stdlib_copies":true,"anneal":"report"}`
	if err := os.WriteFile(filepath.Join(dir, gateSettingsFile), []byte("\ufeff"+valid), 0o644); err != nil {
		t.Fatal(err)
	}
	settings, err = loadGateSettings(dir)
	if err != nil {
		t.Fatalf("BOM settings: %v", err)
	}
	if settings == nil || settings.Budgets["slow"].MaxMS == nil || *settings.Budgets["slow"].MaxMS != 5 ||
		!settings.BlockStdlibCopies || settings.Anneal != "report" {
		t.Fatalf("loaded settings = %+v, want the BOM JSON values", settings)
	}

	utf16 := []byte{0xff, 0xfe, '{', 0, '}', 0}
	if err := os.WriteFile(filepath.Join(dir, gateSettingsFile), utf16, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadGateSettings(dir); err == nil || !strings.Contains(err.Error(), "not UTF-8") {
		t.Fatalf("UTF-16 settings error = %v, want a UTF-8 diagnostic", err)
	}

	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{"top-level misspelling", `{"budget":{}}`, "unknown field"},
		{"budget-field misspelling", `{"budgets":{"slow":{"max_time_original":2}}}`, "unknown field"},
		{"empty budget", `{"budgets":{"slow":{}}}`, "sets neither"},
		{"zero max_ms", `{"budgets":{"slow":{"max_ms":0}}}`, "must be above 0"},
		{"negative max times", `{"budgets":{"slow":{"max_times_original":-1}}}`, "must be above 0"},
		{"bad anneal mode", `{"anneal":"sometimes"}`, "anneal must be off, report or require"},
		{"null document", `null`, "expected a JSON object"},
		{"trailing document", `{"budgets":{}} {}`, "unexpected data"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeGateSettings(t, dir, tc.body)
			_, err := loadGateSettings(dir)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("load error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestGateBudgetsReportOverrunsAndRequireAFreshBench(t *testing.T) {
	dir := writeGateBudgetFixture(t, map[string]string{
		"golang-anything.json": `{"exports":[{"name":"slow"},{"name":"fast"},{"name":"odd"}]}`,
		"port.go":              "package port\n",
	})
	if got := checkGateBudgets(dir); got != nil {
		t.Fatalf("a crate without gate-settings.json produced a budget check: %+v", got)
	}
	writeGateSettings(t, dir, `{
  "budgets": {
    "slow": {"max_times_original": 1.5},
    "*": {"max_ms": 0.01}
  }
}`)
	first := checkGateBudgets(dir)
	if first == nil || !first.Passed || !strings.Contains(first.Detail, "no bench results yet") {
		t.Fatalf("budgets without a bench = %+v, want a passing not-checked result", first)
	}

	stamp := newBenchStamp(dir)
	if stamp.Port == "" || stamp.At == "" || stamp.Schema != "golang-anything/bench@1" {
		t.Fatalf("bench stamp = %+v, want the port version, time and schema", stamp)
	}
	if err := saveBenchResults(dir, stamp, []bench.Row{
		{Name: "slow", OriginalNS: 1000, PortNS: 2000},
		{Name: "fast", OriginalNS: 1000, PortNS: 500},
	}); err != nil {
		t.Fatal(err)
	}
	got := checkGateBudgets(dir)
	if got == nil || got.Passed {
		t.Fatalf("over-budget slow function passed: %+v", got)
	}
	for _, want := range []string{
		"1 function over budget (bench at " + stamp.At + ")",
		"`slow`: 2.00x the original's time, over 1.5x",
		"`odd` (bench has no time for it)",
		"not checked: `odd`",
		"gate-settings.json",
	} {
		if !strings.Contains(got.Detail+" "+got.Fix, want) {
			t.Fatalf("budget review = %+v, want %q", got, want)
		}
	}
	if strings.Contains(got.Detail, "`fast`:") {
		t.Fatalf("a function within budget was reported over it: %q", got.Detail)
	}

	// A source change after the bench makes its numbers belong to another port.
	if err := os.WriteFile(filepath.Join(dir, "port.go"), []byte("package port\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stale := checkGateBudgets(dir)
	if stale == nil || !stale.Passed || !strings.Contains(stale.Detail, "another version of the port") {
		t.Fatalf("bench from another port version = %+v, want a passing stale notice", stale)
	}
}

func TestGateBudgetsUseWildcardUnlessTheFunctionOverridesIt(t *testing.T) {
	dir := writeGateBudgetFixture(t, map[string]string{
		"golang-anything.json": `{"exports":[{"name":"slow"},{"name":"fast"}]}`,
		"port.go":              "package port\n",
	})
	stamp := newBenchStamp(dir)
	if err := saveBenchResults(dir, stamp, []bench.Row{
		{Name: "slow", OriginalNS: 1000, PortNS: 2500},
		{Name: "fast", OriginalNS: 1000, PortNS: 1500},
	}); err != nil {
		t.Fatal(err)
	}

	writeGateSettings(t, dir, `{"budgets":{"*":{"max_times_original":1.0}}}`)
	wildcard := checkGateBudgets(dir)
	if wildcard == nil || wildcard.Passed || !strings.Contains(wildcard.Detail, "2 functions over budget") {
		t.Fatalf("wildcard budget review = %+v, want both functions over budget", wildcard)
	}

	writeGateSettings(t, dir, `{"budgets":{"*":{"max_times_original":1.0},"slow":{"max_times_original":3.0}}}`)
	overridden := checkGateBudgets(dir)
	if overridden == nil || overridden.Passed ||
		!strings.Contains(overridden.Detail, "1 function over budget") ||
		!strings.Contains(overridden.Detail, "`fast`: 1.50x") ||
		strings.Contains(overridden.Detail, "`slow`:") {
		t.Fatalf("named budget override = %+v, want only fast over budget", overridden)
	}

	writeGateSettings(t, dir, `{"budgets":{"slow":{"max_times_original":3.0}}}`)
	namedOnly := checkGateBudgets(dir)
	if namedOnly == nil || !namedOnly.Passed || !strings.Contains(namedOnly.Detail, "1 function within budget") {
		t.Fatalf("named-only budget = %+v, want slow within budget and fast ignored", namedOnly)
	}
}

func TestGateBudgetsRejectUnknownTargetsAndMalformedSettings(t *testing.T) {
	dir := writeGateBudgetFixture(t, map[string]string{
		"golang-anything.json": `{"exports":[{"name":"slow"}]}`,
		"port.go":              "package port\n",
	})
	writeGateSettings(t, dir, `{"budgets":{"gone":{"max_ms":1}}}`)
	unknown := checkGateBudgets(dir)
	if unknown == nil || unknown.Passed ||
		!strings.Contains(unknown.Detail, "`gone`") ||
		!strings.Contains(unknown.Detail, "which this unit does not port") ||
		!strings.Contains(unknown.Detail, "ported: slow") ||
		!strings.Contains(unknown.Fix, gateSettingsFile) {
		t.Fatalf("unknown budget target = %+v, want a failed check naming the ported export", unknown)
	}

	writeGateSettings(t, dir, `{"budget":{}}`)
	malformed := checkGateBudgets(dir)
	if malformed == nil || malformed.Passed ||
		!strings.Contains(malformed.Detail, "unknown field") ||
		!strings.Contains(malformed.Fix, gateSettingsFile) {
		t.Fatalf("malformed gate settings = %+v, want a failed check with a fix", malformed)
	}

	writeGateSettings(t, dir, `{"block_stdlib_copies":true}`)
	if got := checkGateBudgets(dir); got != nil {
		t.Fatalf("settings without budgets produced a budget check: %+v", got)
	}
}

func TestSaveBenchResultsAndPortVersionStampThePortSource(t *testing.T) {
	dir := writeGateBudgetFixture(t, map[string]string{
		"golang-anything.json": `{"exports":[{"name":"f"}]}`,
		"port.go":              "package port\n",
		"answer.go":            "package port\n// generated one\n",
		"wire.go":              "package port\n// generated wire one\n",
		"wasm_support.go":      "package port\n// generated wasm one\n",
		"port_test.go":         "package port\n// test one\n",
		"go.mod":               "module example.com/port\n\ngo 1.26\n",
	})
	version := portVersion(dir)
	if version == "" {
		t.Fatal("portVersion returned empty for a crate with port.go")
	}

	if err := os.WriteFile(filepath.Join(dir, "answer.go"), []byte("package port\n// generated two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "wire.go"), []byte("package port\n// generated wire two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "wasm_support.go"), []byte("package port\n// generated wasm two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "port_test.go"), []byte("package port\n// test two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := portVersion(dir); got != version {
		t.Fatalf("generated/test file changed the port version: %s -> %s", version, got)
	}
	if err := os.WriteFile(filepath.Join(dir, "helper.go"), []byte("package port\n// helper\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	withHelper := portVersion(dir)
	if withHelper == version {
		t.Fatal("a hand-written helper file did not change the port version")
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/port\n\ngo 1.26\n// dependency change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if withMod := portVersion(dir); withMod == withHelper {
		t.Fatal("a go.mod change did not invalidate the port version")
	}

	stamp := newBenchStamp(dir)
	if err := saveBenchResults(dir, stamp, []bench.Row{{Name: "f", OriginalNS: 10, PortNS: 20}}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(lastBenchFile)))
	if err != nil {
		t.Fatal(err)
	}
	var saved savedGateBench
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Schema != stamp.Schema || saved.At != stamp.At || saved.Port != stamp.Port ||
		len(saved.Rows) != 1 || saved.Rows[0].Name != "f" {
		t.Fatalf("saved bench = %+v, want the stamp and rows written", saved)
	}
}

func TestGateFailsOnOverBudgetBenchmark(t *testing.T) {
	repo := t.TempDir()
	crate := filepath.Join(repo, "testdata", "sample", "port-rs")
	copyFixtureTree(t, filepath.Join("testdata", "sample", "port-rs"), crate)
	copyFixtureTree(t, filepath.Join("testdata", "sample", "src", "text.ts"), filepath.Join(repo, "testdata", "sample", "src", "text.ts"))
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module github.com/XiaoBinGan/golang-anything\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeGateSettings(t, crate, `{"budgets":{"count":{"max_times_original":1.5}}}`)
	if err := saveBenchResults(crate, newBenchStamp(crate), []bench.Row{
		{Name: "count", OriginalNS: 1000, PortNS: 2000},
	}); err != nil {
		t.Fatal(err)
	}

	err := runDiff([]string{crate}, true)
	if err == nil {
		t.Fatal("gate passed with an over-budget count function")
	}
	for _, want := range []string{
		"gate: budgets:",
		"1 function over budget",
		"`count`: 2.00x the original's time, over 1.5x",
		"golang-anything bench",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("gate error = %q, want %q", err, want)
		}
	}
}
