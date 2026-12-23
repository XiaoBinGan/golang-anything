package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseDeepReadsCaseLinesDeeperThan128AndRejectsTrailingData(t *testing.T) {
	deep := strings.Repeat("[", 300) + "1" + strings.Repeat("]", 300)
	if value, err := parseDeep(deep); err != nil || value == nil {
		t.Fatalf("parseDeep(deep) = %#v, %v", value, err)
	}
	if _, err := parseDeep("[1] x"); err == nil {
		t.Fatal("parseDeep accepted data after the JSON value")
	}
	if _, err := parseDeep("[1] [2]"); err == nil {
		t.Fatal("parseDeep accepted a second JSON value")
	}
	if _, err := parseDeep("{\"fn\":\"\xff\"}"); err == nil {
		t.Fatal("parseDeep accepted invalid UTF-8")
	}
}

func TestParseRecordedNamesBrokenLineAndExplainsLoneSurrogate(t *testing.T) {
	file := "rust/unit/cases.jsonl"
	broken := `{"fn":"transform","args":["x"],"error":"Invalid regular expression: /\ud83d(/"}`
	_, err := ParseRecorded(file, 12, broken)
	if err == nil {
		t.Fatal("lone surrogate was accepted")
	}
	text := err.Error()
	if !strings.HasPrefix(text, "rust/unit/cases.jsonl:12:") {
		t.Fatalf("error = %s", text)
	}
	if !strings.Contains(text, "(a case of function `transform`)") {
		t.Fatalf("error lacks function owner: %s", text)
	}
	if !strings.Contains(text, "$utf16") {
		t.Fatalf("error lacks lone-surrogate hint: %s", text)
	}
	if strings.Contains(text, "at line 1") {
		t.Fatalf("error kept serde line suffix: %s", text)
	}

	class := `{"class":"Ca\"che","ctor":[1}`
	_, err = ParseRecorded(file, 3, class)
	if err == nil || !strings.Contains(err.Error(), `(a case of class `+"`"+`Ca"che`+"`"+`)`) {
		t.Fatalf("class error = %v", err)
	}
	_, err = ParseRecorded(file, 1, "{oops")
	if err == nil || !strings.Contains(err.Error(), "a case whose function could not be read") {
		t.Fatalf("nameless error = %v", err)
	}
	if _, err := ParseRecorded(file, 1, `{"fn":"f","args":[]}`); err != nil {
		t.Fatalf("valid JSON case rejected: %v", err)
	}
}

func TestParseRecordedAcceptsASurrogatePairAndHintsAtBrokenHexEscape(t *testing.T) {
	paired := `{"fn":"f","args":["\ud83d\ude00"],"ok":"😀"}`
	if _, err := ParseRecorded("cases.jsonl", 1, paired); err != nil {
		t.Fatalf("surrogate pair was rejected: %v", err)
	}
	brokenHex := `{"fn":"f","args":["\ud83g"]}`
	_, err := ParseRecorded("cases.jsonl", 1, brokenHex)
	if err == nil {
		t.Fatal("broken hexadecimal escape was accepted")
	}
	if !strings.Contains(err.Error(), "function `f`") || !strings.Contains(err.Error(), "$utf16") {
		t.Fatalf("broken hexadecimal escape error = %v", err)
	}
}

func TestCheckRecordedReportsMissingFileAndFirstInvalidOutcome(t *testing.T) {
	dir := t.TempDir()
	text, invalid, err := CheckRecorded(filepath.Join(dir, "nothing.jsonl"))
	if err != nil || text != nil || invalid != nil {
		t.Fatalf("missing CheckRecorded = %v, %v, %v", text, invalid, err)
	}

	valid := "{\"fn\":\"f\",\"args\":[],\"ok\":1}\n\n" +
		"{\"fn\":\"g\",\"args\":[],\"ok\":2}\n"
	file := filepath.Join(dir, "valid.jsonl")
	if err := os.WriteFile(file, []byte(valid), 0o644); err != nil {
		t.Fatal(err)
	}
	text, invalid, err = CheckRecorded(file)
	if err != nil || text == nil || *text != valid || invalid != nil {
		t.Fatalf("valid CheckRecorded = %v, %v, %v", text, invalid, err)
	}

	badOutcome := "{\"fn\":\"f\",\"args\":[],\"ok\":1}\n\n" +
		"{\"fn\":\"g\",\"args\":[]}\n"
	file = filepath.Join(dir, "bad-outcome.jsonl")
	if err := os.WriteFile(file, []byte(badOutcome), 0o644); err != nil {
		t.Fatal(err)
	}
	text, invalid, err = CheckRecorded(file)
	if err != nil || text == nil || *text != badOutcome || invalid == nil {
		t.Fatalf("bad outcome CheckRecorded = %v, %v, %v", text, invalid, err)
	}
	if !strings.Contains(*invalid, "bad-outcome.jsonl:3:") ||
		!strings.Contains(*invalid, "expected exactly one of") {
		t.Fatalf("invalid = %q", *invalid)
	}

	notObject := filepath.Join(dir, "not-object.jsonl")
	if err := os.WriteFile(notObject, []byte("[1]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, invalid, err = CheckRecorded(notObject)
	if err != nil || invalid == nil || !strings.Contains(*invalid, "expected a case with one function or class name") {
		t.Fatalf("not-object CheckRecorded = %v, %v", invalid, err)
	}
}

func TestCheckRecordedReturnsTheMalformedLineBeforeAnyOutcomeProblem(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "cases.jsonl")
	content := "{\"fn\":\"f\",\"args\":[],\"ok\":1}\n\n{\"fn\":\"g\",\"args\":[1,\n"
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	text, invalid, err := CheckRecorded(file)
	if err == nil || text != nil || invalid != nil {
		t.Fatalf("CheckRecorded = %v, %v, %v", text, invalid, err)
	}
	if !strings.Contains(err.Error(), "cases.jsonl:3:") || !strings.Contains(err.Error(), "function `g`") {
		t.Fatalf("error = %v", err)
	}
}

func TestCheckRecordedRefusesInvalidUTF8(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "cases.jsonl")
	if err := os.WriteFile(file, []byte("{\"fn\":\"f\",\"args\":[\"\xff\"]}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := CheckRecorded(file); err == nil || !strings.Contains(err.Error(), "invalid UTF-8") {
		t.Fatalf("CheckRecorded error = %v", err)
	}
}
