package anneal

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// CountUnsafe counts the port's kept uses of package unsafe in non-test, non-generated Go
// files. A use counts as kept when the contiguous // comment block immediately above its line
// contains SAFETY:, the same rule upstream applies to Rust unsafe. It returns that count and
// the positions of unexplained uses, both sorted for a reproducible gate note.
func CountUnsafe(crateDir string) (int, []string) {
	var files []string
	_ = filepath.WalkDir(crateDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			if path != crateDir {
				name := entry.Name()
				if name == ".git" || name == ".hg" || name == ".svn" || name == "node_modules" || name == "vendor" || name == "_testdata" || strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
			}
			return nil
		}
		name := entry.Name()
		if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			files = append(files, path)
		}
		return nil
	})
	sort.Strings(files)
	explained := 0
	var unexplained []string
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil || !goSource(string(raw)) {
			continue
		}
		for _, line := range unsafeLines(path, raw) {
			if hasSafety(string(raw), line) {
				explained++
			} else {
				rel, err := filepath.Rel(crateDir, path)
				if err != nil {
					rel = path
				}
				unexplained = append(unexplained, rel+":"+strconv.Itoa(line))
			}
		}
	}
	sort.Strings(unexplained)
	return explained, unexplained
}

func goSource(text string) bool {
	lines := strings.Split(text, "\n")
	if len(lines) > 8 {
		lines = lines[:8]
	}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "// Code generated ") && strings.Contains(trimmed, "DO NOT EDIT.") {
			return false
		}
	}
	return true
}

// unsafeLines returns the sorted, de-duplicated source lines that use package unsafe: every
// selector through an import of "unsafe" (including an explicit alias), plus go:linkname
// directives, which are unsafe escape hatches even though they name no unsafe identifier.
func unsafeLines(path string, raw []byte) []int {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, raw, parser.ParseComments)
	if err != nil {
		return nil
	}
	aliases := map[string]bool{}
	for _, spec := range file.Imports {
		imported, err := strconv.Unquote(spec.Path.Value)
		if err != nil || imported != "unsafe" {
			continue
		}
		if spec.Name == nil {
			aliases["unsafe"] = true
		} else if spec.Name.Name != "_" && spec.Name.Name != "." {
			aliases[spec.Name.Name] = true
		}
	}
	lines := map[int]bool{}
	ast.Inspect(file, func(node ast.Node) bool {
		selector, ok := node.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if ident, ok := selector.X.(*ast.Ident); ok && aliases[ident.Name] {
			lines[fset.Position(selector.Pos()).Line] = true
		}
		return true
	})
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if strings.HasPrefix(comment.Text, "//go:linkname ") {
				lines[fset.Position(comment.Pos()).Line] = true
			}
		}
	}
	out := make([]int, 0, len(lines))
	for line := range lines {
		out = append(out, line)
	}
	sort.Ints(out)
	return out
}

// hasSafety reports whether the comments immediately above a 1-based line contain SAFETY:.
// A blank line or any non-comment line ends the block, as it does upstream.
func hasSafety(text string, line int) bool {
	lines := strings.Split(text, "\n")
	for i := line - 2; i >= 0; i-- {
		trimmed := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(trimmed, "//") {
			return false
		}
		if strings.Contains(trimmed, "SAFETY:") {
			return true
		}
	}
	return false
}
