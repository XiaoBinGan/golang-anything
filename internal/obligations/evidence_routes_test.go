package obligations

import (
	"reflect"
	"strings"
	"testing"
)

func evidenceRouteForTest(name string, detail *string) evidenceRoute {
	return evidenceRouteOf(Obligation{
		ID:     "route:a.ts#" + name,
		Family: FamilyRoute,
		Name:   name,
		Site:   "a.ts:1",
		Detail: detail,
	})
}

func evidenceRouteFitsTest(route evidenceRoute, requestPath string) evidenceRouteFit {
	parts := strings.Split(strings.TrimPrefix(requestPath, "/"), "/")
	return evidenceRouteFits(&route, parts, false)
}

func evidenceHTTPCaseForTest(name, method, requestPath string, status int) evidenceHTTPCase {
	return evidenceHTTPCase{Name: name, Method: method, Path: requestPath, Status: status}
}

func evidenceRouteIndexForTest(routes []evidenceRoute, unread int, requests []evidenceHTTPCase) evidenceRouteIndex {
	return newEvidenceRouteIndexFromRoutes(routes, unread, requests)
}

func evidenceRouteLinked(index evidenceRouteIndex, name string) []string {
	return index.links["route:a.ts#"+name]
}

func TestEvidenceRouteSoleExactRouteWith2xxIsLinked(t *testing.T) {
	index := evidenceRouteIndexForTest(
		[]evidenceRoute{evidenceRouteForTest("GET /a", nil), evidenceRouteForTest("GET /b", nil)},
		0,
		[]evidenceHTTPCase{evidenceHTTPCaseForTest("r", "GET", "/a", 200)},
	)
	if got := evidenceRouteLinked(index, "GET /a"); !reflect.DeepEqual(got, []string{"http:r"}) {
		t.Fatalf("linked=%v", got)
	}
	if got := evidenceRouteLinked(index, "GET /b"); len(got) != 0 {
		t.Fatalf("GET /b linked to %v", got)
	}
}

func TestEvidenceRouteOnly2xxCountsAndOthersAreCited(t *testing.T) {
	for _, status := range []int{100, 301, 302, 304, 400, 401, 404, 405, 500} {
		index := evidenceRouteIndexForTest(
			[]evidenceRoute{evidenceRouteForTest("GET /a", nil)},
			0,
			[]evidenceHTTPCase{evidenceHTTPCaseForTest("r", "GET", "/a", status)},
		)
		if got := evidenceRouteLinked(index, "GET /a"); len(got) != 0 {
			t.Fatalf("status %d linked to %v", status, got)
		}
		if got := index.discarded["route:a.ts#GET /a"]; !reflect.DeepEqual(got, []string{"http:r"}) {
			t.Fatalf("status %d discarded=%v", status, got)
		}
	}
	for _, status := range []int{200, 201, 204, 299} {
		index := evidenceRouteIndexForTest(
			[]evidenceRoute{evidenceRouteForTest("GET /a", nil)},
			0,
			[]evidenceHTTPCase{evidenceHTTPCaseForTest("r", "GET", "/a", status)},
		)
		if got := evidenceRouteLinked(index, "GET /a"); !reflect.DeepEqual(got, []string{"http:r"}) {
			t.Fatalf("status %d linked=%v", status, got)
		}
	}
}

func TestEvidenceRouteCompetitorReadLooselyPreventsLink(t *testing.T) {
	index := evidenceRouteIndexForTest(
		[]evidenceRoute{evidenceRouteForTest("GET /about", nil), evidenceRouteForTest("GET /:slug", nil)},
		0,
		[]evidenceHTTPCase{evidenceHTTPCaseForTest("r", "GET", "/About", 200)},
	)
	if got := evidenceRouteLinked(index, "GET /:slug"); len(got) != 0 {
		t.Fatalf("/:slug linked to %v", got)
	}
	if got := evidenceRouteLinked(index, "GET /about"); len(got) != 0 {
		t.Fatalf("/about linked to %v", got)
	}
	index = evidenceRouteIndexForTest(
		[]evidenceRoute{evidenceRouteForTest("GET /about", nil), evidenceRouteForTest("GET /about/", nil)},
		0,
		[]evidenceHTTPCase{evidenceHTTPCaseForTest("r", "GET", "/about/", 200)},
	)
	if got := evidenceRouteLinked(index, "GET /about/"); len(got) != 0 {
		t.Fatalf("/about/ linked to %v", got)
	}
	if got := evidenceRouteLinked(index, "GET /about"); len(got) != 0 {
		t.Fatalf("/about linked to %v", got)
	}
}

