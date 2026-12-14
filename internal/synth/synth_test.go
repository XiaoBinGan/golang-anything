package synth

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func crate(t *testing.T, manifest string, cases []string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte(strings.Join(cases, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

const oneExport = `{"unit":"src/x.py","exports":[{"name":"count","params":["any"]}]}`

func TestGenerateWritesATableThatAnswersEveryCase(t *testing.T) {
	dir := crate(t, oneExport, []string{
		`{"fn":"count","args":["a b  c"],"ok":3}`,
		`{"fn":"count","args":[""],"ok":0}`,
		`{"fn":"count","args":[1],"error":"AttributeError: 'int' object has no attribute 'split'"}`,
	})
	res, err := Generate(Options{CrateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Generated) != 1 || res.Generated[0] != "count" {
		t.Fatalf("generated %v", res.Generated)
	}
	body, err := os.ReadFile(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	// A value answer, an error answer, and a refusal for anything the recording never saw.
	for _, want := range []string{`return 3, nil`, `AttributeError: 'int' object has no attribute 'split'`, "no recorded answer for this call"} {
		if !strings.Contains(src, want) {
			t.Errorf("the generated port is missing %q", want)
		}
	}
	// The comparison covers the whole call: one 'join(args) ==' per case, and the literal is the rendering.
	if n := strings.Count(src, "case join(args) =="); n != 3 {
		t.Errorf("%d case(s) generated, want 3", n)
	}
}

func TestGenerateRefusesUndefinedAndMethods(t *testing.T) {
	manifest := `{"unit":"src/x.py","exports":[
		{"name":"nothing","params":[]},
		{"name":"method","params":["any"],"receiver":"Row"},
		{"name":"ok_one","params":["any"]}]}`
	dir := crate(t, manifest, []string{
		`{"fn":"nothing","args":[]}`,
		`{"fn":"method","args":["x"],"ok":true}`,
		`{"fn":"ok_one","args":["x"],"ok":true}`,
	})
	res, err := Generate(Options{CrateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Generated) != 1 || res.Generated[0] != "ok_one" {
		t.Fatalf("generated %v, want only ok_one", res.Generated)
	}
	reasons := map[string]string{}
	for _, s := range res.Skipped {
		reasons[s.Export] = s.Why
	}
	if !strings.Contains(reasons["nothing"], "undefined or null") {
		t.Errorf("an undefined answer should say so: %q", reasons["nothing"])
	}
	if !strings.Contains(reasons["method"], "receiver") {
		t.Errorf("a method should say why: %q", reasons["method"])
	}
}

func TestJoinRenderingMatchesTheGeneratedJoin(t *testing.T) {
	// The literal in a case and the value `join()` builds at run time have to render identically: the first
	// versions quoted each argument's Go source, and every generated case missed.
	args := []any{"a b", json.Number("1e6"), true, nil, []any{json.Number("1"), "x"}}
	got := joinRendered(args)
	// The length is in bytes, and the markers are multi-byte-free: "a b" is 3, "\x00n:1e+06" is 8, and the
	// list's JSON is 10. Writing the expected string by hand is the point — it is the contract join() implements.
	want := "3:a b|8:\x00n:1e+06|5:\x00true|5:\x00null|10:\x00j:[1,\"x\"]|"
	if got != want {
		t.Errorf("joinRendered = %q, want %q", got, want)
	}
}
