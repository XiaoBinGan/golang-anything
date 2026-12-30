// This file ports the rule half of upstream src/obligations/evidence/routes.rs: the route
// shapes an obligation may have, the strict match that binds one recorded HTTP case to one
// route, and the aggregation of those cases into links, competitors, blocked links and
// discarded (non-2xx) responses. It deliberately does not port the presentation half
// (Verdict), the port facts that need the app recording config, or the HTTP case reader:
// callers hand it already-read cases, and a verdict can be built from the maps and notes here.

package obligations

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/XiaoBinGan/golang-anything/internal/app"
)

// evidenceRoutesAllMethods is upstream ALL_METHODS: route methods that fit every request.
var evidenceRoutesAllMethods = []string{"ALL", "ANY", "USE", "*"}

// evidenceRouteRelative is the detail of a route declared under a mount prefix that was not read.
const evidenceRouteRelative = "relative to a mount prefix"

var (
	evidenceRouteParamColonOnce  sync.Once
	evidenceRouteParamColonCache *regexp.Regexp
	evidenceRouteParamAngleOnce  sync.Once
	evidenceRouteParamAngleCache *regexp.Regexp
	evidenceRouteParamBraceOnce  sync.Once
	evidenceRouteParamBraceCache *regexp.Regexp
)

func evidenceRouteParamColon() *regexp.Regexp {
	evidenceRouteParamColonOnce.Do(func() { evidenceRouteParamColonCache = regexp.MustCompile(`:([A-Za-z_]\w*)\??`) })
	return evidenceRouteParamColonCache
}

func evidenceRouteParamAngle() *regexp.Regexp {
	evidenceRouteParamAngleOnce.Do(func() { evidenceRouteParamAngleCache = regexp.MustCompile(`<(?:[A-Za-z_]\w*:)?([A-Za-z_]\w*)>`) })
	return evidenceRouteParamAngleCache
}

func evidenceRouteParamBrace() *regexp.Regexp {
	evidenceRouteParamBraceOnce.Do(func() { evidenceRouteParamBraceCache = regexp.MustCompile(`\{([A-Za-z_]\w*)(?::[^}]*)?\}`) })
	return evidenceRouteParamBraceCache
}

// evidenceHTTPCase is the part of an upstream RecordedRequest that route binding reads.
type evidenceHTTPCase struct {
	Name   string
	Method string
	Path   string
	Status int
}

type evidenceRouteKind uint8

const (
	evidenceRouteLiteral evidenceRouteKind = iota
	evidenceRouteParam
	evidenceRouteWild
)

type evidenceRouteConv uint8

const (
	evidenceRouteConvAny evidenceRouteConv = iota
	evidenceRouteConvInt
	evidenceRouteConvSlug
	evidenceRouteConvUUID
	evidenceRouteConvFloat
)

type evidenceRouteSegment struct {
	kind    evidenceRouteKind
	literal string
	conv    evidenceRouteConv
}

type evidenceRoute struct {
	id     string
	method string
	segs   []evidenceRouteSegment
	// tail is true when the path also fits what extends it (trailing wildcard, USE).
	tail bool
	// unlinkable is why the route is never bound automatically; empty when it may be linked.
	unlinkable string
	// ignored marks WEBSOCKET and its neighbours: they do not answer an ordinary HTTP request.
	ignored bool
}

type evidenceRouteFit uint8

const (
	evidenceRouteNo evidenceRouteFit = iota
	// evidenceRouteYes: the route certainly answers.
	evidenceRouteYes
	// evidenceRouteMaybe: it might answer (an unevaluated form).
	evidenceRouteMaybe
)

type evidenceRouteIndex struct {
	routes []evidenceRoute
	// unread is how many route sites the registry could not read.
	unread    int
	links     map[string][]string
	ambiguous map[string][]string
	// blocked holds cases that would bind the route without the unread sites.
	blocked map[string][]string
	// discarded holds non-2xx cases per route that could have received them.
	discarded map[string][]string
	requests  []string
	// closed is why the registry does not allow explaining a request that has no case;
	// empty when it allows it.
	closed string
	// portErr is why an HTTP record does not prove that PORT chose the listening port.
	// It is empty when the recorded start takes a free port and the command does not
	// receive it through `{port}`.
	portErr string
}