func TestEvidenceRouteUnlinkableRouteStillCompetes(t *testing.T) {
	relative := "list; relative to a mount prefix that was not read"
	for _, competitor := range []struct {
		name   string
		detail *string
	}{
		{"GET /users", &relative},
		{"USE /users", nil},
		{"GET /users/<path:p>", nil},
		{"ALL /users", nil},
	} {
		index := evidenceRouteIndexForTest(
			[]evidenceRoute{evidenceRouteForTest("GET /users", nil), evidenceRouteForTest(competitor.name, competitor.detail)},
			0,
			[]evidenceHTTPCase{evidenceHTTPCaseForTest("r", "GET", "/users", 200)},
		)
		if got := evidenceRouteLinked(index, "GET /users"); len(got) != 0 {
			t.Fatalf("%s must prevent the link, linked=%v", competitor.name, got)
		}
	}
}

func TestEvidenceRouteWebsocketNeverCompetesOrAnswers(t *testing.T) {
	index := evidenceRouteIndexForTest(
		[]evidenceRoute{evidenceRouteForTest("WEBSOCKET /ws", nil)},
		0,
		[]evidenceHTTPCase{evidenceHTTPCaseForTest("r", "WEBSOCKET", "/ws", 200)},
	)
	if got := evidenceRouteLinked(index, "WEBSOCKET /ws"); len(got) != 0 {
		t.Fatalf("websocket linked to %v", got)
	}
	index = evidenceRouteIndexForTest(
		[]evidenceRoute{evidenceRouteForTest("GET /ws", nil), evidenceRouteForTest("WEBSOCKET /ws", nil)},
		0,
		[]evidenceHTTPCase{evidenceHTTPCaseForTest("r", "GET", "/ws", 200)},
	)
	if got := evidenceRouteLinked(index, "GET /ws"); !reflect.DeepEqual(got, []string{"http:r"}) {
		t.Fatalf("GET /ws linked=%v", got)
	}
}

func TestEvidenceRouteUnreadSitesBlockParameterButNotLiteralRoutes(t *testing.T) {
	requests := []evidenceHTTPCase{
		evidenceHTTPCaseForTest("p", "GET", "/users/7", 200),
		evidenceHTTPCaseForTest("l", "GET", "/health", 200),
	}
	index := evidenceRouteIndexForTest(
		[]evidenceRoute{evidenceRouteForTest("GET /users/:id", nil), evidenceRouteForTest("GET /health", nil)},
		2,
		requests,
	)
	if got := evidenceRouteLinked(index, "GET /users/:id"); len(got) != 0 {
		t.Fatalf("parameter route linked to %v", got)
	}
	if got := evidenceRouteLinked(index, "GET /health"); !reflect.DeepEqual(got, []string{"http:l"}) {
		t.Fatalf("literal route linked=%v", got)
	}
	if got := index.blocked["route:a.ts#GET /users/:id"]; !reflect.DeepEqual(got, []string{"http:p"}) {
		t.Fatalf("blocked=%v", got)
	}
	none := evidenceRouteIndexForTest(
		[]evidenceRoute{evidenceRouteForTest("GET /users/:id", nil), evidenceRouteForTest("GET /health", nil)},
		0,
		requests,
	)
	if got := evidenceRouteLinked(none, "GET /users/:id"); !reflect.DeepEqual(got, []string{"http:p"}) {
		t.Fatalf("without unread sites linked=%v", got)
	}
}

