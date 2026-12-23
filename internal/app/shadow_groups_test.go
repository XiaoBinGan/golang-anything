package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestShadowGroupsCountDistinctRequestsByShape(t *testing.T) {
	first := 0
	second := 7
	groups := groupShadowMismatches([]ShadowFailure{
		{Case: "GET a", Problems: []ShadowProblem{
			{Field: "body", Shape: "differs", FirstDifferentByte: &first},
			{Field: "status", Shape: "200→500"},
		}},
		{Case: "GET b", Problems: []ShadowProblem{
			{Field: "body", Shape: "differs", FirstDifferentByte: &second},
		}},
		{Case: "GET c", Problems: []ShadowProblem{
			{Field: "body", Shape: "differs"},
			{Field: "header x-shadow", Shape: "extra"},
		}},
		{Case: "GET d", Problems: []ShadowProblem{
			{Field: "body", Shape: "differs"},
			{Field: "header x-shadow", Shape: "extra"},
		}},
		{Case: "GET e", Problems: []ShadowProblem{
			{Field: "status", Shape: "500→503"},
		}},
	})
	want := []ShadowGroup{
		{ID: "a2d64aec", Channel: "body", Kind: "differs", Cases: 4, Example: "GET a"},
		{ID: "4cb36db0", Channel: "header x-shadow", Kind: "extra", Cases: 2, Example: "GET c"},
		{ID: "5292d478", Channel: "status", Kind: "200→500", Cases: 1, Example: "GET a"},
		{ID: "f1e31a28", Channel: "status", Kind: "500→503", Cases: 1, Example: "GET e"},
	}
	if len(groups) != len(want) {
		t.Fatalf("groups = %+v, want %d groups", groups, len(want))
	}
	for i := range want {
		if groups[i] != want[i] {
			t.Errorf("groups[%d] = %+v, want %+v", i, groups[i], want[i])
		}
	}

	// Offsets and lengths are not part of a shape: a failure repeating the same shape once counts once.
	duplicate := groupShadowMismatches([]ShadowFailure{{
		Case: "GET duplicate",
		Problems: []ShadowProblem{
			{Field: "body", Shape: "differs", FirstDifferentByte: &first},
			{Field: "body", Shape: "differs", FirstDifferentByte: &second, OriginalLength: &second, BuildLength: &first},
		},
	}})
	if len(duplicate) != 1 || duplicate[0].Cases != 1 {
		t.Fatalf("duplicate shape was counted twice: %+v", duplicate)
	}
}

func TestShadowGroupsOmitWhenEmpty(t *testing.T) {
	raw, err := (ShadowOutcome{Mismatches: []ShadowFailure{}}).JSON()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"groups"`) {
		t.Fatalf("empty outcome still serializes groups: %s", raw)
	}
}

func TestShadowOutcomeGroupsMismatches(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Shadow", shadowUpstreamHeader)
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"value":"` + shadowUpstreamSecret + `"}`))
	}))
	defer upstream.Close()

	session := startShadowSession(t, ShadowOptions{
		Repo:     t.TempDir(),
		Build:    shadowBuild(t, "mismatch"),
		Upstream: strings.TrimPrefix(upstream.URL, "http://"),
		Requests: 1,
		Timeout:  5 * time.Second,
	})
	status, body, _ := shadowDo(t, shadowClient(), session.addr, "GET", "/orders?token="+shadowQuerySecret, nil, "")
	if status != 200 || !strings.Contains(string(body), shadowUpstreamSecret) {
		t.Fatalf("client did not receive the original: %d %q", status, body)
	}
	outcome := session.finish(t)
	if len(outcome.Mismatches) != 1 || len(outcome.Groups) != 3 {
		t.Fatalf("outcome = %+v, want one mismatch grouped into three shapes", outcome)
	}
	want := []struct{ id, channel, path, kind string }{
		{"5292d478", "status", "", "200→500"},
		{"5f7246a8", "header x-shadow", "", "differs"},
		{"553850db", "body", "$.value", "value"},
	}
	for i, expected := range want {
		group := outcome.Groups[i]
		if group.ID != expected.id || group.Channel != expected.channel || group.Kind != expected.kind ||
			group.Cases != 1 || group.Example != outcome.Mismatches[0].Case || group.Path != expected.path || group.Cause != "" {
			t.Errorf("groups[%d] = %+v, want id=%s channel=%s path=%s kind=%s", i, group, expected.id, expected.channel, expected.path, expected.kind)
		}
	}
	raw, err := outcome.JSON()
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"/orders", shadowQuerySecret, shadowUpstreamSecret, shadowUpstreamHeader} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("shadow JSON leaked %q: %s", secret, raw)
		}
	}
}

