package explain

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTopicIndexListsEveryTopicWithHelpAndLanguages(t *testing.T) {
	text, err := Explain("")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "Topics (golang-anything docs explain <topic>):") {
		t.Fatalf("topic index = %q", text)
	}
	for _, topic := range topicList() {
		if !strings.Contains(text, topic.Name) || !strings.Contains(text, topic.Help) {
			t.Errorf("topic index lacks %q with its help:\n%s", topic.Name, text)
		}
	}
	for _, language := range Languages() {
		if !strings.Contains(text, language) {
			t.Errorf("topic index lacks language %q:\n%s", language, text)
		}
	}
	if got := Topics(); strings.Join(got, ",") != "inputs,messages,values,types,status,dev,rust" {
		t.Errorf("Topics() = %v", got)
	}
}

func TestAnswerAppliesTopicAndSubjectRules(t *testing.T) {
	inputs, err := Answer("inputs", "", "")
	if err != nil || !strings.Contains(inputs, "record/fuzz") {
		t.Fatalf("inputs = %q, err = %v", inputs, err)
	}
	values, err := Answer("values", "", "")
	if err != nil || !strings.Contains(values, "$number") {
		t.Fatalf("values = %q, err = %v", values, err)
	}
	for _, tc := range []struct {
		name                string
		topic, subject, dom string
		wantErr             string
	}{
		{"names a language for types", "types", "", "", "name a language"},
		{"names a language for status? no, status lists all", "status", "", "", ""},
		{"unknown language", "types", "cobol", "", "unknown language"},
		{"subject on a topic that takes none", "inputs", "extra", "", "only `types`, `status` and `rust` take another argument"},
		{"domain off rust", "inputs", "", "web", "--domain applies only to `docs explain rust`"},
		{"domain without a topic", "", "", "web", "--domain applies only to `docs explain rust`"},
		{"unknown topic", "nope", "", "", "unknown docs topic"},
	} {
		_, err := Answer(tc.topic, tc.subject, tc.dom)
		if tc.wantErr == "" {
			if err != nil {
				t.Errorf("%s: err = %v", tc.name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.wantErr)
		}
	}
}

func TestEveryLanguageHasATypeTable(t *testing.T) {
	for _, lang := range languages() {
		for _, name := range append([]string{lang.Name}, lang.Aliases...) {
			text, err := Answer("types", name, "")
			if err != nil {
				t.Errorf("types %q: %v", name, err)
				continue
			}
			if !strings.Contains(text, "# Types: "+lang.Name) || !strings.Contains(text, "| Source type | Go port type | Notes |") {
				t.Errorf("types %q = %q", name, text)
			}
			if len(lang.Types) == 0 {
				t.Errorf("language %q has no type rows", lang.Name)
			}
		}
	}
}

func TestTypeTablesMatchTheScaffoldMapping(t *testing.T) {
	for _, tc := range []struct {
		lang, want string
	}{
		{"typescript", "| `number` | `float64` |"},
		{"javascript", "| `string` | `string` |"},
		{"python", "| `int` | `int` |"},
		{"java", "| `int` | `int32` |"},
		{"kotlin", "| `Double` | `float64` |"},
		{"csharp", "| `long` | `int64` |"},
		{"c", "| `char * / const char *` | `string` |"},
		{"rust", "| `String` | `string` |"},
		{"go", "| `float32 / float64` | `float32 / float64` |"},
	} {
		text, err := Answer("types", tc.lang, "")
		if err != nil {
			t.Fatalf("types %s: %v", tc.lang, err)
		}
		if !strings.Contains(text, tc.want) {
			t.Errorf("types %s lacks %q:\n%s", tc.lang, tc.want, text)
		}
	}
}

func TestStatusListsAllLanguagesAndFiltersToOne(t *testing.T) {
	all, err := Answer("status", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(all, "| Language | record / gate | fuzz | bench | coverage | profile | enable |") {
		t.Fatalf("status header missing:\n%s", all)
	}
	for _, lang := range languages() {
		if !strings.Contains(all, "| "+lang.Name+" | ") {
			t.Errorf("status lacks language %q:\n%s", lang.Name, all)
		}
	}

	python, err := Answer("status", "python", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(python, "| Python | yes | python3 | yes | sys.settrace line tracer | cProfile | yes |") {
		t.Errorf("python status = %q", python)
	}
	if strings.Contains(python, "| Go |") || strings.Contains(python, "| Java |") {
		t.Errorf("python status kept another language's row:\n%s", python)
	}
	if !strings.Contains(python, "## Commands that apply to Python") || !strings.Contains(python, "| `enable` | yes |") {
		t.Errorf("python commands = %q", python)
	}

	c, err := Answer("status", "c", "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(c, "| C# |") || strings.Contains(c, "| C++ |") || !strings.Contains(c, "| C | yes | clang |") {
		t.Errorf("C status mixed languages or lost its row: %q", c)
	}
	if !strings.Contains(c, "| `enable` | — |") {
		t.Errorf("C takeover should be marked unavailable: %q", c)
	}
	goText, err := Answer("status", "golang", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(goText, "P1 record/scaffold; gate/check loop not wired") {
		t.Errorf("Go status lost the P1 limit: %q", goText)
	}
	if _, err := Answer("status", "cobol", ""); err == nil || !strings.Contains(err.Error(), "unknown language") {
		t.Errorf("unknown status language err = %v", err)
	}
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBriefShowsExportsKeptRecordingStateAndLastDiff(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "golang-anything.json"), `{
  "crate": "example.com/a",
  "unit": "a.ts",
  "files": ["a.ts"],
  "exports": [
    {"name":"add","params":["number","number"],"param_names":["a","b"],"returns":"number","line":1,"blocked":""},
    {"name":"each","params":["number"],"returns":"number","line":4,"blocked":"takes a callback"}
  ]
}`)
	writeFile(t, filepath.Join(dir, "cases.jsonl"),
		`{"fn":"add","args":[1,2],"ok":3}`+"\n"+
			`{"fn":"add","args":["",2],"error":"TypeError: empty"}`+"\n")
	writeFile(t, filepath.Join(dir, "recorded-from.json"), `{"unit":"a.ts","fingerprint":"abc"}`)
	writeFile(t, filepath.Join(dir, ".golang-anything", "diff-history.jsonl"), `{"passed":3,"total":4}`+"\n")
	writeFile(t, filepath.Join(dir, "port.go"), "package port\n\nfunc Add(a, b float64) float64 { return a + b }\n")

	brief, err := Brief(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"example.com/a: unit `a.ts` (1 file)",
		"files: a.ts",
		"exports (1):",
		"  add(a: number, b: number): number   a.ts:1",
		"kept in the original (1):",
		"  each   a.ts:4: takes a callback",
		"recording: 2 cases",
		"  add: 2 cases, 1 threw (50%)",
		"    1 x TypeError",
		"recording state: recorded from a.ts; run gate to verify the fingerprint",
		"last diff: 3/4",
		"port: port.go, 3 lines",
	} {
		if !strings.Contains(brief, want) {
			t.Errorf("brief lacks %q:\n%s", want, brief)
		}
	}
}

func TestBriefPointsAtRecordAndReportsStaleProvenance(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "golang-anything.json"), `{"crate":"example.com/a","unit":"a.ts","files":["a.ts"],"exports":[]}`)
	brief, err := Brief(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(brief, "exports (0):") {
		t.Errorf("brief without exports = %q", brief)
	}
	if !strings.Contains(brief, "recording: none (golang-anything record "+dir+"; docs explain inputs says what it draws)") {
		t.Errorf("brief without cases = %q", brief)
	}

	writeFile(t, filepath.Join(dir, "cases.jsonl"), `{"fn":"add","args":[1,2],"ok":3}`+"\n")
	writeFile(t, filepath.Join(dir, "recorded-from.json"), `{"unit":"other.ts"}`)
	brief, err = Brief(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(brief, "recording state: stale: recorded from other.ts, not a.ts") {
		t.Errorf("brief stale state = %q", brief)
	}
	if _, err := Brief(filepath.Join(dir, "missing")); err == nil {
		t.Error("Brief accepted a missing crate")
	}
}
