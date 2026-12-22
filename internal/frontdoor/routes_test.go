package frontdoor

import (
	"strings"
	"testing"
)

func TestParseRoute(t *testing.T) {
	valid := []struct {
		text   string
		method string
		path   string
		key    string
	}{
		{"*", "", "*", "*"},
		{"/health", "", "/health", "/health"},
		{"get /div/{a}/{b}", "GET", "/div/{a}/{b}", "GET /div/{a}/{b}"},
		{"  post   /items  ", "POST", "/items", "POST /items"},
		{"OPTIONS /users/{{id}}", "OPTIONS", "/users/{{id}}", "OPTIONS /users/{{id}}"},
		{"DELETE /files/{*rest}", "DELETE", "/files/{*rest}", "DELETE /files/{*rest}"},
	}
	for _, tc := range valid {
		route, err := ParseRoute(tc.text)
		if err != nil {
			t.Errorf("ParseRoute(%q): %v", tc.text, err)
			continue
		}
		if route.Method != tc.method || route.Path != tc.path || route.Key() != tc.key {
			t.Errorf("ParseRoute(%q) = %+v (key %q), want method %q path %q key %q",
				tc.text, route, route.Key(), tc.method, tc.path, tc.key)
		}
	}
}

func TestParseRouteRefusesInvalidRoutes(t *testing.T) {
	cases := []struct {
		text string
		want string
	}{
		{"FETCH /x", "the method must be one of GET, POST, PUT, DELETE, PATCH, HEAD, OPTIONS"},
		{"GET x", "give `METHOD /path`"},
		{"GET /x?query=value", "query strings and fragments are not part of wired route paths"},
		{"GET /x#section", "query strings and fragments are not part of wired route paths"},
		{"/x#section", "query strings and fragments are not part of wired route paths"},
		{"GET /x y", "query strings and fragments are not part of wired route paths"},
		{"   ", "give `METHOD /path`"},
	}
	for _, tc := range cases {
		route, err := ParseRoute(tc.text)
		if err == nil {
			t.Errorf("ParseRoute(%q) = %+v, want an error", tc.text, route)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("ParseRoute(%q) error = %q, want it to contain %q", tc.text, err, tc.want)
		}
	}
}

func TestRouteHasParams(t *testing.T) {
	for _, tc := range []struct {
		route string
		want  bool
	}{
		{"/users/{id}", true},
		{"/files/{*rest}", true},
		{"/users/{{id}}", true},
		{"/users", false},
		{"*", false},
	} {
		route, err := ParseRoute(tc.route)
		if err != nil {
			t.Fatal(err)
		}
		if got := route.HasParams(); got != tc.want {
			t.Errorf("ParseRoute(%q).HasParams() = %v, want %v", tc.route, got, tc.want)
		}
	}
}

func routeState(routes ...string) State {
	return State{Units: []WiredUnit{{Name: "api", Routes: routes}}}
}

func TestCheckRoutesOverlaps(t *testing.T) {
	state := routeState("GET /hello", "*")
	if _, err := CheckRoutes(state, "other", []string{"POST /hello"}); err != nil {
		t.Errorf("another method on the same path is a distinct route: %v", err)
	}
	for _, route := range []string{"GET /hello", "/hello", "*"} {
		_, err := CheckRoutes(state, "other", []string{route})
		if err == nil {
			t.Errorf("%q overlaps a route already wired to api", route)
			continue
		}
		if !strings.Contains(err.Error(), "overlaps") || !strings.Contains(err.Error(), "api") {
			t.Errorf("%q error = %q, want an overlap naming api", route, err)
		}
	}
	if _, err := CheckRoutes(state, "api", []string{"GET /hello"}); err != nil {
		t.Errorf("a unit can rewire its own route: %v", err)
	}
	if _, err := CheckRoutes(state, "other", []string{"GET /a", "POST /a"}); err != nil {
		t.Errorf("same path, different methods, is allowed: %v", err)
	}
	if _, err := CheckRoutes(state, "other", []string{"GET /a", "/a"}); err == nil {
		t.Error("a path for any method overlaps a method-specific route")
	}
	if _, err := CheckRoutes(state, "other", []string{"POST /a", "POST /a"}); err == nil {
		t.Error("two identical routes in one call overlap each other")
	}
}