// newEvidenceRouteIndex builds the index from a ledger and already-read HTTP cases. It is the
// rule half of upstream routes::Index::new; the config-dependent port facts are not included.
func newEvidenceRouteIndex(ledger Ledger, requests []evidenceHTTPCase) evidenceRouteIndex {
	return newEvidenceRouteIndexWithConfig(ledger, requests, nil)
}

// newEvidenceRouteIndexWithConfig is Index::new with the application config that decides
// whether an HTTP record proves PORT. A nil config leaves the port unproven.
func newEvidenceRouteIndexWithConfig(ledger Ledger, requests []evidenceHTTPCase, config *app.Config) evidenceRouteIndex {
	routes := make([]evidenceRoute, 0)
	for _, o := range ledger.Obligations {
		if o.Family == FamilyRoute {
			routes = append(routes, evidenceRouteOf(o))
		}
	}
	unread := 0
	for _, u := range ledger.Unresolved {
		if u.Family == FamilyRoute {
			unread++
		}
	}
	index := newEvidenceRouteIndexFromRoutesWithConfig(routes, unread, requests, config)
	index.closed = evidenceRouteClosedReason(ledger, unread)
	return index
}

func newEvidenceRouteIndexFromRoutes(routes []evidenceRoute, unread int, requests []evidenceHTTPCase) evidenceRouteIndex {
	return newEvidenceRouteIndexFromRoutesWithConfig(routes, unread, requests, nil)
}

func newEvidenceRouteIndexFromRoutesWithConfig(routes []evidenceRoute, unread int, requests []evidenceHTTPCase, config *app.Config) evidenceRouteIndex {
	links := map[string]map[string]bool{}
	ambiguous := map[string]map[string]bool{}
	blocked := map[string]map[string]bool{}
	discarded := map[string]map[string]bool{}
	names := make([]string, 0, len(requests))
	for _, request := range requests {
		reference := "http:" + request.Name
		names = append(names, reference)
		placement := evidenceRoutePlace(routes, unread, request.Method, request.Path, request.Status)
		switch placement.kind {
		case evidenceRoutePlacementSkipped:
			continue
		case evidenceRoutePlacementDiscarded:
			addEvidenceRouteCases(discarded, placement.ids, reference)
		case evidenceRoutePlacementLinked, evidenceRoutePlacementBlocked:
			target := links
			if placement.kind == evidenceRoutePlacementBlocked {
				target = blocked
			}
			addEvidenceRouteCases(target, []string{placement.id}, reference)
		case evidenceRoutePlacementAmbiguous:
			addEvidenceRouteCases(ambiguous, placement.ids, reference)
		}
	}
	return evidenceRouteIndex{
		routes:    routes,
		unread:    unread,
		links:     sortedEvidenceRouteCases(links),
		ambiguous: sortedEvidenceRouteCases(ambiguous),
		blocked:   sortedEvidenceRouteCases(blocked),
		discarded: sortedEvidenceRouteCases(discarded),
		requests:  names,
		portErr:   evidencePortFacts(requests, config),
	}
}

// evidencePortFacts is upstream port_facts: the port is chosen by PORT when HTTP cases exist,
// the start takes a free port (`http.port` absent) and the command does not receive it through
// `{port}`.
func evidencePortFacts(requests []evidenceHTTPCase, config *app.Config) string {
	if len(requests) == 0 {
		return "no recorded HTTP case"
	}
	if config == nil {
		return "no readable rust/app-cases/rust-anything.json"
	}
	var http struct {
		Port *int     `json:"port"`
		Args []string `json:"args"`
	}
	if len(config.HTTP) == 0 || string(config.HTTP) == "null" {
		return "the recording has no `http` section"
	}
	if err := json.Unmarshal(config.HTTP, &http); err != nil {
		return "no readable rust/app-cases/rust-anything.json"
	}
	if http.Port != nil {
		return "the recording fixes the port (`http.port`), so PORT does not choose it"
	}
	for _, word := range append(append([]string{}, config.Run...), http.Args...) {
		if strings.Contains(word, "{port}") {
			return "the command receives the port as `{port}`, not through PORT"
		}
	}
	return ""
}

