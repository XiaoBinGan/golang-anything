package frontdoor

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"
)

// HTTPRoute registers the handler that answers one wired route. Unit is optional;
// when the route is wired in a front door state, an empty Unit is filled from the
// state and an empty Switch uses that unit's kill switch.
type HTTPRoute struct {
	Route   Route
	Handler http.Handler
	Unit    string
	Switch  string
}

// HTTPMux sends requests to the most specific registered route and gives
// everything else to its fallback, normally the original server's HTTPProxy.
// A route whose kill switch is set to "original" also uses the fallback.
type HTTPMux struct {
	routes   []compiledHTTPRoute
	fallback http.Handler
}

type compiledHTTPRoute struct {
	route      Route
	handler    http.Handler
	switchName string
	pattern    *regexp.Regexp
	names      []string
	score      []int
}

type pathParamsContextKey struct{}

// PathParams returns the percent-decoded parameters captured for the matched
// route. A value whose escapes are not valid UTF-8 stays as sent. It returns an
// empty map when the request did not go through HTTPMux or the route has no
// parameters.
func PathParams(r *http.Request) map[string]string {
	if r != nil {
		if params, ok := r.Context().Value(pathParamsContextKey{}).(map[string]string); ok {
			return params
		}
	}
	return map[string]string{}
}

// NewHTTPMux validates and compiles the registered routes. Routes may not
// overlap in method and path (CheckRoutes applies), and every route needs a
// handler. A nil fallback answers 404.
func NewHTTPMux(routes []HTTPRoute, fallback http.Handler) (*HTTPMux, error) {
	if fallback == nil {
		fallback = http.NotFoundHandler()
	}
	state := State{}
	compiled := make([]compiledHTTPRoute, 0, len(routes))
	seen := make(map[string]bool, len(routes))
	for i, registered := range routes {
		if registered.Handler == nil {
			return nil, fmt.Errorf("front door HTTP route %q has no handler", registered.Route.Key())
		}
		route, err := ParseRoute(registered.Route.Key())
		if err != nil {
			return nil, err
		}
		if seen[route.Key()] {
			return nil, fmt.Errorf("front door HTTP route `%s` is registered twice", route.Key())
		}
		seen[route.Key()] = true
		owner := fmt.Sprintf("route %d", i+1)
		if _, err := CheckRoutes(state, owner, []string{route.Key()}); err != nil {
			return nil, fmt.Errorf("front door HTTP routes: %w", err)
		}
		state.Units = append(state.Units, WiredUnit{
			Name:     owner,
			Commands: []string{},
			Routes:   []string{route.Key()},
		})

		item := compiledHTTPRoute{
			route:      route,
			handler:    registered.Handler,
			switchName: registered.Switch,
		}
		if route.Path != "*" {
			pattern, names, score, err := compileRoutePath(route.Path)
			if err != nil {
				return nil, fmt.Errorf("front door HTTP route `%s`: %w", route.Key(), err)
			}
			item.pattern, item.names, item.score = pattern, names, score
		}
		compiled = append(compiled, item)
	}
	return &HTTPMux{routes: compiled, fallback: fallback}, nil
}

// compileRoutePath turns axum-style path patterns (/users/{id}, /users/id{id},
// /files/{*rest}, and doubled braces for literal braces) into a whole-path
// matcher. The score records how specific each segment is, so static segments
// outrank parameters and parameters outrank a catch-all.
func compileRoutePath(path string) (*regexp.Regexp, []string, []int, error) {
	var expression strings.Builder
	expression.WriteString("^")
	names := []string{}
	seenNames := map[string]bool{}
	segments := strings.Split(strings.TrimPrefix(path, "/"), "/")
	score := make([]int, 0, len(segments))
	catchAll := false
	for segmentIndex, segment := range segments {
		if segmentIndex > 0 {
			expression.WriteByte('/')
		}
		segmentScore := 3
		for at := 0; at < len(segment); {
			switch {
			case strings.HasPrefix(segment[at:], "{{"):
				expression.WriteString(`\{`)
				at += 2
			case strings.HasPrefix(segment[at:], "}}"):
				expression.WriteString(`\}`)
				at += 2
			case segment[at] == '{':
				end := strings.IndexByte(segment[at+1:], '}')
				if end < 0 {
					return nil, nil, nil, fmt.Errorf("unclosed parameter in path %q", path)
				}
				end += at + 1
				name := segment[at+1 : end]
				if name == "" {
					return nil, nil, nil, fmt.Errorf("empty parameter in path %q", path)
				}
				if strings.HasPrefix(name, "*") {
					if catchAll {
						return nil, nil, nil, fmt.Errorf("path %q has more than one catch-all parameter", path)
					}
					if segmentIndex != len(segments)-1 {
						return nil, nil, nil, fmt.Errorf("catch-all parameter in path %q must be in the last segment", path)
					}
					catchAll = true
					name = strings.TrimPrefix(name, "*")
					if name == "" {
						return nil, nil, nil, fmt.Errorf("empty catch-all parameter in path %q", path)
					}
					expression.WriteString("(.*)")
					segmentScore = 1
				} else {
					if strings.ContainsAny(name, "{}") {
						return nil, nil, nil, fmt.Errorf("invalid parameter in path %q", path)
					}
					expression.WriteString("([^/]+)")
					if segmentScore != 1 {
						segmentScore = 2
					}
				}
				if seenNames[name] {
					return nil, nil, nil, fmt.Errorf("duplicate parameter %q in path %q", name, path)
				}
				seenNames[name] = true
				names = append(names, name)
				at = end + 1
			case segment[at] == '}':
				return nil, nil, nil, fmt.Errorf("unmatched `}` in path %q", path)
			default:
				start := at
				for at < len(segment) && segment[at] != '{' && segment[at] != '}' {
					at++
				}
				expression.WriteString(regexp.QuoteMeta(segment[start:at]))
			}
		}
		score = append(score, segmentScore)
	}
	expression.WriteByte('$')
	pattern, err := regexp.Compile(expression.String())
	if err != nil {
		return nil, nil, nil, err
	}
	return pattern, names, score, nil
}

