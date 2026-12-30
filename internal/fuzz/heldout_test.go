package fuzz

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/diff"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

func TestHeldOutPerturbationsKeepTypeAndChangeValue(t *testing.T) {
	str := &heldOutType{kind: typeStr}
	integer := &heldOutType{kind: typeInt}
	float := &heldOutType{kind: typeFloat}
	integerList := &heldOutType{kind: typeVec, inner: integer}
	boolean := &heldOutType{kind: typeBool}
	cases := []struct {
		typ  *heldOutType
		val  any
		same func(any) bool
	}{
		{str, "abc", func(v any) bool { _, ok := v.(string); return ok }},
		{integer, int64(5), func(v any) bool { _, ok := integerValue(v); return ok }},
		{float, 1.5, func(v any) bool { _, ok := v.(float64); return ok }},
		{integerList, []any{int64(1), int64(2)}, func(v any) bool { _, ok := v.([]any); return ok }},
		{boolean, true, func(v any) bool { _, ok := v.(bool); return ok }},
	}
	for i, tc := range cases {
		p := pick(uint64(i + 1))
		got, ok := perturbValue(tc.val, tc.typ, &p)
		if !ok {
			t.Errorf("case %d did not perturb %#v", i, tc.val)
			continue
		}
		if !tc.same(got) {
			t.Errorf("case %d changed type: %#v", i, got)
		}
		if normalizedJSON(got) == normalizedJSON(tc.val) {
			t.Errorf("case %d left the value unchanged: %#v", i, got)
		}
	}
}

func TestHeldOutPerturbationRefusesChangesOutsideItsTypes(t *testing.T) {
	p := pick(1)
	for _, tc := range []struct {
		typ *heldOutType
		val any
	}{
		{&heldOutType{kind: typeVec, inner: &heldOutType{kind: typeJSON}}, []any{map[string]any{"a": 1}}},
		{&heldOutType{kind: typeJSON}, map[string]any{"$num": "NaN"}},
		{&heldOutType{kind: typeStr}, 3.0},
		{&heldOutType{kind: typeOpt, inner: &heldOutType{kind: typeStr}}, nil},
	} {
		if got, ok := perturbValue(tc.val, tc.typ, &p); ok {
			t.Errorf("perturbValue(%#v, %+v) = %#v, want refusal", tc.val, tc.typ, got)
		}
	}
}

func TestHeldOutSignaturesRejectIllTypedCallsAndAcceptMissingOptionals(t *testing.T) {
	params := []ts.Param{
		{Name: "items", Type: "string[]"},
		{Name: "count", Type: "number", Optional: true},
	}
	types := []ts.LocalType{{Name: "Pair", Text: "[string, number]"}}
	if !callConforms([]any{[]any{"a"}, 2.0}, params, types) {
		t.Error("a valid optional argument was rejected")
	}
	bad := []struct {
		param ts.Param
		value any
	}{
		{ts.Param{Name: "x", Type: "string[]"}, "not an array"},
		{ts.Param{Name: "x", Type: "number"}, "not a number"},
		{ts.Param{Name: "x", Type: "string | null"}, 4.0},
		{ts.Param{Name: "x", Type: "boolean"}, "not a boolean"},
	}
	for _, tc := range bad {
		if callConforms([]any{tc.value}, []ts.Param{tc.param}, nil) {
			t.Errorf("ill-typed call accepted: %#v for %+v", tc.value, tc.param)
		}
	}
	if !callConforms([]any{[]any{"a", 2.0}}, []ts.Param{{Name: "pair", Type: "[string, number]"}}, nil) {
		t.Error("a valid tuple was rejected")
	}
}

