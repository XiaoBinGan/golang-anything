package app

import (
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
	want := []struct{ id, channel, kind string }{
		{"5292d478", "status", "200→500"},
		{"5f7246a8", "header x-shadow", "differs"},
		{"a2d64aec", "body", "differs"},
	}
	for i, expected := range want {
		group := outcome.Groups[i]
		if group.ID != expected.id || group.Channel != expected.channel || group.Kind != expected.kind ||
			group.Cases != 1 || group.Example != outcome.Mismatches[0].Case || group.Path != "" || group.Cause != "" {
			t.Errorf("groups[%d] = %+v, want id=%s channel=%s kind=%s", i, group, expected.id, expected.channel, expected.kind)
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
