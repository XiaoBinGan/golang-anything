package coverage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func auditFixture(t *testing.T, manifest string, rows []string, intervals ...string) AuditReport {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	body := strings.Join(rows, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	specs := make([]Interval, 0, len(intervals))
	for _, s := range intervals {
		iv, err := ParseInterval(s)
		if err != nil {
			t.Fatal(err)
		}
		specs = append(specs, iv)
	}
	r, err := Audit(dir, specs)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func auditHas(r AuditReport, code string) bool {
	for _, f := range r.Findings {
		if f.Code == code {
			return true
		}
	}
	return false
}

func TestAuditSeparatesInputListsNumbersShapesAndReturns(t *testing.T) {
	manifest := `{"unit":"example","exports":[{"name":"score","params":[{"name":"ratio","type":"number"},{"name":"scale","type":"number"}]}]}`
	rows := []string{
		`{"fn":"score","args":[0.25,1],"ok":2}`,
		`{"fn":"score","args":[0.25,1],"ok":1,"from":"PRIVATE"}`,
		`{"fn":"score","args":[0.25,2],"ok":{"$num":"-0"}}`,
		`{"fn":"score","args":[0.5,2],"ok":{"$num":"Infinity"}}`,
		`{"fn":"score","args":[0.75,2],"error":"PRIVATE"}`,
		`{"fn":"score","args":[{"$num":"-0"}],"ok":1}`,
		`{"fn":"score","args":[1],"ok":2}`,
		`{"fn":"score","args":[2],"ok":2}`,
		`{"fn":"score","args":[-1],"ok":0}`,
		`{"fn":"score","args":[{"$num":"NaN"}],"ok":2}`,
		`{"fn":"score","args":["PRIVATE"],"panic":"PRIVATE"}`,
		`{"fn":"score","args":[{"$PRIVATE":0}],"ok":"PRIVATE"}`,
		`{"fn":"score","args":[],"ok":0}`,
		`{"fn":"PRIVATE","args":[],"ok":0}`,
	}
	r := auditFixture(t, manifest, rows, "score:0:0:1")
	if r.Cases != 14 || r.UnrecognizedCases != 1 {
		t.Fatalf("cases=%d unrecognized=%d", r.Cases, r.UnrecognizedCases)
	}
	if !auditHas(r, "unrecognized_cases") {
		t.Fatal("unrecognized case not reported")
	}
	f := r.Functions[0]
	if f.Cases != 13 || f.Threw != 2 || f.DistinctInputs != 12 {
		t.Fatalf("function=%+v", f)
	}
	if f.Parameters[0].Shapes["negative_zero"] != 1 || f.Parameters[1].Omitted != 8 {
		t.Fatalf("parameters=%+v", f.Parameters)
	}
	rng := f.Intervals[0]
	if rng.Interior != 5 || rng.DistinctInteriorValues != 3 || rng.DistinctInteriorInputs != 4 {
		t.Fatalf("interior=%+v", rng)
	}
	if rng.ThrewInside != 1 || rng.FiniteReturnsInside != 3 {
		t.Fatalf("interior results=%+v", rng)
	}
	if rng.Below != 1 || rng.Above != 1 || rng.AtLower != 1 || rng.AtUpper != 1 || rng.Omitted != 1 || rng.NonNumeric != 2 || rng.NonFinite != 1 {
		t.Fatalf("counters=%+v", rng)
	}
	if rng.Quarters != [4]int{0, 3, 1, 1} {
		t.Fatalf("quarters=%v", rng.Quarters)
	}
	if !auditHas(r, "thin_interior") || auditHas(r, "missing_boundary") {
		t.Fatalf("findings=%+v", r.Findings)
	}
	if strings.Contains(RenderAudit(r), "PRIVATE") {
		t.Fatal("human audit leaked a recorded value")
	}
}

func TestAuditMeasuresJointCoverageAndBothOrdersIncludingTies(t *testing.T) {
	manifest := `{"unit":"example","exports":[{"name":"score","params":[{"name":"ratio","type":"number"},{"name":"scale","type":"number"}]}]}`
	rows := []string{
		`{"fn":"score","args":[0.2,0.0],"ok":1}`,
		`{"fn":"score","args":[0.4,0.8],"ok":1}`,
		`{"fn":"score","args":[0.3,0.6],"ok":1}`,
		`{"fn":"score","args":[0.6,0.3],"ok":1}`,
		`{"fn":"score","args":[0.7,1.0],"ok":1}`,
		`{"fn":"score","args":[0.4,-1.0],"ok":1}`,
		`{"fn":"score","args":[0.5,2.0],"ok":1}`,
		`{"fn":"score","args":[0.5,2.0],"ok":1}`,
		`{"fn":"score","args":[0.5,2.0],"ok":1}`,
		`{"fn":"score","args":[0.5,2.0],"ok":1}`,
		`{"fn":"score","args":[0.5,2.0],"ok":1}`,
	}
	r := auditFixture(t, manifest, rows, "score:1:0:1", "score:0:0:1")
	f := r.Functions[0]
	if f.Intervals[0].Interior != 11 || f.Intervals[0].InteriorWithOthersInRange != 5 || f.Intervals[1].InteriorWithOthersInRange != 3 {
		t.Fatalf("intervals=%+v", f.Intervals)
	}
	pair := f.Pairs[0]
	if pair.Left != 0 || pair.Right != 1 || pair.Less != 3 || pair.Equal != 0 || pair.Greater != 2 {
		t.Fatalf("pair=%+v", pair)
	}
	if !auditHas(r, "thin_joint") || !auditHas(r, "missing_equality") {
		t.Fatalf("findings=%+v", r.Findings)
	}
	rows = append(rows, `{"fn":"score","args":[0.5,0.5],"ok":1}`)
	after := auditFixture(t, manifest, rows, "score:1:0:1", "score:0:0:1")
	if after.Functions[0].Pairs[0].Equal != 1 || auditHas(after, "missing_equality") || auditHas(after, "thin_joint") {
		t.Fatalf("after=%+v findings=%+v", after.Functions[0].Pairs[0], after.Findings)
	}
}

func TestAuditCountsKeywordArgumentsMissingExportsAndConstructorFailures(t *testing.T) {
	manifest := `{
		"unit":"example",
		"exports":[
			{"name":"score","params":[{"name":"ratio","type":"number"},{"name":"scale","type":"number","keyword_only":true}]},
			{"name":"absent","params":[]}
		],
		"classes":[{"name":"Box","methods":[{"name":"read"},{"name":"write"}]}]
	}`
	rows := []string{
		`{"fn":"score","args":[1],"kwargs":{"scale":0.5},"ok":1}`,
		`{"fn":"score","args":[1],"kwargs":{"scale":1.0},"ok":1}`,
		`{"class":"Box","ctor":[],"calls":[{"method":"write","args":[]}],"results":[{"error":"PRIVATE"}]}`,
		`{"class":"Box","ctor":[],"calls":[{"method":"read","args":[]}],"results":[{"ok":true},{"ok":0}]}`,
	}
	r := auditFixture(t, manifest, rows, "score:1:0:1")
	if r.Functions[0].DistinctInputs != 2 || r.Functions[0].Parameters[1].Distinct != 2 || r.Functions[0].Intervals[0].Interior != 1 {
		t.Fatalf("function=%+v", r.Functions[0])
	}
	if r.Classes[0].ConstructorErrors != 1 || r.Classes[0].Methods["read"] != 1 || r.Classes[0].Methods["write"] != 0 {
		t.Fatalf("class=%+v", r.Classes[0])
	}
	if !auditHas(r, "missing_export") || !auditHas(r, "missing_method") {
		t.Fatalf("findings=%+v", r.Findings)
	}
}

func TestAuditDiagnosesErrorsNoInteriorAndSkippedCOutcomes(t *testing.T) {
	manifest := `{"unit":"example","exports":[{"name":"score","params":[{"name":"ratio","type":"number"},{"name":"scale","type":"number"}]}]}`
	rows := []string{`{"fn":"score","args":[0,0],"error":"crash: PRIVATE"}`}
	r := auditFixture(t, manifest, rows, "score:0:0:1")
	for _, code := range []string{"no_interior", "missing_boundary", "thin_inputs", "errors_only"} {
		if !auditHas(r, code) {
			t.Errorf("missing finding %q in %+v", code, r.Findings)
		}
	}
	cAbi := `{"unit":"example","kind":"c-abi","exports":[{"name":"score","params":[{"name":"ratio","type":"number"},{"name":"scale","type":"number"}]}]}`
	skipped := auditFixture(t, cAbi, rows)
	if skipped.Functions[0].NotRerun != 1 || !auditHas(skipped, "no_replayable_cases") {
		t.Fatalf("skipped=%+v", skipped.Functions[0])
	}
}

func TestAuditDoesNotAskForVariedArgumentsOnParameterlessFunction(t *testing.T) {
	manifest := `{"unit":"example","exports":[{"name":"ping","params":[]}]}`
	rows := []string{`{"fn":"ping","args":[],"ok":1}`, `{"fn":"ping","args":[],"ok":2}`}
	r := auditFixture(t, manifest, rows)
	if auditHas(r, "thin_inputs") {
		t.Fatalf("parameterless function got thin_inputs: %+v", r.Findings)
	}
}

func TestAuditPythonExactNumbersAndMalformedInput(t *testing.T) {
	manifest := `{"unit":"example","language":"python","exports":[{"name":"f","params":[{"name":"x","type":"number"}]}]}`
	rows := []string{
		`{"fn":"f","args":[{"$int":"9007199254740992"}],"ok":1}`,
		`{"fn":"f","args":[{"$int":"9007199254740993"}],"ok":1}`,
		`{"fn":"f","args":[{"$float":"2.0"}],"ok":1}`,
	}
	r := auditFixture(t, manifest, rows, "f:0:9007199254740992:9007199254740994")
	if r.Functions[0].Parameters[0].Shapes["positive_integer"] != 2 || r.Functions[0].Parameters[0].Shapes["zero"] != 0 {
		t.Fatalf("shapes=%+v", r.Functions[0].Parameters[0].Shapes)
	}
	if r.Functions[0].Intervals[0].NonNumeric != 1 {
		t.Fatalf("non_numeric=%d", r.Functions[0].Intervals[0].NonNumeric)
	}
}