// route is upstream Index::route for one route obligation.
func (i evidenceRouteIndex) route(o Obligation) evidenceCLIVerdict {
	candidate := evidenceRouteCandidate(o)
	for _, route := range i.routes {
		if route.id != o.ID {
			continue
		}
		if route.unlinkable != "" {
			return evidenceCLIVerdict{Note: route.unlinkable + ": bind a case", Candidate: candidate}
		}
		if cases := i.links[route.id]; len(cases) > 0 {
			return evidenceCLIVerdict{Rule: "http-route", Cases: cases}
		}
		note := ""
		switch {
		case len(i.requests) == 0:
			note = "no recorded HTTP case"
		case len(i.blocked[route.id]) > 0:
			note = fmt.Sprintf("%d route sites were not read; one of them may answer this request (%s): bind the case explicitly",
				i.unread, evidenceCLICite(i.blocked[route.id]))
		case len(i.ambiguous[route.id]) > 0:
			note = fmt.Sprintf("%s also fit another route (or one the rule cannot evaluate): bind a case",
				evidenceCLICite(i.ambiguous[route.id]))
		case len(i.discarded[route.id]) > 0:
			note = fmt.Sprintf("no recorded request answered by `%s` with a 2xx response; not counted for their status: %s",
				o.Name, evidenceCLICite(i.discarded[route.id]))
		default:
			note = fmt.Sprintf("no recorded request answered by `%s` with a 2xx response", o.Name)
		}
		return evidenceCLIVerdict{Note: note, Candidate: candidate}
	}
	return evidenceCLIVerdict{Note: "not a route the ledger lists", Candidate: candidate}
}

// port is upstream Index::port: env:PORT is proven when every recorded HTTP case exists, the
// start takes a free port and the command does not receive it through `{port}`.
func (i evidenceRouteIndex) port(o Obligation) evidenceCLIVerdict {
	candidate := `{"method":"GET","path":"/"}`
	if i.portErr == "" {
		return evidenceCLIVerdict{Rule: "http-port", Cases: append([]string(nil), i.requests...)}
	}
	return evidenceCLIVerdict{Note: o.Name + ": " + i.portErr, Candidate: candidate}
}

func addEvidenceRouteCases(into map[string]map[string]bool, ids []string, reference string) {
	for _, id := range ids {
		if into[id] == nil {
			into[id] = map[string]bool{}
		}
		into[id][reference] = true
	}
}

func sortedEvidenceRouteCases(sets map[string]map[string]bool) map[string][]string {
	out := make(map[string][]string, len(sets))
	for id, cases := range sets {
		list := make([]string, 0, len(cases))
		for reference := range cases {
			list = append(list, reference)
		}
		sort.Strings(list)
		out[id] = list
	}
	return out
}

// evidenceRouteNote is the note half of upstream routes::Index::route, in its order: an
// unknown route, an unlinkable route, a linked route (empty note), no recorded request,
// blocked by an unread site, ambiguous, discarded non-2xx, or simply no matching 2xx request.
// The matched rule and candidate JSON are supplied by the caller through evidenceRouteCandidate.
func (i evidenceRouteIndex) evidenceRouteNote(o Obligation) string {
	var route *evidenceRoute
	for idx := range i.routes {
		if i.routes[idx].id == o.ID {
			route = &i.routes[idx]
			break
		}
	}
	if route == nil {
		return "not a route the ledger lists"
	}
	if route.unlinkable != "" {
		return route.unlinkable + ": bind a case"
	}
	if _, ok := i.links[o.ID]; ok {
		return ""
	}
	if len(i.requests) == 0 {
		return "no recorded HTTP case"
	}
	if cases := i.blocked[o.ID]; len(cases) > 0 {
		return fmt.Sprintf("%d route sites were not read; one of them may answer this request (%s): bind the case explicitly",
			i.unread, strings.Join(cases, ", "))
	}
	if cases := i.ambiguous[o.ID]; len(cases) > 0 {
		return fmt.Sprintf("%s also fit another route (or one the rule cannot evaluate): bind a case",
			strings.Join(cases, ", "))
	}
	if cases := i.discarded[o.ID]; len(cases) > 0 {
		return fmt.Sprintf("no recorded request answered by `%s` with a 2xx response; not counted for their status: %s",
			o.Name, strings.Join(cases, ", "))
	}
	return fmt.Sprintf("no recorded request answered by `%s` with a 2xx response", o.Name)
}

