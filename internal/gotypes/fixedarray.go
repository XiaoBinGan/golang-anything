package gotypes

import (
	"go/ast"
	"go/token"
	"strconv"
	"strings"
)

// FixedArrayMaxLen bounds the fixed-array lengths the bridge carries. Recording enumerates samples,
// so an unbounded length would turn a declaration into an unbounded driver; the bound covers the
// small positional tuples real APIs use while keeping every stage's grammar identical.
const FixedArrayMaxLen = 8

// fixedArrayElemTypes are the element spellings a direct fixed-array parameter or result may carry.
// They match the direct scalar slice elements: every value survives the JSON round trip with its
// Go type and range intact, with float32/float64 non-finite values carried as wire markers.
// Struct fields keep their own narrower, array-free grammar.
func isFixedArrayElemType(name string) bool {
	switch name {
	case "int", "int64", "uint8", "byte", "string", "bool", "float32", "float64":
		return true
	}
	return false
}

// FixedArrayType recognizes a direct fixed-array type expression and returns its canonical spelling,
// such as "[3]int". The length must be a plain decimal integer literal with no sign, expression,
// underscore or leading zero, and at most FixedArrayMaxLen; the element must be one of the supported
// scalar spellings. Everything else returns false so the caller keeps its blocking reason.
func FixedArrayType(expr ast.Expr) (string, bool) {
	expr = unparen(expr)
	array, ok := expr.(*ast.ArrayType)
	if !ok || array.Len == nil {
		return "", false
	}
	lit, ok := array.Len.(*ast.BasicLit)
	if !ok || lit.Kind != token.INT || !fixedArrayLen(lit.Value) {
		return "", false
	}
	n, err := strconv.Atoi(lit.Value)
	if err != nil || n < 0 || n > FixedArrayMaxLen {
		return "", false
	}
	elem, ok := unparen(array.Elt).(*ast.Ident)
	if !ok || !isFixedArrayElemType(elem.Name) {
		return "", false
	}
	return "[" + strconv.Itoa(n) + "]" + elem.Name, true
}

func fixedArrayLen(s string) bool {
	if s == "" {
		return false
	}
	if len(s) > 1 && s[0] == '0' {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// SplitFixedArray reads one canonical fixed-array spelling back into its length and element type.
// The recorder, scaffold and synth use it on the spellings FixedArrayType and the analyzers emitted,
// so a type one stage accepted cannot be a later stage's surprise.
func SplitFixedArray(typ string) (int, string, bool) {
	if len(typ) < 4 || typ[0] != '[' {
		return 0, "", false
	}
	end := strings.IndexByte(typ, ']')
	if end < 2 || end == len(typ)-1 {
		return 0, "", false
	}
	digits := typ[1:end]
	if !fixedArrayLen(digits) {
		return 0, "", false
	}
	n, err := strconv.Atoi(digits)
	if err != nil || n < 0 || n > FixedArrayMaxLen {
		return 0, "", false
	}
	elem := typ[end+1:]
	if !isFixedArrayElemType(elem) {
		return 0, "", false
	}
	if typ != "["+strconv.Itoa(n)+"]"+elem {
		return 0, "", false
	}
	return n, elem, true
}
