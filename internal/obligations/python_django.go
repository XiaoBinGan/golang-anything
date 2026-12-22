//go:build cgo

package obligations

import (
	"fmt"
	"sort"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

// A bounded port of upstream python/routes.rs Django URLConf reading. It follows module-level
// path()/re_path()/url() patterns, include() and list variables made of those patterns, composes
// literal path() prefixes, emits ANY <path> for plain views, and files a site for regex routes,
// includes from other modules, and views it cannot recognise. It does not read URLConf modules
// loaded from other files.

type pyDjangoPattern struct {
	call        *sitter.Node
	kind        string // path, re_path, url
	includeKind string // plain, local, unknownInclude, unknownView
	viewText    string
	parents     []pyDjangoMount
	prefixes    []string
	prefixDone  bool
}

type pyDjangoMount struct {
	parent *pyDjangoPattern
	local  bool
}

func (c *pythonContext) isDjangoPatternCall(n *sitter.Node) (string, bool) {
	if n == nil || n.Type() != "call" {
		return "", false
	}
	q := c.callQualified(pyField(n, "function"), 0)
	if q == "" || pythonModuleHead(q) != "django" {
		return "", false
	}
	last := lastQualified(q)
	switch last {
	case "path", "re_path", "url":
		return last, true
	}
	return "", false
}

func pyDjangoArg(args pyArgs, name string, positional int) *sitter.Node {
	n := args.positionalAt(positional)
	if n == nil {
		n = args.keyword(name)
	}
	return n
}

func pyLastPart(text string) string {
	text = strings.TrimSpace(text)
	if i := strings.LastIndexAny(text, "._"); i >= 0 {
		return text[i+1:]
	}
	return text
}

func pyLooksLikePatterns(name string) bool {
	name = strings.ToLower(name)
	return strings.HasSuffix(name, "urls") || strings.HasSuffix(name, "patterns")
}

func (c *pythonContext) readDjangoRoutes() {
	if !c.pythonModuleImported("django") {
		return
	}
	patterns := map[uintptr]*pyDjangoPattern{}
	var order []*pyDjangoPattern
	assignments := map[string][]*sitter.Node{}
	walkPyNodes(c.root, func(n *sitter.Node) {
		switch n.Type() {
		case "assignment", "augmented_assignment":
			left := pyField(n, "left")
			right := pyField(n, "right")
			if left != nil && left.Type() == "identifier" && right != nil {
				name := pyText(left, c.source)
				assignments[name] = append(assignments[name], right)
			}
		case "call":
			kind, ok := c.isDjangoPatternCall(n)
			if !ok {
				return
			}
			p := &pyDjangoPattern{call: n, kind: kind, includeKind: "plain"}
			patterns[n.ID()] = p
			order = append(order, p)
		}
	})
	if len(order) == 0 {
		return
	}
	c.recognised(FamilyRoute, "django")
	c.out.HasServer = true

	var resolveRoots func(node *sitter.Node, seen map[string]bool) (roots []*sitter.Node, local bool)
	resolveRoots = func(node *sitter.Node, seen map[string]bool) ([]*sitter.Node, bool) {
		if node == nil {
			return nil, false
		}
		switch node.Type() {
		case "list":
			return []*sitter.Node{node}, true
		case "tuple":
			for _, child := range pyNamed(node) {
				if child.Type() != "comment" {
					return resolveRoots(child, seen)
				}
			}
			return nil, false
		case "parenthesized_expression":
			for _, child := range pyNamed(node) {
				return resolveRoots(child, seen)
			}
			return nil, false
		case "identifier":
			name := pyText(node, c.source)
			if seen[name] {
				return nil, false
			}
			seen[name] = true
			var out []*sitter.Node
			local := false
			for _, right := range assignments[name] {
				roots, ok := resolveRoots(right, seen)
				if ok {
					out = append(out, roots...)
					local = true
				}
			}
			delete(seen, name)
			return out, local
		}
		return nil, false
	}

	isIncludeCall := func(n *sitter.Node) bool {
		if n == nil || n.Type() != "call" {
			return false
		}
		q := c.callQualified(pyField(n, "function"), 0)
		return q != "" && pythonModuleHead(q) == "django" && lastQualified(q) == "include"
	}
	collectPatterns := func(root *sitter.Node, self *sitter.Node) []*pyDjangoPattern {
		var out []*pyDjangoPattern
		seen := map[uintptr]bool{}
		walkPyNodes(root, func(n *sitter.Node) {
			if n.ID() == self.ID() || seen[n.ID()] {
				return
			}
			if p, ok := patterns[n.ID()]; ok {
				seen[n.ID()] = true
				out = append(out, p)
			}
		})
		return out
	}

	for _, p := range order {
		args := c.args(p.call)
		view := pyDjangoArg(args, "view", 1)
		if view != nil {
			p.viewText = clipPython(pyText(view, c.source))
		}
		var roots []*sitter.Node
		local := false
		unknownInclude := false
		unknownView := false
		switch {
		case view == nil:
			// No view argument: the site still has its path, emitted below.
		case isIncludeCall(view):
			inner := c.args(view)
			arg := pyDjangoArg(inner, "arg", 0)
			roots, local = resolveRoots(arg, map[string]bool{})
			if !local {
				unknownInclude = true
			}
		case view.Type() == "list" || view.Type() == "tuple":
			roots, local = resolveRoots(view, map[string]bool{})
			if !local {
				unknownInclude = true
			}
		case view.Type() == "identifier":
			name := pyText(view, c.source)
			roots, local = resolveRoots(view, map[string]bool{})
			if !local && pyLooksLikePatterns(name) {
				unknownInclude = true
			}
		case view.Type() == "attribute":
			if pyLooksLikePatterns(pyLastPart(pyText(view, c.source))) {
				unknownInclude = true
			}
		case view.Type() == "parenthesized_expression":
			inner := pyNamed(view)
			if len(inner) > 0 {
				roots, local = resolveRoots(inner[0], map[string]bool{})
				if !local && pyLooksLikePatterns(pyLastPart(pyText(inner[0], c.source))) {
					unknownInclude = true
				}
			}
		case view.Type() == "call":
			method := pyField(view, "function")
			plain := false
			if method != nil && method.Type() == "attribute" {
				if attr := pyField(method, "attribute"); attr != nil && pyText(attr, c.source) == "as_view" {
					plain = true // a class-based view
				}
			}
			for f := method; f != nil && !plain; {
				if q := c.callQualified(f, 0); strings.Contains(q, ".decorators.") {
					plain = true // a Django view decorator applied to a view
					break
				}
				if f.Type() != "call" {
					break
				}
				f = pyField(f, "function")
			}
			if !plain {
				unknownView = true
			}
		case view.Type() == "lambda":
			// Plain.
		default:
			unknownView = true
		}
		switch {
		case local:
			p.includeKind = "local"
			for _, root := range roots {
				for _, child := range collectPatterns(root, p.call) {
					child.parents = append(child.parents, pyDjangoMount{parent: p, local: true})
				}
			}
		case unknownInclude:
			p.includeKind = "unknownInclude"
		case unknownView:
			p.includeKind = "unknownView"
		default:
			p.includeKind = "plain"
		}
	}

	// Prefixes are composed from literal path() mounts that resolve to patterns in this file.
	// Regular expressions and unreadable includes contribute no prefix; the child route is not
	// emitted at a made-up root path.
	var prefixes func(p *pyDjangoPattern, depth int, stack map[uintptr]bool) []string
	prefixes = func(p *pyDjangoPattern, depth int, stack map[uintptr]bool) []string {
		if p.prefixDone {
			return p.prefixes
		}
		if depth >= 8 || stack[p.call.ID()] {
			return nil
		}
		var out []string
		if len(p.parents) == 0 {
			out = []string{""}
		} else {
			stack[p.call.ID()] = true
			for _, mount := range p.parents {
				if !mount.local || mount.parent.kind != "path" {
					continue
				}
				lit := pyDjangoArg(c.args(mount.parent.call), "route", 0)
				literal, ok := c.literalString(lit)
				if !ok {
					continue
				}
				for _, parentPrefix := range prefixes(mount.parent, depth+1, stack) {
					if len(out) < 64 {
						out = append(out, parentPrefix+literal)
					}
				}
			}
			delete(stack, p.call.ID())
		}
		out = uniquePyStrings(out)
		p.prefixes = out
		p.prefixDone = true
		return out
	}

	for _, p := range order {
		line := pyLine(p.call)
		args := c.args(p.call)
		routeNode := pyDjangoArg(args, "route", 0)
		if p.kind != "path" {
			c.unresolved(FamilyRoute, line, "route is a regular expression")
			if p.includeKind == "unknownInclude" || p.includeKind == "unknownView" {
				c.unresolved(FamilyRoute, line, "a route is mounted through a re_path()/url() view whose prefix is not followed; listed paths under it are relative")
			}
			continue
		}
		switch p.includeKind {
		case "local":
			// The included pattern calls carry this path's prefix.
			continue
		case "unknownInclude":
			what := "include(...)"
			if p.viewText != "" && !strings.HasPrefix(p.viewText, "include(") {
				what = p.viewText
			}
			c.unresolved(FamilyRoute, line, fmt.Sprintf("path() view %s mounts routes under a prefix; listed paths under it are relative", what))
			continue
		case "unknownView":
			c.unresolved(FamilyRoute, line, fmt.Sprintf("path() view %s may mount routes under a prefix; listed paths under it are relative", p.viewText))
			continue
		}
		literal, ok := c.literalString(routeNode)
		if !ok {
			c.unresolved(FamilyRoute, line, "route path is not a string literal")
			continue
		}
		for _, prefix := range prefixes(p, 0, map[uintptr]bool{}) {
			full := prefix + literal
			if !strings.HasPrefix(full, "/") {
				full = "/" + full
			}
			detail := fmt.Sprintf("path literal %q", literal)
			if prefix != "" {
				detail += fmt.Sprintf(" under %q", prefix)
			}
			if p.viewText != "" {
				detail += "; view " + p.viewText
			}
			c.found(FamilyRoute, "ANY "+full, line, nil, &detail)
		}
	}
	// Sorting route prefixes is handled per pattern; sort the parent mount lists for determinism.
	for _, p := range order {
		sort.SliceStable(p.parents, func(i, j int) bool {
			return p.parents[i].parent.call.StartByte() < p.parents[j].parent.call.StartByte()
		})
	}
}
