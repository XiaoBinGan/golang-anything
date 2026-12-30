package ts

import (
	"regexp"
	"sync"
	"unicode"
)

// ReExport is a top-level export declaration that forwards another module.
type ReExport struct {
	Kind  string      `json:"kind"` // "all" or "named"
	From  string      `json:"from"`
	Names [][2]string `json:"names,omitempty"`
}

var jsIdentifierREOnce sync.Once
var jsIdentifierRECache *regexp.Regexp

func jsIdentifierRE() *regexp.Regexp {
	jsIdentifierREOnce.Do(func() { jsIdentifierRECache = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`) })
	return jsIdentifierRECache
}

var reservedModuleName = map[string]bool{
	"break": true, "case": true, "catch": true, "class": true, "const": true, "continue": true, "debugger": true, "default": true, "delete": true, "do": true, "else": true, "export": true, "extends": true, "finally": true, "for": true, "function": true, "if": true, "import": true, "in": true, "instanceof": true, "new": true, "return": true, "super": true, "switch": true, "this": true, "throw": true, "try": true, "typeof": true, "var": true, "void": true, "while": true, "with": true, "yield": true, "let": true, "static": true, "enum": true, "await": true, "implements": true, "package": true, "protected": true, "interface": true, "private": true, "public": true, "null": true, "true": true, "false": true,
}

// ValidModuleBinding reports whether name is a legal ESM module binding.
func ValidModuleBinding(name string) bool {
	if !jsIdentifierRE().MatchString(name) || reservedModuleName[name] || name == "eval" || name == "arguments" {
		return false
	}
	return true
}

// validClassBinding mirrors the narrower name a generated class binding can take: unlike an ESM
// binding, it starts with a letter or `_` and contains no `$`.
func validClassBinding(name string) bool {
	if name == "" || reservedModuleName[name] || name == "eval" || name == "arguments" {
		return false
	}
	for i, r := range name {
		if i == 0 {
			if !unicode.IsLetter(r) && r != '_' {
				return false
			}
		} else if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
			return false
		}
	}
	return true
}

func jsIdentifierName(name string) bool { return jsIdentifierRE().MatchString(name) }

// ExportedFn is an exported TS/JS function with source-level metadata.
type ExportedFn struct {
	Name        string   `json:"name"`
	File        string   `json:"file"`
	Line        uint32   `json:"line"`
	Params      []Param  `json:"params"`
	Returns     string   `json:"returns"`
	IsAsync     bool     `json:"is_async,omitempty"`
	IsGenerator bool     `json:"is_generator,omitempty"`
	TypeParams  []string `json:"type_params,omitempty"`
	// UsesInstanceof says the body checks class identity with `instanceof`.
	UsesInstanceof bool   `json:"uses_instanceof,omitempty"`
	WholeModule    bool   `json:"whole_module,omitempty"`
	Blocker        string `json:"blocker,omitempty"`
	// Mutates names the parameters the body changes in place.
	Mutates []string `json:"mutates,omitempty"`
	// Prints says the body writes to standard output.
	Prints bool `json:"prints,omitempty"`
	// Calls names functions the body calls; the bridge fills this while following calls.
	Calls    []string `json:"-"`
	Warnings []string `json:"-"`
}

// ExportedClass groups exported methods by their constructor.
type ExportedClass struct {
	Name        string       `json:"name"`
	File        string       `json:"file"`
	Line        uint32       `json:"line,omitempty"`
	Constructor []Param      `json:"constructor,omitempty"`
	Methods     []ExportedFn `json:"methods"`
	Blocker     string       `json:"blocker,omitempty"`
}

// ExportedFunctions returns the top-level exported functions and function-valued constants from
// source.
func ExportedFunctions(path, source string) []ExportedFn { return exportedFunctionsImpl(path, source) }

// DeclaredFunctions returns function signatures without a body (TypeScript overloads). The
// implementation of an overloaded function is not repeated here; use ExportedFunctions for it.
func DeclaredFunctions(path, source string) []ExportedFn { return declaredFunctionsImpl(path, source) }

// ExportedClasses returns runtime classes exported directly, by export list, or as default.
func ExportedClasses(path, source string) []ExportedClass { return exportedClassesImpl(path, source) }

// PythonExportNames returns the public top-level function names followed by
// class names, honoring literal __all__ assignments. It is the reader a
// library front door uses to list what each Python unit exports.
func PythonExportNames(path, source string) []string { return pythonExportNamesImpl(path, source) }

// Reexports finds top-level ESM re-exports in source, including imported names exported again.
func Reexports(path, source string) []ReExport { return reexportsImpl(path, source) }

// LocalTypes scans top-level type aliases and interfaces into LocalType entries.
func LocalTypes(path, source string) []LocalType { return localTypesImpl(path, source) }

// IsCommonJS reports whether source assigns to module.exports or exports.
func IsCommonJS(path, source string) bool { return isCommonJSImpl(path, source) }

// CommonJSLocals returns exported names and their local identifiers for CommonJS exports.
func CommonJSLocals(path, source string) [][2]string { return commonJSLocalsImpl(path, source) }

// ExportLocals returns exported names paired with their local binding names.
func ExportLocals(path, source string) [][2]string { return exportLocalsImpl(path, source) }
