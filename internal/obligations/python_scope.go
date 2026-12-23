//go:build cgo

package obligations

import (
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

// pythonScopes is the bounded binding table used by the framework-configuration reader. It ports
// the scope half of upstream src/obligations/python/scope.rs that decides which function, class or
// module binds a name. Evaluation order, branch positions and dynamic bindings are not included.
type pythonScopes struct {
	root       uintptr
	scopes     map[uintptr]*pythonScopeInfo
	of         map[uintptr]uintptr
	localNames map[string]bool
}

type pythonScopeInfo struct {
	parent    uintptr
	hasParent bool
	class     bool
	bound     map[string]bool
	imported  map[string]bool
	globals   map[string]bool
	nonlocals map[string]bool
}

func newPythonScopeInfo(parent uintptr, hasParent, class bool) *pythonScopeInfo {
	return &pythonScopeInfo{
		parent:    parent,
		hasParent: hasParent,
		class:     class,
		bound:     map[string]bool{},
		imported:  map[string]bool{},
		globals:   map[string]bool{},
		nonlocals: map[string]bool{},
	}
}

type pythonScopeNode struct {
	node  *sitter.Node
	scope uintptr
}

// readPythonScopes reads bindings in one iterative walk. A definition binds its name in the
// enclosing scope and introduces a new scope for its parameters and body; a class frame is not
// visible to names looked up from a method.
func readPythonScopes(root *sitter.Node, source []byte) *pythonScopes {
	out := &pythonScopes{
		root:       root.ID(),
		scopes:     map[uintptr]*pythonScopeInfo{},
		of:         map[uintptr]uintptr{},
		localNames: map[string]bool{},
	}
	out.scopes[root.ID()] = newPythonScopeInfo(root.ID(), false, false)
	stack := []pythonScopeNode{{node: root, scope: root.ID()}}
	for len(stack) > 0 {
		item := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		node, scope := item.node, item.scope
		inner := scope
		outerName := uintptr(0)

		switch node.Type() {
		case "identifier":
			out.of[node.ID()] = scope
		case "function_definition", "lambda", "class_definition":
			class := node.Type() == "class_definition"
			if name := pyField(node, "name"); name != nil {
				out.bind(scope, pyText(name, source))
				outerName = name.ID()
			}
			out.scopes[node.ID()] = newPythonScopeInfo(scope, true, class)
			if !class {
				for _, name := range pyParameterNames(node, source) {
					out.scopes[node.ID()].bound[name] = true
					out.localNames[name] = true
				}
			}
			inner = node.ID()
		case "assignment", "augmented_assignment", "for_statement", "for_in_clause":
			if left := pyField(node, "left"); left != nil {
				out.bindTargets(scope, left, source)
			}
		case "named_expression":
			if name := pyField(node, "name"); name != nil {
				out.bind(scope, pyText(name, source))
			}
		case "as_pattern_target":
			out.bindTargets(scope, node, source)
		case "global_statement", "nonlocal_statement":
			global := node.Type() == "global_statement"
			info := out.scopes[scope]
			if info == nil {
				continue
			}
			for _, child := range pyNamed(node) {
				if global {
					info.globals[pyText(child, source)] = true
				} else {
					info.nonlocals[pyText(child, source)] = true
				}
			}
		case "import_statement", "import_from_statement":
			info := out.scopes[scope]
			if info == nil {
				continue
			}
			for i := 0; i < int(node.ChildCount()); i++ {
				if node.FieldNameForChild(i) != "name" {
					continue
				}
				item := node.Child(i)
				local := pyText(item, source)
				if alias := pyField(item, "alias"); alias != nil {
					local = pyText(alias, source)
				} else {
					nameNode := pyField(item, "name")
					if nameNode == nil {
						nameNode = item
					}
					name := pyText(nameNode, source)
					if dot := strings.IndexByte(name, '.'); dot >= 0 {
						name = name[:dot]
					}
					local = strings.TrimSpace(name)
				}
				info.imported[local] = true
			}
		}

		children := pyNamed(node)
		for i := len(children) - 1; i >= 0; i-- {
			child := children[i]
			childScope := inner
			if child.ID() == outerName {
				childScope = scope
			}
			stack = append(stack, pythonScopeNode{node: child, scope: childScope})
		}
	}
	return out
}

func (s *pythonScopes) bind(scope uintptr, name string) {
	if scope != s.root {
		s.localNames[name] = true
	}
	if info := s.scopes[scope]; info != nil {
		info.bound[name] = true
	}
}

// bindTargets binds the names of an assignment target: a, a.b is not bound, and tuple/list
// unpackings contribute each identifier.
func (s *pythonScopes) bindTargets(scope uintptr, target *sitter.Node, source []byte) {
	if target == nil {
		return
	}
	stack := []*sitter.Node{target}
	for len(stack) > 0 {
		node := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch node.Type() {
		case "identifier":
			s.bind(scope, pyText(node, source))
		case "pattern_list", "tuple_pattern", "list_pattern", "tuple", "list",
			"parenthesized_expression", "list_splat_pattern", "as_pattern_target":
			stack = append(stack, pyNamed(node)...)
		}
	}
}

// resolve returns the scope that binds name seen from scope, skipping class frames when lookup
// continues into an enclosing scope, and honouring global/nonlocal declarations.
func (s *pythonScopes) resolve(scope uintptr, name string) uintptr {
	current := scope
	first := true
	for i := 0; i < 256; i++ {
		if current == s.root {
			return s.root
		}
		info := s.scopes[current]
		if info == nil {
			return s.root
		}
		if info.globals[name] {
			return s.root
		}
		visible := first || !info.class
		if visible && !info.nonlocals[name] && (info.bound[name] || info.imported[name]) {
			return current
		}
		first = false
		if !info.hasParent {
			return s.root
		}
		current = info.parent
	}
	return s.root
}

// binding is the non-module scope that binds the identifier, if any.
func (s *pythonScopes) binding(node *sitter.Node, source []byte) (uintptr, bool) {
	if s == nil || node == nil || node.Type() != "identifier" {
		return 0, false
	}
	scope, ok := s.of[node.ID()]
	if !ok {
		return 0, false
	}
	resolved := s.resolve(scope, pyText(node, source))
	return resolved, resolved != s.root
}

// shadowsImport reports that a non-import binding in a function or class hides a module-level
// import at this identifier.
func (s *pythonScopes) shadowsImport(node *sitter.Node, source []byte) bool {
	if s == nil || node == nil || node.Type() != "identifier" {
		return false
	}
	name := pyText(node, source)
	if !s.localNames[name] {
		return false
	}
	scope, ok := s.binding(node, source)
	if !ok {
		return false
	}
	info := s.scopes[scope]
	return info != nil && (!info.imported[name] || info.bound[name])
}

func pyParameterNames(function *sitter.Node, source []byte) []string {
	parameters := pyField(function, "parameters")
	if parameters == nil {
		return nil
	}
	out := make([]string, 0, parameters.NamedChildCount())
	for _, param := range pyNamed(parameters) {
		switch param.Type() {
		case "identifier":
			out = append(out, pyText(param, source))
		case "typed_parameter":
			for _, child := range pyNamed(param) {
				if child.Type() == "identifier" {
					out = append(out, pyText(child, source))
					break
				}
			}
		case "default_parameter", "typed_default_parameter":
			if name := pyField(param, "name"); name != nil {
				out = append(out, pyText(name, source))
			}
		}
	}
	return out
}