func TestCheckRoutesParsesEveryRouteBeforeChecking(t *testing.T) {
	state := routeState("GET /hello")
	routes, err := CheckRoutes(state, "other", []string{"GET /new", "FETCH /bad"})
	if err == nil {
		t.Fatal("an invalid route must fail the whole call")
	}
	if routes != nil {
		t.Errorf("routes = %+v after a parse error, want nil", routes)
	}
	if !strings.Contains(err.Error(), "the method must be one of") {
		t.Errorf("error = %q, want the invalid-method explanation", err)
	}
}

func TestCheckRoutesIgnoresUnparseableRoutesOfOtherUnits(t *testing.T) {
	state := routeState("FETCH /x", "not a route")
	routes, err := CheckRoutes(state, "other", []string{"GET /x"})
	if err != nil {
		t.Fatalf("an old invalid route must not block a valid one: %v", err)
	}
	if len(routes) != 1 || routes[0].Key() != "GET /x" {
		t.Errorf("routes = %+v, want GET /x", routes)
	}
}

func TestCheckRoutesRefusesRouterParameterClashes(t *testing.T) {
	state := routeState("GET /users/{id}", "GET /files/{*rest}")
	for _, clash := range []string{
		"GET /users/{name}",
		"DELETE /users/{name}",
		"GET /users/{*rest}",
		"/files/{name}",
	} {
		_, err := CheckRoutes(state, "other", []string{clash})
		if err == nil {
			t.Errorf("%q clashes with a route already wired to api", clash)
			continue
		}
		if !strings.Contains(err.Error(), "axum refuses") {
			t.Errorf("%q error = %q, want the parameter-clash explanation", clash, err)
		}
	}
	for _, fine := range []string{
		"DELETE /users/{id}",
		"GET /users/me",
		"GET /users/{id}/posts",
		"GET /users/{name}/posts",
		"GET /files/x/{*rest}",
		"GET /users/{{id}}",
		"GET /users/id{id}",
	} {
		if _, err := CheckRoutes(state, "other", []string{fine}); err != nil {
			t.Errorf("%q does not clash: %v", fine, err)
		}
	}
	if _, err := CheckRoutes(state, "api", []string{"GET /a/{x}", "POST /a/{y}"}); err == nil {
		t.Error("two routes of one wire may not name a parameter differently")
	}

	state = routeState("GET /cmd/{tool}/{sub}")
	if _, err := CheckRoutes(state, "other", []string{"GET /cmd/{xxx}/names"}); err != nil {
		t.Errorf("a different static tail does not clash: %v", err)
	}
	for _, clash := range []string{
		"GET /cmd/{xxx}/{sub}",
		"GET /cmd/{xxx}/{*rest}",
	} {
		if _, err := CheckRoutes(state, "other", []string{clash}); err == nil {
			t.Errorf("%q clashes with /cmd/{tool}/{sub}", clash)
		}
	}

	state = routeState("GET /asset_{*rest}")
	if _, err := CheckRoutes(state, "other", []string{"GET /asset_{id}/foo"}); err == nil {
		t.Error("/asset_{id}/foo clashes with /asset_{*rest}")
	}
}

func TestCheckRoutesAllowsANewParameterNameForTheSameUnit(t *testing.T) {
	state := routeState("GET /users/{id}")
	routes, err := CheckRoutes(state, "api", []string{"GET /users/{name}"})
	if err != nil {
		t.Fatalf("rewiring a unit replaces its routes: %v", err)
	}
	if len(routes) != 1 || routes[0].Path != "/users/{name}" {
		t.Errorf("routes = %+v, want /users/{name}", routes)
	}
}
