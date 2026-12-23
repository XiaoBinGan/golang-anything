package obligations

import (
	"reflect"
	"testing"
)

func evidenceGainObligation(id string, family Family) Obligation {
	return Obligation{ID: id, Family: family, Name: id, Site: "a.ts:1"}
}

func evidenceGainRoute(id, name string) Obligation {
	return Obligation{ID: id, Family: FamilyRoute, Name: name, Site: "a.ts:1"}
}

func TestEvidenceGainsAggregatesBoundUncoveredProbesOnly(t *testing.T) {
	env := evidenceGainObligation("env:a.ts#PORT", FamilyEnv)
	command := evidenceGainObligation("command:a.ts#serve", FamilyCommand)
	flag := evidenceGainObligation("flag:a.ts#--port", FamilyFlag)
	route := evidenceGainObligation("route:a.ts#GET /a", FamilyRoute)
	exported := evidenceGainObligation("export:a.ts#go", FamilyExport)
	errorPath := evidenceGainObligation("error-path:a.ts#boom", FamilyErrorPath)
	covered := evidenceGainObligation("route:a.ts#GET /covered", FamilyRoute)
	unbound := evidenceGainObligation("flag:a.ts#--quiet", FamilyFlag)
	ledger := Ledger{Obligations: []Obligation{env, command, flag, route, exported, errorPath, covered, unbound}}
	uncovered := map[string]bool{
		env.ID: true, command.ID: true, flag.ID: true, route.ID: true,
		exported.ID: true, errorPath.ID: true, covered.ID: false, unbound.ID: true,
	}
	clis := []FallbackCLIProbe{
		{Name: "c1", Args: []string{"serve"}},
		{Name: "c2", Args: []string{"serve", "--port", "0"}},
	}
	https := []FallbackHTTPProbe{
		{Name: "h1", Method: "GET", Target: "/a"},
		{Name: "h2", Method: "GET", Target: "/b"},
	}
	cases := map[string][]string{
		env.ID:       {"http:h2", "cli:c1"},
		command.ID:   {"cli:c2", "cli:c1", "cli:absent", "cli:c1"},
		flag.ID:      {"cli:c2"},
		route.ID:     {"http:recorded", "http:h1", "http:h1"},
		exported.ID:  {"http:h1"},
		errorPath.ID: {"http:h1"},
		covered.ID:   {"http:h1"},
	}
	got := evidenceGains(ledger, uncovered, clis, https, func(o Obligation) []string {
		return cases[o.ID]
	})
	want := map[string][]string{
		"h1": {route.ID},
		"h2": {env.ID},
		"c1": {env.ID, command.ID},
		"c2": {command.ID, flag.ID},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("gains = %#v, want %#v", got, want)
	}
}

func TestEvidenceGainsKeepsRepeatedBareNameFromBothProbeKinds(t *testing.T) {
	env := evidenceGainObligation("env:a.ts#PORT", FamilyEnv)
	ledger := Ledger{Obligations: []Obligation{env}}
	got := evidenceGains(
		ledger,
		map[string]bool{env.ID: true},
		[]FallbackCLIProbe{{Name: "same"}},
		[]FallbackHTTPProbe{{Name: "same", Method: "GET", Target: "/a"}},
		func(Obligation) []string { return []string{"http:same", "cli:same"} },
	)
	want := map[string][]string{"same": {env.ID, env.ID}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("same-name gains = %#v, want %#v", got, want)
	}
}

func TestEvidenceGainsWithoutProbesOrBindingIsEmpty(t *testing.T) {
	route := evidenceGainObligation("route:a.ts#GET /a", FamilyRoute)
	ledger := Ledger{Obligations: []Obligation{route}}
	uncovered := map[string]bool{route.ID: true}
	cases := func(Obligation) []string { return []string{"http:h"} }
	if got := evidenceGains(ledger, uncovered, nil, nil, cases); len(got) != 0 {
		t.Fatalf("no-probe gains = %#v", got)
	}
	probe := []FallbackHTTPProbe{{Name: "h", Method: "GET", Target: "/a"}}
	if got := evidenceGains(ledger, uncovered, nil, probe, nil); len(got) != 0 {
		t.Fatalf("nil-binding gains = %#v", got)
	}
}

