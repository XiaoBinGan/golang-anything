package record

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/scaffold"
)

// Upstream's two-file Go package: the exported functions sit in api.go while the defined scalar
// type and the bounded struct they use are declared in types.go. The unit is still one package,
// scaffold declares both types, and the recorder builds every sample literal and cast from the
// sibling declarations.
func TestGoPackageSiblingStructAndDefinedTypeRecord(t *testing.T) {
	requireGo(t)
	root := t.TempDir()
	writeGoFile(t, filepath.Join(root, "go.mod"), "module example.com/godemo\n\ngo 1.24\n")
	writeGoFile(t, filepath.Join(root, "types.go"), `package demo

type ID string

type Point struct {
	X int `+"`json:\"x\"`"+`
	Y int `+"`json:\"y\"`"+`
}
`)
	writeGoFile(t, filepath.Join(root, "api.go"), `package demo

func Echo(id ID) ID { return id }

func Move(p Point, dx int) Point {
	p.X += dx
	return p
}
`)
	unit := findGoUnit(t, root, ".")
	if unit.Bridgeable != 2 {
		t.Fatalf("bridgeable = %d, want both functions over the sibling types: %+v", unit.Bridgeable, unit.Exports)
	}
	for _, e := range unit.Exports {
		if e.Blocked != "" {
			t.Fatalf("export %s is blocked: %s", e.Name, e.Blocked)
		}
	}

	crate := filepath.Join(root, "port-go")
	cratePath := "example.com/godemo/port-go"
	if _, err := scaffold.Run(scaffold.Options{CrateDir: crate, Unit: unit, Crate: cratePath}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	portSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"type ID string",
		"type Point struct {",
		"X int `json:\"x\"`",
		"Y int `json:\"y\"`",
		"func Echo(id ID) ID {",
		"func Move(p Point, dx int) Point {",
	} {
		if !strings.Contains(string(portSource), want) {
			t.Errorf("scaffold port.go is missing %q:\n%s", want, portSource)
		}
	}
	goBuildTest(t, crate, "build", ".")

	inputs := filepath.Join(root, "inputs.jsonl")
	writeGoFile(t, inputs, strings.Join([]string{
		`{"fn":"Echo","args":["hi"]}`,
		`{"fn":"Move","args":[{"x":1,"y":2},3]}`,
	}, "\n")+"\n")
	sum, err := Run(Options{CrateDir: crate, Unit: unit, Inputs: inputs})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if sum.Functions != 2 || sum.Cases == 0 || sum.Dropped != 0 {
		t.Fatalf("summary = %+v, want both functions recorded without drops", sum)
	}
	list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var echoOK, moveOK bool
	for _, c := range list {
		if c.Err != "" {
			continue
		}
		switch c.Fn {
		case "Echo":
			if len(c.Args) == 1 && c.Args[0] == "hi" && c.Ok == "hi" {
				echoOK = true
			}
		case "Move":
			ok, isObject := c.Ok.(map[string]any)
			if !isObject {
				continue
			}
			// encoding/json writes the renamed lowercase keys from the sibling struct's tags.
			if ok["x"] == float64(4) && ok["y"] == float64(2) {
				moveOK = true
			}
		}
	}
	if !echoOK {
		t.Errorf("Echo(\"hi\") = \"hi\" was not recorded across the defined type: %+v", list)
	}
	if !moveOK {
		t.Errorf("Move(Point{X:1,Y:2}, 3) = Point{X:4,Y:2} was not recorded across the sibling struct: %+v", list)
	}
}

// Upstream go_internal_packages.rs and go_module_paths.rs: a package under internal/ and versioned
// modules (v2 and gopkg.in's .v1) in a directory whose name has spaces must all record through
// the generated require/replace driver. A wrong driver module prefix is refused by go -> internal,
// and an unquoted replace path with a space breaks go.mod parsing, so Run succeeding is the proof.
func TestGoRecordInternalPackageAndVersionedModulePaths(t *testing.T) {
	requireGo(t)
	cases := []struct {
		name, module, unitDir string
		version               string
	}{
		{"internal-package", "example.com/app", "internal/textkit", "v0.0.0"},
		{"v2-module", "example.com/textkit/v2", "textkit", "v2.0.0"},
		{"gopkg-in-v1", "gopkg.in/textkit.v1", "textkit", "v1.0.0"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "go module paths "+c.name)
			writeGoFile(t, filepath.Join(root, "go.mod"), "module "+c.module+"\n\ngo 1.22\n")
			writeGoFile(t, filepath.Join(root, filepath.FromSlash(c.unitDir), "textkit.go"),
				"package textkit\n\nfunc Upper(s string) string { return s }\n")
			unit := findGoUnit(t, root, c.unitDir)
			crate := filepath.Join(root, "port-go")
			cratePath := c.module + "/port-go"
			if _, err := scaffold.Run(scaffold.Options{CrateDir: crate, Unit: unit, Crate: cratePath}); err != nil {
				t.Fatalf("scaffold: %v", err)
			}
			sum, err := Run(Options{CrateDir: crate, Unit: unit})
			if err != nil {
				t.Fatalf("record: %v", err)
			}
			if sum.Cases == 0 || sum.Functions != 1 {
				t.Fatalf("summary = %+v, want one function with cases", sum)
			}
			gomod, err := os.ReadFile(filepath.Join(crate, "work", "go-recorder", "go.mod"))
			if err != nil {
				t.Fatal(err)
			}
			text := string(gomod)
			if !strings.Contains(text, "require "+c.module+" "+c.version) {
				t.Errorf("driver go.mod does not require %s %s:\n%s", c.module, c.version, text)
			}
			if !strings.Contains(text, "replace "+c.module+" => \"") {
				t.Errorf("driver go.mod does not quote the space-containing replace path for %s:\n%s", c.module, text)
			}
		})
	}
}
