//go:build cgo

package obligations

import (
	"fmt"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

// This file is the bounded port of upstream src/obligations/python/leak.rs: an argparse parser,
// subparsers handle or Typer application read only through recognised forms is consumed; any other
// reference is a leak. Passed to an unknown function, stored in an attribute or a collection, used
// in an unrecognised expression: what code elsewhere adds to it cannot be seen, so both command
// and flag families get a site. A call to a function of this file that hands the object on through
// its parameter is followed for a few hops over the bodies of those functions.
//
// The parser/validator/Typer reference walk is ported. Factory calls (`def build_parser():
// return argparse.ArgumentParser()` passed on as `register(build_parser())`) and click command
// objects are not part of this chunk: the Go reader has no return-expression table and does not
// bind click commands to variables, so those references are not followed.

const (
	pyLeakClimb = 8
	pyLeakBody  = 5000
	pyLeakHops  = 4
)

var pyLeakHarmless = map[string]bool{
	"print":      true,
	"isinstance": true,
	"issubclass": true,
	"repr":       true,
	"str":        true,
	"id":         true,
	"type":       true,
	"hasattr":    true,
	"getattr":    true,
	"len":        true,
	"bool":       true,
	"callable":   true,
}

type pyLeakState struct {
	// reported holds "object\x00line" pairs so one leaked object is reported once per line.
	reported map[string]bool
	// escapes caches whether a function's parameter leaves the file.
	escapes map[string]bool
	// functions maps every function defined in the file to its definition for local hand-offs.
	functions map[string]*sitter.Node
	// parameters is the union of function parameter names, a cheap guard before climbing.
	parameters map[string]bool
}

func newPythonLeakState(root *sitter.Node, source []byte) *pyLeakState {
	out := &pyLeakState{
		reported:   map[string]bool{},
		escapes:    map[string]bool{},
		functions:  map[string]*sitter.Node{},
		parameters: map[string]bool{},
	}
	if root == nil {
		return out
	}
	stack := []*sitter.Node{root}
	for len(stack) > 0 {
		node := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if node.Type() == "function_definition" {
			if name := pyField(node, "name"); name != nil {
				out.functions[pyText(name, source)] = node
			}
			for _, name := range pyParameterNames(node, source) {
				out.parameters[name] = true
			}
		}
		children := pyNamed(node)
		for i := len(children) - 1; i >= 0; i-- {
			stack = append(stack, children[i])
		}
	}
	return out
}

// pyIsReference reports that an identifier refers to a variable rather than naming an attribute,
// parameter, keyword or import.
func pyIsReference(node *sitter.Node) bool {
	if node == nil {
		return false
	}
	parent := node.Parent()
	if parent == nil {
		return true
	}
	is := func(field string) bool {
		child := pyField(parent, field)
		return child != nil && child.ID() == node.ID()
	}
	switch parent.Type() {
	case "attribute":
		return is("object")
	case "keyword_argument":
		return is("value")
	case "dotted_name", "aliased_import", "import_statement", "import_from_statement",
		"parameters", "lambda_parameters", "typed_parameter", "list_splat_pattern",
		"dictionary_splat_pattern", "function_definition", "class_definition":
		return false
	case "default_parameter", "typed_default_parameter":
		return is("value")
	}
	return true
}

// pyIsParameter reports that node names a parameter of a function that contains it.
func (c *pythonContext) pyIsParameter(node *sitter.Node) bool {
	name := pyText(node, c.source)
	if name == "self" || name == "cls" || c.leaks == nil || !c.leaks.parameters[name] {
		return false
	}
	current := node.Parent()
	for i := 0; i < 256 && current != nil; i++ {
		if current.Type() == "function_definition" {
			for _, parameter := range pyParameterNames(current, c.source) {
				if parameter == name {
					return true
				}
			}
		}
		current = current.Parent()
	}
	return false
}

type pyLeakUseKind uint8

const (
	pyLeakConsumed pyLeakUseKind = iota
	pyLeakEscape
	pyLeakLocal
)

type pyLeakUse struct {
	kind     pyLeakUseKind
	how      string
	function *sitter.Node
	param    string
}

// trackedReference is hooked for identifier and attribute nodes: if the name holds a tracked
// argparse or Typer object, what surrounds the reference decides whether it is consumed or leaks.
func (c *pythonContext) trackedReference(node *sitter.Node, scope uintptr) {
	if c.leaks == nil || node == nil {
		return
	}
	if node.Type() != "identifier" && node.Type() != "attribute" {
		return
	}
	v, ok := c.value(node, scope)
	if !ok || v.kind == pyWeb {
		return
	}
	if v.kind != pyParser && v.kind != pySubparsers && v.kind != pyTyper {
		return
	}
	if node.Type() == "identifier" && (!pyIsReference(node) || c.pyIsParameter(node)) {
		return
	}
	name, _ := pyKey(node, c.source)
	c.leakCheck(node, v, name)
}

func (c *pythonContext) leakCheck(node *sitter.Node, v pythonVar, name string) {
	use := c.leakUseOf(node)
	switch use.kind {
	case pyLeakConsumed:
		return
	case pyLeakLocal:
		if !c.pyParameterEscapes(use.function, use.param, 0) {
			return
		}
		callee := ""
		if defName := pyField(use.function, "name"); defName != nil {
			callee = pyText(defName, c.source)
		}
		use.how = "passed to " + callee + ", which hands it on to code outside this file"
	}
	at := pyLine(node)
	key := fmt.Sprintf("%s\x00%d", name, at)
	if c.leaks.reported[key] {
		return
	}
	c.leaks.reported[key] = true
	var what string
	var families []Family
	switch v.kind {
	case pyParser, pySubparsers:
		what = fmt.Sprintf("argparse parser %s", name)
		families = []Family{FamilyFlag, FamilyCommand}
	case pyTyper:
		what = fmt.Sprintf("typer app %s", name)
		families = []Family{FamilyCommand, FamilyFlag}
	default:
		return
	}
	reason := fmt.Sprintf("%s is %s; what is added to it there is not enumerated", what, use.how)
	for _, family := range families {
		c.unresolved(family, at, reason)
	}
}

// leakUseOf reads what the code around node does with the object, climbing parentheses and
// conditional expressions as upstream does.
func (c *pythonContext) leakUseOf(node *sitter.Node) pyLeakUse {
	current := node
	for i := 0; i < pyLeakClimb; i++ {
		parent := current.Parent()
		if parent == nil {
			return pyLeakUse{kind: pyLeakConsumed}
		}
		is := func(field string) bool {
			child := pyField(parent, field)
			return child != nil && child.ID() == current.ID()
		}
		switch parent.Type() {
		case "parenthesized_expression", "conditional_expression", "await":
			current = parent
			continue
		case "attribute", "call", "expression_statement", "comparison_operator", "not_operator",
			"boolean_operator", "global_statement", "nonlocal_statement", "delete_statement",
			"if_statement", "elif_clause", "while_statement", "assert_statement",
			"return_statement", "yield", "interpolation", "subscript":
			return pyLeakUse{kind: pyLeakConsumed}
		case "assignment", "augmented_assignment":
			if !is("right") {
				return pyLeakUse{kind: pyLeakConsumed}
			}
			if parent.Type() == "augmented_assignment" {
				return pyLeakUse{kind: pyLeakEscape, how: "used in an expression of kind augmented assignment"}
			}
			return c.leakStored(parent)
		case "argument_list":
			return c.leakArgumentUse(parent, current, "")
		case "keyword_argument":
			if !is("value") {
				return pyLeakUse{kind: pyLeakConsumed}
			}
			keyword := ""
			if name := pyField(parent, "name"); name != nil {
				keyword = pyText(name, c.source)
			}
			list := parent.Parent()
			if list == nil {
				return pyLeakUse{kind: pyLeakConsumed}
			}
			return c.leakArgumentUse(list, parent, keyword)
		case "list", "tuple":
			if c.pyIsParentsList(parent) {
				return pyLeakUse{kind: pyLeakConsumed}
			}
			return pyLeakUse{kind: pyLeakEscape, how: "stored in a collection"}
		case "set", "dictionary", "pair", "expression_list":
			return pyLeakUse{kind: pyLeakEscape, how: "stored in a collection"}
		default:
			kind := strings.ReplaceAll(parent.Type(), "_", " ")
			return pyLeakUse{kind: pyLeakEscape, how: "used in an expression of kind " + kind}
		}
	}
	return pyLeakUse{kind: pyLeakEscape, how: "used in an expression that is not followed"}
}

// leakStored keeps an object assigned to a plain name (or self.name, which the reader follows)
// inside the file; any other attribute or unpacking stores it where others can read it.
func (c *pythonContext) leakStored(assignment *sitter.Node) pyLeakUse {
	left := pyField(assignment, "left")
	if left == nil {
		return pyLeakUse{kind: pyLeakConsumed}
	}
	followed := left.Type() == "identifier"
	if left.Type() == "attribute" {
		if key, ok := pyKey(left, c.source); ok && strings.HasPrefix(key, "self.") {
			followed = true
		}
	}
	if followed {
		return pyLeakUse{kind: pyLeakConsumed}
	}
	return pyLeakUse{kind: pyLeakEscape, how: "stored in " + pyClip(pyText(left, c.source))}
}

func (c *pythonContext) pyIsParentsList(list *sitter.Node) bool {
	parent := list.Parent()
	if parent == nil || parent.Type() != "keyword_argument" {
		return false
	}
	name := pyField(parent, "name")
	return name != nil && pyText(name, c.source) == "parents"
}

// leakArgumentPosition returns the positional index of argument in call's argument list, or -1.
func (c *pythonContext) leakArgumentPosition(call, argument *sitter.Node) int {
	arguments := pyField(call, "arguments")
	if arguments == nil || arguments.Type() != "argument_list" {
		return -1
	}
	position := 0
	for _, child := range pyNamed(arguments) {
		switch child.Type() {
		case "comment", "keyword_argument", "list_splat", "dictionary_splat":
			continue
		}
		if child.ID() == argument.ID() {
			return position
		}
		position++
	}
	return -1
}

// leakArgumentUse classifies an object passed as an argument of the call that owns list.
func (c *pythonContext) leakArgumentUse(list, argument *sitter.Node, keyword string) pyLeakUse {
	parent := list.Parent()
	if parent == nil || parent.Type() != "call" {
		return pyLeakUse{kind: pyLeakEscape, how: "used in a class or decorator argument"}
	}
	call := parent
	if _, method, ok := pyCallMethod(call, c.source); ok && (method == "add_command" || method == "add_typer") {
		return pyLeakUse{kind: pyLeakConsumed}
	}
	function := pyField(call, "function")
	if function == nil {
		return pyLeakUse{kind: pyLeakConsumed}
	}
	callee := pyText(function, c.source)
	if function.Type() == "identifier" && pyLeakHarmless[callee] {
		return pyLeakUse{kind: pyLeakConsumed}
	}
	if function.Type() == "identifier" {
		if definition, ok := c.leaks.functions[callee]; ok {
			names := pyParameterNames(definition, c.source)
			parameter := keyword
			if parameter == "" {
				position := c.leakArgumentPosition(call, argument)
				if position >= 0 && position < len(names) {
					parameter = names[position]
				}
			}
			if parameter != "" {
				return pyLeakUse{kind: pyLeakLocal, function: definition, param: parameter}
			}
		}
	}
	return pyLeakUse{kind: pyLeakEscape, how: "passed to " + pyClip(callee)}
}

// pyParameterEscapes reports whether parameter of function leaves the file. Functions of the file
// that hand it to each other are followed over pyLeakHops levels; beyond that, or in a body that
// is too large, the answer is yes (the safe side).
func (c *pythonContext) pyParameterEscapes(function *sitter.Node, parameter string, hops int) bool {
	if function == nil || parameter == "" {
		return false
	}
	key := fmt.Sprintf("%d\x00%s", function.ID(), parameter)
	if known, ok := c.leaks.escapes[key]; ok {
		return known
	}
	// A function that hands the object back to itself: the answer is no while it is being read.
	c.leaks.escapes[key] = false
	escapes := hops >= pyLeakHops || c.pyBodyEscapes(function, parameter, hops)
	c.leaks.escapes[key] = escapes
	return escapes
}

func (c *pythonContext) pyBodyEscapes(function *sitter.Node, parameter string, hops int) bool {
	body := pyField(function, "body")
	if body == nil {
		return false
	}
	stack := []*sitter.Node{body}
	seen := 0
	for len(stack) > 0 {
		node := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		seen++
		if seen > pyLeakBody {
			return true
		}
		if node.Type() == "identifier" && pyText(node, c.source) == parameter && pyIsReference(node) {
			use := c.leakUseOf(node)
			switch use.kind {
			case pyLeakEscape:
				return true
			case pyLeakLocal:
				if c.pyParameterEscapes(use.function, use.param, hops+1) {
					return true
				}
			}
		}
		stack = append(stack, pyNamed(node)...)
	}
	return false
}
