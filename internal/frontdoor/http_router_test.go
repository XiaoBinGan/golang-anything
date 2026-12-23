package frontdoor

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func routeText(route Route, text string) HTTPRoute {
	return HTTPRoute{
		Route: route,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			params := PathParams(r)
			for name, value := range params {
				w.Header().Add("X-Param-"+name, value)
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, text)
		}),
	}
}

func TestHTTPMuxMatchesRoutesByMethodAndSpecificity(t *testing.T) {
	fallback := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		_, _ = io.WriteString(w, "original")
	})
	mux, err := NewHTTPMux([]HTTPRoute{
		routeText(Route{Path: "*"}, "star"),
		routeText(Route{Method: "GET", Path: "/users/{id}"}, "param"),
		routeText(Route{Method: "GET", Path: "/users/me"}, "static"),
		routeText(Route{Method: "POST", Path: "/users/{id}"}, "post"),
		routeText(Route{Method: "GET", Path: "/files/{*rest}"}, "files"),
		routeText(Route{Method: "POST", Path: "/orders/new"}, "post-only"),
		routeText(Route{Method: "GET", Path: "/orders/{id}"}, "order-param"),
		routeText(Route{Path: "/any"}, "any"),
	}, fallback)
	if err != nil {
		t.Fatalf("NewHTTPMux: %v", err)
	}

	for _, tc := range []struct {
		method string
		target string
		status int
		body   string
		param  string
	}{
		{http.MethodGet, "/users/me", http.StatusAccepted, "static", ""},
		{http.MethodGet, "/users/42", http.StatusAccepted, "param", "id=42"},
		{http.MethodHead, "/users/42", http.StatusAccepted, "param", "id=42"},
		{http.MethodPost, "/users/42", http.StatusAccepted, "post", "id=42"},
		{http.MethodDelete, "/any", http.StatusAccepted, "any", ""},
		{http.MethodGet, "/files/a/b%20c", http.StatusAccepted, "files", "rest=a/b c"},
		{http.MethodGet, "/orders/42", http.StatusAccepted, "order-param", "id=42"},
		{http.MethodGet, "/anything/else", http.StatusAccepted, "star", ""},
	} {
		request := httptest.NewRequest(tc.method, "http://front"+tc.target, nil)
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, request)
		if recorder.Code != tc.status {
			t.Errorf("%s %s status = %d, want %d", tc.method, tc.target, recorder.Code, tc.status)
		}
		if got := strings.TrimSpace(recorder.Body.String()); got != tc.body {
			t.Errorf("%s %s body = %q, want %q", tc.method, tc.target, got, tc.body)
		}
		if tc.param != "" {
			name, value, _ := strings.Cut(tc.param, "=")
			if got := recorder.Header().Get("X-Param-" + name); got != value {
				t.Errorf("%s %s param %s = %q, want %q", tc.method, tc.target, name, got, value)
			}
		}
	}

	// A method with no route for a static path goes to the fallback, not to a
	// less specific parameter route or the catch-all.
	for _, target := range []string{"/users/me", "/orders/new"} {
		request := httptest.NewRequest(http.MethodGet, "http://front"+target, nil)
		if target == "/users/me" {
			request = httptest.NewRequest(http.MethodPatch, "http://front"+target, nil)
		}
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusTeapot || recorder.Body.String() != "original" {
			t.Fatalf("%s %s = %d %q, want fallback", request.Method, target, recorder.Code, recorder.Body.String())
		}
	}
}

func TestHTTPMuxFallsBackAndHonorsKillSwitch(t *testing.T) {
	t.Setenv("GOLANG_ANYTHING_UNIT_API", "original")
	mux, err := NewHTTPMux([]HTTPRoute{{
		Route:   Route{Method: "GET", Path: "/users/{id}"},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }),
		Switch:  "GOLANG_ANYTHING_UNIT_API",
	}}, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, "original")
	}))
	if err != nil {
		t.Fatalf("NewHTTPMux: %v", err)
	}

	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "http://front/users/7", nil))
	if recorder.Code != http.StatusBadGateway || recorder.Body.String() != "original" {
		t.Fatalf("switched route = %d %q, want fallback", recorder.Code, recorder.Body.String())
	}

	t.Setenv("GOLANG_ANYTHING_UNIT_API", "")
	recorder = httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "http://front/users/7", nil))
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("enabled route status = %d, want 204", recorder.Code)
	}

	mux, err = NewHTTPMux(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	recorder = httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "http://front/missing", nil))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("nil fallback status = %d, want 404", recorder.Code)
	}
}

