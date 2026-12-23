package ts

import (
	"strings"
	"testing"
)

// A same-file struct with direct exported JSON-safe scalar fields is the next bounded Go shape.
// It crosses under its source name, and the analyzer keeps mixed scalar/slice/map/named signatures.
func TestGoSameFileScalarStructs(t *testing.T) {
	src := []byte(`package sample

type ID string

type Profile struct {
	Name   string
	Age    int
	Score  int64
	Level  uint8
	Raw    byte
	Active bool
	Alias  string ` + "`json:\"alias_name\"`" + `
	_      int
}

func Echo(p Profile) Profile { return p }

func Build(p Profile, xs []int, flags map[string]bool, id ID) (Profile, error) {
	return p, nil
}

func Current() Profile { return Profile{} }
`)
	f, err := ParseSource(src, Go, "profile.go")
	if err != nil {
		t.Fatal(err)
	}
	if !f.ParseOK {
		t.Fatal("valid Go source reported parse errors")
	}
	fns := map[string]Fn{}
	for _, fn := range f.Fns {
		fns[fn.Name] = fn
	}
	for name, params := range map[string]int{"Echo": 1, "Build": 4, "Current": 0} {
		if fn := fns[name]; fn.Blocked != "" || len(fn.Params) != params {
			t.Errorf("%s = %+v, want %d params and no block", name, fn, params)
		}
	}
	if fn := fns["Echo"]; fn.Params[0].Type != "Profile" || fn.Returns != "Profile" {
		t.Errorf("Echo should keep the struct spelling in its signature: %+v", fn)
	}
	if fn := fns["Build"]; fn.Params[0].Type != "Profile" || fn.Params[1].Type != "[]int" ||
		fn.Params[2].Type != "map[string]bool" || fn.Params[3].Type != "ID" {
		t.Errorf("Build lost an existing supported parameter shape: %+v", fn)
	}
}

// Every shape outside the bounded struct chunk keeps an explicit reason naming the broken field
// or declaration, so callers can tell support apart from a silent omission.
func TestGoStructsBlockUnsupportedDeclarationsExplicitly(t *testing.T) {
	cases := []struct {
		name, decl, want string
	}{
		{"unexported", "type Hidden struct { Name string; secret int }\nfunc Bad(p Hidden) {}", "unexported field secret"},
		{"embedded", "type Profile struct { Name string }\ntype Wrapper struct { Profile }\nfunc Bad(p Wrapper) {}", "embedded field"},
		{"json-omitempty", "type Tagged struct { Name string `json:\"name,omitempty\"` }\nfunc Bad(p Tagged) {}", `json tag option "omitempty"`},
		{"json-string", "type Tagged struct { Age int `json:\"age,string\"` }\nfunc Bad(p Tagged) {}", `json tag option "string"`},
		{"json-hidden", "type Tagged struct { Name string `json:\"-\"` }\nfunc Bad(p Tagged) {}", "json:\"-\""},
		{"duplicate-json", "type Dup struct { A string `json:\"x\"`; B string `json:\"x\"` }\nfunc Bad(p Dup) {}", "two fields with JSON name x"},
		{"slice-field", "type Batch struct { Values []int }\nfunc Bad(p Batch) {}", "field Values of type []int"},
		{"named-scalar-field", "type ID string\ntype Row struct { ID ID }\nfunc Bad(p Row) {}", "field ID of type ID"},
		{"map-field", "type Lookup struct { Values map[string]int }\nfunc Bad(p Lookup) {}", "field Values of type map[string]int"},
		{"nested-struct-field", "type Inner struct { N int }\ntype Outer struct { In Inner }\nfunc Bad(p Outer) {}", "field In of type Inner"},
		{"generic", "type Box[T any] struct { Value T }\nfunc Bad(p Box[int]) {}", "generic"},
		{"alias", "type Profile struct { Name string }\ntype Alias = Profile\nfunc Bad(p Alias) {}", "Alias"},
		{"custom-codec", "type Encoded struct { Name string }\nfunc (Encoded) MarshalJSON() ([]byte, error) { return nil, nil }\nfunc Bad(p Encoded) {}", "custom JSON/text codec"},
		{"reserved-name", "type Registry struct { Name string }\nfunc Bad(p Registry) {}", "collides with a fixed identifier"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, err := ParseSource([]byte("package p\n\n"+c.decl+"\n"), Go, "p.go")
			if err != nil {
				t.Fatal(err)
			}
			if !f.ParseOK {
				t.Fatalf("test source should parse: %+v", f)
			}
			if len(f.Fns) != 1 {
				t.Fatalf("want one export, got %+v", f.Fns)
			}
			if fn := f.Fns[0]; fn.Blocked == "" || !strings.Contains(fn.Blocked, c.want) {
				t.Errorf("%s reason %q does not mention %q", c.name, fn.Blocked, c.want)
			}
		})
	}
}
