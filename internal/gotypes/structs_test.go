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

// Upstream audit2_go_c.rs: a json:",string" option changes the wire type, duplicate JSON names are
// dropped by encoding/json, and a look-alike tag key is not the json key at all. The first two
// block the struct with a reason; the third keeps the Go field name as the JSON key.
func TestParseStructsRefusesUnsafeJSONTags(t *testing.T) {
	cases := []struct {
		name, field, want string
	}{
		{"string-option", "N int `json:\"n,string\"`", "option \"string\""},
		{"string-option-on-slice", "Xs []string `json:\"xs,string\"`", "option \"string\""},
		{"omitempty", "N int `json:\"n,omitempty\"`", "option \"omitempty\""},
		{"ignored", "N int `json:\"-\"`", "json:\"-\""},
		{"duplicate-name", "A int `json:\"n\"`\n\tB int `json:\"n\"`", "two fields with JSON name n"},
		{"duplicate-predeclared-name", "N int `json:\"N\"`\n\tN int", "two fields with JSON name N"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			file := parseStructTestFile(t, "package p\n\ntype Row struct {\n\t"+c.field+"\n}\n")
			set := ParseStructs(file)
			if set.Supports("Row") {
				t.Fatalf("Row with %s is supported", c.name)
			}
			if issue := set.Issue("Row"); !strings.Contains(issue, c.want) {
				t.Errorf("Row issue = %q, want %q", issue, c.want)
			}
		})
	}

	// A field tag under a look-alike key (jsonx, or JSON) is not read as the json tag, so the field
	// keeps its Go name; an empty json name keeps it too.
	file := parseStructTestFile(t, "package p\n\ntype Row struct {\n\tA int `jsonx:\"renamed\"`\n\tB int `JSON:\"upper\"`\n\tD int `json:\"\"`\n}\n")
	set := ParseStructs(file)
	st, ok := set.Structs["Row"]
	if !ok {
		t.Fatalf("Row was refused: %s", set.Issue("Row"))
	}
	want := map[string]string{"A": "A", "B": "B", "D": "D"}
	for _, field := range st.Fields {
		if want[field.Name] != field.JSONName {
			t.Errorf("field %s JSON name = %q, want %q", field.Name, field.JSONName, want[field.Name])
		}
	}
}