func TestNewHTTPMuxRefusesBadAndOverlappingRoutes(t *testing.T) {
	ok := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	for _, tc := range []struct {
		name   string
		routes []HTTPRoute
		want   string
	}{
		{"nil handler", []HTTPRoute{{Route: Route{Method: "GET", Path: "/x"}}}, "no handler"},
		{"bad method", []HTTPRoute{{Route: Route{Method: "FETCH", Path: "/x"}, Handler: ok}}, "method"},
		{"duplicate", []HTTPRoute{
			{Route: Route{Method: "GET", Path: "/x"}, Handler: ok},
			{Route: Route{Method: "GET", Path: "/x"}, Handler: ok},
		}, "registered twice"},
		{"overlap", []HTTPRoute{
			{Route: Route{Method: "GET", Path: "/x"}, Handler: ok},
			{Route: Route{Path: "/x"}, Handler: ok},
		}, "overlaps"},
		{"parameter clash", []HTTPRoute{
			{Route: Route{Method: "GET", Path: "/users/{id}"}, Handler: ok},
			{Route: Route{Method: "GET", Path: "/users/{name}"}, Handler: ok},
		}, "axum refuses"},
		{"bad catch-all", []HTTPRoute{{Route: Route{Method: "GET", Path: "/files/{*rest}/tail"}, Handler: ok}}, "last segment"},
		{"duplicate parameter", []HTTPRoute{{Route: Route{Method: "GET", Path: "/users/{id}/{id}"}, Handler: ok}}, "duplicate parameter"},
		{"unclosed parameter", []HTTPRoute{{Route: Route{Method: "GET", Path: "/users/{id"}, Handler: ok}}, "unclosed parameter"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewHTTPMux(tc.routes, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("NewHTTPMux error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestPathParamsSupportsPrefixSuffixEscapedBracesAndCatchAll(t *testing.T) {
	for _, tc := range []struct {
		route  string
		path   string
		params map[string]string
	}{
		{"/users/{id}", "/users/42", map[string]string{"id": "42"}},
		{"/users/id{id}", "/users/id42", map[string]string{"id": "42"}},
		{"/users/{{id}}", "/users/{id}", map[string]string{}},
		{"/files/{*rest}", "/files/a/b%20c", map[string]string{"rest": "a/b c"}},
		{"/asset_{*rest}", "/asset_x/y", map[string]string{"rest": "x/y"}},
		{"/files/{*rest}.json", "/files/a/b.json", map[string]string{"rest": "a/b"}},
	} {
		mux, err := NewHTTPMux([]HTTPRoute{{
			Route: Route{Method: "GET", Path: tc.route},
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got := PathParams(r)
				for _, key := range []string{"id", "rest"} {
					if value, ok := got[key]; ok {
						_, _ = io.WriteString(w, key+"="+value+"\n")
					}
				}
			}),
		}}, nil)
		if err != nil {
			t.Fatalf("NewHTTPMux(%q): %v", tc.route, err)
		}
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "http://front"+tc.path, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s %s status = %d, want 200", tc.route, tc.path, recorder.Code)
		}
		for name, want := range tc.params {
			if !strings.Contains(recorder.Body.String(), name+"="+want+"\n") {
				t.Errorf("%s %s params = %q, missing %s=%s", tc.route, tc.path, recorder.Body.String(), name, want)
			}
		}
		if len(tc.params) == 0 && recorder.Body.Len() != 0 {
			t.Errorf("%s %s unexpectedly decoded params: %q", tc.route, tc.path, recorder.Body.String())
		}
	}
}

func TestHTTPMuxMatchesEscapedPathAndDecodesParametersAfterRouting(t *testing.T) {
	fallback := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		_, _ = io.WriteString(w, "original")
	})
	mux, err := NewHTTPMux([]HTTPRoute{
		routeText(Route{Method: "GET", Path: "/users/me"}, "static"),
		routeText(Route{Method: "GET", Path: "/users/{id}"}, "user"),
		routeText(Route{Method: "GET", Path: "/files/{*rest}"}, "files"),
	}, fallback)
	if err != nil {
		t.Fatalf("NewHTTPMux: %v", err)
	}

	for _, tc := range []struct {
		name   string
		target string
		body   string
		params map[string]string
	}{
		{"encoded slash stays inside one parameter", "/users/a%2Fb", "user", map[string]string{"id": "a/b"}},
		{"encoded percent is decoded once", "/users/100%25", "user", map[string]string{"id": "100%"}},
		{"invalid UTF-8 stays as sent", "/users/%FF", "user", map[string]string{"id": "%FF"}},
		{"any invalid UTF-8 leaves the whole value as sent", "/users/%41%FF", "user", map[string]string{"id": "%41%FF"}},
		{"plus is not a space", "/users/a+b", "user", map[string]string{"id": "a+b"}},
		{"catch-all decodes slashes and spaces in its value", "/files/a%2Fb/c%20d", "files", map[string]string{"rest": "a/b/c d"}},
		{"encoded static text does not select the static branch", "/users/%6De", "user", map[string]string{"id": "me"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "http://front"+tc.target, nil))
			if recorder.Code != http.StatusAccepted {
				t.Fatalf("GET %s status = %d, want 202", tc.target, recorder.Code)
			}
			if got := recorder.Body.String(); got != tc.body {
				t.Fatalf("GET %s body = %q, want %q", tc.target, got, tc.body)
			}
			for name, want := range tc.params {
				if got := recorder.Header().Get("X-Param-" + name); got != want {
					t.Errorf("GET %s param %s = %q, want %q", tc.target, name, got, want)
				}
			}
		})
	}
}

func TestDecodeRouteParamLeavesMalformedEscapesLiteral(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"plain", "plain"},
		{"a%2Fb", "a/b"},
		{"a%2fb", "a/b"},
		{"a%20b", "a b"},
		{"a+b", "a+b"},
		{"%", "%"},
		{"%2", "%2"},
		{"%2G", "%2G"},
		{"%FF", "%FF"},
		{"%41%FF", "%41%FF"},
		{"%C3%A9", "é"},
	} {
		if got := decodeRouteParam(tc.in); got != tc.want {
			t.Errorf("decodeRouteParam(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