func TestShadowGroupsAttributePathCauseAndFunction(t *testing.T) {
	groups := groupShadowMismatches([]ShadowFailure{
		{Case: "GET a", Problems: []ShadowProblem{{Field: "body", Shape: "value", Path: "$.items[0].name"}}},
		{Case: "GET b", Problems: []ShadowProblem{{Field: "body", Shape: "value", Path: "$.items[2].name"}}},
		{Case: "GET c", Problems: []ShadowProblem{{Field: "body", Shape: "value", Path: "$.items[0].name", Cause: "letter case"}}},
		{Function: "f", Case: "f 1", Problems: []ShadowProblem{{Field: "body", Shape: "value", Path: "$.items[0].name"}}},
		{Function: "g", Case: "g 1", Problems: []ShadowProblem{{Field: "body", Shape: "value", Path: "$.items[0].name"}}},
		{Case: "GET quoted", Problems: []ShadowProblem{{Field: "body", Shape: "value", Path: `$["alice@example.com"].plan`}}},
	})
	want := []struct {
		id, function, path, kind, cause string
		cases                           int
	}{
		{"e3fabda4", "", "$.items[].name", "value", "", 2},
		{"0df75376", "", "$.items[].name", "value", "letter case", 1},
		{"486da97d", "f", "$.items[].name", "value", "", 1},
		{"3920c9fd", "g", "$.items[].name", "value", "", 1},
		{"213e67e0", "", `$["#9b486fc1ad24b5ac"].plan`, "value", "", 1},
	}
	if len(groups) != len(want) {
		t.Fatalf("groups = %+v, want %d groups", groups, len(want))
	}
	for i, expected := range want {
		group := groups[i]
		if group.ID != expected.id || group.Function != expected.function || group.Path != expected.path ||
			group.Kind != expected.kind || group.Cause != expected.cause || group.Cases != expected.cases {
			t.Errorf("groups[%d] = %+v, want id=%s fn=%q path=%q kind=%q cause=%q cases=%d",
				i, group, expected.id, expected.function, expected.path, expected.kind, expected.cause, expected.cases)
		}
	}
	raw, err := json.Marshal(groups)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"alice", "example.com", "items[0]", "items[2]"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("groups leaked %q: %s", secret, raw)
		}
	}
	if !strings.Contains(string(raw), `"fn":"f"`) {
		t.Errorf("optional function attribution is missing from group JSON: %s", raw)
	}
}

func TestShadowGroupsDoNotRedactComparedBodyPathTwice(t *testing.T) {
	problem := shadowBodyProblem(t,
		`{"alice@example.com":{"plan":"pro"}}`,
		`{"alice@example.com":{"plan":"free"}}`,
	)
	if !problem.pathRedacted || strings.Contains(problem.Path, "alice") {
		t.Fatalf("compared body path is not redacted once: %+v", problem)
	}
	groups := groupShadowMismatches([]ShadowFailure{{Case: "GET quoted", Problems: []ShadowProblem{problem}}})
	if len(groups) != 1 || groups[0].Path != `$["#9b486fc1ad24b5ac"].plan` || groups[0].ID != "213e67e0" {
		t.Fatalf("groups = %+v, want the single-hashed quoted key path and stable id", groups)
	}
}
