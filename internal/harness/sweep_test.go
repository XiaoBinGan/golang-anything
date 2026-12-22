package harness

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func stringPtr(s string) *string { return &s }

func TestSweepSizesAreCheckedAgainstTheFunctionsOwnRecordedCalls(t *testing.T) {
	text := "{\"fn\":\"a\",\"args\":[1]}\n" +
		"{\"fn\":\"b\",\"args\":[1]}\n" +
		"\n" +
		"{\"fn\":\"a\",\"class\":\"a\",\"args\":[1]}\n" +
		"{\"fn\":\"a\",\"args\":[2]}\n"
	if err := CheckSizes(&text, "a", []int{1, 2}); err != nil {
		t.Fatalf("sizes 1,2: %v", err)
	}
	if err := CheckSizes(nil, "a", []int{9}); err != nil {
		t.Fatalf("no recording: %v", err)
	}
	err := CheckSizes(&text, "a", []int{1, 3})
	if err == nil || err.Error() != "batch size 3 is more than the 2 recorded calls of `a`. Use sizes from 1 to 2" {
		t.Fatalf("a size 3 err = %v", err)
	}
	err = CheckSizes(&text, "b", []int{2})
	if err == nil || !strings.Contains(err.Error(), "1 recorded call of `b`") {
		t.Fatalf("b size 2 err = %v", err)
	}
	err = CheckSizes(&text, "c", []int{1})
	if err == nil || !strings.Contains(err.Error(), "no recorded calls") {
		t.Fatalf("c size 1 err = %v", err)
	}
}

func TestSweepSizeCheckUsesTheFirstOversizedRequestAndIgnoresClasses(t *testing.T) {
	text := "{\"fn\":\"a\",\"class\":null,\"args\":[]}\n" +
		"{\"fn\":\"a\",\"args\":[]}\n" +
		"{\"fn\":\"a\",\"args\":[]}\n" +
		"{\"fn\":1,\"args\":[]}\n" +
		"not json\n"
	// Stop before the malformed line: only the first three lines matter here.
	valid := "{\"fn\":\"a\",\"class\":null,\"args\":[]}\n" +
		"{\"fn\":\"a\",\"args\":[]}\n" +
		"{\"fn\":\"a\",\"args\":[]}\n" +
		"{\"fn\":1,\"args\":[]}\n"
	err := CheckSizes(&valid, "a", []int{1, 3, 4})
	if err == nil || !strings.HasPrefix(err.Error(), "batch size 3 is more than the 2 recorded calls") {
		t.Fatalf("out-of-order oversized err = %v", err)
	}
	if err := CheckSizes(&valid, "a", []int{1, 2}); err != nil {
		t.Fatalf("valid sizes: %v", err)
	}
	if err := CheckSizes(&text, "a", []int{1}); err == nil || !strings.Contains(err.Error(), "cases.jsonl:0") {
		t.Fatalf("malformed line err = %v", err)
	}
	// A missing function name is not a case of the empty function name.
	if err := CheckSizes(&valid, "", []int{1}); err == nil || !strings.Contains(err.Error(), "no recorded calls") {
		t.Fatalf("missing fn counted: %v", err)
	}
}

func TestSweepCustomSizesAreBoundedAndUnique(t *testing.T) {
	got, err := Sizes(stringPtr("1, 5,10"))
	if err != nil || !reflect.DeepEqual(got, []int{1, 5, 10}) {
		t.Fatalf("Sizes = %v, %v", got, err)
	}
	got, err = Sizes(nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("Sizes(nil) = %v, %v", got, err)
	}
	for _, bad := range []string{
		"",
		"0",
		"1,2,1",
		"4.5",
		"-2",
		"1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17",
	} {
		if _, err := Sizes(stringPtr(bad)); err == nil {
			t.Fatalf("Sizes(%q) accepted", bad)
		}
	}
	_, err = Sizes(stringPtr("0"))
	if err == nil || err.Error() != "use at most 16 different positive batch sizes" {
		t.Fatalf("zero size err = %v", err)
	}
	_, err = Sizes(stringPtr("4.5"))
	if err == nil || err.Error() != "batch sizes must be comma-separated positive integers" {
		t.Fatalf("non-integer err = %v", err)
	}
	// Exactly 16 distinct sizes are allowed.
	many := "1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16"
	if got, err := Sizes(stringPtr(many)); err != nil || len(got) != 16 {
		t.Fatalf("Sizes(16) = %v, %v", got, err)
	}
}