func TestEvidenceRouteParameterSyntaxesTakeOneSegment(t *testing.T) {
	for _, name := range []string{
		"GET /users/:id",
		"GET /users/<id>",
		"GET /users/<int:id>",
		"GET /users/{id}",
		"GET /users/{id:int}",
	} {
		route := evidenceRouteForTest(name, nil)
		if route.unlinkable != "" {
			t.Fatalf("%s unlinkable: %s", name, route.unlinkable)
		}
		if got := evidenceRouteFitsTest(route, "/users/42"); got != evidenceRouteYes {
			t.Fatalf("%s fits /users/42 = %d", name, got)
		}
		if got := evidenceRouteFitsTest(route, "/users/"); got != evidenceRouteNo {
			t.Fatalf("%s fits /users/ = %d", name, got)
		}
		if got := evidenceRouteFitsTest(route, "/users/42/x"); got != evidenceRouteNo {
			t.Fatalf("%s fits /users/42/x = %d", name, got)
		}
		if got := evidenceRouteFitsTest(route, "/user/42"); got != evidenceRouteNo {
			t.Fatalf("%s fits /user/42 = %d", name, got)
		}
	}
}

func TestEvidenceRouteIntConverterRefusesNonDigits(t *testing.T) {
	for _, name := range []string{"GET /n/<int:id>", "GET /n/{id:int}"} {
		route := evidenceRouteForTest(name, nil)
		if got := evidenceRouteFitsTest(route, "/n/12"); got != evidenceRouteYes {
			t.Fatalf("%s fits /n/12 = %d", name, got)
		}
		for _, requestPath := range []string{"/n/abc", "/n/-1", "/n/1.5"} {
			if got := evidenceRouteFitsTest(route, requestPath); got != evidenceRouteNo {
				t.Fatalf("%s fits %s = %d", name, requestPath, got)
			}
		}
	}
	any := evidenceRouteForTest("GET /n/<id>", nil)
	if got := evidenceRouteFitsTest(any, "/n/abc"); got != evidenceRouteYes {
		t.Fatalf("generic parameter fits /n/abc = %d", got)
	}
}

func TestEvidenceRouteSlugUUIDAndFloatConverters(t *testing.T) {
	for _, tc := range []struct {
		conv evidenceRouteConv
		part string
		want bool
	}{
		{evidenceRouteConvSlug, "a-b-1", true},
		{evidenceRouteConvSlug, "A-b", false},
		{evidenceRouteConvSlug, "a--b", false},
		{evidenceRouteConvUUID, "123e4567-e89b-12d3-a456-426614174000", true},
		{evidenceRouteConvUUID, "123e4567", false},
		{evidenceRouteConvFloat, "1.5", true},
		{evidenceRouteConvFloat, "15", false},
	} {
		if got := evidenceRouteConvFits(tc.conv, tc.part); got != tc.want {
			t.Fatalf("conv %d %q = %v", tc.conv, tc.part, got)
		}
	}
}

func TestEvidenceRouteUnevaluableFormIsNeverLinked(t *testing.T) {
	for _, name := range []string{
		"GET /files/<path:p>",
		"GET /files/*",
		"GET /a/:id?",
		"GET /a/:id(\\d+)",
		"GET /a/(.*)",
		"GET /a/{p:path}",
	} {
		route := evidenceRouteForTest(name, nil)
		if route.unlinkable == "" {
			t.Fatalf("%s must not be linkable", name)
		}
	}
	star := evidenceRouteForTest("GET /files/*", nil)
	if got := evidenceRouteFitsTest(star, "/files/a/b"); got != evidenceRouteMaybe {
		t.Fatalf("star fits /files/a/b = %d", got)
	}
	if got := evidenceRouteFitsTest(star, "/other/a"); got != evidenceRouteNo {
		t.Fatalf("star fits /other/a = %d", got)
	}
}

func TestEvidenceRouteRelativeAndMiddlewareNeverLinkButCompete(t *testing.T) {
	relative := evidenceRouteForTest("GET /users", stringPtr("list; relative to a mount prefix that was not read"))
	if relative.unlinkable == "" {
		t.Fatalf("relative route linkable")
	}
	if got := evidenceRouteFitsTest(relative, "/users"); got != evidenceRouteYes {
		t.Fatalf("relative route fits /users = %d", got)
	}
	middleware := evidenceRouteForTest("USE /api", nil)
	if middleware.unlinkable == "" || !middleware.tail {
		t.Fatalf("middleware unlinkable=%q tail=%v", middleware.unlinkable, middleware.tail)
	}
	if got := evidenceRouteFitsTest(middleware, "/api/x/y"); got != evidenceRouteMaybe {
		t.Fatalf("middleware fits /api/x/y = %d", got)
	}
}

func stringPtr(s string) *string { return &s }

