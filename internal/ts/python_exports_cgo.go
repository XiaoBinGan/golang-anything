//go:build cgo

package ts

import (
	"context"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
	"github.com/smacker/go-tree-sitter/python"
)

func pythonExportNamesImpl(path, source string) []string {
	parser := sitter.NewParser()
	parser.SetLanguage(python.GetLanguage())
	tree, err := parser.ParseCtx(context.Background(), nil, []byte(source))
	if err != nil {
		return nil
	}
	defer tree.Close()
	root := tree.RootNode()
	src := []byte(source)
	all, scoped := pythonDunderAll(root, src)
	visible := func(name string) bool {
		if scoped {
			for _, listed := range all {
				if listed == name {
					return true
				}
			}
			return false
		}
		return !strings.HasPrefix(name, "_")
	}

	var functions, classes []string
	for i := 0; i < int(root.NamedChildCount()); i++ {
		definition := pythonTopDefinition(root.NamedChild(i))
		if definition == nil {
			continue
		}
		nameNode := definition.ChildByFieldName("name")
		if nameNode == nil {
			continue
		}
		name := pythonNodeText(nameNode, src)
		if name == "" || !visible(name) {
			continue
		}
		switch definition.Type() {
		case "function_definition":
			functions = append(functions, name)
		case "class_definition":
			classes = append(classes, name)
		}
	}
	return append(functions, classes...)
}

func pythonTopDefinition(node *sitter.Node) *sitter.Node {
	if node == nil {
		return nil
	}
	if node.Type() == "expression_statement" && node.NamedChildCount() == 1 {
		node = node.NamedChild(0)
	}
	if node.Type() == "decorated_definition" {
		return node.ChildByFieldName("definition")
	}
	return node
}

func pythonNodeText(node *sitter.Node, src []byte) string {
	if node == nil {
		return ""
	}
	return node.Content(src)
}

// pythonDunderAll reads literal __all__ assignments and returns the names they
// list. scoped is false when the source has no usable __all__, including when a
// later top-level or control-flow statement changes it another way.
func pythonDunderAll(root *sitter.Node, src []byte) ([]string, bool) {
	names := []string{}
	scoped := false
	for i := 0; i < int(root.NamedChildCount()); i++ {
		top := root.NamedChild(i)
		node := top
		if node.Type() == "expression_statement" && node.NamedChildCount() == 1 {
			node = node.NamedChild(0)
		}
		switch node.Type() {
		case "assignment":
			left := node.ChildByFieldName("left")
			if left == nil || left.Type() != "identifier" || pythonNodeText(left, src) != "__all__" {
				break
			}
			right := node.ChildByFieldName("right")
			if right == nil {
				// `__all__: list[str]` only declares; a later assignment supplies it.
				continue
			}
			values, ok := pythonAllLiterals(pythonNodeText(right, src))
			if !ok {
				return nil, false
			}
			names = values
			scoped = true
			continue
		case "augmented_assignment":
			left := node.ChildByFieldName("left")
			if left == nil || left.Type() != "identifier" || pythonNodeText(left, src) != "__all__" {
				break
			}
			operator := pythonNodeText(node.ChildByFieldName("operator"), src)
			if operator != "+=" || !scoped {
				return nil, false
			}
			values, ok := pythonAllLiterals(pythonNodeText(node.ChildByFieldName("right"), src))
			if !ok {
				return nil, false
			}
			names = append(names, values...)
			continue
		}
		raw := strings.TrimSpace(string(top.Content(src)))
		if strings.HasPrefix(raw, "__all__:") && !strings.Contains(raw, "=") {
			// `__all__: list[str]` only declares; a later assignment supplies it.
			continue
		}
		if pythonWritesAll(top, src) {
			return nil, false
		}
	}
	return names, scoped
}

// pythonWritesAll finds a write or mutating call on __all__ in a top-level
// statement. Function and class bodies are skipped: reading __all__ there does
// not change what the module exports.
func pythonWritesAll(node *sitter.Node, src []byte) bool {
	if node == nil || node.Type() == "function_definition" || node.Type() == "class_definition" ||
		node.Type() == "decorated_definition" || node.Type() == "lambda" {
		return false
	}
	switch node.Type() {
	case "assignment", "augmented_assignment", "named_expression":
		if pythonAllObject(node.ChildByFieldName("left"), src) {
			return true
		}
	case "call":
		if pythonAllObject(node.ChildByFieldName("function"), src) {
			return true
		}
	}
	for i := 0; i < int(node.NamedChildCount()); i++ {
		if pythonWritesAll(node.NamedChild(i), src) {
			return true
		}
	}
	return false
}

func pythonAllObject(node *sitter.Node, src []byte) bool {
	for node != nil {
		switch node.Type() {
		case "identifier":
			return pythonNodeText(node, src) == "__all__"
		case "attribute":
			node = node.ChildByFieldName("object")
		case "subscript":
			node = node.ChildByFieldName("value")
		default:
			return false
		}
	}
	return false
}
