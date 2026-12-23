package gotypes

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

func parseStructTestFile(t *testing.T, src string) *ast.File {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "p.go", src, parser.AllErrors|parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return file
}

// Scalar slices and string-keyed scalar maps, including two collection layers, stay bounded
// struct field shapes. The declaration keeps each field's source spelling and JSON name so every
// later stage builds the concrete type the original declares.
func TestParseStructsSupportsScalarSliceAndMapFields(t *testing.T) {
	file := parseStructTestFile(t, `package p

type Row struct {
	Name      string
	Counts    []int
	Big       []int64
	Bytes     []byte
	Octets    []uint8
	Words     []string         `+"`json:\"words\"`"+`
	Flags     []bool
	Ints      map[string]int
	BigMap    map[string]int64
	BytesMap  map[string]byte
	OctetsMap map[string]uint8
	Strings   map[string]string
	Bools     map[string]bool
	Matrix    [][]int
	Groups    map[string][]string
	Rows      []map[string]bool
	Lookup    map[string]map[string]int64
	_         []string
}
`)
	set := ParseStructs(file)
	if issue := set.Issue("Row"); issue != "" {
		t.Fatalf("Row was refused: %s", issue)
	}
	st, ok := set.Structs["Row"]
	if !ok {
		t.Fatal("Row is not supported")
	}
	want := []Field{
		{Name: "Name", JSONName: "Name", Type: "string"},
		{Name: "Counts", JSONName: "Counts", Type: "[]int"},
		{Name: "Big", JSONName: "Big", Type: "[]int64"},
		{Name: "Bytes", JSONName: "Bytes", Type: "[]byte"},
		{Name: "Octets", JSONName: "Octets", Type: "[]uint8"},
		{Name: "Words", JSONName: "words", Type: "[]string"},
		{Name: "Flags", JSONName: "Flags", Type: "[]bool"},
		{Name: "Ints", JSONName: "Ints", Type: "map[string]int"},
		{Name: "BigMap", JSONName: "BigMap", Type: "map[string]int64"},
		{Name: "BytesMap", JSONName: "BytesMap", Type: "map[string]byte"},
		{Name: "OctetsMap", JSONName: "OctetsMap", Type: "map[string]uint8"},
		{Name: "Strings", JSONName: "Strings", Type: "map[string]string"},
		{Name: "Bools", JSONName: "Bools", Type: "map[string]bool"},
		{Name: "Matrix", JSONName: "Matrix", Type: "[][]int"},
		{Name: "Groups", JSONName: "Groups", Type: "map[string][]string"},
		{Name: "Rows", JSONName: "Rows", Type: "[]map[string]bool"},
		{Name: "Lookup", JSONName: "Lookup", Type: "map[string]map[string]int64"},
	}
	if len(st.Fields) != len(want) {
		t.Fatalf("fields = %+v, want %d", st.Fields, len(want))
	}
	for i := range want {
		if st.Fields[i] != want[i] {
			t.Errorf("field %d = %+v, want %+v", i, st.Fields[i], want[i])
		}
	}
}

func TestParseStructsBlocksUnsupportedCollectionFields(t *testing.T) {
	cases := []struct {
		name, field string
	}{
		{"named-scalar", "ID ID"},
		{"slice-of-named", "IDs []ID"},
		{"deeper-slice", "Cube [][][]int"},
		{"nested-byte-slice", "Encoded [][]byte"},
		{"map-of-byte-slice", "EncodedByKey map[string][]uint8"},
		{"fixed-array", "Fixed [3]int"},
		{"unsupported-slice-element", "Floats []float64"},
		{"non-string-map-key", "ByInt map[int]string"},
		{"nested-map-key", "ByID map[string]map[int]string"},
		{"map-of-named", "Named map[string]ID"},
		{"unsupported-map-element", "Rates map[string]float64"},
		{"nested-struct", "Inner Inner"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			file := parseStructTestFile(t, `package p

type ID string
type Inner struct { N int }
type Row struct { `+c.field+` }
`)
			set := ParseStructs(file)
			if set.Supports("Row") {
				t.Fatalf("Row with %s is supported", c.field)
			}
			issue := set.Issue("Row")
			if !strings.Contains(issue, "field "+strings.Fields(c.field)[0]+" of type") ||
				!strings.Contains(issue, "at most two collection layers") ||
				!strings.Contains(issue, "deeper collections, nested byte slices, fixed arrays, named scalar and nested struct fields stay blocked") {
				t.Errorf("Row issue = %q, want the field, its type, and the bounded-field rule", issue)
			}
		})
	}
}