func TestSweepValidateFunctionNamesTheInput(t *testing.T) {
	for _, name := range []string{"f", "  f  "} {
		if err := ValidateFunction(name, InputCLI); err != nil {
			t.Fatalf("ValidateFunction(%q, CLI) = %v", name, err)
		}
	}
	for _, name := range []string{"", "   ", " :x"} {
		if err := ValidateFunction(name, InputCLI); err == nil || err.Error() != "--batch-sweep needs a non-empty function name" {
			t.Fatalf("CLI empty err for %q = %v", name, err)
		}
		if err := ValidateFunction(name, InputMCP); err == nil || err.Error() != "`batch_sweep` must be a non-empty function name" {
			t.Fatalf("MCP empty err for %q = %v", name, err)
		}
	}
	err := ValidateFunction("a:b", InputCLI)
	if err == nil || err.Error() != "batch sweep takes the function name alone; use --batch-sweep a" {
		t.Fatalf("CLI colon err = %v", err)
	}
	err = ValidateFunction("my fn:param", InputCLI)
	if err == nil || err.Error() != "batch sweep takes the function name alone; use --batch-sweep 'my fn'" {
		t.Fatalf("CLI quoted err = %v", err)
	}
	err = ValidateFunction("a:b", InputMCP)
	if err == nil || err.Error() != "`batch_sweep` must be the function name alone; use \"batch_sweep\": \"a\"" {
		t.Fatalf("MCP colon err = %v", err)
	}
	err = ValidateFunction("<é x>:p", InputMCP)
	if err == nil || err.Error() != "`batch_sweep` must be the function name alone; use \"batch_sweep\": \"<é x>\"" {
		t.Fatalf("MCP escaping err = %v", err)
	}
}

func TestSweepReportMarshalsTimingsFlat(t *testing.T) {
	rec := 4
	orig := 12.34
	report := Report{
		Schema:       "golang-anything/batch-sweep@1",
		Function:     "f",
		Parameter:    "n",
		OriginalFile: "src/index.ts",
		Machine:      Machine{Cores: 8},
		Notes:        []string{"note"},
		Timings: Timings{
			Cases:           3,
			Trials:          5,
			RecommendedSize: &rec,
			Rows: []Row{{
				Size: 4, Tail: 0, OriginalNS: orig, BatchNS: 5.67, Speedup: 2.18, Wins: 4,
				Samples: []Sample{{OriginalNS: orig, BatchNS: 5.67}},
			}},
		},
	}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{
		`"schema":"golang-anything/batch-sweep@1"`,
		`"original_file":"src/index.ts"`,
		`"recommended_size":4`,
		`"cases":3`,
		`"trials":5`,
		`"samples":[{"original_ns":12.34,"batch_ns":5.67}]`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("JSON missing %s: %s", want, text)
		}
	}
	if strings.Contains(text, `"Timings"`) {
		t.Fatalf("timings nested instead of flattened: %s", text)
	}
	var back Report
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !reflect.DeepEqual(back, report) {
		t.Fatalf("round trip = %#v, want %#v", back, report)
	}
}

func TestSweepReportLinesTableAndRecommendation(t *testing.T) {
	rec := 4
	report := Report{
		Function:     "f",
		Parameter:    "n",
		OriginalFile: "src/index.ts",
		Machine:      Machine{Cores: 8, Load: ptrFloat(2.5)},
		Notes:        []string{"verified note"},
		Timings: Timings{
			Cases:           3,
			Trials:          5,
			RecommendedSize: &rec,
			Rows: []Row{{
				Size: 4, Tail: 0, OriginalNS: 12.34, BatchNS: 5.67, Speedup: 2.18, Wins: 4,
			}},
		},
	}
	want := []string{
		"Machine: load 2.50 on 8 cores.",
		"verified note",
		"JavaScript baseline from src/index.ts",
		"f over 3 recorded calls, batching n. Includes construction, packing and readback.",
		"size   tail   JS ns/item   batch ns/item   speedup   wins",
		"   4      0        12.34            5.67     2.18x   4/5",
		"Smallest sustained win among tested sizes: 4.",
		"A sustained win needs at least 4/5 faster trials and 1.05x median paired speedup at this size and every larger tested size.",
	}
	got := report.Lines()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Lines =\n%q\nwant\n%q", got, want)
	}
	report.RecommendedSize = nil
	got = report.Lines()
	if got[len(got)-2] != "No sustained win at the tested sizes. Keep the scalar JS path for this workload." {
		t.Fatalf("no-win line = %q", got[len(got)-2])
	}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"recommended_size":null`) {
		t.Fatalf("nil recommendation must be explicit null: %s", raw)
	}
}

func ptrFloat(v float64) *float64 { return &v }
