//go:build cgo

package obligations

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	sitter "github.com/smacker/go-tree-sitter"
	"github.com/smacker/go-tree-sitter/golang"
)

// readCodeBodies reads the declarations upstream's other_facts exposes for Go: top-level
// exported functions. Names and lines come from lang::exports, whose Go reader only lists
// function_declaration nodes with an uppercase name; the body is the declaration span found at
// that line, here the same node. Other languages have no body reader in this port yet.
func readCodeBodies(lang Language, file, text string) []codeBody {
	if lang != LangGo || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
		return nil
	}
	parser := sitter.NewParser()
	defer parser.Close()
	parser.SetLanguage(golang.GetLanguage())
	source := []byte(text)
	tree, err := parser.ParseCtx(context.Background(), nil, source)
	if err != nil || tree == nil {
		return nil
	}
	defer tree.Close()
	root := tree.RootNode()
	var bodies []codeBody
	for i := 0; i < int(root.NamedChildCount()); i++ {
		node := root.NamedChild(i)
		if node == nil || node.Type() != "function_declaration" {
			continue
		}
		nameNode := node.ChildByFieldName("name")
		if nameNode == nil {
			continue
		}
		name := nameNode.Content(source)
		first, _ := utf8.DecodeRuneInString(name)
		if name == "" || !unicode.IsUpper(first) {
			continue
		}
		var tokens []byte
		treeTokens(LangGo, node, text, &tokens)
		bodies = append(bodies, codeBody{name: name, tokens: tokens})
	}
	return bodies
}

// treeTokens ports upstream code::tree_tokens. Comments are dropped, commas that close a
// collection and optional semicolons are dropped, whitespace that only formatted the source is
// dropped, and the remaining tree shape is written with each node's kind. Literal nodes keep
// their exact text, so a change inside a string or a regex still changes the digest.
func treeTokens(lang Language, node *sitter.Node, source string, out *[]byte) {
	if node == nil {
		return
	}
	kind := node.Type()
	start, end := int(node.StartByte()), int(node.EndByte())
	if end > len(source) {
		end = len(source)
	}
	if start < 0 {
		start = 0
	}
	if start > end {
		start = end
	}
	text := source[start:end]
	if strings.Contains(kind, "comment") {
		return
	}
	whole := []string{"string", "regex", "heredoc", "char", "text"}
	keepsWhole := false
	for _, part := range whole {
		if strings.Contains(kind, part) {
			keepsWhole = true
			break
		}
	}
	if node.ChildCount() == 0 || keepsWhole {
		if strings.TrimSpace(text) != "" {
			*out = append(*out, text...)
			*out = append(*out, '\n')
		}
		return
	}
	children := make([]*sitter.Node, 0, node.ChildCount())
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child == nil || strings.Contains(child.Type(), "comment") {
			continue
		}
		children = append(children, child)
	}
	optional := (lang == LangGo || lang == LangKotlin || lang == LangSwift || lang == LangRuby || lang == LangPowerShell) && !strings.Contains(kind, "for")
	*out = append(*out, "("+kind+"\n"...)
	at := int(node.StartByte())
	for i, child := range children {
		childStart, childEnd := int(child.StartByte()), int(child.EndByte())
		if childStart > len(source) {
			childStart = len(source)
		}
		if childStart < 0 {
			childStart = 0
		}
		from := at
		if from > childStart {
			from = childStart
		}
		if from < 0 {
			from = 0
		}
		if from > len(source) {
			from = len(source)
		}
		if childStart > len(source) {
			childStart = len(source)
		}
		if from <= childStart {
			gap := strings.TrimSpace(source[from:childStart])
			if gap != "" && !nodeHasComment(node, from, childStart) {
				*out = append(*out, gap...)
				*out = append(*out, '\n')
			}
		}
		at = childEnd
		closes := false
		if i+1 < len(children) {
			switch children[i+1].Type() {
			case ")", "]", "}":
				closes = true
			}
		}
		if (child.Type() == "," && closes) || (child.Type() == ";" && optional) {
			continue
		}
		treeTokens(lang, child, source, out)
	}
	*out = append(*out, ")\n"...)
}

// nodeHasComment reports a direct comment child inside [from, to); tokens between it and the next
// child are whitespace around a comment, not code kept as an unparsed gap.
func nodeHasComment(node *sitter.Node, from, to int) bool {
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child == nil {
			continue
		}
		if strings.Contains(child.Type(), "comment") && int(child.StartByte()) >= from && int(child.EndByte()) <= to {
			return true
		}
	}
	return false
}
