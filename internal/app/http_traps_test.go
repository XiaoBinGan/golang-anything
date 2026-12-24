package app

import (
	"fmt"
	"strings"
	"testing"
)

func TestHTTPPercentDecodeOnlyReadsCompleteHexEscapes(t *testing.T) {
	tests := map[string]string{
		"a%20b%zz":  "a b%zz",
		"%+1":       "%+1",
		"%-1":       "%-1",
		"%2b":       "+",
		"%2B":       "+",
		"%4":        "%4",
		"caf%C3%A9": "café",
		"%FF":       "\uFFFD",
		"%FF%FE":    "\uFFFD\uFFFD",
		"%E2%82":    "\uFFFD",
		"%E2%28%A1": "\uFFFD(\uFFFD",
		"%F0%80":    "\uFFFD\uFFFD",
		"%ED%A0%80": "\uFFFD\uFFFD\uFFFD",
	}
	for input, want := range tests {
		if got := httpPercentDecode(input); got != want {
			t.Fatalf("httpPercentDecode(%q)=%q, want %q", input, got, want)
		}
	}
}

func TestHTTPTrapValuesClassifyNumbersAndStrings(t *testing.T) {
	if got := httpTrapValues("7"); len(got) != len(httpIntTraps) || got[0] != "-7" {
		t.Fatalf("integer traps=%v", got)
	}
	// An integer wider than int64 still picks integer traps, as the upstream
	// i128 parse does.
	if got := httpTrapValues("18446744073709551616"); len(got) != len(httpIntTraps) {
		t.Fatalf("wide integer traps=%v", got)
	}
	if got := httpTrapValues("1e21"); len(got) != len(httpFloatTraps) || got[0] != "-0.0" {
		t.Fatalf("float traps=%v", got)
	}
	if got := httpTrapValues("bob"); len(got) != len(httpStringTraps) || got[0] != "héllo wörld" {
		t.Fatalf("string traps=%v", got)
	}
	if got := httpTrapValues("1e"); len(got) != len(httpStringTraps) {
		t.Fatalf("malformed exponent is not an integer or float: %v", got)
	}
}