func TestEvidenceRouteTrailingSlashAndCaseAreStrict(t *testing.T) {
	route := evidenceRouteForTest("GET /users", nil)
	if got := evidenceRouteFitsTest(route, "/users"); got != evidenceRouteYes {
		t.Fatalf("/users = %d", got)
	}
	for _, requestPath := range []string{"/users/", "/Users"} {
		if got := evidenceRouteFitsTest(route, requestPath); got != evidenceRouteNo {
			t.Fatalf("%s = %d", requestPath, got)
		}
	}
	root := evidenceRouteForTest("GET /", nil)
	if got := evidenceRouteFitsTest(root, "/"); got != evidenceRouteYes {
		t.Fatalf("/ = %d", got)
	}
}

func TestEvidenceRouteMethodsAndWebsocket(t *testing.T) {
	for _, tc := range []struct {
		route, request string
		want           bool
	}{
		{"ALL", "DELETE", true},
		{"ANY", "GET", true},
		{"GET", "GET", true},
		{"GET", "POST", false},
	} {
		if got := evidenceRouteMethodFits(tc.route, tc.request); got != tc.want {
			t.Fatalf("method %s fits %s = %v", tc.route, tc.request, got)
		}
	}
	if !evidenceRouteForTest("WEBSOCKET /ws", nil).ignored {
		t.Fatalf("WEBSOCKET route not ignored")
	}
	if evidenceRouteForTest("GET /ws", nil).ignored {
		t.Fatalf("GET route ignored")
	}
}

func TestEvidenceRouteCandidateNamesParameters(t *testing.T) {
	candidate := func(name string) string {
		return evidenceRouteCandidate(Obligation{ID: "route:a#" + name, Family: FamilyRoute, Name: name})
	}
	if got, want := candidate("GET /users/:id"), `{"method":"GET","path":"/users/<id>"}`; got != want {
		t.Fatalf("candidate=%s want=%s", got, want)
	}
	if got, want := candidate("ANY /api/<int:pk>/"), `{"method":"GET","path":"/api/<pk>/"}`; got != want {
		t.Fatalf("candidate=%s want=%s", got, want)
	}
	if got, want := candidate("POST /u/{id:int}"), `{"method":"POST","path":"/u/<id>"}`; got != want {
		t.Fatalf("candidate=%s want=%s", got, want)
	}
}

func TestEvidenceRouteIndexReadsLedgerAndExplainsOpenRegistries(t *testing.T) {
	id := "route:a.ts#GET /users/:id"
	ledger := Ledger{
		Obligations: []Obligation{{ID: id, Family: FamilyRoute, Name: "GET /users/:id", Site: "a.ts:1"}},
		Unresolved:  []Unresolved{{Family: FamilyRoute, Site: "a.ts:9", Reason: "dynamic route"}},
		Families:    []FamilyReport{{Family: FamilyRoute, Completeness: Enumerated}, {Family: FamilyExport, Completeness: Complete}},
	}
	index := newEvidenceRouteIndex(ledger, []evidenceHTTPCase{evidenceHTTPCaseForTest("p", "GET", "/users/7", 200)})
	if got := index.links[id]; len(got) != 0 {
		t.Fatalf("parameter route linked with unread sites: %v", got)
	}
	if _, err := index.explains("GET", "/users/7"); err == nil || !strings.Contains(err.Error(), "not read") {
		t.Fatalf("explains with unread sites = %v", err)
	}

	ledger.Unresolved = nil
	ledger.Families[0].Completeness = Enumerated
	index = newEvidenceRouteIndex(ledger, nil)
	if _, err := index.explains("GET", "/users/7?x=1"); err != nil {
		t.Fatalf("explains readable request: %v", err)
	}
	if route, err := index.explains("GET", "/users/7?x=1#top"); err != nil || route != id {
		t.Fatalf("explains request with query = %q, %v", route, err)
	}
	if _, err := index.explains("GET", "/other"); err == nil {
		t.Fatalf("unknown path was explained")
	}

	ledger.Families[0].Completeness = Partial
	index = newEvidenceRouteIndex(ledger, nil)
	if _, err := index.explains("GET", "/users/7"); err == nil || !strings.Contains(err.Error(), "partial") {
		t.Fatalf("open family explains = %v", err)
	}
	ledger.Families = nil
	index = newEvidenceRouteIndex(ledger, nil)
	if _, err := index.explains("GET", "/users/7"); err == nil || !strings.Contains(err.Error(), "no route family") {
		t.Fatalf("missing family explains = %v", err)
	}
}

