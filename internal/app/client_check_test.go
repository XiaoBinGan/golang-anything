package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// clientRows builds evidence rows that should pass, including the memory suite's peak_bytes.
func clientRows(t *testing.T, suite ClientSuite) []any {
	t.Helper()
	cases, err := ClientCaseList(suite)
	if err != nil {
		t.Fatal(err)
	}
	rows := make([]any, len(cases))
	for i, c := range cases {
		expect, ok := c.Expect.(map[string]any)
		if !ok {
			t.Fatalf("suite %s case %d: expected an object", suite, i+1)
		}
		observed := make(map[string]any, len(expect)+1)
		for k, v := range expect {
			observed[k] = v
		}
		if suite == ClientSuiteMemory {
			observed["peak_bytes"] = 4096
		}
		rows[i] = map[string]any{"case": i + 1, "input": c.Input, "observed": observed}
	}
	return rows
}

func clientEvidence(t *testing.T, suite ClientSuite, tweak func(i int, row map[string]any)) []byte {
	t.Helper()
	rows := clientRows(t, suite)
	if tweak != nil {
		for i, row := range rows {
			tweak(i, row.(map[string]any))
		}
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestClientCheckSuiteTable(t *testing.T) {
	want := []struct {
		suite ClientSuite
		cases int
	}{
		{ClientSuiteSSE, 84},
		{ClientSuiteRetry, 4},
		{ClientSuiteCancel, 6},
		{ClientSuiteSchema, 6},
		{ClientSuiteCredentials, 4},
		{ClientSuiteMemory, 3},
		{ClientSuiteTransport, 9},
	}
	suites := ClientSuites()
	if len(suites) != len(want) {
		t.Fatalf("suite table has %d entries, want %d", len(suites), len(want))
	}
	for i, w := range want {
		if suites[i] != w.suite {
			t.Errorf("suite %d is %q, want %q", i, suites[i], w.suite)
		}
		parsed, err := ParseClientSuite(string(w.suite))
		if err != nil || parsed != w.suite {
			t.Errorf("ParseClientSuite(%q) = %q, %v", w.suite, parsed, err)
		}
		raw, err := ClientPlan(w.suite)
		if err != nil {
			t.Fatalf("plan %s: %v", w.suite, err)
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var plan []map[string]any
		if err := dec.Decode(&plan); err != nil {
			t.Fatalf("plan %s is not JSON: %v", w.suite, err)
		}
		if len(plan) != w.cases {
			t.Errorf("suite %s plans %d cases, want %d", w.suite, len(plan), w.cases)
		}
		for j, row := range plan {
			if len(row) != 2 {
				t.Errorf("suite %s case %d plan row has %d keys, want case and input: %v", w.suite, j+1, len(row), row)
			}
			if row["case"] != json.Number(strconv.Itoa(j+1)) {
				t.Errorf("suite %s plan case order: row %d is %v", w.suite, j+1, row["case"])
			}
			if _, ok := row["input"]; !ok {
				t.Errorf("suite %s case %d has no input", w.suite, j+1)
			}
			if _, ok := row["observed"]; ok {
				t.Errorf("suite %s case %d leaks an observation in the plan", w.suite, j+1)
			}
		}
	}
	for _, bad := range []string{"", "SSE", "unknown", "Transport"} {
		if _, err := ParseClientSuite(bad); err == nil {
			t.Errorf("ParseClientSuite(%q) must fail", bad)
		}
		if _, err := ClientPlan(ClientSuite(bad)); err == nil {
			t.Errorf("ClientPlan(%q) must fail", bad)
		}
	}
}

func TestClientCheckRetryCancelAndMemoryVectors(t *testing.T) {
	cases, err := ClientCaseList(ClientSuiteRetry)
	if err != nil {
		t.Fatal(err)
	}
	if got := cases[0].Input.(map[string]any)["statuses"]; !reflect.DeepEqual(got, []any{json.Number("429"), json.Number("503"), json.Number("200")}) {
		t.Errorf("retry case 1 statuses: %v", got)
	}
	if got := cases[0].Expect.(map[string]any)["attempts_ms"]; !reflect.DeepEqual(got, []any{json.Number("0"), json.Number("2000"), json.Number("2200")}) {
		t.Errorf("retry case 1 attempts: %v", got)
	}
	if got := cases[3].Input.(map[string]any)["retry_after_s"]; got != json.Number("5") {
		t.Errorf("retry case 4 retry_after_s: %v", got)
	}
	cases, err = ClientCaseList(ClientSuiteCancel)
	if err != nil {
		t.Fatal(err)
	}
	if got := cases[4].Expect.(map[string]any); got["reason"] != "timeout" {
		t.Errorf("cancel case 5 reason: %v", got["reason"])
	}
	if got := cases[5].Expect.(map[string]any)["stop_ms"]; got != json.Number("200") {
		t.Errorf("cancel case 6 stop_ms: %v", got)
	}
	cases, err = ClientCaseList(ClientSuiteMemory)
	if err != nil {
		t.Fatal(err)
	}
	if got := cases[1].Expect.(map[string]any)["bytes"]; got != json.Number("4194304") {
		t.Errorf("memory case 2 bytes: %v", got)
	}
}
func TestClientCheckNoMissingReorderedOrSharedWrongAnswers(t *testing.T) {
	for _, suite := range ClientSuites() {
		t.Run(string(suite), func(t *testing.T) {
			raw := clientEvidence(t, suite, nil)
			failed, err := ValidateClientEvidence(suite, raw)
			if err != nil {
				t.Fatalf("valid evidence refused: %v", err)
			}
			if len(failed) != 0 {
				t.Fatalf("valid evidence failed cases %v", failed)
			}

			rows := clientRows(t, suite)
			first := rows[0].(map[string]any)
			if suite == ClientSuiteMemory {
				first["observed"].(map[string]any)["peak_bytes"] = 262145
			} else {
				first["observed"] = nil
			}
			tampered, err := json.Marshal(rows)
			if err != nil {
				t.Fatal(err)
			}
			failed, err = ValidateClientEvidence(suite, tampered)
			if err != nil || !reflect.DeepEqual(failed, []int{1}) {
				t.Errorf("one wrong observation: failed=%v err=%v", failed, err)
			}

			rows = clientRows(t, suite)
			rows[0].(map[string]any)["case"] = 2
			tampered, _ = json.Marshal(rows)
			if _, err := ValidateClientEvidence(suite, tampered); err == nil {
				t.Error("a reordered case must be refused")
			}

			rows = clientRows(t, suite)
			rows = rows[:len(rows)-1]
			tampered, _ = json.Marshal(rows)
			if _, err := ValidateClientEvidence(suite, tampered); err == nil {
				t.Error("missing observations must be refused")
			}
		})
	}
}

func TestClientCheckMemoryPeakRule(t *testing.T) {
	tests := []struct {
		name    string
		present bool
		peak    any
		want    []int
	}{
		{"at lower bound", true, 4096, []int{}},
		{"below lower bound", true, 4095, []int{1}},
		{"at budget", true, 262144, []int{}},
		{"above budget", true, 262145, []int{1}},
		{"negative", true, json.Number("-1"), []int{1}},
		{"string", true, "4096", []int{1}},
		{"fraction", true, json.Number("4096.0"), []int{1}},
		{"null", true, nil, []int{1}},
		{"absent", false, nil, []int{1}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rows := clientRows(t, ClientSuiteMemory)
			observed := rows[0].(map[string]any)["observed"].(map[string]any)
			if tc.present {
				observed["peak_bytes"] = tc.peak
			} else {
				delete(observed, "peak_bytes")
			}
			raw, err := json.Marshal(rows)
			if err != nil {
				t.Fatal(err)
			}
			failed, err := ValidateClientEvidence(ClientSuiteMemory, raw)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(failed, tc.want) {
				t.Errorf("failed = %v, want %v", failed, tc.want)
			}
		})
	}

	// A peak is only special where the case declares a budget; elsewhere it is an extra field.
	rows := clientRows(t, ClientSuiteSSE)
	rows[0].(map[string]any)["observed"].(map[string]any)["peak_bytes"] = 4096
	raw, _ := json.Marshal(rows)
	failed, err := ValidateClientEvidence(ClientSuiteSSE, raw)
	if err != nil || !reflect.DeepEqual(failed, []int{1}) {
		t.Errorf("peak_bytes outside memory: failed=%v err=%v", failed, err)
	}

	// Removing the peak and leaving another mismatch still fails.
	rows = clientRows(t, ClientSuiteMemory)
	observed := rows[0].(map[string]any)["observed"].(map[string]any)
	delete(observed, "bytes")
	raw, _ = json.Marshal(rows)
	failed, err = ValidateClientEvidence(ClientSuiteMemory, raw)
	if err != nil || !reflect.DeepEqual(failed, []int{1}) {
		t.Errorf("missing bytes with valid peak: failed=%v err=%v", failed, err)
	}

	// Extra fields other than peak_bytes also fail.
	rows = clientRows(t, ClientSuiteMemory)
	rows[0].(map[string]any)["observed"].(map[string]any)["extra"] = 1
	raw, _ = json.Marshal(rows)
	failed, err = ValidateClientEvidence(ClientSuiteMemory, raw)
	if err != nil || !reflect.DeepEqual(failed, []int{1}) {
		t.Errorf("extra observed field: failed=%v err=%v", failed, err)
	}
}

func TestClientCheckEvidenceStructure(t *testing.T) {
	suite := ClientSuiteSSE
	valid := clientEvidence(t, suite, nil)

	cases := []struct {
		name string
		raw  []byte
		want string
	}{
		{"invalid JSON", []byte("{"), "invalid evidence JSON"},
		{"trailing JSON", append(append([]byte{}, valid...), []byte(" {}")...), "invalid evidence JSON"},
		{"not an array", []byte(`{"cases":[]}`), "expected an array of observations"},
		{"null", []byte(`null`), "expected an array of observations"},
		{"too large", bytes.Repeat([]byte(" "), MaxClientEvidenceBytes+1), "evidence exceeds 1 MiB"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ValidateClientEvidence(suite, tc.raw)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}

	t.Run("missing and extra rows", func(t *testing.T) {
		rows := clientRows(t, suite)
		short, _ := json.Marshal(rows[:len(rows)-1])
		if _, err := ValidateClientEvidence(suite, short); err == nil || !strings.Contains(err.Error(), "incomplete or extra observations") {
			t.Errorf("short evidence: %v", err)
		}
		extra, _ := json.Marshal(append(rows, map[string]any{"case": 999}))
		if _, err := ValidateClientEvidence(suite, extra); err == nil || !strings.Contains(err.Error(), "incomplete or extra observations") {
			t.Errorf("extra evidence: %v", err)
		}
	})

	t.Run("strict rows", func(t *testing.T) {
		check := func(name string, mutate func(row map[string]any)) {
			t.Helper()
			rows := clientRows(t, suite)
			mutate(rows[0].(map[string]any))
			raw, err := json.Marshal(rows)
			if err != nil {
				t.Fatal(err)
			}
			_, err = ValidateClientEvidence(suite, raw)
			if err == nil || !strings.Contains(err.Error(), "missing, reordered or changed case 1") {
				t.Errorf("%s: err = %v", name, err)
			}
		}
		check("extra row key", func(row map[string]any) { row["extra"] = true })
		check("missing observed", func(row map[string]any) { delete(row, "observed") })
		check("changed input", func(row map[string]any) {
			row["input"].(map[string]any)["split"] = json.Number("999")
		})
		check("case is a string", func(row map[string]any) { row["case"] = "1" })
		check("case is a float", func(row map[string]any) { row["case"] = json.Number("1.0") })
		check("missing input", func(row map[string]any) { delete(row, "input") })
	})
}

func TestClientCheckRunAndArguments(t *testing.T) {
	dir := t.TempDir()
	original := filepath.Join(dir, "original.json")
	candidate := filepath.Join(dir, "candidate.json")
	write := func(path string, raw []byte) {
		t.Helper()
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(original, clientEvidence(t, ClientSuiteRetry, nil))
	write(candidate, clientEvidence(t, ClientSuiteRetry, nil))

	raw, passed, err := RunClientCheck(ClientSuiteRetry, original, candidate)
	if err != nil || !passed {
		t.Fatalf("matching captures: passed=%v err=%v", passed, err)
	}
	var result ClientCheckResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if result.Cases != 4 || !result.Passed || len(result.OriginalFailed) != 0 || len(result.CandidateFailed) != 0 {
		t.Errorf("unexpected report: %+v", result)
	}
	if !strings.Contains(string(raw), `"original_failed":[]`) ||
		!strings.Contains(string(raw), `"candidate_failed":[]`) {
		t.Errorf("empty failure lists must be JSON arrays: %s", raw)
	}

	// One side failing reports only that side.
	bad := filepath.Join(dir, "candidate-bad.json")
	write(bad, clientEvidence(t, ClientSuiteRetry, func(i int, row map[string]any) {
		if i == 0 {
			row["observed"] = nil
		}
	}))
	raw, passed, err = RunClientCheck(ClientSuiteRetry, original, bad)
	if err != nil || passed {
		t.Fatalf("bad candidate: passed=%v err=%v", passed, err)
	}
	result = ClientCheckResult{}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if result.Passed || len(result.OriginalFailed) != 0 || !reflect.DeepEqual(result.CandidateFailed, []int{1}) {
		t.Errorf("unexpected report: %+v", result)
	}

	// Both sides failing.
	badOriginal := filepath.Join(dir, "original-bad.json")
	write(badOriginal, clientEvidence(t, ClientSuiteRetry, func(i int, row map[string]any) {
		if i == 3 {
			row["observed"] = nil
		}
	}))
	check, err := CheckClientEvidence(ClientSuiteRetry, badOriginal, bad)
	if err != nil {
		t.Fatal(err)
	}
	if check.Passed || !reflect.DeepEqual(check.OriginalFailed, []int{4}) || !reflect.DeepEqual(check.CandidateFailed, []int{1}) {
		t.Errorf("unexpected check: %+v", check)
	}

	// One-sided arguments are an error.
	for _, args := range [][2]string{{original, ""}, {"", candidate}} {
		if _, _, err := RunClientCheck(ClientSuiteRetry, args[0], args[1]); err == nil || !strings.Contains(err.Error(), "supply both --original and --candidate") {
			t.Errorf("one-sided args %v: %v", args, err)
		}
	}
	if _, err := CheckClientEvidence(ClientSuiteRetry, "", ""); err == nil || !strings.Contains(err.Error(), "supply both --original and --candidate") {
		t.Errorf("CheckClientEvidence with no paths: %v", err)
	}

	// Neither argument prints the plan and passes.
	raw, passed, err = RunClientCheck(ClientSuiteMemory, "", "")
	if err != nil || !passed {
		t.Fatalf("plan mode: passed=%v err=%v", passed, err)
	}
	var plan []map[string]any
	if err := json.Unmarshal(raw, &plan); err != nil || len(plan) != 3 {
		t.Errorf("plan mode output: %s err=%v", raw, err)
	}

	// Same path, or a symlink to it, is not two captures.
	if _, err := CheckClientEvidence(ClientSuiteRetry, original, original); err == nil || !strings.Contains(err.Error(), "provide separate captures") {
		t.Errorf("same path: %v", err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(original, link); err == nil {
		if _, err := CheckClientEvidence(ClientSuiteRetry, original, link); err == nil || !strings.Contains(err.Error(), "provide separate captures") {
			t.Errorf("symlinked path: %v", err)
		}
	}

	// File and JSON errors surface as errors.
	if _, err := CheckClientEvidence(ClientSuiteRetry, filepath.Join(dir, "missing.json"), candidate); err == nil {
		t.Error("a missing evidence file must fail")
	}
	broken := filepath.Join(dir, "broken.json")
	write(broken, []byte("not json"))
	if _, err := CheckClientEvidence(ClientSuiteRetry, broken, candidate); err == nil || !strings.Contains(err.Error(), "invalid evidence JSON") {
		t.Errorf("broken evidence: %v", err)
	}

	// Unknown suites fail in every entry point.
	for name, call := range map[string]func() error{
		"ClientCaseList":         func() error { _, err := ClientCaseList("nope"); return err },
		"ClientPlan":             func() error { _, err := ClientPlan("nope"); return err },
		"ValidateClientEvidence": func() error { _, err := ValidateClientEvidence("nope", []byte("[]")); return err },
		"CheckClientEvidence":    func() error { _, err := CheckClientEvidence("nope", original, candidate); return err },
		"RunClientCheck":         func() error { _, _, err := RunClientCheck("nope", "", ""); return err },
	} {
		if err := call(); err == nil {
			t.Errorf("%s accepted an unknown suite", name)
		}
	}
}

func TestClientLocalTransport(t *testing.T) {
	switch runtime.GOOS {
	case "linux", "darwin", "windows":
	default:
		t.Skipf("unsupported host %s", runtime.GOOS)
	}
	raw, err := ClientLocalTransport()
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var rows []map[string]any
	if err := dec.Decode(&rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("local transport emitted %d rows, want 3", len(rows))
	}
	offset := 1
	if runtime.GOOS == "darwin" {
		offset = 4
	} else if runtime.GOOS == "windows" {
		offset = 7
	}
	for i, row := range rows {
		if len(row) != 3 {
			t.Errorf("row %d keys: %v", i+1, row)
		}
		if row["case"] != json.Number(strconv.Itoa(offset+i)) {
			t.Errorf("row %d case = %v, want %d", i+1, row["case"], offset+i)
		}
	}
	first := rows[0]["observed"].(map[string]any)
	if first["status"] != json.Number("200") || first["body"] != "ok" || first["id"] != "abc" {
		t.Errorf("first observation: %v", first)
	}
	second := rows[1]["observed"].(map[string]any)
	if second["error"] != "incomplete" {
		t.Errorf("second observation: %v", second)
	}
	third := rows[2]["observed"].(map[string]any)
	if third["status"] != json.Number("429") || third["body"] != "" || third["id"] != "xyz" {
		t.Errorf("third observation: %v", third)
	}
}
