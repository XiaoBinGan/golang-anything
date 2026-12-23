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

func TestGeneratePrefersTheSourceWhenItCanTranslate(t *testing.T) {
	// A crate in a repository whose source says `count`: the generated file should be Go written from that
	// source (`strings.Fields`), not a switch over the recorded calls. The decision table is the fallback, not
	// the first choice.
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "text.py"), []byte("def count(text):\n    return len(text.split())\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "go-ports", "text-go")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"unit":"src/text.py","exports":[{"name":"count","params":["any"]}]}`
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte(`{"fn":"count","args":["a b  c"],"ok":3}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Generate(Options{CrateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.FromSource) != 1 || res.FromSource[0] != "count" {
		t.Fatalf("from source: %v, skipped: %v", res.FromSource, res.Skipped)
	}
	src, err := os.ReadFile(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)
	if !strings.Contains(body, "strings.Fields(text)") {
		t.Errorf("the generated port is not the source translation:\n%s", body)
	}
	if strings.Contains(body, "case join(args) ==") {
		t.Error("a table was generated although the source translated")
	}
	// An input the recording never saw is answered by construction, which is the point of translating.
	if !strings.Contains(body, "func count(text string) int") {
		t.Errorf("the typed signature is missing:\n%s", body)
	}
}

func TestWireMarkersBecomeTheDriversOwnValues(t *testing.T) {
	// The driver's DecodeArgs turns {"$number":"-0"} into a float -0 before the port sees it; the table's key and
	// its answer literal have to agree with that, or every negative-zero case misses.
	if got := keyValue(map[string]any{"$number": "-0"}); got != "\x00n:-0" {
		t.Errorf("argument key for -0: %q", got)
	}
	if got, why := goValue(map[string]any{"$number": "-0"}); got != "math.Copysign(0, -1)" {
		t.Errorf("answer literal for -0: %q %s", got, why)
	}
	if got := keyValue(map[string]any{"$number": "NaN"}); got != "\x00n:NaN" {
		t.Errorf("argument key for NaN: %q", got)
	}
	if got, why := goValue(map[string]any{"$number": "NaN"}); got != "math.NaN()" {
		t.Errorf("answer literal for NaN: %q %s", got, why)
	}
	// $utf16 decodes to []uint16, which the driver's mark turns back into the same marker.
	if got, why := goValue(map[string]any{"$utf16": []any{json.Number("104")}}); got != "[]uint16{104}" {
		t.Errorf("answer literal for $utf16: %q %s", got, why)
	}
}

// A Go scalar-slice parameter arrives as a JSON array, and a trailing error becomes the Registry's
// second return value. The table has to carry both without needing a Go-source translation.
func TestGenerateTableHandlesScalarSliceArgsAndTrailingError(t *testing.T) {
	manifest := `{"unit":"src/slices.go","exports":[{"name":"Sum","params":["[]int"],"returns":"int","returns_error":true}]}`
	dir := crate(t, manifest, []string{
		`{"fn":"Sum","args":[[1,2,3]],"ok":6}`,
		`{"fn":"Sum","args":[[]],"ok":0}`,
		`{"fn":"Sum","args":[[-1,2]],"error":"negative total"}`,
	})
	res, err := Generate(Options{CrateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Generated) != 1 || res.Generated[0] != "Sum" {
		t.Fatalf("generated %v, skipped: %+v", res.Generated, res.Skipped)
	}
	body, err := os.ReadFile(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	for _, want := range []string{
		"func Sum(args []any) (any, error) {",
		`if len(args) != 1 {`,
		"return 6, nil",
		"return 0, nil",
		`return nil, fmt.Errorf("%s", "negative total")`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated table is missing %q:\n%s", want, src)
		}
	}
	if n := strings.Count(src, "case join(args) =="); n != 3 {
		t.Errorf("%d slice case(s) generated, want 3:\n%s", n, src)
	}
}

// A bounded map answer crosses the table as a concrete Go map, not map[string]any: the generated
// native typed entry point asserts the concrete type, and the generic registry driver marshals the
// same value back to the recorded JSON object.
func TestGenerateTableEmitsTypedMapResults(t *testing.T) {
	manifest := `{"unit":"src/maps.go","exports":[{"name":"Counts","params":["map[string]int"],"returns":"map[string]int","returns_error":true}]}`
	dir := crate(t, manifest, []string{
		`{"fn":"Counts","args":[{"b":2,"a":1}],"ok":{"b":2,"a":1}}`,
		`{"fn":"Counts","args":[{}],"ok":{}}`,
		`{"fn":"Counts","args":[{"nil":1}],"ok":null}`,
		`{"fn":"Counts","args":[{"negative":-1}],"error":"negative count"}`,
	})
	res, err := Generate(Options{CrateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Generated) != 1 || res.Generated[0] != "Counts" {
		t.Fatalf("generated %v, skipped: %+v", res.Generated, res.Skipped)
	}
	body, err := os.ReadFile(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	for _, want := range []string{
		`return map[string]int{"a": 1, "b": 2}, nil`,
		`return map[string]int{}, nil`,
		`return map[string]int(nil), nil`,
		`return nil, fmt.Errorf("%s", "negative count")`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated table is missing %q:\n%s", want, src)
		}
	}
	if strings.Contains(src, `return map[string]any{`) {
		t.Errorf("a bounded map answer fell back to map[string]any:\n%s", src)
	}
}

// Direct nested collection results use the same concrete two-layer literals as struct fields: no
// map[string]any fallback, typed nils at collection positions, and element literals matching the
// declared leaf type.
func TestGenerateTableEmitsTypedNestedCollectionResults(t *testing.T) {
	manifest := `{"unit":"src/nested.go","exports":[
		{"name":"Matrix","params":["[][]int"],"returns":"[][]int","returns_error":true},
		{"name":"Groups","params":["map[string][]string"],"returns":"map[string][]int","returns_error":true},
		{"name":"Rows","params":["[]map[string]int"],"returns":"[]map[string]bool","returns_error":true},
		{"name":"Lookup","params":["map[string]map[string]int64"],"returns":"map[string]map[string]int64","returns_error":true}]}`
	dir := crate(t, manifest, []string{
		`{"fn":"Matrix","args":[[[1,2]]],"ok":[[1,2],[],null]}`,
		`{"fn":"Matrix","args":[[null]],"ok":null}`,
		`{"fn":"Groups","args":[{"a":["x"]}],"ok":{"a":[1,2],"none":null}}`,
		`{"fn":"Rows","args":[[{"ok":true}]],"ok":[{"ok":true},{}]}`,
		`{"fn":"Lookup","args":[{"a":{"n":3}}],"ok":{"a":{"n":3}}}`,
	})
	res, err := Generate(Options{CrateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Generated) != 4 {
		t.Fatalf("generated %v, skipped %+v", res.Generated, res.Skipped)
	}
	body, err := os.ReadFile(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	for _, want := range []string{
		`return [][]int{[]int{1, 2}, []int{}, []int(nil)}, nil`,
		`return [][]int(nil), nil`,
		`return map[string][]int{"a": []int{1, 2}, "none": []int(nil)}, nil`,
		`return []map[string]bool{map[string]bool{"ok": true}, map[string]bool{}}, nil`,
		`return map[string]map[string]int64{"a": map[string]int64{"n": 3}}, nil`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated nested table is missing %q:\n%s", want, src)
		}
	}
	if strings.Contains(src, `return map[string]any{`) {
		t.Errorf("a nested collection answer fell back to map[string]any:\n%s", src)
	}
}

// A bounded scalar slice answer crosses the table with its concrete Go type, including nil and
// empty slices. Element literals are validated against the slice type so no wrong-kind or
// out-of-range answer is emitted as a different Go value.
func TestGenerateTableEmitsTypedSliceResults(t *testing.T) {
	manifest := `{"unit":"src/slices.go","exports":[{"name":"Echo","params":["[]int"],"returns":"[]int","returns_error":true}]}`
	dir := crate(t, manifest, []string{
		`{"fn":"Echo","args":[[3,2,1]],"ok":[1,2,3]}`,
		`{"fn":"Echo","args":[[]],"ok":[]}`,
		`{"fn":"Echo","args":[null],"ok":null}`,
		`{"fn":"Echo","args":[[-1]],"error":"negative"}`,
	})
	res, err := Generate(Options{CrateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Generated) != 1 || res.Generated[0] != "Echo" {
		t.Fatalf("generated %v, skipped: %+v", res.Generated, res.Skipped)
	}
	body, err := os.ReadFile(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	for _, want := range []string{
		`return []int{1, 2, 3}, nil`,
		`return []int{}, nil`,
		`return []int(nil), nil`,
		`return nil, fmt.Errorf("%s", "negative")`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated table is missing %q:\n%s", want, src)
		}
	}
	if strings.Contains(src, `return []any{`) {
		t.Errorf("a bounded slice answer fell back to []any:\n%s", src)
	}
}

// A fixed-array answer crosses the table with its concrete Go array type and exactly the declared
// length. A null, wrong length or wrong-kind element is not padded into an array the original
// never answered.
func TestGenerateTableEmitsTypedFixedArrayResults(t *testing.T) {
	manifest := `{"unit":"src/arrays.go","exports":[{"name":"Echo","params":["[3]int"],"returns":"[3]int","returns_error":true}]}`
	dir := crate(t, manifest, []string{
		`{"fn":"Echo","args":[[3,2,1]],"ok":[1,2,3]}`,
		`{"fn":"Echo","args":[[0,0,0]],"ok":[0,0,0]}`,
		`{"fn":"Echo","args":[[1,2,3]],"error":"bad array"}`,
	})
	res, err := Generate(Options{CrateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Generated) != 1 || res.Generated[0] != "Echo" {
		t.Fatalf("generated %v, skipped: %+v", res.Generated, res.Skipped)
	}
	body, err := os.ReadFile(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	for _, want := range []string{
		`return [3]int{1, 2, 3}, nil`,
		`return [3]int{0, 0, 0}, nil`,
		`return nil, fmt.Errorf("%s", "bad array")`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated table is missing %q:\n%s", want, src)
		}
	}
	if strings.Contains(src, `return []any{`) || strings.Contains(src, `return [3]any{`) {
		t.Errorf("a bounded fixed-array answer fell back to an untyped array:\n%s", src)
	}

	bad := crate(t, `{"unit":"src/arrays.go","exports":[{"name":"Echo","params":["[3]int"],"returns":"[3]int"}]}`, []string{
		`{"fn":"Echo","args":[[1,2,3]],"ok":[1,2]}`,
	})
	if res, err := Generate(Options{CrateDir: bad}); err == nil || len(res.Generated) != 0 {
		t.Fatalf("wrong-length array answer was generated: %+v", res)
	} else if len(res.Skipped) != 1 || !strings.Contains(res.Skipped[0].Why, "want 3") {
		t.Fatalf("wrong-length array reason = %+v, want a want-3 explanation", res.Skipped)
	}

	nullBad := crate(t, `{"unit":"src/arrays.go","exports":[{"name":"Echo","params":["[3]int"],"returns":"[3]int"}]}`, []string{
		`{"fn":"Echo","args":[[1,2,3]],"ok":null}`,
	})
	if res, err := Generate(Options{CrateDir: nullBad}); err == nil || len(res.Generated) != 0 {
		t.Fatalf("null fixed-array answer was generated: %+v", res)
	}
}

// Float slices and small fixed float arrays keep concrete element widths in decision tables.
// Finite JSON numbers become typed constants, while $number markers become math helpers so NaN,
// the infinities and negative zero survive the table exactly.
func TestGenerateTableEmitsTypedFloatCollectionResults(t *testing.T) {
	manifest := `{"unit":"src/floats.go","exports":[
		{"name":"Echo","params":["[]float64"],"returns":"[]float64","returns_error":true},
		{"name":"Pair","params":["[2]float32"],"returns":"[2]float32","returns_error":true}]}`
	dir := crate(t, manifest, []string{
		`{"fn":"Echo","args":[[1,2.5]],"ok":[1.5,{"$number":"NaN"},{"$number":"Infinity"},{"$number":"-Infinity"},{"$number":"-0"}]}`,
		`{"fn":"Echo","args":[[0]],"ok":null}`,
		`{"fn":"Echo","args":[[2]],"error":"empty"}`,
		`{"fn":"Pair","args":[[0.5,-1.25]],"ok":[{"$number":"NaN"},{"$number":"-0"}]}`,
		`{"fn":"Pair","args":[[1,2]],"ok":[0.5,-2.5]}`,
	})
	res, err := Generate(Options{CrateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Generated) != 2 {
		t.Fatalf("generated %v, skipped: %+v", res.Generated, res.Skipped)
	}
	body, err := os.ReadFile(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	for _, want := range []string{
		`return []float64{float64(1.5), float64(math.NaN()), float64(math.Inf(1)), float64(math.Inf(-1)), float64(math.Copysign(0, -1))}, nil`,
		`return []float64(nil), nil`,
		`return nil, fmt.Errorf("%s", "empty")`,
		`return [2]float32{float32(math.NaN()), float32(math.Copysign(0, -1))}, nil`,
		`return [2]float32{float32(0.5), float32(-2.5)}, nil`,
		`func joinValue(v any) any`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated table is missing %q:\n%s", want, src)
		}
	}

	bad := crate(t, `{"unit":"src/floats.go","exports":[{"name":"Big","params":["[1]float32"],"returns":"[1]float32"}]}`, []string{
		`{"fn":"Big","args":[[1]],"ok":[1e39]}`,
	})
	if res, err := Generate(Options{CrateDir: bad}); err == nil || len(res.Generated) != 0 {
		t.Fatalf("out-of-range float32 answer was generated: %+v", res)
	} else if len(res.Skipped) != 1 {
		t.Fatalf("float32 overflow reason = %+v, want one skipped export", res.Skipped)
	}

	badElem := crate(t, `{"unit":"src/floats.go","exports":[{"name":"Echo","params":["[]float64"],"returns":"[]float64"}]}`, []string{
		`{"fn":"Echo","args":[[1]],"ok":["1"]}`,
	})
	if res, err := Generate(Options{CrateDir: badElem}); err == nil || len(res.Generated) != 0 {
		t.Fatalf("non-number float element was generated: %+v", res)
	}
}

// Same-file defined scalar results keep their concrete named Go type in decision tables. The
// manifest's bounded go_types table supplies the underlying scalar and the local declaration.
func TestGenerateTableEmitsTypedNamedScalarResults(t *testing.T) {
	manifest := `{"unit":"src/named.go","go_types":{"ID":"string","Count":"int64"},"exports":[
		{"name":"Echo","params":["ID"],"returns":"ID"},
		{"name":"Total","params":["Count"],"returns":"Count"}]}`
	dir := crate(t, manifest, []string{
		`{"fn":"Echo","args":["abc"],"ok":"abc"}`,
		`{"fn":"Echo","args":[""],"ok":""}`,
		`{"fn":"Total","args":[9],"ok":9}`,
	})
	res, err := Generate(Options{CrateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Generated) != 2 {
		t.Fatalf("generated %v, skipped %+v", res.Generated, res.Skipped)
	}
	body, err := os.ReadFile(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	for _, want := range []string{
		"type ID string",
		"type Count int64",
		`return ID("abc"), nil`,
		`return ID(""), nil`,
		"return Count(9), nil",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated table is missing %q:\n%s", want, src)
		}
	}
}

func TestGoSliceResultElementsKeepTheirTypesAndRange(t *testing.T) {
	good := []struct {
		value any
		elem  string
		want  string
	}{
		{json.Number("1"), "int", "1"},
		{json.Number("-9223372036854775807"), "int64", "-9223372036854775807"},
		{json.Number("255"), "uint8", "255"},
		{json.Number("0"), "byte", "0"},
		{"hé\nllo", "string", "\"hé\\nllo\""},
		{true, "bool", "true"},
	}
	for _, c := range good {
		got, why := goSliceResultElem(c.value, c.elem)
		if got != c.want || why != "" {
			t.Errorf("goSliceResultElem(%#v, %q) = %q, %q; want %q", c.value, c.elem, got, why, c.want)
		}
	}
	bad := []struct {
		value any
		elem  string
	}{
		{"1", "int"},
		{json.Number("1.5"), "int"},
		{json.Number("1e3"), "int64"},
		{json.Number("256"), "uint8"},
		{json.Number("-1"), "byte"},
		{json.Number("1"), "string"},
		{"true", "bool"},
	}
	for _, c := range bad {
		if got, why := goSliceResultElem(c.value, c.elem); got != "" || why == "" {
			t.Errorf("goSliceResultElem(%#v, %q) = %q, %q; want a refusal with a reason", c.value, c.elem, got, why)
		}
	}
}

// A supported struct result is synthesized as a concrete struct literal, not map[string]any. The
// manifest's field table drives both the local declaration (with its JSON tag) and the literal body.
func TestGenerateGoStructResultsAndDeclarations(t *testing.T) {
	manifest := `{"unit":"people","exports":[{"name":"Current","params":[],"returns":"Profile"}],
	"go_structs":{"Profile":[
		{"name":"Name","json":"Name","type":"string"},
		{"name":"Age","json":"Age","type":"int"},
		{"name":"Alias","json":"alias_name","type":"string"}
	]}}`
	dir := crate(t, manifest, []string{
		`{"fn":"Current","args":[],"ok":{"Name":"Ada","Age":36,"alias_name":"ada"}}`,
	})
	res, err := Generate(Options{CrateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Generated) != 1 || res.Generated[0] != "Current" {
		t.Fatalf("generated %v, skipped %+v", res.Generated, res.Skipped)
	}
	body, err := os.ReadFile(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	for _, want := range []string{
		"type Profile struct {",
		"Alias string `json:\"alias_name\"`",
		`return Profile{Name: "Ada", Age: 36, Alias: "ada"}, nil`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated struct table is missing %q:\n%s", want, src)
		}
	}
}

// Slice and map fields are emitted with their concrete Go types. A nil field stays a typed nil, and
// a byte slice reaches synth as the base64 string encoding/json writes inside an object.
func TestGenerateGoCollectionStructResults(t *testing.T) {
	manifest := `{"unit":"people","exports":[
		{"name":"Current","params":[],"returns":"Profile"},
		{"name":"Maybe","params":[],"returns":"Profile"}],
	"go_structs":{"Profile":[
		{"name":"Name","json":"Name","type":"string"},
		{"name":"Tags","json":"tags","type":"[]string"},
		{"name":"Counts","json":"Counts","type":"[]int"},
		{"name":"Flags","json":"Flags","type":"map[string]bool"},
		{"name":"Raw","json":"Raw","type":"[]byte"}
	]}}`
	dir := crate(t, manifest, []string{
		`{"fn":"Current","args":[],"ok":{"Name":"Ada","tags":["a","b"],"Counts":[1,2],"Flags":{"ok":true},"Raw":"AQI="}}`,
		`{"fn":"Maybe","args":[],"ok":{"Name":"","tags":null,"Counts":null,"Flags":null,"Raw":null}}`,
	})
	res, err := Generate(Options{CrateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Generated) != 2 {
		t.Fatalf("generated %v, skipped %+v", res.Generated, res.Skipped)
	}
	body, err := os.ReadFile(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	for _, want := range []string{
		"Tags   []string `json:\"tags\"`",
		"Counts []int",
		"Flags  map[string]bool",
		"Raw    []byte",
		`return Profile{Name: "Ada", Tags: []string{"a", "b"}, Counts: []int{1, 2}, Flags: map[string]bool{"ok": true}, Raw: []byte{1, 2}}, nil`,
		`return Profile{Name: "", Tags: []string(nil), Counts: []int(nil), Flags: map[string]bool(nil), Raw: []byte(nil)}, nil`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated collection struct table is missing %q:\n%s", want, src)
		}
	}
}

// Two-layer fields become concrete nested Go literals. Nulls at either collection position stay
// distinct typed nil values, so the synthesized answer marshals like the recorded object.
func TestGenerateGoNestedCollectionStructResults(t *testing.T) {
	manifest := `{"unit":"reports","exports":[
		{"name":"Current","params":[],"returns":"Report"},
		{"name":"Maybe","params":[],"returns":"Report"}],
	"go_structs":{"Report":[
		{"name":"Name","json":"name","type":"string"},
		{"name":"Matrix","json":"matrix","type":"[][]int"},
		{"name":"Groups","json":"groups","type":"map[string][]string"},
		{"name":"Rows","json":"Rows","type":"[]map[string]bool"},
		{"name":"Lookup","json":"Lookup","type":"map[string]map[string]int64"}
	]}}`
	dir := crate(t, manifest, []string{
		`{"fn":"Current","args":[],"ok":{"name":"Ada","matrix":[[1,2],[],null],"groups":{"a":["x","y"],"none":null},"Rows":[{"ok":true}],"Lookup":{"a":{"n":3}}}}`,
		`{"fn":"Maybe","args":[],"ok":{"name":"","matrix":null,"groups":null,"Rows":null,"Lookup":null}}`,
	})
	res, err := Generate(Options{CrateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Generated) != 2 {
		t.Fatalf("generated %v, skipped %+v", res.Generated, res.Skipped)
	}
	body, err := os.ReadFile(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	for _, want := range []string{
		"Matrix [][]int             `json:\"matrix\"`",
		"Groups map[string][]string `json:\"groups\"`",
		"Rows   []map[string]bool",
		"Lookup map[string]map[string]int64",
		`return Report{Name: "Ada", Matrix: [][]int{[]int{1, 2}, []int{}, []int(nil)}, Groups: map[string][]string{"a": []string{"x", "y"}, "none": []string(nil)}, Rows: []map[string]bool{map[string]bool{"ok": true}}, Lookup: map[string]map[string]int64{"a": map[string]int64{"n": 3}}}, nil`,
		`return Report{Name: "", Matrix: [][]int(nil), Groups: map[string][]string(nil), Rows: []map[string]bool(nil), Lookup: map[string]map[string]int64(nil)}, nil`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated nested struct table is missing %q:\n%s", want, src)
		}
	}
}
