package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeCasesCLIFixture(t *testing.T, casesBody, metaBody string, manifestBody string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte(casesBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if metaBody != "" {
		if err := os.WriteFile(filepath.Join(dir, "recorded-from.json"), []byte(metaBody), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if manifestBody != "" {
		if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(manifestBody), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestCasesJSONCarriesFunctionsWarningsStatsAndSources(t *testing.T) {
	body := `{"fn":"parse","args":["1"],"ok":1,"from":{"source":"tests"}}
{"fn":"parse","args":[null],"error":"bad","error_type":"TypeError"}
{"fn":"parse","args":["x"],"error":"bad","error_type":"TypeError","from":{"source":"inputs"}}
{"fn":"parse","args":["y"],"error":"other","error_type":"TypeError"}
{"fn":"parse","args":["z"],"error":"more","error_type":"TypeError"}
{"class":"Cache","ctor":[3],"calls":[{"method":"get","args":["k"]}],"results":[{"ok":null}]}
`
	dir := writeCasesCLIFixture(t, body, `{"sources":true}`, `{"language":"typescript"}`)
	out, errOut := runWith(t, "cases", "--stats", "--json", dir)
	if strings.TrimSpace(errOut) != "" {
		t.Fatalf("stderr = %q", errOut)
	}
	var report struct {
		Cases     int `json:"cases"`
		Functions []struct {
			Name    string           `json:"name"`
			Cases   int              `json:"cases"`
			Threw   int              `json:"threw"`
			Sources map[string]int   `json:"sources"`
			Errors  []map[string]any `json:"top_errors"`
		} `json:"functions"`
		Warnings []string `json:"warnings"`
		Stats    []struct {
			Name    string         `json:"name"`
			Kind    string         `json:"kind"`
			Methods map[string]int `json:"methods"`
		} `json:"stats"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("cases JSON: %v\n%s", err, out)
	}
	if report.Cases != 6 || len(report.Functions) != 2 || len(report.Stats) != 2 {
		t.Fatalf("report counts = %+v", report)
	}
	if report.Functions[0].Name != "Cache" || report.Functions[1].Cases != 5 || report.Functions[1].Threw != 4 {
		t.Fatalf("functions = %+v", report.Functions)
	}
	if got := report.Functions[1].Sources; len(got) != 3 || got["generated"] != 3 || got["tests"] != 1 || got["inputs"] != 1 {
		t.Fatalf("sources = %v", got)
	}
	if len(report.Warnings) != 1 || !strings.Contains(report.Warnings[0], "`parse` threw on 4 of its 5 recorded cases (80%)") {
		t.Fatalf("warnings = %q", report.Warnings)
	}
	if report.Stats[0].Kind != "class" || report.Stats[0].Methods["get"] != 1 {
		t.Fatalf("class stats = %+v", report.Stats[0])
	}
}

func TestCasesHumanOutputLooksLikeUpstream(t *testing.T) {
	body := `{"fn":"f","args":[1],"ok":2,"from":{"source":"tests"}}
{"fn":"g","args":[null],"error":"first\nsecond","error_type":"TypeError"}
`
	dir := writeCasesCLIFixture(t, body, `{"sources":true}`, "")
	out, errOut := runWith(t, "cases", dir)
	if strings.TrimSpace(errOut) != "" {
		t.Fatalf("stderr = %q", errOut)
	}
	for _, want := range []string{
		"2 cases in " + filepath.Join(dir, "cases.jsonl"),
		"  f: 1 case, none threw",
		"    from: tests 1",
		"  g: 1 case, 1 threw (100%)",
		"    1 x TypeError: first...",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout missing %q:\n%s", want, out)
		}
	}
}

func TestCasesMinimizeJSONDoesNotWriteUntilWriteFlag(t *testing.T) {
	body := `{"fn":"f","args":[1],"ok":2,"from":{"source":"tests"}}
{"fn":"f","args":[2],"ok":2,"from":{"source":"generated"}}
{"fn":"f","args":[3],"ok":2,"from":{"source":"generated"}}
{"fn":"f","args":[1],"ok":2,"from":{"source":"inputs"}}
`
	dir := writeCasesCLIFixture(t, body, `{"sources":true}`, `{"language":"typescript"}`)
	out, errOut := runWith(t, "cases", "--minimize", "--json", dir)
	if strings.TrimSpace(errOut) != "" {
		t.Fatalf("stderr = %q", errOut)
	}
	var report struct {
		Schema       string `json:"schema"`
		File         string `json:"file"`
		Cases        int    `json:"cases"`
		Kept         int    `json:"kept"`
		Written      bool   `json:"written"`
		SourcesKnown bool   `json:"sources_known"`
		Dropped      []struct {
			Line     int    `json:"line"`
			Function string `json:"fn"`
			Reason   string `json:"reason"`
			SameAs   int    `json:"same_as"`
			Source   string `json:"source"`
		} `json:"dropped"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("minimize JSON: %v\n%s", err, out)
	}
	if report.Schema != "golang-anything/minimize@1" || report.Cases != 4 || report.Kept != 1 || report.Written || !report.SourcesKnown {
		t.Fatalf("report = %+v", report)
	}
	if len(report.Dropped) != 3 {
		t.Fatalf("dropped = %+v", report.Dropped)
	}
	for _, i := range []int{0, 1} {
		if report.Dropped[i].Line != i+2 || report.Dropped[i].Reason != "same shape and outcome" || report.Dropped[i].SameAs != 1 || report.Dropped[i].Source != "generated" {
			t.Errorf("shape drop %d = %+v", i, report.Dropped[i])
		}
	}
	if report.Dropped[2].Line != 4 || report.Dropped[2].Reason != "exact duplicate" || report.Dropped[2].SameAs != 1 || report.Dropped[2].Source != "inputs" {
		t.Errorf("exact drop = %+v", report.Dropped[2])
	}
	after, err := os.ReadFile(filepath.Join(dir, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != body {
		t.Fatal("--minimize without --write changed cases.jsonl")
	}
}

func TestCasesRejectsInvalidFlagCombinationsBeforeReadingFiles(t *testing.T) {
	dir := t.TempDir()
	if err := runCases([]string{"--write", dir}); err == nil || !strings.Contains(err.Error(), "--write requires --minimize") {
		t.Fatalf("--write error = %v", err)
	}
	if err := runCases([]string{"--stats", "--minimize", dir}); err == nil || !strings.Contains(err.Error(), "cannot be combined") {
		t.Fatalf("--stats --minimize error = %v", err)
	}
	if err := runCases([]string{"a", "b"}); err == nil || !strings.Contains(err.Error(), "at most one crate folder") {
		t.Fatalf("too many folders error = %v", err)
	}
	if err := runCases([]string{dir}); err == nil || !strings.Contains(err.Error(), "no golang-anything.json") {
		t.Fatalf("missing crate error = %v", err)
	}
}

func TestCasesReadOnlyRunLeavesARecordingTrusted(t *testing.T) {
	dir := writeCasesCLIFixture(t, `{"fn":"f","args":[],"ok":1}`+"\n", "", "")
	if err := runCases([]string{dir}); err != nil {
		t.Fatal(err)
	}
	if got := casesTrimmed(dir + "/cases.jsonl"); got != `{"fn":"f","args":[],"ok":1}` {
		t.Fatalf("cases changed: %q", got)
	}
}

func casesTrimmed(path string) string {
	raw, _ := os.ReadFile(path)
	return strings.TrimSpace(string(raw))
}