func TestHTTPTrapsChangePathSegmentsQueriesAndBodies(t *testing.T) {
	base := wireRequest{
		Method:  "POST",
		Target:  "/div/7/2?name=bob",
		Headers: []httpHeader{{Name: "X-Test", Value: "1"}},
		Body:    []byte(`{"a":1}`),
		HasBody: true,
	}
	traps, dropped := httpTraps([]wireRequest{base})
	if dropped != 0 {
		t.Fatalf("dropped=%d", dropped)
	}
	hasPath := func(want string) bool {
		for _, trap := range traps {
			if trap.Target == want {
				return true
			}
		}
		return false
	}
	for _, want := range []string{
		"/div/-7/2?name=bob",
		"/div/7/0?name=bob",
		"/div/7/2?name=%F0%9F%91%8D%F0%9F%8F%BD%20thumbs",
		"/div/7/2?name=",
	} {
		if !hasPath(want) {
			t.Fatalf("missing trap path %q", want)
		}
	}
	for _, trap := range traps {
		if !strings.HasPrefix(trap.Target, "/div/") && trap.Target != httpUnknownRoute {
			t.Fatalf("unexpected trap path %q", trap.Target)
		}
		if trap.Target == base.Target && trap.HasBody && string(trap.Body) == string(base.Body) {
			t.Fatalf("body trap retained the base body: %q", trap.Target)
		}
		if trap.Target != httpUnknownRoute && (len(trap.Headers) != 1 || trap.Headers[0] != base.Headers[0]) {
			t.Fatalf("trap lost its headers: %+v", trap.Headers)
		}
	}
	for _, body := range httpJSONTraps {
		found := false
		for _, trap := range traps {
			if trap.HasBody && string(trap.Body) == body {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing JSON body trap %q", body)
		}
	}
	if base.Target != "/div/7/2?name=bob" || string(base.Body) != `{"a":1}` {
		t.Fatalf("base request was mutated: %+v", base)
	}
}

func TestHTTPTrapsUseTextBodyTrapsForNonJSONBodies(t *testing.T) {
	base := wireRequest{Method: "POST", Target: "/notes", Body: []byte("plain text"), HasBody: true}
	traps, _ := httpTraps([]wireRequest{base})
	for _, want := range httpStdinTraps {
		found := false
		for _, trap := range traps {
			if trap.HasBody && string(trap.Body) == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing text body trap %q", want)
		}
	}
	for _, trap := range traps {
		if trap.Target == "/notes" && trap.HasBody && string(trap.Body) == string(base.Body) {
			t.Fatalf("text trap kept the base body")
		}
	}
}

func TestHTTPTrapsSpreadKeepUnknownRouteAndDeduplicate(t *testing.T) {
	// 40 endpoints each with a numeric path segment and a query param -> more
	// than 300 raw traps.
	bases := make([]wireRequest, 0, 40)
	for i := 0; i < 40; i++ {
		bases = append(bases, wireRequest{Method: "GET", Target: fmt.Sprintf("/ep%02d/7?name=bob", i)})
	}
	traps, dropped := httpTraps(bases)
	if len(traps) != maxHTTPTraps {
		t.Fatalf("len=%d, want %d", len(traps), maxHTTPTraps)
	}
	if dropped == 0 {
		t.Fatal("expected unique traps beyond the bound to be dropped")
	}
	foundUnknown := false
	for _, trap := range traps {
		if trap.Method == "GET" && trap.Target == httpUnknownRoute {
			foundUnknown = true
		}
	}
	if !foundUnknown {
		t.Fatal("unknown-route trap was dropped")
	}
	for i := 0; i < 40; i++ {
		prefix := fmt.Sprintf("/ep%02d/", i)
		count := 0
		for _, trap := range traps {
			if strings.HasPrefix(trap.Target, prefix) {
				count++
			}
		}
		if count < 7 {
			t.Fatalf("%s only got %d traps", prefix, count)
		}
	}
	keys := make(map[string]bool, len(traps))
	for _, trap := range traps {
		key := httpWireRequestKey(trap)
		if keys[key] {
			t.Fatalf("duplicate trap %+v", trap)
		}
		keys[key] = true
	}
	for _, base := range bases {
		if keys[httpWireRequestKey(base)] {
			t.Fatalf("trap repeats base %+v", base)
		}
	}

	// Colliding traps deduplicate before truncating, so later endpoints still
	// get probes even though more than 300 are produced.
	colliding := make([]wireRequest, 0, 41)
	for i := 1; i <= 40; i++ {
		colliding = append(colliding, wireRequest{Method: "GET", Target: fmt.Sprintf("/items/%d", i)})
	}
	colliding = append(colliding, wireRequest{Method: "GET", Target: "/tail/hello"})
	ct, cdropped := httpTraps(colliding)
	if cdropped != 0 {
		t.Fatalf("colliding traps dropped=%d", cdropped)
	}
	hasTail, hasUnknown := false, false
	for _, trap := range ct {
		if strings.HasPrefix(trap.Target, "/tail/") {
			hasTail = true
		}
		if trap.Target == httpUnknownRoute {
			hasUnknown = true
		}
	}
	if !hasTail || !hasUnknown {
		t.Fatalf("tail=%v unknown=%v", hasTail, hasUnknown)
	}
	ckeys := make(map[string]bool, len(ct))
	for _, trap := range ct {
		key := httpWireRequestKey(trap)
		if ckeys[key] {
			t.Fatalf("duplicate colliding trap %+v", trap)
		}
		ckeys[key] = true
	}
}

func TestHTTPTrapsSkipAnExistingUnknownRouteBase(t *testing.T) {
	base := wireRequest{Method: "GET", Target: httpUnknownRoute}
	traps, dropped := httpTraps([]wireRequest{base})
	if dropped != 0 || len(traps) != 0 {
		t.Fatalf("traps=%+v dropped=%d", traps, dropped)
	}
}

func TestHTTPTrapsKeepReservedTrapFirstWhenBounded(t *testing.T) {
	var bases []wireRequest
	for i := 0; i < 100; i++ {
		bases = append(bases, wireRequest{Method: "GET", Target: fmt.Sprintf("/v%d/7", i)})
	}
	traps, dropped := httpTraps(bases)
	if len(traps) != maxHTTPTraps || dropped == 0 {
		t.Fatalf("len=%d dropped=%d", len(traps), dropped)
	}
	if traps[0].Method != "GET" || traps[0].Target != httpUnknownRoute {
		t.Fatalf("first trap=%+v, want the unknown-route probe", traps[0])
	}
}
