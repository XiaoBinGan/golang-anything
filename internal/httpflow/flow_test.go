package httpflow

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPathRefsAcceptsOnlyCompletePathSegments(t *testing.T) {
	tests := []struct {
		path string
		want []string
	}{
		{path: "/items/{{item}}", want: []string{"item"}},
		{path: "/users/{{id}}/posts?q=}}", want: []string{"id"}},
		{path: "/search?filter={\"a\":{\"b\":1}}"},
		{path: "/{{first}}/x/{{second}}?q=plain", want: []string{"first", "second"}},
	}
	for _, test := range tests {
		refs, err := pathRefs(test.path)
		if err != nil {
			t.Fatalf("pathRefs(%q): %v", test.path, err)
		}
		got := make([]string, len(refs))
		for i, ref := range refs {
			got[i] = ref.name
		}
		if strings.Join(got, ",") != strings.Join(test.want, ",") {
			t.Fatalf("pathRefs(%q)=%v, want %v", test.path, got, test.want)
		}
	}
}

func TestPathRefsRejectsAmbiguousOrPartialBindings(t *testing.T) {
	for _, path := range []string{
		"/search?q={{x}}",
		"/users/{{id",
		"/users/{{id}}x",
		"/users/{{id}}#section",
		"/users/x{{id}}",
		"/users/pre{{id}}/posts",
		"/users/{{bad-name}}",
		"/users/{{}}",
		"/users/}}/{{id}}",
		"users/{{id}}",
		"//users/{{id}}",
	} {
		if refs, err := pathRefs(path); err == nil {
			t.Fatalf("pathRefs(%q)=%v, want an error", path, refs)
		}
	}
}

func TestFlowValidateTracksCapturesAndDependencies(t *testing.T) {
	names := map[string]struct{}{}
	create := Flow{
		ExpectStatus: 201,
		Capture:      map[string]string{"item": "/id"},
	}
	if err := create.Validate("/items", names); err != nil {
		t.Fatalf("create Validate: %v", err)
	}
	if _, ok := names["item"]; !ok {
		t.Fatal("create did not record its capture")
	}
	read := Flow{
		ExpectStatus: 200,
		ResponseRefs: map[string]string{"/id": "item"},
	}
	if err := read.Validate("/items/{{item}}", names); err != nil {
		t.Fatalf("read Validate: %v", err)
	}
	// A failed validation must not publish captures from that same step.
	bad := Flow{
		ExpectStatus: 200,
		Capture:      map[string]string{"first": "/first", "second": "/missing"},
		ResponseRefs: map[string]string{"/id": "missing"},
	}
	if err := bad.Validate("/items", names); err == nil {
		t.Fatal("bad flow validated")
	}
	if _, ok := names["first"]; ok {
		t.Fatal("failed validation mutated the capture set")
	}
}

func TestFlowValidateRefusesBadBindings(t *testing.T) {
	names := map[string]struct{}{"taken": {}}
	tests := []struct {
		name string
		flow Flow
		path string
		want string
	}{
		{
			name: "status below range",
			flow: Flow{ExpectStatus: 99},
			path: "/x",
			want: "invalid flow.expect_status",
		},
		{
			name: "status above range",
			flow: Flow{ExpectStatus: 600},
			path: "/x",
			want: "invalid flow.expect_status",
		},
		{
			name: "missing earlier capture",
			flow: Flow{ExpectStatus: 200},
			path: "/x/{{later}}",
			want: "no earlier capture",
		},
		{
			name: "duplicate capture",
			flow: Flow{ExpectStatus: 200, Capture: map[string]string{"taken": "/id"}},
			path: "/x",
			want: "duplicate capture taken",
		},
		{
			name: "invalid capture name",
			flow: Flow{ExpectStatus: 200, Capture: map[string]string{"bad-name": "/id"}},
			path: "/x",
			want: "invalid capture name",
		},
		{
			name: "bad capture pointer",
			flow: Flow{ExpectStatus: 200, Capture: map[string]string{"id": "id"}},
			path: "/x",
			want: "must start with /",
		},
		{
			name: "bad pointer escape",
			flow: Flow{ExpectStatus: 200, ResponseRefs: map[string]string{"/a~2": "taken"}},
			path: "/x",
			want: "invalid JSON pointer escape",
		},
		{
			name: "unknown response reference",
			flow: Flow{ExpectStatus: 200, ResponseRefs: map[string]string{"/id": "absent"}},
			path: "/x",
			want: "response reference absent has no capture",
		},
		{
			name: "conflicting capture and reference",
			flow: Flow{
				ExpectStatus: 200,
				Capture:      map[string]string{"one": "/id"},
				ResponseRefs: map[string]string{"/id": "taken"},
			},
			path: "/x",
			want: "conflicting response bindings at /id",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.flow.Validate(test.path, names)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Validate error=%v, want %q", err, test.want)
			}
			if _, ok := names["one"]; ok {
				t.Fatal("failed Validate published a capture")
			}
		})
	}
}

func TestFlowSamePointerWithSameNameIsNotAConflict(t *testing.T) {
	names := map[string]struct{}{"item": {}}
	flow := Flow{
		ExpectStatus: 200,
		Capture:      map[string]string{"item": "/id"},
		ResponseRefs: map[string]string{"/id": "item"},
	}
	// Capture names must be new; this checks References independently of Validate.
	refs, err := flow.References()
	if err != nil {
		t.Fatalf("References: %v", err)
	}
	if refs["/id"] != "item" {
		t.Fatalf("references=%v", refs)
	}
	if err := flow.Validate("/x", names); err == nil || !strings.Contains(err.Error(), "duplicate capture item") {
		t.Fatalf("Validate error=%v, want duplicate capture", err)
	}
}

func TestFlowJSONShapeIsStrict(t *testing.T) {
	var flow Flow
	body := []byte(`{"expect_status":201,"capture":{"item":"/id"},"response_refs":{"/id":"item"}}`)
	if err := json.Unmarshal(body, &flow); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if flow.ExpectStatus != 201 || flow.Capture["item"] != "/id" || flow.ResponseRefs["/id"] != "item" {
		t.Fatalf("flow=%+v", flow)
	}
	var defaults Flow
	if err := json.Unmarshal([]byte(`{"expect_status":204}`), &defaults); err != nil {
		t.Fatalf("default maps: %v", err)
	}
	if defaults.Capture == nil || defaults.ResponseRefs == nil {
		t.Fatalf("default maps are nil: %+v", defaults)
	}

	for _, bad := range []string{
		`{"capture":{"item":"/id"}}`,
		`{"expect_status":201,"unknown":true}`,
		`{"expect_status":"201"}`,
		`{"expect_status":70000}`,
		`{"expect_status":201,"capture":null}`,
		`{"expect_status":201,"capture":{"item":7}}`,
		`{"expect_status":201,"response_refs":[]}`,
		`{"expect_status":201,"expect_status":200}`,
		`{"expect_status":201,"capture":{"item":"/id","\u0069tem":"/other"}}`,
		`{"expect_status":201,"capture":{"item":"/\ud800"}}`,
		`{"expect_status":201} {}`,
	} {
		var strict Flow
		if err := json.Unmarshal([]byte(bad), &strict); err == nil {
			t.Fatalf("Unmarshal(%s) succeeded", bad)
		}
	}
}

func TestFlowMarshalOmitsEmptyMaps(t *testing.T) {
	raw, err := json.Marshal(Flow{ExpectStatus: 204})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"expect_status":204}` {
		t.Fatalf("Marshal=%s", raw)
	}
}
