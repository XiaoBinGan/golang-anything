//go:build cgo

package obligations

import (
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

// This file ports upstream src/obligations/python/libs.rs. Importing a framework without a
// detector or an environment helper is not a site by itself: a reference that uses it is. The
// exceptions are the named readers of decouple and environs, whose literal variable names can be
// enumerated; environs prefixes are composed from enclosing `with` blocks.

const pyEnvNameNotLiteral = "environment variable name is not a string literal"

// The typed readers of environs: env.int("PORT"), env.bool("DEBUG"), and so on.
var pyEnvironsReaders = map[string]bool{
	"str": true, "int": true, "bool": true, "float": true, "decimal": true, "list": true,
	"dict": true, "json": true, "datetime": true, "date": true, "time": true, "timedelta": true,
	"url": true, "uuid": true, "path": true, "log_level": true, "enum": true,
}

func pyListContains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// pyOtherServers mirrors upstream OTHER_SERVERS: frameworks for which a route detector does not
// exist. django, starlette and aiohttp are excluded because the bounded reader follows their
// common mounts.
func pyOtherServers() []string {
	out := make([]string, 0, len(pythonUnsupportedRoutes))
	for _, name := range pythonUnsupportedRoutes {
		if name == "django" || name == "starlette" || name == "aiohttp" {
			continue
		}
		out = append(out, name)
	}
	return out
}

// libraryReference handles an identifier or attribute reference through imports. A bare module
// name is not enough: `dotenv` in `import dotenv` is not a use.
func (c *pythonContext) libraryReference(node *sitter.Node) {
	if node == nil {
		return
	}
	if node.Type() == "identifier" && (!pyIsReference(node) || c.pyIsParameter(node)) {
		return
	}
	qualified := c.qualify(node)
	if !strings.Contains(qualified, ".") {
		return
	}
	pkg := pyHead(qualified)
	if pyListContains(pyOtherServers(), pkg) {
		reason := "requests are handled by " + pkg + ", which has no detector"
		c.librarySite(pkg, FamilyRoute, pyLine(node), reason)
	} else if pyListContains(pythonUnsupportedEnv, pkg) && !c.libraryNamedReader(node, qualified) {
		reason := "environment variables are read through " + pkg + "; they are not enumerated"
		c.librarySite(pkg, FamilyEnv, pyLine(node), reason)
	}
}

func (c *pythonContext) librarySite(pkg string, family Family, at uint32, reason string) {
	if c.libraryReported[pkg] {
		return
	}
	c.libraryReported[pkg] = true
	c.unresolved(family, at, reason)
}

// libraryNamedReader reports a reference whose literal variable name the call/assignment hooks
// enumerate. Those hooks add the found obligation, so the reference itself is not a site.
func (c *pythonContext) libraryNamedReader(node *sitter.Node, qualified string) bool {
	switch pyHead(qualified) {
	case "decouple":
		switch pyLast(qualified) {
		case "config":
			return pyIsCalled(node)
		case "Csv", "Choices", "undefined":
			return true
		}
	case "environs":
		switch pyLast(qualified) {
		case "Env":
			return c.environsTarget(node) != "" || pyIsCalled(node)
		case "EnvError", "ValidationError":
			return true
		}
	}
	return false
}

// environsTarget returns the key of `x = environs.Env()` (or `self.env = ...`) for a reference to
// the Env constructor.
func (c *pythonContext) environsTarget(node *sitter.Node) string {
	if node == nil {
		return ""
	}
	call := node.Parent()
	if call == nil || call.Type() != "call" {
		return ""
	}
	assignment := call.Parent()
	if assignment == nil || assignment.Type() != "assignment" {
		return ""
	}
	key, ok := pyKey(pyField(assignment, "left"), c.source)
	if !ok {
		return ""
	}
	return key
}

// libraryAssign records `x = environs.Env()` so a later `x.int("PORT")` can be enumerated.
func (c *pythonContext) libraryAssign(assignment *sitter.Node) {
	right := pyField(assignment, "right")
	if right == nil || right.Type() != "call" {
		return
	}
	function := pyField(right, "function")
	if c.qualify(function) != "environs.Env" {
		return
	}
	target, ok := pyKey(pyField(assignment, "left"), c.source)
	if ok {
		c.environs[target] = true
	}
}

// libraryCall ports decouple.config and the typed environs.Env() readers.
func (c *pythonContext) libraryCall(call *sitter.Node) {
	function := pyField(call, "function")
	if c.qualify(function) == "decouple.config" {
		c.libraryRead(c.args(call), "option", "decouple", pyLine(call), "")
		return
	}
	receiver, method, ok := pyCallMethod(call, c.source)
	if !ok || !c.isEnvirons(receiver) {
		return
	}
	switch {
	case pyEnvironsReaders[method]:
		args := c.args(call)
		prefix, known := c.environsPrefix(call)
		if !known {
			c.recognised(FamilyEnv, "environs")
			c.unresolved(FamilyEnv, pyLine(call),
				"environs reads this variable under a prefix that is not a string literal; it is not enumerated")
			return
		}
		c.libraryRead(args, "name", "environs", pyLine(call), prefix)
	case method == "prefixed":
		literal := pyArgAt(c.args(call), 0, "prefix")
		_, isLiteral := c.literalString(literal)
		if isLiteral && pyWithItem(call) {
			return
		}
		c.unresolved(FamilyEnv, pyLine(call),
			"environs reads its variables under a prefix; they are not enumerated")
	}
}

// isEnvirons reports whether the receiver is a tracked Env() variable or the constructor call
// itself.
func (c *pythonContext) isEnvirons(receiver *sitter.Node) bool {
	if receiver == nil {
		return false
	}
	if key, ok := pyKey(receiver, c.source); ok && c.environs[key] {
		return true
	}
	if receiver.Type() == "call" {
		return c.qualify(pyField(receiver, "function")) == "environs.Env"
	}
	return false
}

// environsPrefix composes the literal prefixes of enclosing `with env.prefixed("P_"):` blocks,
// outermost first. A computed prefix returns known=false.
func (c *pythonContext) environsPrefix(call *sitter.Node) (string, bool) {
	parts := make([]string, 0)
	node := call
	for node != nil {
		parent := node.Parent()
		if parent == nil {
			break
		}
		node = parent
		if parent.Type() != "with_statement" {
			continue
		}
		body := pyField(parent, "body")
		if body == nil || body.StartByte() > call.StartByte() || call.EndByte() > body.EndByte() {
			continue
		}
		items := make([]*sitter.Node, 0)
		for _, child := range pyNamed(parent) {
			if child.Type() != "with_clause" {
				continue
			}
			for _, item := range pyNamed(child) {
				if item.Type() == "with_item" {
					items = append(items, item)
				}
			}
		}
		for i := len(items) - 1; i >= 0; i-- {
			value := pyField(items[i], "value")
			if value == nil {
				continue
			}
			if value.Type() == "as_pattern" {
				named := pyNamed(value)
				if len(named) == 0 {
					continue
				}
				value = named[0]
			}
			receiver, method, ok := pyCallMethod(value, c.source)
			if !ok || method != "prefixed" || !c.isEnvirons(receiver) {
				continue
			}
			literal := pyArgAt(c.args(value), 0, "prefix")
			prefix, ok := c.literalString(literal)
			if !ok {
				return "", false
			}
			parts = append(parts, prefix)
		}
	}
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	return strings.Join(parts, ""), true
}

func (c *pythonContext) libraryRead(args pyArgs, keyword, library string, at uint32, prefix string) {
	c.recognised(FamilyEnv, library)
	nameNode := pyArgAt(args, 0, keyword)
	name, ok := c.literalString(nameNode)
	if !ok {
		c.unresolved(FamilyEnv, at, pyEnvNameNotLiteral)
		return
	}
	var detail *string
	defaultNode := args.keyword("default")
	if defaultNode == nil {
		defaultNode = pyArgAt(args, 1, "default")
	}
	if defaultNode != nil {
		value := "default " + pyClip(pyText(defaultNode, c.source))
		detail = &value
	}
	c.found(FamilyEnv, prefix+name, at, nil, detail)
}

// withItem reports that the call is the value of a `with` item (or `... as name`).
func pyWithItem(call *sitter.Node) bool {
	parent := call.Parent()
	if parent != nil && parent.Type() == "as_pattern" {
		parent = parent.Parent()
	}
	return parent != nil && parent.Type() == "with_item"
}

// pyIsCalled reports that the node is the function of a call.
func pyIsCalled(node *sitter.Node) bool {
	if node == nil {
		return false
	}
	parent := node.Parent()
	if parent == nil || parent.Type() != "call" {
		return false
	}
	function := pyField(parent, "function")
	return function != nil && function.ID() == node.ID()
}