// ServeHTTP picks the most specific path branch first, as axum does: a static
// path that exists but does not answer the request method falls back to the
// original instead of dropping to a less specific parameter route. Only routes
// on that best path compete by method; an explicit method beats an any-method
// route, and HEAD may use a GET route when no HEAD route is registered.
//
// Matching uses the raw request path, as axum does, so an encoded slash stays
// inside one parameter and is decoded only after the route has been selected.
func (m *HTTPMux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if m == nil {
		http.NotFound(w, r)
		return
	}
	target := routeRequestPath(r)
	type pathCandidate struct {
		route  *compiledHTTPRoute
		params map[string]string
	}
	var candidates []pathCandidate
	var bestScore []int
	havePath := false
	for i := range m.routes {
		route := &m.routes[i]
		params := map[string]string{}
		if route.route.Path != "*" {
			matched := route.pattern.FindStringSubmatch(target)
			if matched == nil {
				continue
			}
			for index, name := range route.names {
				if index+1 < len(matched) {
					params[name] = decodeRouteParam(matched[index+1])
				}
			}
		}
		comparison := 1
		if havePath {
			comparison = compareRouteScore(route.score, bestScore)
		}
		switch {
		case !havePath || comparison > 0:
			havePath = true
			bestScore = route.score
			candidates = []pathCandidate{{route: route, params: params}}
		case comparison == 0:
			candidates = append(candidates, pathCandidate{route: route, params: params})
		}
	}

	best := -1
	bestMethod := 0
	for i := range candidates {
		rank := routeMethodRank(candidates[i].route.route.Method, r.Method)
		if rank > bestMethod {
			best, bestMethod = i, rank
		}
	}
	if best < 0 || (candidates[best].route.switchName != "" && os.Getenv(candidates[best].route.switchName) == "original") {
		m.fallback.ServeHTTP(w, r)
		return
	}
	selected := candidates[best]
	if len(selected.params) > 0 {
		r = r.WithContext(context.WithValue(r.Context(), pathParamsContextKey{}, selected.params))
	}
	selected.route.handler.ServeHTTP(w, r)
}

// routeRequestPath returns the path the client sent, without its leading slash.
// RequestURI is authoritative for origin-form requests; otherwise RawPath keeps
// non-canonical escapes that EscapedPath would normalize. A query is never part
// of the routed path.
func routeRequestPath(r *http.Request) string {
	if r == nil || r.URL == nil {
		return ""
	}
	target := r.RequestURI
	if strings.HasPrefix(target, "/") {
		if end := strings.IndexByte(target, '?'); end >= 0 {
			target = target[:end]
		}
		return strings.TrimPrefix(target, "/")
	}
	if r.URL.RawPath != "" {
		return strings.TrimPrefix(r.URL.RawPath, "/")
	}
	return strings.TrimPrefix(r.URL.EscapedPath(), "/")
}

// decodeRouteParam percent-decodes one captured path value. Malformed escapes
// stay literal, '+' is not a space, and a value that does not decode to UTF-8 is
// returned as sent, matching the original front door's path_params helper.
func decodeRouteParam(text string) string {
	decoded := make([]byte, 0, len(text))
	for i := 0; i < len(text); {
		if text[i] == '%' && i+2 < len(text) {
			high, okHigh := routeHexValue(text[i+1])
			low, okLow := routeHexValue(text[i+2])
			if okHigh && okLow {
				decoded = append(decoded, high<<4|low)
				i += 3
				continue
			}
		}
		decoded = append(decoded, text[i])
		i++
	}
	if !utf8.Valid(decoded) {
		return text
	}
	return string(decoded)
}

func routeHexValue(b byte) (byte, bool) {
	switch {
	case '0' <= b && b <= '9':
		return b - '0', true
	case 'a' <= b && b <= 'f':
		return b - 'a' + 10, true
	case 'A' <= b && b <= 'F':
		return b - 'A' + 10, true
	}
	return 0, false
}

func routeMethodRank(routeMethod, requestMethod string) int {
	switch {
	case routeMethod == "":
		return 2
	case routeMethod == requestMethod:
		return 3
	case requestMethod == http.MethodHead && routeMethod == http.MethodGet:
		return 1
	default:
		return 0
	}
}

func compareRouteScore(a, b []int) int {
	length := len(a)
	if len(b) > length {
		length = len(b)
	}
	for i := 0; i < length; i++ {
		left, right := 0, 0
		if i < len(a) {
			left = a[i]
		}
		if i < len(b) {
			right = b[i]
		}
		if left > right {
			return 1
		}
		if left < right {
			return -1
		}
	}
	return 0
}
