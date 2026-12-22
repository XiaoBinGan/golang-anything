package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func intPtr(n int) *int { return &n }

func captureRowJSON(t *testing.T, row CaptureExchange) string {
	t.Helper()
	raw, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func writeCaptureTrace(t *testing.T, root string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	content := ""
	for _, line := range lines {
		content += line + "\n"
	}
	if err := os.WriteFile(filepath.Join(root, "trace.jsonl"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeSavedFixture(t *testing.T, root, name, fixture string, body []byte) {
	t.Helper()
	dir := filepath.Join(root, Dir, HTTPDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".toml"), []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".body"), body, 0o600); err != nil {
		t.Fatal(err)
	}
}

func fixtureFor(method string, status int) string {
	return "[request]\nmethod = \"" + method + "\"\npath = \"/x\"\n\n" +
		"[response]\nstatus = " + strconv.Itoa(status) + "\noptional_headers = []\n\n" +
		"[response.headers]\n\"content-type\" = \"text/plain\"\n"
}

func TestDefaultCaptureLimitMatchesInspectCLI(t *testing.T) {
	if DefaultCaptureLimit != 20 {
		t.Fatalf("DefaultCaptureLimit=%d, want 20", DefaultCaptureLimit)
	}
}

func TestInspectCaptureFiltersAndCounts(t *testing.T) {
	root := t.TempDir()
	rows := []CaptureExchange{
		{Index: 1, Method: "GET", Status: intPtr(200), RequestBytes: 0, ResponseBytes: intPtr(10), ElapsedMS: 5, Result: "metadata"},
		{Index: 2, Method: "POST", Status: intPtr(404), RequestBytes: 3, ResponseBytes: intPtr(4), ElapsedMS: 20, Result: "saved", Case: "capture-0000000002"},
		{Index: 3, Method: "GET", Status: nil, RequestBytes: 0, ResponseBytes: nil, ElapsedMS: 100, Result: "upstream_error"},
		{Index: 4, Method: "OTHER", Status: intPtr(500), RequestBytes: 0, ResponseBytes: intPtr(0), ElapsedMS: 1, Result: "sensitive"},
	}
	var lines []string
	for _, row := range rows {
		lines = append(lines, captureRowJSON(t, row))
	}
	writeCaptureTrace(t, root, lines...)
	writeSavedFixture(t, root, "capture-0000000002", fixtureFor("POST", 404), []byte("nope"))

	report, err := InspectCapture(root, CaptureFilter{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if report.Total != 4 || report.Selected != 4 || len(report.Rows) != 2 {
		t.Fatalf("report: %+v", report)
	}
	if report.Rows[0].Index != 1 || report.Rows[1].Index != 2 {
		t.Fatalf("row order: %+v", report.Rows)
	}
	if report.Statuses[200] != 1 || report.Statuses[404] != 1 || report.Statuses[500] != 1 || len(report.Statuses) != 3 {
		t.Fatalf("statuses: %+v", report.Statuses)
	}
	if report.Outcomes["metadata"] != 1 || report.Outcomes["saved"] != 1 ||
		report.Outcomes["upstream_error"] != 1 || report.Outcomes["sensitive"] != 1 {
		t.Fatalf("outcomes: %+v", report.Outcomes)
	}
	if report.SlowestMS == nil || *report.SlowestMS != 100 {
		t.Fatalf("slowest: %+v", report.SlowestMS)
	}

	report, err = InspectCapture(root, CaptureFilter{Method: "get", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if report.Selected != 2 || len(report.Rows) != 2 || report.Rows[0].Index != 1 || report.Rows[1].Index != 3 {
		t.Fatalf("GET filter: %+v", report)
	}
	if report.Statuses[200] != 1 || len(report.Statuses) != 1 || report.Outcomes["upstream_error"] != 1 {
		t.Fatalf("GET counts: %+v", report)
	}

	report, err = InspectCapture(root, CaptureFilter{Method: "OTHER", Limit: 10})
	if err != nil || report.Selected != 1 || report.Rows[0].Index != 4 {
		t.Fatalf("OTHER filter: report=%+v err=%v", report, err)
	}

	report, err = InspectCapture(root, CaptureFilter{Status: intPtr(200), Limit: 10})
	if err != nil || report.Selected != 1 || report.Rows[0].Index != 1 {
		t.Fatalf("status filter: report=%+v err=%v", report, err)
	}

	report, err = InspectCapture(root, CaptureFilter{MinMS: 20, Limit: 10})
	if err != nil || report.Selected != 2 || report.Rows[0].Index != 2 || report.Rows[1].Index != 3 {
		t.Fatalf("min-ms filter: report=%+v err=%v", report, err)
	}

	report, err = InspectCapture(root, CaptureFilter{Method: "GET", MinMS: 50, Limit: 10})
	if err != nil || report.Selected != 1 || report.Rows[0].Index != 3 {
		t.Fatalf("combined filter: report=%+v err=%v", report, err)
	}

	report, err = InspectCapture(root, CaptureFilter{Limit: 0})
	if err != nil || report.Total != 4 || report.Selected != 4 || len(report.Rows) != 0 ||
		report.SlowestMS == nil || *report.SlowestMS != 100 || report.Payload != nil {
		t.Fatalf("limit 0: report=%+v err=%v", report, err)
	}

	report, err = InspectCapture(root, CaptureFilter{Limit: 10, ShowCase: 2})
	if err != nil {
		t.Fatal(err)
	}
	if report.Selected != 1 || len(report.Rows) != 1 || report.Payload == nil {
		t.Fatalf("show-case report: %+v", report)
	}
	if report.Payload.ResponseBody != "nope" || !strings.Contains(report.Payload.FixtureTOML, "method = \"POST\"") {
		t.Fatalf("payload: %+v", report.Payload)
	}

	report, err = InspectCapture(root, CaptureFilter{Method: "POST", Status: intPtr(404), MinMS: 20, Limit: 10, ShowCase: 2})
	if err != nil || report.Selected != 1 || report.Payload == nil {
		t.Fatalf("show-case with matching filters: report=%+v err=%v", report, err)
	}

	if _, err := InspectCapture(root, CaptureFilter{Limit: 10, ShowCase: 3}); err == nil ||
		!strings.Contains(err.Error(), "Only --save-cases") {
		t.Fatalf("non-saved show-case err=%v", err)
	}
	if _, err := InspectCapture(root, CaptureFilter{Method: "GET", Limit: 10, ShowCase: 2}); err == nil ||
		!strings.Contains(err.Error(), "no matching saved exchange") {
		t.Fatalf("filtered-out show-case err=%v", err)
	}
	if _, err := InspectCapture(root, CaptureFilter{Limit: 10, ShowCase: 99}); err == nil ||
		!strings.Contains(err.Error(), "no matching saved exchange") {
		t.Fatalf("missing show-case err=%v", err)
	}
}

func TestInspectCaptureRejectsBadFilters(t *testing.T) {
	root := t.TempDir()
	writeCaptureTrace(t, root)
	cases := []struct {
		filter CaptureFilter
		want   string
	}{
		{CaptureFilter{Limit: -1}, "--limit"},
		{CaptureFilter{MinMS: -1}, "--min-ms"},
		{CaptureFilter{ShowCase: -1}, "--show-case"},
		{CaptureFilter{Status: intPtr(70000), Limit: 1}, "--status"},
		{CaptureFilter{Method: "TRACE", Limit: 1}, "unknown method category"},
	}
	for _, tc := range cases {
		if _, err := InspectCapture(root, tc.filter); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("filter %+v: err=%v, want %q", tc.filter, err, tc.want)
		}
	}
	report, err := InspectCapture(root, CaptureFilter{Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if report.Total != 0 || report.Selected != 0 || report.Rows == nil || len(report.Rows) != 0 ||
		report.Statuses == nil || report.Outcomes == nil || report.SlowestMS != nil {
		t.Fatalf("empty trace report: %+v", report)
	}
}

func TestInspectCaptureDetectsCorruptTraces(t *testing.T) {
	valid := captureRowJSON(t, CaptureExchange{
		Index: 1, Method: "GET", Status: intPtr(200), RequestBytes: 0,
		ResponseBytes: intPtr(1), ElapsedMS: 2, Result: "metadata",
	})
	savedNoCase := captureRowJSON(t, CaptureExchange{
		Index: 1, Method: "GET", Status: intPtr(200), RequestBytes: 0,
		ResponseBytes: intPtr(1), ElapsedMS: 2, Result: "saved",
	})
	metadataWithoutStatus := captureRowJSON(t, CaptureExchange{
		Index: 1, Method: "GET", Status: nil, RequestBytes: 0,
		ResponseBytes: intPtr(1), ElapsedMS: 2, Result: "metadata",
	})
	upstreamWithStatus := captureRowJSON(t, CaptureExchange{
		Index: 1, Method: "GET", Status: intPtr(502), RequestBytes: 0,
		ResponseBytes: nil, ElapsedMS: 2, Result: "upstream_error",
	})
	savedWrongCase := captureRowJSON(t, CaptureExchange{
		Index: 1, Method: "GET", Status: intPtr(200), RequestBytes: 0,
		ResponseBytes: intPtr(1), ElapsedMS: 2, Result: "saved", Case: "capture-0000000009",
	})
	notSavedWithCase := captureRowJSON(t, CaptureExchange{
		Index: 1, Method: "GET", Status: intPtr(200), RequestBytes: 0,
		ResponseBytes: intPtr(1), ElapsedMS: 2, Result: "metadata", Case: "capture-0000000001",
	})
	wrongIndex := captureRowJSON(t, CaptureExchange{
		Index: 2, Method: "GET", Status: intPtr(200), RequestBytes: 0,
		ResponseBytes: intPtr(1), ElapsedMS: 2, Result: "metadata",
	})
	negativeBytes := captureRowJSON(t, CaptureExchange{
		Index: 1, Method: "GET", Status: intPtr(200), RequestBytes: 0,
		ResponseBytes: intPtr(-1), ElapsedMS: 2, Result: "metadata",
	})
	negativeElapsed := captureRowJSON(t, CaptureExchange{
		Index: 1, Method: "GET", Status: intPtr(200), RequestBytes: 0,
		ResponseBytes: intPtr(1), ElapsedMS: -1, Result: "metadata",
	})
	badStatusRange := `{"index":1,"method":"GET","status":70000,"request_bytes":0,"response_bytes":1,"elapsed_ms":2,"result":"metadata"}`
	unknownField := `{"index":1,"method":"GET","status":200,"request_bytes":0,"response_bytes":1,"elapsed_ms":2,"result":"metadata","extra":1}`
	missingField := `{"index":1,"method":"GET","status":200,"response_bytes":1,"elapsed_ms":2,"result":"metadata"}`
	missingMethod := `{"index":1,"status":200,"request_bytes":0,"response_bytes":1,"elapsed_ms":2,"result":"metadata"}`
	tooLong := valid + strings.Repeat(" ", 4096-len(valid))
	duplicateField := `{"index":1,"index":1,"method":"GET","status":200,"request_bytes":0,"response_bytes":1,"elapsed_ms":2,"result":"metadata"}`
	symlinkRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(symlinkRoot, "real.jsonl"), []byte(valid+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(symlinkRoot, "real.jsonl"), filepath.Join(symlinkRoot, "trace.jsonl")); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name  string
		lines []string
		raw   string
		want  string
	}{
		{"malformed", []string{"{"}, "", "invalid trace at line 1"},
		{"unknown field", []string{unknownField}, "", "invalid trace at line 1"},
		{"duplicate field", []string{duplicateField}, "", "invalid trace at line 1"},
		{"missing required field", []string{missingField}, "", "invalid trace at line 1"},
		{"missing method", []string{missingMethod}, "", "invalid trace at line 1"},
		{"array line", []string{"[]"}, "", "invalid trace at line 1"},
		{"trailing json", []string{valid + " {}"}, "", "invalid trace at line 1"},
		{"wrong index", []string{wrongIndex}, "", "inconsistent trace at line 1"},
		{"metadata without status", []string{metadataWithoutStatus}, "", "inconsistent trace at line 1"},
		{"upstream error with status", []string{upstreamWithStatus}, "", "inconsistent trace at line 1"},
		{"saved without case", []string{savedNoCase}, "", "inconsistent trace at line 1"},
		{"saved wrong case", []string{savedWrongCase}, "", "inconsistent trace at line 1"},
		{"non-saved with case", []string{notSavedWithCase}, "", "inconsistent trace at line 1"},
		{"negative response bytes", []string{negativeBytes}, "", "inconsistent trace at line 1"},
		{"negative elapsed", []string{negativeElapsed}, "", "inconsistent trace at line 1"},
		{"status out of range", []string{badStatusRange}, "", "inconsistent trace at line 1"},
		{"second line bad", []string{valid, "{"}, "", "invalid trace at line 2"},
		{"line too long", []string{tooLong}, "", "trace line 1 is too long"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeCaptureTrace(t, root, tc.lines...)
			_, err := InspectCapture(root, CaptureFilter{Limit: 5})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v, want %q", err, tc.want)
			}
		})
	}

	if runtime.GOOS != "windows" {
		t.Run("symlink trace", func(t *testing.T) {
			if _, err := InspectCapture(symlinkRoot, CaptureFilter{Limit: 5}); err == nil ||
				!strings.Contains(err.Error(), "unexpected link in capture") {
				t.Fatalf("symlink trace err=%v", err)
			}
		})
	}
	t.Run("directory trace", func(t *testing.T) {
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, "trace.jsonl"), 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := InspectCapture(root, CaptureFilter{Limit: 5}); err == nil ||
			!strings.Contains(err.Error(), "expected a regular capture file") {
			t.Fatalf("directory trace err=%v", err)
		}
	})
	t.Run("missing trace", func(t *testing.T) {
		if _, err := InspectCapture(t.TempDir(), CaptureFilter{Limit: 5}); err == nil {
			t.Fatal("missing trace should fail")
		}
	})
}

func TestInspectCaptureCrossChecksSavedFixture(t *testing.T) {
	root := t.TempDir()
	row := CaptureExchange{
		Index: 1, Method: "POST", Status: intPtr(404), RequestBytes: 3,
		ResponseBytes: intPtr(4), ElapsedMS: 2, Result: "saved", Case: "capture-0000000001",
	}
	writeCaptureTrace(t, root, captureRowJSON(t, row))
	fixture := fixtureFor("POST", 404)
	writeSavedFixture(t, root, "capture-0000000001", fixture, []byte("nope"))
	if report, err := InspectCapture(root, CaptureFilter{Limit: 5, ShowCase: 1}); err != nil ||
		report.Payload == nil || report.Payload.ResponseBody != "nope" {
		t.Fatalf("baseline show-case: report=%+v err=%v", report, err)
	}

	check := func(t *testing.T, body []byte, toml string, want string) {
		t.Helper()
		root := t.TempDir()
		writeCaptureTrace(t, root, captureRowJSON(t, row))
		writeSavedFixture(t, root, "capture-0000000001", toml, body)
		if _, err := InspectCapture(root, CaptureFilter{Limit: 5, ShowCase: 1}); err == nil ||
			!strings.Contains(err.Error(), want) {
			t.Fatalf("err=%v, want %q", err, want)
		}
	}
	t.Run("body length disagrees", func(t *testing.T) {
		check(t, []byte("nope!"), fixture, "saved case disagrees with the trace")
	})
	t.Run("method disagrees", func(t *testing.T) {
		check(t, []byte("nope"), fixtureFor("GET", 404), "saved case disagrees with the trace")
	})
	t.Run("status disagrees", func(t *testing.T) {
		check(t, []byte("nope"), fixtureFor("POST", 405), "saved case disagrees with the trace")
	})
	t.Run("invalid toml", func(t *testing.T) {
		check(t, []byte("nope"), "this is not toml", "invalid saved TOML")
	})
	t.Run("invalid toml value", func(t *testing.T) {
		check(t, []byte("nope"), fixture+"garbage = ???\n", "invalid saved TOML")
	})
	t.Run("duplicate toml key", func(t *testing.T) {
		check(t, []byte("nope"), "[request]\nmethod = \"POST\"\nmethod = \"POST\"\n\n[response]\nstatus = 404\n", "invalid saved TOML")
	})
	t.Run("missing response status", func(t *testing.T) {
		check(t, []byte("nope"), "[request]\nmethod = \"POST\"\n", "invalid saved TOML")
	})
	t.Run("body not utf8", func(t *testing.T) {
		root := t.TempDir()
		writeCaptureTrace(t, root, captureRowJSON(t, row))
		writeSavedFixture(t, root, "capture-0000000001", fixture, []byte{0xff, 0xfe, 0xfd, 0xfc})
		if _, err := InspectCapture(root, CaptureFilter{Limit: 5, ShowCase: 1}); err == nil {
			t.Fatal("non-UTF-8 saved body should fail")
		}
	})
	if runtime.GOOS != "windows" {
		t.Run("symlink fixture", func(t *testing.T) {
			root := t.TempDir()
			writeCaptureTrace(t, root, captureRowJSON(t, row))
			dir := filepath.Join(root, Dir, HTTPDir)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			external := filepath.Join(t.TempDir(), "fixture.toml")
			if err := os.WriteFile(external, []byte(fixture), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(external, filepath.Join(dir, "capture-0000000001.toml")); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "capture-0000000001.body"), []byte("nope"), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := InspectCapture(root, CaptureFilter{Limit: 5, ShowCase: 1}); err == nil ||
				!strings.Contains(err.Error(), "unexpected link in capture") {
				t.Fatalf("symlink fixture err=%v", err)
			}
		})
	}
}
