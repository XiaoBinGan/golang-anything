package frontdoor

import (
	"fmt"
	"strings"
)

// httpMethods are the methods a wired HTTP route may name. A route without a
// method answers every method, the same way a router's bare path does.
var httpMethods = [...]string{"GET", "POST", "PUT", "DELETE", "PATCH", "HEAD", "OPTIONS"}

// Route is a wired HTTP route: `METHOD /path/{param}`, `/path` for any method,
// or `*` for everything no other route answers. An empty Method means any
// method, and Path is `*` for the catch-all route.
type Route struct {
	Method string
	Path   string
}

// ParseRoute parses one wired route. The method is normalized to upper case;
// the path must start with `/` and must not carry a query string, a fragment
// or a space. Parameter syntax is router syntax such as `/users/{id}` and
// `/files/{*rest}`; braces themselves are validated by the router.
func ParseRoute(text string) (Route, error) {
	text = strings.TrimSpace(text)
	if text == "*" {
		return Route{Path: "*"}, nil
	}
	method, path := "", text
	if before, after, ok := strings.Cut(text, " "); ok {
		method = strings.ToUpper(strings.TrimSpace(before))
		path = strings.TrimSpace(after)
	}
	if method != "" {
		known := false
		for _, candidate := range httpMethods {
			if method == candidate {
				known = true
				break
			}
		}
		if !known {
			return Route{}, fmt.Errorf("route `%s`: the method must be one of %s", text, strings.Join(httpMethods[:], ", "))
		}
	}
	if !strings.HasPrefix(path, "/") || strings.Contains(path, " ") || strings.ContainsAny(path, "?#") {
		return Route{}, fmt.Errorf(
			"route `%s`: give `METHOD /path` (axum syntax: /users/{{id}}, /files/{{*rest}}), `/path` for any method, or `*`; query strings and fragments are not part of wired route paths",
			text)
	}
	return Route{Method: method, Path: path}, nil
}

// Key is the route as it is written in state and passed to a unit: the method
// and path, or just the path when the route answers any method.
func (r Route) Key() string {
	if r.Method == "" {
		return r.Path
	}
	return r.Method + " " + r.Path
}

// HasParams reports whether the route contains a path parameter placeholder.
func (r Route) HasParams() bool {
	return strings.Contains(r.Path, "{")
}

// CheckRoutes parses routes and rejects any that overlap a route already wired
// to another unit, including two routes in the same call. A unit's own existing
// routes are not conflicts with each other, so rewiring a unit can replace its
// routes. Routes of other units that do not parse are ignored, as the original
// does, because they cannot have been router-valid routes.
func CheckRoutes(state State, unit string, routes []string) ([]Route, error) {
	parsed := make([]Route, 0, len(routes))
	for _, text := range routes {
		route, err := ParseRoute(text)
		if err != nil {
			return nil, err
		}
		parsed = append(parsed, route)
	}

	type owned struct {
		owner string
		route Route
	}
	var all []owned
	for _, wired := range state.Units {
		if wired.Name == unit {
			continue
		}
		for _, text := range wired.Routes {
			route, err := ParseRoute(text)
			if err != nil {
				continue
			}
			all = append(all, owned{owner: wired.Name, route: route})
		}
	}
	for _, route := range parsed {
		for _, other := range all {
			if mine, theirs, clash := paramClash(route.Path, other.route.Path); clash {
				return nil, fmt.Errorf(
					"`%s` has `%s` where `%s`, already wired to %s, has `%s`: axum refuses two names or kinds of parameter at one place in a path, so name it `%s` too",
					route.Key(), mine, other.route.Key(), other.owner, theirs, theirs)
			}
			if other.route.Path == route.Path &&
				(other.route.Method == route.Method ||
					other.route.Method == "" ||
					route.Method == "") {
				return nil, fmt.Errorf(
					"`%s` overlaps `%s`, already wired to %s",
					route.Key(), other.route.Key(), other.owner)
			}
		}
		all = append(all, owned{owner: unit, route: route})
	}
	return parsed, nil
}

// paramClash finds the segments of a and b at the same place after an equal
// start that a router refuses together: a parameter and a catch-all (`{id}` and
// `{*rest}`), or the first parameters named differently in two paths of the
// same shape (`/users/{id}` and `/users/{name}`). Doubled braces are literal
// braces, not parameters.
func paramClash(a, b string) (string, string, bool) {
	left, right := strings.Split(a, "/"), strings.Split(b, "/")
	mine, theirs, hasRenamed := "", "", false
	for i := 0; i < len(left) && i < len(right); i++ {
		x, y := left[i], right[i]
		if x == y {
			continue
		}
		xs, xp, xok := routeParam(x)
		ys, yp, yok := routeParam(y)
		if !xok || !yok || xs != ys {
			return "", "", false
		}
		if strings.HasPrefix(xp, "{*") != strings.HasPrefix(yp, "{*") {
			return x, y, true
		}
		if !hasRenamed {
			mine, theirs, hasRenamed = x, y, true
		}
	}
	if !hasRenamed || len(left) != len(right) {
		return "", "", false
	}
	return mine, theirs, true
}

// routeParam splits the first unescaped parameter segment into its literal
// prefix and the parameter part beginning at `{`. A doubled `{{` is an escaped
// literal brace.
func routeParam(segment string) (string, string, bool) {
	for at := 0; at < len(segment); {
		i := strings.IndexByte(segment[at:], '{')
		if i < 0 {
			return "", "", false
		}
		i += at
		if strings.HasPrefix(segment[i:], "{{") {
			at = i + 2
			continue
		}
		return segment[:i], segment[i:], true
	}
	return "", "", false
}