func TestHeldOutPerturbedCasesChangeOneBindingAndKeepOthers(t *testing.T) {
	params := []ts.Param{{Name: "text", Type: "string"}, {Name: "count", Type: "number"}}
	m := heldOutManifest{Exports: []struct {
		Name   string     `json:"name"`
		File   string     `json:"file"`
		Params []ts.Param `json:"params"`
	}{{Name: "f", Params: params}}}
	sigs := heldOutSignatures{"f": {params: params}}
	recorded := []cases.Case{{Fn: "f", Args: []any{"abc", 2.0}, Kwargs: map[string]any{"flag": true}}}

	got := perturbedCases(recorded, m, sigs, 1, 42, map[string]bool{})
	if len(got) != 1 {
		t.Fatalf("perturbed cases = %#v", got)
	}
	c := got[0]
	if len(c.Args) != 2 || c.Kwargs["flag"] != true {
		t.Fatalf("other bindings changed: %#v", c)
	}
	argChanged := normalizedJSON(c.Args[0]) != `"abc"` || normalizedJSON(c.Args[1]) != "2"
	if !argChanged {
		t.Errorf("no positional argument was changed: %#v", c.Args)
	}
	if c.Ok != nil || c.Err != "" || c.Panic != "" || c.Skip != "" {
		t.Errorf("perturbed case kept a recorded answer: %#v", c)
	}
}

func TestHeldOutKeywordOnlyCallAndDedupe(t *testing.T) {
	params := []ts.Param{{Name: "text", Type: "string", KeywordOnly: true}}
	m := heldOutManifest{Exports: []struct {
		Name   string     `json:"name"`
		File   string     `json:"file"`
		Params []ts.Param `json:"params"`
	}{{Name: "f", Params: params}}}
	sigs := heldOutSignatures{"f": {params: params}}
	recorded := []cases.Case{{Fn: "f", Args: []any{}, Kwargs: map[string]any{"text": "abc"}}}
	seen := map[string]bool{heldOutCaseID(recorded[0]): true}
	first := perturbedCases(recorded, m, sigs, 1, 7, seen)
	if len(first) != 1 || len(first[0].Args) != 0 || first[0].Kwargs["text"] == "abc" {
		t.Fatalf("keyword perturbation = %#v", first)
	}
	second := perturbedCases(recorded, m, sigs, 1, 7, seen)
	if len(second) > 0 && heldOutCaseID(second[0]) == heldOutCaseID(first[0]) {
		t.Fatalf("a seen perturbed call was produced again: %#v", second)
	}
}

func TestHeldOutObjectKeyOrderDoesNotCreateADuplicateCase(t *testing.T) {
	first := cases.Case{Fn: "f", Args: []any{map[string]any{"a": 1.0, "b": 2.0}}}
	second := cases.Case{Fn: "f", Args: []any{map[string]any{"b": 2.0, "a": 1.0}}}
	if heldOutCaseID(first) != heldOutCaseID(second) {
		t.Fatalf("case ids differ by object key order: %s vs %s", heldOutCaseID(first), heldOutCaseID(second))
	}
	kw := cases.Case{Fn: "f", Args: []any{}, Kwargs: map[string]any{"a": 1.0}}
	if heldOutCaseID(first) == heldOutCaseID(kw) {
		t.Fatal("keyword arguments did not distinguish the case id")
	}
}

func TestHeldOutManifestPreservesParamTypes(t *testing.T) {
	params := []ts.Param{{Name: "x", Type: "string | null", Optional: true}}
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	var decoded []ts.Param
	if err := json.Unmarshal(raw, &decoded); err != nil || decoded[0].Type != "string | null" {
		t.Fatalf("params did not round-trip: %#v, %v", decoded, err)
	}
}

func TestPerturbedRecordedReadsTheManifestAndSkipsRecordedInputs(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "a.ts"),
		[]byte("export function f(text: string) { return text }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(root, "crate")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"unit":"src/a.ts","exports":[{"name":"f","file":"src/a.ts","params":[{"name":"text","type":"string"}]}]}`
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	recorded := `{"fn":"f","args":["abc"],"ok":"abc"}`
	if err := os.WriteFile(filepath.Join(crate, "cases.jsonl"), []byte(recorded+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := PerturbedRecorded(crate, 1, 9)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].Args) != 1 || got[0].Args[0] == "abc" {
		t.Fatalf("perturbed = %#v", got)
	}
	if got[0].Fn != "f" || got[0].Ok != nil || got[0].Err != "" {
		t.Fatalf("perturbed case kept recorded fields: %#v", got[0])
	}
}