func TestEvidenceRouteIndexNotesFollowPriority(t *testing.T) {
	id := "route:a.ts#GET /users/:id"
	o := Obligation{ID: id, Family: FamilyRoute, Name: "GET /users/:id", Site: "a.ts:1"}
	index := evidenceRouteIndexForTest(
		[]evidenceRoute{evidenceRouteForTest("GET /users/:id", nil)},
		0,
		nil,
	)
	if note := index.evidenceRouteNote(o); note != "no recorded HTTP case" {
		t.Fatalf("no requests note=%q", note)
	}
	index = evidenceRouteIndexForTest(
		[]evidenceRoute{evidenceRouteForTest("GET /users/:id", nil), evidenceRouteForTest("GET /users/<int:id2>", nil)},
		0,
		[]evidenceHTTPCase{evidenceHTTPCaseForTest("r", "GET", "/users/7", 200)},
	)
	if note := index.evidenceRouteNote(o); !strings.Contains(note, "also fit another route") {
		t.Fatalf("ambiguous note=%q", note)
	}
	index = evidenceRouteIndexForTest(
		[]evidenceRoute{evidenceRouteForTest("GET /users/:id", nil)},
		0,
		[]evidenceHTTPCase{evidenceHTTPCaseForTest("r", "GET", "/users/7", 404)},
	)
	if note := index.evidenceRouteNote(o); !strings.Contains(note, "not counted for their status") {
		t.Fatalf("discarded note=%q", note)
	}
	index = evidenceRouteIndexForTest(
		[]evidenceRoute{evidenceRouteForTest("GET /users/:id", nil)},
		1,
		[]evidenceHTTPCase{evidenceHTTPCaseForTest("r", "GET", "/users/7", 200)},
	)
	if note := index.evidenceRouteNote(o); !strings.Contains(note, "bind the case explicitly") {
		t.Fatalf("blocked note=%q", note)
	}
	if note := index.evidenceRouteNote(Obligation{ID: "route:a.ts#GET /missing"}); note != "not a route the ledger lists" {
		t.Fatalf("unknown route note=%q", note)
	}
}

func TestEvidenceRouteNoteHandlesLinkableAndUnlinkableRoutes(t *testing.T) {
	linked := evidenceRouteIndexForTest(
		[]evidenceRoute{evidenceRouteForTest("GET /a", nil)},
		0,
		[]evidenceHTTPCase{evidenceHTTPCaseForTest("r", "GET", "/a", 200)},
	)
	if note := linked.evidenceRouteNote(Obligation{ID: "route:a.ts#GET /a"}); note != "" {
		t.Fatalf("linked route note=%q", note)
	}
	relative := evidenceRouteForTest("GET /a", stringPtr("list; relative to a mount prefix that was not read"))
	unlinkable := evidenceRouteIndexForTest([]evidenceRoute{relative}, 0, nil)
	note := unlinkable.evidenceRouteNote(Obligation{ID: "route:a.ts#GET /a"})
	if !strings.Contains(note, "mount prefix") || !strings.Contains(note, "bind a case") {
		t.Fatalf("unlinkable route note=%q", note)
	}
}

func TestEvidenceRouteLinksSortAndDeduplicateCaseReferences(t *testing.T) {
	index := evidenceRouteIndexForTest(
		[]evidenceRoute{evidenceRouteForTest("GET /a", nil)},
		0,
		[]evidenceHTTPCase{
			evidenceHTTPCaseForTest("b", "GET", "/a", 200),
			evidenceHTTPCaseForTest("a", "GET", "/a", 201),
			evidenceHTTPCaseForTest("b", "GET", "/a", 200),
		},
	)
	want := []string{"http:a", "http:b"}
	if got := evidenceRouteLinked(index, "GET /a"); !reflect.DeepEqual(got, want) {
		t.Fatalf("linked=%v want=%v", got, want)
	}
	if got := index.requests; !reflect.DeepEqual(got, []string{"http:b", "http:a", "http:b"}) {
		t.Fatalf("requests=%v", got)
	}
}