// explains reports whether the registry explains a request that no case records. It returns
// the route only when the rule binds the request to exactly one route, as it would bind a case
// that answers 200; otherwise it returns the reason. target may carry a query or a fragment.
func (i evidenceRouteIndex) explains(method, target string) (string, error) {
	if i.closed != "" {
		return "", fmt.Errorf("%s", i.closed)
	}
	if i.unread > 0 {
		return "", fmt.Errorf("%d route sites were not read", i.unread)
	}
	path := target
	if cut := strings.IndexAny(path, "?#"); cut >= 0 {
		path = path[:cut]
	}
	placement := evidenceRoutePlace(i.routes, i.unread, method, path, 200)
	switch placement.kind {
	case evidenceRoutePlacementLinked:
		return placement.id, nil
	case evidenceRoutePlacementBlocked:
		return "", fmt.Errorf("a route site was not read")
	case evidenceRoutePlacementAmbiguous:
		return "", fmt.Errorf("no single route answers it (or one the rule cannot evaluate may)")
	default:
		return "", fmt.Errorf("the path is not one the rule can read")
	}
}

func evidenceRouteClosedReason(ledger Ledger, unread int) string {
	for _, f := range ledger.Families {
		if f.Family != FamilyRoute {
			continue
		}
		if f.Completeness.IsOpen() {
			return fmt.Sprintf("the route family is %s", f.Completeness.Label())
		}
		if unread > 0 {
			return fmt.Sprintf("%d route sites were not read", unread)
		}
		return ""
	}
	return "the ledger has no route family"
}

// evidenceRoutePlacement is where the rule files a request.
type evidenceRoutePlacementKind uint8

const (
	// evidenceRoutePlacementSkipped: no absolute path; the request is judged against nothing.
	evidenceRoutePlacementSkipped evidenceRoutePlacementKind = iota
	// evidenceRoutePlacementDiscarded: a non-2xx response; the routes that could have received it.
	evidenceRoutePlacementDiscarded
	// evidenceRoutePlacementLinked: the only route that answers it, without reservation.
	evidenceRoutePlacementLinked
	// evidenceRoutePlacementBlocked: the only route, but an unread site may also answer it.
	evidenceRoutePlacementBlocked
	// evidenceRoutePlacementAmbiguous: several routes (or a route and a competitor).
	evidenceRoutePlacementAmbiguous
)

type evidenceRoutePlacement struct {
	kind evidenceRoutePlacementKind
	id   string
	ids  []string
}

func evidenceRoutePlace(routes []evidenceRoute, unread int, method, requestPath string, status int) evidenceRoutePlacement {
	if !strings.HasPrefix(requestPath, "/") {
		return evidenceRoutePlacement{kind: evidenceRoutePlacementSkipped}
	}
	parts := strings.Split(strings.TrimPrefix(requestPath, "/"), "/")
	method = evidenceRouteASCIIUpper(method)
	candidates := make([]*evidenceRoute, 0, len(routes))
	for idx := range routes {
		route := &routes[idx]
		if !route.ignored && evidenceRouteMethodFits(route.method, method) {
			candidates = append(candidates, route)
		}
	}
	if status < 200 || status >= 300 {
		ids := make([]string, 0)
		for _, route := range candidates {
			if evidenceRouteFits(route, parts, false) != evidenceRouteNo {
				ids = append(ids, route.id)
			}
		}
		return evidenceRoutePlacement{kind: evidenceRoutePlacementDiscarded, ids: ids}
	}
	broad := evidenceRouteBroadParts(parts)
	exact := make([]*evidenceRoute, 0, len(candidates))
	competitors := 0
	for _, route := range candidates {
		if evidenceRouteFits(route, parts, false) == evidenceRouteYes && route.unlinkable == "" {
			exact = append(exact, route)
		}
		if evidenceRouteFits(route, broad, true) != evidenceRouteNo {
			competitors++
		}
	}
	if len(exact) == 1 && competitors == 1 {
		only := exact[0]
		if unread > 0 && evidenceRouteIsParam(only) {
			return evidenceRoutePlacement{kind: evidenceRoutePlacementBlocked, id: only.id}
		}
		return evidenceRoutePlacement{kind: evidenceRoutePlacementLinked, id: only.id}
	}
	ids := make([]string, 0, len(exact))
	for _, route := range exact {
		ids = append(ids, route.id)
	}
	return evidenceRoutePlacement{kind: evidenceRoutePlacementAmbiguous, ids: ids}
}

func evidenceRouteMethodFits(route, request string) bool {
	for _, method := range evidenceRoutesAllMethods {
		if method == route {
			return true
		}
	}
	return route == request
}

