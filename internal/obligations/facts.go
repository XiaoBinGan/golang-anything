package obligations

import "sort"

// This file ports the language-neutral fact shapes and remaining pure helpers from upstream
// src/obligations/facts.rs. collapse/Statement and path normalization already live in ids.go and
// closure.go. The per-language readers that populate FileFacts are not ported yet; Go goroutine
// stacks grow as needed, so upstream's explicit stack helpers have no counterpart here. Callers
// should still respect MaxDepth when walking syntax trees.

// MaxDepth is the deepest tree the upstream readers enumerate. A node beyond this depth becomes
// an unenumerated site rather than an export or an error path.
const MaxDepth = 256

// Named is a name exported by a file.
type Named struct {
	Name   string
	Line   uint32
	Detail *string // value, enum, re-export, static method, ...
}

// NewNamed builds a Named, copying the optional detail as upstream Named::new does.
func NewNamed(name string, line uint32, detail *string) Named {
	var copied *string
	if detail != nil {
		value := *detail
		copied = &value
	}
	return Named{Name: name, Line: line, Detail: copied}
}

// Raise is a statement that raises an error and the nearest named function that contains it.
type Raise struct {
	// Owner is "Class.method" or "(module)" at file level.
	Owner string
	Line  uint32
	// Statement is the exact statement text with whitespace collapsed to one space.
	Statement string
}

// FactSite is a place reading a file could not name. Reason says what was hidden.
type FactSite struct {
	Line   uint32
	Reason string
}

// FactSpan is a named byte range within a source file. End is exclusive.
type FactSpan struct {
	Name  string
	Start int
	End   int
}

// Alias maps a name as written to the local name it refers to.
type Alias struct {
	Name  string
	Local string
}

// PythonClassKind distinguishes a Python class definition from a class re-export.
type PythonClassKind uint8

const (
	// PythonClassDefinition is a class declared in the file.
	PythonClassDefinition PythonClassKind = iota
	// PythonClassReexport names a class imported from another module.
	PythonClassReexport
)

// PythonClass is a class declaration or re-export found in a Python file.
type PythonClass struct {
	Kind   PythonClassKind
	Name   string
	Line   uint32 // set for PythonClassDefinition
	Module string // set for PythonClassReexport
}

// CallModeKind is how a call argument is passed: absent, a literal mode, or computed.
type CallModeKind uint8

const (
	// CallModeAbsent means the mode argument was not supplied.
	CallModeAbsent CallModeKind = iota
	// CallModeWritten means a literal mode string was supplied.
	CallModeWritten
	// CallModeComputed means the mode is a computed expression.
	CallModeComputed
)

// CallMode is the mode argument of a call. Written is set only for CallModeWritten.
type CallMode struct {
	Kind    CallModeKind
	Written string
}

// Call is the data shape from upstream obligations/outside.rs that FileFacts carries. The pure
// effect classifiers and call-graph helpers live in outside.go; the source readers that populate
// Calls remain outside this port.
type Call struct {
	Owner  string
	Line   uint32
	Target *string
	Names  []string
	Mode   CallMode
}

// FileFacts is what reading one source file hands to the registry, whatever the language.
type FileFacts struct {
	ParseErrors int
	Named       []Named
	// Unresolved are exports without a nameable declaration: line and reason.
	Unresolved []FactSite
	// RelativeReexports are unrenamed relative re-exports, whose targets must be inventoried.
	RelativeReexports []FactSite
	PythonClasses     []PythonClass
	// Unreadable are sites hidden from every family: excessive nesting or a non-literal import.
	Unreadable []FactSite
	// Raises are error-raising sites in the whole file; empty when no AST reader ran.
	Raises  []Raise
	Bodies  []FactSpan
	Values  []FactSpan
	Aliases []Alias
	Calls   []Call
}

// dedupeLast keeps one Named per name. The last assignment wins, at the position where the name
// first appeared (for example, a reassigned CommonJS export).
func dedupeLast(named []Named) []Named {
	out := make([]Named, 0, len(named))
	at := make(map[string]int, len(named))
	for _, n := range named {
		if i, ok := at[n.Name]; ok {
			out[i] = n
			continue
		}
		at[n.Name] = len(out)
		out = append(out, n)
	}
	return out
}

// Lines maps byte offsets to one-based line numbers. It mirrors upstream facts::Lines.
type Lines struct {
	starts []uint32
}

// NewLines records the start offset of every line in source. Line starts are saturated at the
// largest uint32, as upstream stores them as u32.
func NewLines(source string) Lines {
	starts := []uint32{0}
	for i := 0; i < len(source); i++ {
		if source[i] == '\n' {
			starts = append(starts, saturatingUint32(uint64(i)+1))
		}
	}
	return Lines{starts: starts}
}

// At returns the one-based line containing the byte offset. The end offset of source belongs to
// the line after its final newline, matching upstream Lines::at.
func (l Lines) At(offset uint32) uint32 {
	before := sort.Search(len(l.starts), func(i int) bool { return l.starts[i] > offset })
	return saturatingUint32(uint64(before))
}

func saturatingUint32(n uint64) uint32 {
	const maxUint32 = ^uint32(0)
	if n > uint64(maxUint32) {
		return maxUint32
	}
	return uint32(n)
}