func TestEvidenceHTTPRouteGainsAddsSuccessfulProbesAtQuerylessPath(t *testing.T) {
	usersID := "route:a.ts#GET /users/:id"
	healthID := "route:a.ts#GET /health"
	commandID := "command:a.ts#serve"
	ledger := Ledger{
		Obligations: []Obligation{
			evidenceGainRoute(usersID, "GET /users/:id"),
			evidenceGainRoute(healthID, "GET /health"),
			evidenceGainObligation(commandID, FamilyCommand),
		},
		Families: []FamilyReport{{Family: FamilyRoute, Completeness: Enumerated}},
	}
	uncovered := map[string]bool{usersID: true, healthID: false, commandID: true}
	recorded := []evidenceHTTPCase{
		{Name: "recorded-health", Method: "GET", Path: "/health", Status: 200},
		{Name: "recorded-other", Method: "GET", Path: "/other", Status: 200},
	}
	recordedBefore := append([]evidenceHTTPCase(nil), recorded...)
	probes := []FallbackHTTPProbe{
		{Name: "fallback-users-query", Method: "GET", Target: "/users/42?tab=1"},
		{Name: "fallback-users-fragment", Method: "GET", Target: "/users/7#profile"},
		{Name: "fallback-health", Method: "GET", Target: "/health"},
		{Name: "fallback-wrong-method", Method: "POST", Target: "/users/42"},
		{Name: "fallback-unknown", Method: "GET", Target: "/missing"},
	}
	got := evidenceHTTPRouteGains(ledger, recorded, uncovered, probes)
	want := map[string][]string{
		"fallback-users-query":    {usersID},
		"fallback-users-fragment": {usersID},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("route gains = %#v, want %#v", got, want)
	}
	if !reflect.DeepEqual(recorded, recordedBefore) {
		t.Fatalf("recorded cases mutated: %#v", recorded)
	}
}

func TestEvidenceHTTPRouteGainsRequiresOneUnblockedLinkableRoute(t *testing.T) {
	t.Run("ambiguous", func(t *testing.T) {
		first := "route:a.ts#GET /users/:id"
		second := "route:a.ts#GET /users/<int:id2>"
		ledger := Ledger{Obligations: []Obligation{
			evidenceGainRoute(first, "GET /users/:id"),
			evidenceGainRoute(second, "GET /users/<int:id2>"),
		}}
		probes := []FallbackHTTPProbe{{Name: "fallback", Method: "GET", Target: "/users/7"}}
		if got := evidenceHTTPRouteGains(ledger, nil, map[string]bool{first: true, second: true}, probes); len(got) != 0 {
			t.Fatalf("ambiguous gains = %#v", got)
		}
	})

	t.Run("unread site blocks parameter route", func(t *testing.T) {
		id := "route:a.ts#GET /users/:id"
		ledger := Ledger{
			Obligations: []Obligation{evidenceGainRoute(id, "GET /users/:id")},
			Unresolved:  []Unresolved{{Family: FamilyRoute, Site: "a.ts:8", Reason: "dynamic route"}},
		}
		probes := []FallbackHTTPProbe{{Name: "fallback", Method: "GET", Target: "/users/7"}}
		if got := evidenceHTTPRouteGains(ledger, nil, map[string]bool{id: true}, probes); len(got) != 0 {
			t.Fatalf("blocked gains = %#v", got)
		}
	})

	t.Run("unread site does not block literal route", func(t *testing.T) {
		id := "route:a.ts#GET /health"
		ledger := Ledger{
			Obligations: []Obligation{evidenceGainRoute(id, "GET /health")},
			Unresolved:  []Unresolved{{Family: FamilyRoute, Site: "a.ts:8", Reason: "dynamic route"}},
		}
		probes := []FallbackHTTPProbe{{Name: "fallback", Method: "GET", Target: "/health"}}
		got := evidenceHTTPRouteGains(ledger, nil, map[string]bool{id: true}, probes)
		want := map[string][]string{"fallback": {id}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("literal gains = %#v, want %#v", got, want)
		}
	})

	t.Run("unlinkable route", func(t *testing.T) {
		id := "route:a.ts#GET /mounted"
		detail := "list; relative to a mount prefix that was not read"
		ledger := Ledger{Obligations: []Obligation{{
			ID: id, Family: FamilyRoute, Name: "GET /mounted", Site: "a.ts:1", Detail: &detail,
		}}}
		probes := []FallbackHTTPProbe{{Name: "fallback", Method: "GET", Target: "/mounted"}}
		if got := evidenceHTTPRouteGains(ledger, nil, map[string]bool{id: true}, probes); len(got) != 0 {
			t.Fatalf("unlinkable gains = %#v", got)
		}
	})
}

func TestEvidenceRequestTargetPathCutsQueryOrFragment(t *testing.T) {
	for _, tc := range []struct{ target, want string }{
		{"/a", "/a"},
		{"/a?x=1", "/a"},
		{"/a#top", "/a"},
		{"/a?x=1#top", "/a"},
		{"?x=1", ""},
		{"", ""},
	} {
		if got := evidenceRequestTargetPath(tc.target); got != tc.want {
			t.Fatalf("path(%q) = %q, want %q", tc.target, got, tc.want)
		}
	}
}