// evidenceRouteASCIILower and evidenceRouteASCIIUpper mirror Rust's to_ascii_lowercase and
// to_ascii_uppercase: only ASCII letters change, whatever the locale or Unicode tables say.
func evidenceRouteASCIILower(s string) string {
	raw := []byte(s)
	for i, c := range raw {
		if c >= 'A' && c <= 'Z' {
			raw[i] = c + ('a' - 'A')
		}
	}
	return string(raw)
}

func evidenceRouteASCIIUpper(s string) string {
	raw := []byte(s)
	for i, c := range raw {
		if c >= 'a' && c <= 'z' {
			raw[i] = c - ('a' - 'A')
		}
	}
	return string(raw)
}

func evidenceRouteIsParam(route *evidenceRoute) bool {
	for _, seg := range route.segs {
		if seg.kind == evidenceRouteParam {
			return true
		}
	}
	return false
}

// evidenceRouteBroadParts reads the request segments broadly: no trailing slash, lowercase.
func evidenceRouteBroadParts(parts []string) []string {
	out := make([]string, len(parts))
	for i, part := range parts {
		out[i] = evidenceRouteASCIILower(part)
	}
	for len(out) > 1 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

// evidenceRouteFits reports whether a route answers these segments. With broad set, case and
// the trailing slash are ignored: that read finds competitors, it does not bind.
func evidenceRouteFits(route *evidenceRoute, parts []string, broad bool) evidenceRouteFit {
	segs := route.segs
	if broad {
		for len(segs) > 1 && segs[len(segs)-1].kind == evidenceRouteLiteral && segs[len(segs)-1].literal == "" {
			segs = segs[:len(segs)-1]
		}
	}
	wild := false
	for _, seg := range segs {
		if seg.kind == evidenceRouteWild {
			wild = true
			break
		}
	}
	min := len(segs)
	if wild {
		min = len(segs) - 1
		if min < 0 {
			min = 0
		}
	}
	if len(parts) < min || (!route.tail && len(parts) > len(segs)) {
		return evidenceRouteNo
	}
	for i := 0; i < len(segs) && i < len(parts); i++ {
		seg, part := segs[i], parts[i]
		switch seg.kind {
		case evidenceRouteLiteral:
			if seg.literal != part && !(broad && evidenceRouteASCIILower(seg.literal) == part) {
				return evidenceRouteNo
			}
		case evidenceRouteParam:
			if !evidenceRouteConvFits(seg.conv, part) {
				return evidenceRouteNo
			}
		case evidenceRouteWild:
		}
	}
	if wild || route.tail {
		return evidenceRouteMaybe
	}
	return evidenceRouteYes
}

func evidenceRouteConvFits(conv evidenceRouteConv, part string) bool {
	if part == "" {
		return false
	}
	switch conv {
	case evidenceRouteConvAny:
		return true
	case evidenceRouteConvInt:
		return evidenceRouteDigits(part)
	case evidenceRouteConvFloat:
		before, after, found := strings.Cut(part, ".")
		return found && evidenceRouteDigits(before) && evidenceRouteDigits(after)
	case evidenceRouteConvSlug:
		for _, piece := range strings.Split(part, "-") {
			if piece == "" {
				return false
			}
			for i := 0; i < len(piece); i++ {
				c := piece[i]
				if !(c >= 'a' && c <= 'z') && !(c >= '0' && c <= '9') {
					return false
				}
			}
		}
		return true
	case evidenceRouteConvUUID:
		groups := strings.Split(part, "-")
		lengths := []int{8, 4, 4, 4, 12}
		if len(groups) != len(lengths) {
			return false
		}
		for i, group := range groups {
			if len(group) != lengths[i] {
				return false
			}
			for j := 0; j < len(group); j++ {
				c := group[j]
				if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
					return false
				}
			}
		}
		return true
	}
	return false
}

func evidenceRouteDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// evidenceRouteOf reads the route of an obligation: `METHOD /path`.
func evidenceRouteOf(o Obligation) evidenceRoute {
	method, routePath, found := strings.Cut(o.Name, " ")
	if !found {
		// Upstream split_once(' ').unwrap_or(("", name)).
		method, routePath = "", o.Name
	}
	method = evidenceRouteASCIIUpper(method)
	unlinkable := ""
	note := func(why string) {
		if unlinkable == "" {
			unlinkable = why
		}
	}
	if o.Detail != nil && strings.Contains(*o.Detail, evidenceRouteRelative) {
		note("declared under a mount prefix that was not read")
	}
	if method == "" || !strings.HasPrefix(routePath, "/") {
		note("the route has no absolute path the rule can read")
	}
	ignored := method == "WEBSOCKET"
	tail := method == "USE"
	if method == "USE" {
		note("middleware mounted on a prefix answers requests below it")
	}
	trimmed := strings.TrimPrefix(routePath, "/")
	segs := make([]evidenceRouteSegment, 0)
	for _, part := range strings.Split(trimmed, "/") {
		seg, wild, why := evidenceRouteSegmentOf(part)
		if why != "" {
			note(why)
		}
		tail = tail || wild
		segs = append(segs, seg)
	}
	return evidenceRoute{
		id:         o.ID,
		method:     method,
		segs:       segs,
		tail:       tail,
		unlinkable: unlinkable,
		ignored:    ignored,
	}
}

// evidenceRouteSegmentOf classifies a path segment: what it is, whether it also covers what
// follows, and why it cannot be evaluated.
func evidenceRouteSegmentOf(part string) (evidenceRouteSegment, bool, string) {
	unknown := func(why string) (evidenceRouteSegment, bool, string) {
		return evidenceRouteSegment{kind: evidenceRouteWild}, true, why
	}
	name := func(s string) bool {
		if s == "" {
			return false
		}
		for i := 0; i < len(s); i++ {
			c := s[i]
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_') {
				return false
			}
		}
		return true
	}
	convert := func(c string) (evidenceRouteConv, bool) {
		switch c {
		case "", "str", "string":
			return evidenceRouteConvAny, true
		case "int", "integer":
			return evidenceRouteConvInt, true
		case "slug":
			return evidenceRouteConvSlug, true
		case "uuid":
			return evidenceRouteConvUUID, true
		case "float":
			return evidenceRouteConvFloat, true
		}
		return 0, false
	}
	if part == "" {
		return evidenceRouteSegment{kind: evidenceRouteLiteral, literal: ""}, false, ""
	}
	if rest, ok := strings.CutPrefix(part, ":"); ok {
		if name(rest) {
			return evidenceRouteSegment{kind: evidenceRouteParam, conv: evidenceRouteConvAny}, false, ""
		}
		return unknown(fmt.Sprintf("`%s` is a parameter form the rule does not read", part))
	}
	for _, pair := range [][2]byte{{'<', '>'}, {'{', '}'}} {
		inner, ok := strings.CutPrefix(part, string(pair[0]))
		if !ok {
			continue
		}
		inner, ok = strings.CutSuffix(inner, string(pair[1]))
		if !ok {
			continue
		}
		convName, paramName := "", inner
		if before, after, found := strings.Cut(inner, ":"); found {
			if pair[0] == '<' {
				convName, paramName = before, after
			} else {
				paramName, convName = before, after
			}
		}
		conv, convOK := convert(convName)
		if name(paramName) && convOK {
			return evidenceRouteSegment{kind: evidenceRouteParam, conv: conv}, false, ""
		}
		return unknown(fmt.Sprintf("`%s` has a converter or a form the rule does not read", part))
	}
	if strings.ContainsAny(part, ":<>{}*?()[]+\\^$|") {
		return unknown(fmt.Sprintf("`%s` is a segment form the rule does not read", part))
	}
	return evidenceRouteSegment{kind: evidenceRouteLiteral, literal: part}, false, ""
}

// evidenceRouteCandidate is the path of a candidate case: parameters become `<name>`.
func evidenceRouteCandidate(o Obligation) string {
	method, routePath, found := strings.Cut(o.Name, " ")
	if !found {
		method, routePath = "GET", o.Name
	}
	isAll := false
	for _, known := range evidenceRoutesAllMethods {
		if known == method {
			isAll = true
			break
		}
	}
	if isAll || method == "WEBSOCKET" {
		method = "GET"
	}
	routePath = evidenceRouteParamBrace().ReplaceAllString(routePath, "<$1>")
	routePath = evidenceRouteParamAngle().ReplaceAllString(routePath, "<$1>")
	routePath = evidenceRouteParamColon().ReplaceAllString(routePath, "<$1>")
	var out strings.Builder
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	// Two strings cannot fail to encode; a write into a strings.Builder cannot fail either.
	_ = encoder.Encode(struct {
		Method string `json:"method"`
		Path   string `json:"path"`
	}{method, routePath})
	return strings.TrimSuffix(out.String(), "\n")
}
