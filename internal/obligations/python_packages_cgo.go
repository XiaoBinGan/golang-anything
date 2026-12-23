//go:build cgo

package obligations

import (
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

// notePackageImport records an absolute literal import. Relative imports name the repository and
// are left to the closure; the head module is what the unknown-package rule classifies.
func (c *pythonContext) notePackageImport(module string, line uint32) {
	if module == "" || strings.HasPrefix(module, ".") {
		return
	}
	head := pythonModuleHead(module)
	if head == "" {
		return
	}
	c.out.PackageUses = append(c.out.PackageUses, pythonPackageUse{
		PackageName: head,
		Specifier:   module,
		Line:        line,
	})
}

// dynamicImport ports the Python reader's dynamic import rules. A literal module name is
// classified like a static import; a computed name cannot be enumerated and becomes a site on
// each surface family. Installed entry points may load commands and flags this file never sees.
func (c *pythonContext) dynamicImport(call *sitter.Node) {
	fn := pyField(call, "function")
	if fn == nil {
		return
	}
	q := c.qualify(fn)
	builtin := fn.Type() == "identifier" && pyText(fn, c.source) == "__import__"
	at := pyLine(call)
	if builtin || q == "importlib.import_module" || q == "importlib.__import__" {
		args := c.args(call)
		name := args.positionalAt(0)
		if name == nil {
			name = args.keyword("name")
		}
		if lit, ok := c.literalString(name); ok {
			if !strings.HasPrefix(lit, ".") {
				c.notePackageImport(lit, at)
			}
			return
		}
		reason := "a module is imported by a computed name; what it declares is not enumerated"
		for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyRoute, FamilyEnv} {
			c.unresolved(family, at, reason)
		}
		return
	}
	switch q {
	case "importlib.metadata.entry_points", "importlib_metadata.entry_points", "pkg_resources.iter_entry_points":
		reason := "commands may be loaded from installed plugins (entry points); they are not enumerated"
		c.unresolved(FamilyCommand, at, reason)
		c.unresolved(FamilyFlag, at, reason)
	}
}
