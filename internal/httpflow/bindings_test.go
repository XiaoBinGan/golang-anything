package httpflow

import (
	"strings"
	"testing"
)

func TestDuplicateJSONKeysCannotSeedFollowupRequests(t *testing.T) {
	flow := Flow{
		ExpectStatus: 200,
		Capture:      map[string]string{"order": "/id"},
	}
	bindings := NewBindings()
	for _, wrong := range [][]byte{
		[]byte(`{"id":1,"\u0069d":2}`),
		[]byte(`{"id":"\ud800"}`),
	} {
		if _, err := bindings.Response(flow, 200, wrong); err == nil || !strings.Contains(err.Error(), "flow response must be valid JSON with unique keys") {
			t.Fatalf("malformed response %q error=%v", wrong, err)
		}
		if _, ok := bindings.Lookup("order"); ok {
			t.Fatalf("malformed response %q seeded a binding", wrong)
		}
	}
	if _, err := bindings.Response(flow, 200, []byte(`{"id":2}`)); err != nil {
		t.Fatalf("valid response: %v", err)
	}
	value, ok := bindings.Lookup("order")
	if !ok || value.Kind() != ScalarInteger || value.Text() != "2" {
		t.Fatalf("binding=%+v ok=%v", value, ok)
	}
}

func TestBindingsCaptureBindAndReplaceResponseReferences(t *testing.T) {
	bindings := NewBindings()
	create := Flow{
		ExpectStatus: 201,
		Capture:      map[string]string{"item": "/id"},
	}
	body, err := bindings.Response(create, 201, []byte(`{"id":"a/b c","state":"open"}`))
	if err != nil {
		t.Fatalf("create response: %v", err)
	}
	if got, want := string(body), `{"id":{"$flow_binding":"item","type":"string"},"state":"open"}`; got != want {
		t.Fatalf("rewritten create body=%s, want %s", got, want)
	}
	value, ok := bindings.Lookup("item")
	if !ok || value.Kind() != ScalarString || value.Text() != "a/b c" {
		t.Fatalf("binding=%+v ok=%v", value, ok)
	}

	path, err := bindings.RequestPath("/items/{{item}}/close?q=}}")
	if err != nil {
		t.Fatalf("RequestPath: %v", err)
	}
	if path != "/items/a%2Fb%20c/close?q=}}" {
		t.Fatalf("path=%q", path)
	}

	read := Flow{
		ExpectStatus: 200,
		ResponseRefs: map[string]string{"/id": "item"},
	}
	rewritten, err := bindings.Response(read, 200, []byte(`{"state":"open","id":"a/b c"}`))
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	if got, want := string(rewritten), `{"state":"open","id":{"$flow_binding":"item","type":"string"}}`; got != want {
		t.Fatalf("rewritten read body=%s, want %s", got, want)
	}
}

func TestBindingsRequestPathRejectsDotSegmentsAndQueries(t *testing.T) {
	for _, value := range []string{".", ".."} {
		bindings := &Bindings{values: map[string]Value{"item": {kind: ScalarString, text: value}}}
		if _, err := bindings.RequestPath("/items/{{item}}"); err == nil || !strings.Contains(err.Error(), "dot path segment") {
			t.Fatalf("dot binding %q error=%v", value, err)
		}
	}
	bindings := NewBindings()
	if _, err := bindings.RequestPath("/items/{{missing}}"); err == nil || !strings.Contains(err.Error(), "missing path binding") {
		t.Fatalf("missing binding error=%v", err)
	}
	if _, err := bindings.RequestPath("/items/{{missing}}?q={{missing}}"); err == nil {
		t.Fatal("binding-looking query validated")
	}
}

func TestBindingsRequestPathUsesCanonicalIntegersAndUTF8Escapes(t *testing.T) {
	bindings := &Bindings{values: map[string]Value{
		"big":  {kind: ScalarInteger, text: "18446744073709551615"},
		"utf8": {kind: ScalarString, text: "é"},
	}}
	path, err := bindings.RequestPath("/items/{{big}}/{{utf8}}")
	if err != nil {
		t.Fatal(err)
	}
	if path != "/items/18446744073709551615/%C3%A9" {
		t.Fatalf("path=%q", path)
	}
}

func TestBindingsResponseAcceptsOnlyNonemptyStringsAndIntegers(t *testing.T) {
	for _, body := range []string{
		`{"id":""}`,
		`{"id":1.0}`,
		`{"id":1e2}`,
		`{"id":true}`,
		`{"id":null}`,
		`{"id":{}}`,
		`{"id":[]}`,
		`{"id":18446744073709551616}`,
	} {
		bindings := NewBindings()
		flow := Flow{ExpectStatus: 200, Capture: map[string]string{"id": "/id"}}
		if _, err := bindings.Response(flow, 200, []byte(body)); err == nil || !strings.Contains(err.Error(), "nonempty string or integer") {
			t.Fatalf("body %s error=%v", body, err)
		}
		if _, ok := bindings.Lookup("id"); ok {
			t.Fatalf("body %s seeded a binding", body)
		}
	}

	bindings := NewBindings()
	flow := Flow{ExpectStatus: 200, Capture: map[string]string{"neg": "/neg", "pos": "/pos"}}
	if _, err := bindings.Response(flow, 200, []byte(`{"neg":-9223372036854775808,"pos":18446744073709551615}`)); err != nil {
		t.Fatalf("integer limits: %v", err)
	}
	neg, _ := bindings.Lookup("neg")
	pos, _ := bindings.Lookup("pos")
	if neg.Text() != "-9223372036854775808" || pos.Text() != "18446744073709551615" {
		t.Fatalf("neg=%+v pos=%+v", neg, pos)
	}
}

