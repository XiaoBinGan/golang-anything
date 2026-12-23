//go:build cgo

package obligations

import (
	"reflect"
	"strings"
	"testing"
)

func pythonLeakReasons(scan pythonScan, family Family) []string {
	var out []string
	for _, u := range scan.Unresolved {
		if u.Family == family && strings.Contains(u.Reason, "is not enumerated") {
			out = append(out, u.Reason)
		}
	}
	return out
}

func TestPythonLeakPassedToLocalFunctionThatHandsItOn(t *testing.T) {
	source := `import argparse
parser = argparse.ArgumentParser()
register(parser)

def register(p):
    configure(p)

parser.add_argument('--verbose')
print(parser)
other = parser
`
	scan := scanPython(t, source)
	want := []string{
		"argparse parser parser is passed to register, which hands it on to code outside this file; what is added to it there is not enumerated",
	}
	for _, family := range []Family{FamilyFlag, FamilyCommand} {
		if got := pythonLeakReasons(scan, family); !reflect.DeepEqual(got, want) {
			t.Fatalf("%v leaks = %v, want %v", family, got, want)
		}
	}
}

func TestPythonLeakLocalFunctionThatOnlyReadsTheParser(t *testing.T) {
	source := `import argparse
parser = argparse.ArgumentParser()

def register(p):
    p.add_argument('--verbose')
    p.parse_args()
    print(p)
    return p

register(parser)
alias = parser
alias.add_argument('--quiet')
opts = argparse.ArgumentParser(parents=[parser])
`
	scan := scanPython(t, source)
	for _, family := range []Family{FamilyFlag, FamilyCommand} {
		if got := pythonLeakReasons(scan, family); len(got) != 0 {
			t.Fatalf("%v reported a consumed parser: %v", family, got)
		}
	}
}

func TestPythonLeakStoredInAttributeAndCollections(t *testing.T) {
	source := `import argparse
parser = argparse.ArgumentParser()
holder.parser = parser
items = [parser]
data = {'p': parser}
opts = (parser,)
self.parser = parser
sub = parser.add_subparsers()
holder.sub = sub
`
	scan := scanPython(t, source)
	want := []string{
		"argparse parser parser is stored in a collection; what is added to it there is not enumerated",
		"argparse parser parser is stored in holder.parser; what is added to it there is not enumerated",
		"argparse parser sub is stored in holder.sub; what is added to it there is not enumerated",
	}
	for _, family := range []Family{FamilyFlag, FamilyCommand} {
		got := pythonLeakReasons(scan, family)
		// The three objects produce two collection reports for parser (list, dict, tuple), one
		// attribute report, and one for the subparsers handle.
		if len(got) != 5 {
			t.Fatalf("%v leak count = %d, want 5: %v", family, len(got), got)
		}
		for _, reason := range want {
			found := false
			for _, g := range got {
				if g == reason {
					found = true
				}
			}
			if !found {
				t.Fatalf("%v missing %q in %v", family, reason, got)
			}
		}
	}
}

func TestPythonLeakTyperAppStoredInCollection(t *testing.T) {
	source := `import typer
app = typer.Typer()

@app.command()
def main():
    pass

registry = [app]
`
	scan := scanPython(t, source)
	want := []string{
		"typer app app is stored in a collection; what is added to it there is not enumerated",
	}
	for _, family := range []Family{FamilyCommand, FamilyFlag} {
		if got := pythonLeakReasons(scan, family); !reflect.DeepEqual(got, want) {
			t.Fatalf("%v leaks = %v, want %v", family, got, want)
		}
	}
}

func TestPythonLeakExpressionsAndSafeOperators(t *testing.T) {
	source := `import argparse
parser = argparse.ArgumentParser()
value = parser + 1
both = parser or fallback
same = parser == other
picked = parser if flag else fallback
chosen = unknown(parser)
`
	scan := scanPython(t, source)
	want := []string{
		"argparse parser parser is used in an expression of kind binary operator; what is added to it there is not enumerated",
		"argparse parser parser is passed to unknown; what is added to it there is not enumerated",
	}
	for _, family := range []Family{FamilyFlag, FamilyCommand} {
		if got := pythonLeakReasons(scan, family); !reflect.DeepEqual(got, want) {
			t.Fatalf("%v leaks = %v, want %v", family, got, want)
		}
	}
}

func TestPythonLeakKeepsParameterNameOutOfTrackedObjects(t *testing.T) {
	source := `import argparse
parser = argparse.ArgumentParser()

def register(parser):
    configure(parser)
    parser.add_argument('--inner')
`
	scan := scanPython(t, source)
	for _, family := range []Family{FamilyFlag, FamilyCommand} {
		if got := pythonLeakReasons(scan, family); len(got) != 0 {
			t.Fatalf("%v reported a parameter that shadows the parser: %v", family, got)
		}
	}
}

func TestPythonLeakAliasCarriesTheTrackedObject(t *testing.T) {
	source := `import argparse
parser = argparse.ArgumentParser()
alias = parser
register(alias)
`
	scan := scanPython(t, source)
	want := []string{
		"argparse parser alias is passed to register; what is added to it there is not enumerated",
	}
	if got := pythonLeakReasons(scan, FamilyFlag); !reflect.DeepEqual(got, want) {
		t.Fatalf("flag leaks = %v, want %v", got, want)
	}
}

func TestPythonLeakReportsOncePerObjectAndLine(t *testing.T) {
	source := `import argparse
parser = argparse.ArgumentParser()
register(parser); configure(parser)
`
	scan := scanPython(t, source)
	for _, family := range []Family{FamilyFlag, FamilyCommand} {
		if got := pythonLeakReasons(scan, family); len(got) != 1 {
			t.Fatalf("%v leaks = %v, want one report for the line", family, got)
		}
	}
}

func TestPythonLeakFollowsLocalHandOffsOnlyForAFewHops(t *testing.T) {
	source := `import argparse

def one(p):
    two(p)

def two(p):
    three(p)

def three(p):
    four(p)

def four(p):
    five(p)

def five(p):
    print(p)

parser = argparse.ArgumentParser()
one(parser)
`
	scan := scanPython(t, source)
	want := []string{
		"argparse parser parser is passed to one, which hands it on to code outside this file; what is added to it there is not enumerated",
	}
	if got := pythonLeakReasons(scan, FamilyFlag); !reflect.DeepEqual(got, want) {
		t.Fatalf("flag leaks = %v, want %v", got, want)
	}
}