func TestPlanHeldOutCombinesFreshAndPerturbedWithoutRecorded(t *testing.T) {
	dir := t.TempDir()
	manifest := `{"unit":"src/a.ts","exports":[{"name":"count","params":["string","number"]}]}`
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	recorded := []cases.Case{
		{Fn: "count", Args: []any{"abc", 2.0}},
		{Fn: "count", Args: []any{"", -1.0}},
	}
	if err := cases.Write(filepath.Join(dir, "cases.jsonl"), recorded); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanHeldOut(dir, 3, 99)
	if err != nil {
		t.Fatal(err)
	}
	seenRecorded := map[string]bool{}
	for _, c := range recorded {
		seenRecorded[heldOutCaseID(c)] = true
	}
	seenDraw := map[string]bool{}
	fresh, perturbed := 0, 0
	for _, c := range plan.Calls {
		id := heldOutCaseID(c)
		if seenRecorded[id] || seenDraw[id] {
			t.Fatalf("plan repeated a recorded or earlier input: %#v", c)
		}
		seenDraw[id] = true
		if c.Ok != nil || c.Err != "" || c.Panic != "" || c.Skip != "" {
			t.Fatalf("planned call kept a recorded answer: %#v", c)
		}
		if len(c.Args) != 2 {
			t.Fatalf("planned call dropped an argument: %#v", c)
		}
		switch plan.Kinds[diff.CallKey(c.Fn, c.Args)] {
		case HeldOutFresh:
			fresh++
		case HeldOutPerturbed:
			perturbed++
		default:
			t.Fatalf("planned call has no class: %#v", c)
		}
	}
	if fresh == 0 || perturbed == 0 {
		t.Fatalf("plan = %d fresh, %d perturbed; want both", fresh, perturbed)
	}
	if plan.Requested != 3 || plan.Seed != 99 {
		t.Fatalf("plan metadata = requested %d seed %d", plan.Requested, plan.Seed)
	}
	if plan.Bounds != (HeldOutBounds{States: 100, Depth: 8}) || plan.Bounds != DefaultHeldOutBounds() {
		t.Fatalf("explorer bounds = %+v, want upstream default 100 states and depth 8", plan.Bounds)
	}
	if _, err := PlanHeldOut(dir, 0, 99); err == nil {
		t.Fatal("zero held-out cases was accepted")
	}
}

func TestPlanHeldOutSeedReplaysAndCountsEachExport(t *testing.T) {
	dir := t.TempDir()
	manifest := `{"unit":"src/a.ts","exports":[
		{"name":"f","params":["string","number"]},
		{"name":"g","params":["string","number"]}
	]}`
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	recorded := []cases.Case{
		{Fn: "f", Args: []any{"abc", 2.0}},
		{Fn: "g", Args: []any{"xyz", -1.0}},
	}
	if err := cases.Write(filepath.Join(dir, "cases.jsonl"), recorded); err != nil {
		t.Fatal(err)
	}
	first, err := PlanHeldOut(dir, 5, 42)
	if err != nil {
		t.Fatal(err)
	}
	again, err := PlanHeldOut(dir, 5, 42)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first.Calls, again.Calls) || !reflect.DeepEqual(first.Kinds, again.Kinds) || first.Seed != again.Seed {
		t.Fatal("the same held-out seed did not replay the same prepared draw")
	}
	other, err := PlanHeldOut(dir, 5, 43)
	if err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(first.Calls, other.Calls) {
		t.Fatal("two held-out seeds produced the same draw")
	}
	fresh := map[string]int{}
	perturbed := 0
	for _, c := range first.Calls {
		switch first.Kinds[diff.CallKey(c.Fn, c.Args)] {
		case HeldOutFresh:
			fresh[c.Fn]++
		case HeldOutPerturbed:
			perturbed++
		default:
			t.Fatalf("planned call has no class: %#v", c)
		}
	}
	if fresh["f"] == 0 || fresh["g"] == 0 {
		t.Fatalf("fresh inputs by export = %v, want both exports drawn", fresh)
	}
	if perturbed == 0 {
		t.Fatalf("draw = %#v, want perturbed recorded inputs too", first.Calls)
	}
	random, err := PlanHeldOut(dir, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if random.Seed == 0 {
		t.Fatal("a zero held-out seed was not replaced by a fresh one")
	}
}

func TestPlanHeldOutLeavesMarkerBindingsAlone(t *testing.T) {
	if plainHeldOutValue(map[string]any{"$number": "-0"}) {
		t.Fatal("a wire marker was treated as a plain value")
	}
	if !plainHeldOutValue([]any{"text", 2.0, map[string]any{"nested": true}}) {
		t.Fatal("a plain nested value was rejected")
	}
}
