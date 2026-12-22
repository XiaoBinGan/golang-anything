package ts

import "regexp"

// ReExport is a top-level export declaration that forwards another module.
type ReExport struct {
	Kind  string      `json:"kind"` // "all" or "named"
	From  string      `json:"from"`
	Names [][2]string `json:"names,omitempty"`
}

var jsIdentifierRE = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)
var reservedModuleName = map[string]bool{
	"break": true, "case": true, "catch": true, "class": true, "const": true, "continue": true, "debugger": true, "default": true, "delete": true, "do": true, "else": true, "export": true, "extends": true, "finally": true, "for": true, "function": true, "if": true, "import": true, "in": true, "instanceof": true, "new": true, "return": true, "super": true, "switch": true, "this": true, "throw": true, "try": true, "typeof": true, "var": true, "void": true, "while": true, "with": true, "yield": true, "let": true, "static": true, "enum": true, "await": true, "implements": true, "package": true, "protected": true, "interface": true, "private": true, "public": true, "null": true, "true": true, "false": true,
}

// ValidModuleBinding reports whether name is a legal ESM module binding.
func ValidModuleBinding(name string) bool {
	if !jsIdentifierRE.MatchString(name) || reservedModuleName[name] || name == "eval" || name == "arguments" {
		return false
	}
	return true
}