func TestBindingsResponseFailureDoesNotCommitAnyCapture(t *testing.T) {
	bindings := &Bindings{values: map[string]Value{"item": {kind: ScalarString, text: "expected"}}}
	flow := Flow{
		ExpectStatus: 200,
		Capture:      map[string]string{"fresh": "/fresh"},
		ResponseRefs: map[string]string{"/id": "item"},
	}
	if _, err := bindings.Response(flow, 200, []byte(`{"id":"different","fresh":1}`)); err == nil || !strings.Contains(err.Error(), "does not match binding item") {
		t.Fatalf("mismatched ref error=%v", err)
	}
	if _, ok := bindings.Lookup("fresh"); ok {
		t.Fatal("mismatched response committed a new capture")
	}
	if _, err := bindings.Response(flow, 500, []byte(`{"id":"expected","fresh":1}`)); err == nil || !strings.Contains(err.Error(), "expected flow status 200, got 500") {
		t.Fatalf("status error=%v", err)
	}
}

func TestBindingsResponseChecksPointersAndTypes(t *testing.T) {
	bindings := &Bindings{values: map[string]Value{
		"item": {kind: ScalarInteger, text: "7"},
		"note": {kind: ScalarString, text: "same"},
	}}
	flow := Flow{ExpectStatus: 200, ResponseRefs: map[string]string{"/id": "item"}}
	if _, err := bindings.Response(flow, 200, []byte(`{"id":8}`)); err == nil || !strings.Contains(err.Error(), "does not match binding item") {
		t.Fatalf("integer mismatch error=%v", err)
	}
	if _, err := bindings.Response(flow, 200, []byte(`{"id":"7"}`)); err == nil || !strings.Contains(err.Error(), "does not match binding item") {
		t.Fatalf("type mismatch error=%v", err)
	}
	if _, err := bindings.Response(flow, 200, []byte(`{"other":7}`)); err == nil || !strings.Contains(err.Error(), "missing response reference /id") {
		t.Fatalf("missing pointer error=%v", err)
	}
	if _, err := bindings.Response(flow, 200, []byte(`{"id":7} extra`)); err == nil || !strings.Contains(err.Error(), "invalid JSON") {
		t.Fatalf("trailing data error=%v", err)
	}
}

func TestBindingsResponseSupportsPointerEscapesAndArrays(t *testing.T) {
	bindings := &Bindings{values: map[string]Value{
		"id":   {kind: ScalarInteger, text: "7"},
		"note": {kind: ScalarString, text: "v"},
	}}
	flow := Flow{
		ExpectStatus: 200,
		ResponseRefs: map[string]string{
			"/items/0/id": "id",
			"/a~1b/~0key": "note",
		},
	}
	body := []byte(`{"items":[{"id":7,"name":"kept"}],"a/b":{"~key":"v"}}`)
	got, err := bindings.Response(flow, 200, body)
	if err != nil {
		t.Fatalf("Response: %v", err)
	}
	want := `{"items":[{"id":{"$flow_binding":"id","type":"integer"},"name":"kept"}],"a/b":{"~key":{"$flow_binding":"note","type":"string"}}}`
	if string(got) != want {
		t.Fatalf("body=%s, want %s", got, want)
	}
}

func TestBindingsResponsePreservesOrderAndDoesNotEscapeHTML(t *testing.T) {
	bindings := NewBindings()
	flow := Flow{ExpectStatus: 200, Capture: map[string]string{"id": "/id"}}
	body := []byte("{\n  \"z\": \"x<y>&\",\n  \"id\": 1,\n  \"a\": [1, 2]\n}")
	got, err := bindings.Response(flow, 200, body)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"z":"x<y>&","id":{"$flow_binding":"id","type":"integer"},"a":[1,2]}`
	if string(got) != want {
		t.Fatalf("body=%s, want %s", got, want)
	}
}

func TestBindingsResponseWithoutCapturesStillChecksStatus(t *testing.T) {
	bindings := NewBindings()
	body := []byte("not json at all")
	flow := Flow{ExpectStatus: 204}
	got, err := bindings.Response(flow, 204, body)
	if err != nil {
		t.Fatalf("Response: %v", err)
	}
	if string(got) != string(body) {
		t.Fatalf("body changed: %q", got)
	}
	if _, err := bindings.Response(flow, 200, body); err == nil {
		t.Fatal("unexpected status accepted")
	}
}

func TestBindingsResponseRejectsDuplicateCaptureAcrossSteps(t *testing.T) {
	bindings := &Bindings{values: map[string]Value{"id": {kind: ScalarString, text: "old"}}}
	flow := Flow{ExpectStatus: 200, Capture: map[string]string{"id": "/id"}}
	if _, err := bindings.Response(flow, 200, []byte(`{"id":"new"}`)); err == nil || !strings.Contains(err.Error(), "duplicate capture id") {
		t.Fatalf("duplicate capture error=%v", err)
	}
	value, _ := bindings.Lookup("id")
	if value.Text() != "old" {
		t.Fatalf("binding replaced: %+v", value)
	}
}
