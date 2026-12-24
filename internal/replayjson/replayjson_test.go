package replayjson

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestParseAcceptsValidValuesAndKeepsNumberSpelling(t *testing.T) {
	valid := []byte(`[{"id":18446744073709551615},{"id":-1},true,null,0.25,"text",1.0,-0]`)
	got, err := Parse(valid)
	if err != nil {
		t.Fatalf("Parse(valid): %v", err)
	}
	var want any
	decoder := json.NewDecoder(bytes.NewReader(valid))
	decoder.UseNumber()
	if err := decoder.Decode(&want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Parse(valid) = %#v, want %#v", got, want)
	}
	numbers := got.([]any)[0].(map[string]any)
	if gotNumber := numbers["id"].(json.Number).String(); gotNumber != "18446744073709551615" {
		t.Fatalf("large integer spelling = %q, want it preserved", gotNumber)
	}
	items := got.([]any)
	if gotNumber := items[6].(json.Number).String(); gotNumber != "1.0" {
		t.Fatalf("decimal spelling = %q, want 1.0", gotNumber)
	}
	if gotNumber := items[7].(json.Number).String(); gotNumber != "-0" {
		t.Fatalf("negative zero spelling = %q, want -0", gotNumber)
	}
}

func TestParseRejectsAmbiguousMalformedAndInvalidText(t *testing.T) {
	for _, input := range [][]byte{
		[]byte(`{"a":1,"a":1}`),
		[]byte(`{"x":[{"a":false,"\u0061":null}]}`),
		[]byte(`{} {}`),
		[]byte(`[1,]`),
		[]byte(`{"a":`),
		{'"', 0xff, '"'},
		[]byte(`"\ud800"`),
		[]byte(`"\udc00"`),
		[]byte(`{"\ud800":1}`),
	} {
		if _, err := Parse(input); err == nil {
			t.Errorf("Parse(%q) accepted invalid input", input)
		}
		if err := Validate(input); err == nil {
			t.Errorf("Validate(%q) accepted invalid input", input)
		}
	}
	for _, input := range [][]byte{
		[]byte(`{"a":1,"a":1}`),
		[]byte(`{"x":{"a":1,"a":2}}`),
	} {
		if err := Validate(input); err == nil || !strings.Contains(err.Error(), "duplicate JSON key") {
			t.Errorf("Validate(%s) error = %v, want duplicate JSON key", input, err)
		}
	}
}

func TestParseAllowsRepeatedNamesInDifferentObjectsAndSurrogatePairs(t *testing.T) {
	input := []byte(`[{"a":1},{"a":2},"\ud83d\ude00","\\ud800"]`)
	got, err := Parse(input)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	items := got.([]any)
	if items[2] != "😀" {
		t.Errorf("surrogate pair = %q, want 😀", items[2])
	}
	if items[3] != `\ud800` {
		t.Errorf("escaped literal = %q, want backslash-u-d-8-0-0", items[3])
	}
}

func TestUnmarshalRejectsDuplicatesBeforeTypedDecode(t *testing.T) {
	type payload struct {
		Fn   string `json:"fn"`
		Args []any  `json:"args"`
	}
	var got payload
	if err := Unmarshal([]byte(`{"fn":"f","args":[1]}`), &got); err != nil {
		t.Fatalf("Unmarshal valid: %v", err)
	}
	if got.Fn != "f" || len(got.Args) != 1 {
		t.Fatalf("Unmarshal valid = %#v", got)
	}
	if _, ok := got.Args[0].(float64); !ok {
		t.Fatalf("typed decode number = %T, want encoding/json's float64", got.Args[0])
	}
	var duplicate payload
	if err := Unmarshal([]byte(`{"fn":"f","fn":"g","args":[]}`), &duplicate); err == nil || !strings.Contains(err.Error(), "duplicate JSON key") {
		t.Fatalf("Unmarshal duplicate error = %v", err)
	}
	if duplicate.Fn != "" {
		t.Fatalf("duplicate input reached the destination: %#v", duplicate)
	}
}

func TestMarshalMatchesSerdeJSONEscaping(t *testing.T) {
	input := "<tag>&\u2028\u2029" + `\u2028\u2029`
	got, err := Marshal(input)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	want := "\"<tag>&\u2028\u2029\\\\u2028\\\\u2029\""
	if string(got) != want {
		t.Fatalf("Marshal = %q, want %q", got, want)
	}
	if !json.Valid(got) {
		t.Fatalf("Marshal wrote invalid JSON: %q", got)
	}
	back, err := Parse(got)
	if err != nil {
		t.Fatalf("Parse(Marshal): %v", err)
	}
	if back != input {
		t.Fatalf("round trip = %q, want %q", back, input)
	}
	if bytes.HasSuffix(got, []byte("\n")) {
		t.Fatal("Marshal added a trailing newline")
	}
}

func TestMarshalCompactsValues(t *testing.T) {
	got, err := Marshal([]any{nil, true, json.Number("9007199254740993"), map[string]any{"b": 2, "a": 1}})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if string(got) != `[null,true,9007199254740993,{"a":1,"b":2}]` {
		t.Fatalf("Marshal = %s", got)
	}
}
