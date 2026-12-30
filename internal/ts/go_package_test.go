package ts

import (
	"strings"
	"testing"
)

// Upstream's two-file Go packages: a function in one file may use a defined scalar type or a
// bounded struct declared in a sibling file. ParseGoPackage resolves those declarations across the
// package while ParseSource keeps the narrow per-file view used when a single file is inspected.
func TestGoPackageSeesSiblingTypeDeclarations(t *testing.T) {
	typesSrc := []byte("package demo\n\ntype ID string\n\ntype Point struct {\n\tX int `json:\"x\"`\n\tY int `json:\"y\"`\n}\n")
	apiSrc := []byte("package demo\n\nfunc Echo(id ID) ID { return id }\n\nfunc Move(p Point, dx int) Point {\n\tp.X += dx\n\treturn p\n}\n")
	files := ParseGoPackage([]GoSource{
		{Path: "types.go", Src: typesSrc},
		{Path: "api.go", Src: apiSrc},
	})
	if len(files) != 2 {
		t.Fatalf("files = %d, want 2", len(files))
	}
	fns := map[string]Fn{}
	for _, f := range files {
		if !f.ParseOK {
			t.Fatalf("%s reported parse errors", f.Path)
		}
		for _, fn := range f.Fns {
			fns[fn.Name] = fn
		}
	}
	echo, ok := fns["Echo"]
	if !ok || echo.Blocked != "" || len(echo.Params) != 1 || echo.Params[0].Type != "ID" || echo.Returns != "ID" {
		t.Errorf("Echo = %+v, want bridgeable (ID) ID from the sibling file", echo)
	}
	move, ok := fns["Move"]
	if !ok || move.Blocked != "" || len(move.Params) != 2 || move.Params[0].Type != "Point" || move.Returns != "Point" {
		t.Errorf("Move = %+v, want bridgeable (Point, int) Point from the sibling file", move)
	}

	// The same api.go alone still cannot see the declarations: the narrow view is not lost.
	alone, err := ParseSource(apiSrc, Go, "api.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(alone.Fns) != 2 || alone.Fns[0].Blocked == "" {
		t.Errorf("one-file parse = %+v, want Echo and Move blocked without their sibling declarations", alone.Fns)
	}
}

// A codec method declared in a sibling file blocks its type for the whole package, so an exported
// function that carries it is refused with the type named instead of bridging the wrong shape.
func TestGoPackageSiblingCodecBlocksItsType(t *testing.T) {
	files := ParseGoPackage([]GoSource{
		{Path: "types.go", Src: []byte("package demo\n\ntype ID string\n")},
		{Path: "codec.go", Src: []byte("package demo\n\nfunc (ID) MarshalJSON() ([]byte, error) { return []byte(\"x\"), nil }\n")},
		{Path: "api.go", Src: []byte("package demo\n\nfunc Echo(id ID) ID { return id }\n")},
	})
	var echo Fn
	found := false
	for _, f := range files {
		for _, fn := range f.Fns {
			if fn.Name == "Echo" {
				echo, found = fn, true
			}
		}
	}
	if !found {
		t.Fatal("Echo was not exported")
	}
	if echo.Blocked == "" || !strings.Contains(echo.Blocked, "ID") {
		t.Errorf("Echo = %+v, want a blocked reason naming ID", echo)
	}
}
