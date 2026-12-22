//go:build cgo

package obligations

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

func scanPython(t *testing.T, source string) pythonScan {
	t.Helper()
	scan, ok := scanPythonSurface("app.py", source)
	if !ok {
		t.Fatal("the Python parser is not available")
	}
	return scan
}

func pythonFound(scan pythonScan, family Family) []string {
	var out []string
	for _, f := range scan.Found {
		if f.Family != family {
			continue
		}
		name := f.Name
		if f.Scope != nil {
			name = *f.Scope + "/" + name
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func pythonSites(scan pythonScan, family Family) []string {
	var out []string
	for _, u := range scan.Unresolved {
		if u.Family == family {
			out = append(out, u.Reason)
		}
	}
	sort.Strings(out)
	return out
}

func TestPythonArgparseCommandsFlagsAndScopes(t *testing.T) {
	source := `import argparse

parser = argparse.ArgumentParser(prog='tool')
parser.add_argument('-v', '--verbose', action='store_true')
parser.add_argument('path')
sub = parser.add_subparsers(dest='cmd')
serve = sub.add_parser('serve', aliases=['s', 'run'])
serve.add_argument('-p', '--port', type=int)
serve.add_argument('--host')
build = sub.add_parser('build')
group = build.add_mutually_exclusive_group()
group.add_argument('--fast', action='store_true')
build.add_argument('-q')
`
	scan := scanPython(t, source)
	if got, want := pythonFound(scan, FamilyCommand), []string{"build", "serve"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
	wantFlags := []string{"--verbose", "<path>", "build/--fast", "build/-q", "serve/--host", "serve/--port"}
	if got := pythonFound(scan, FamilyFlag); !reflect.DeepEqual(got, wantFlags) {
		t.Fatalf("flags = %v, want %v", got, wantFlags)
	}
	if scan.HasCLI != true {
		t.Fatal("argparse parser did not mark the CLI entry point")
	}
	if got := pythonSites(scan, FamilyFlag); len(got) != 0 {
		t.Fatalf("unexpected flag sites: %v", got)
	}
}

func TestPythonArgparseNestedSubparsersAndPositionalDetails(t *testing.T) {
	source := `import argparse
p = argparse.ArgumentParser()
sub = p.add_subparsers()
remote = sub.add_parser('remote')
rsub = remote.add_subparsers()
rsub.add_parser('add').add_argument('--tags')
p.add_argument('paths', nargs='*')
p.add_argument('rest', nargs=argparse.REMAINDER)
p.add_argument('--color', action=argparse.BooleanOptionalAction)
`
	scan := scanPython(t, source)
	if got, want := pythonFound(scan, FamilyCommand), []string{"remote", "remote add"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
	if got, want := pythonFound(scan, FamilyFlag), []string{"--color", "[paths...]", "[rest...]", "remote add/--tags"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("flags = %v, want %v", got, want)
	}
	for _, f := range scan.Found {
		switch f.Name {
		case "rest", "[rest...]":
			if f.Detail == nil || *f.Detail != "positional remainder" {
				t.Fatalf("rest detail = %v", f.Detail)
			}
		case "--color":
			if f.Detail == nil || *f.Detail != "--no-color" {
				t.Fatalf("--color detail = %v", f.Detail)
			}
		}
	}
}

func TestPythonArgparseUnresolvedDynamicNames(t *testing.T) {
	source := `import argparse
p = argparse.ArgumentParser()
for name in names:
    p.add_argument(f'--{name}')
p.add_argument(*spec)
sub = p.add_subparsers()
sub.add_parser(command_name)
`
	scan := scanPython(t, source)
	if got := pythonFound(scan, FamilyFlag); len(got) != 0 {
		t.Fatalf("dynamic flags were enumerated: %v", got)
	}
	if got := pythonSites(scan, FamilyFlag); len(got) == 0 {
		t.Fatal("dynamic flags left no unresolved site")
	}
	if got := pythonFound(scan, FamilyCommand); len(got) != 0 {
		t.Fatalf("dynamic command was enumerated: %v", got)
	}
	if got := pythonSites(scan, FamilyCommand); len(got) != 1 {
		t.Fatalf("dynamic command sites = %v", got)
	}
}

func TestPythonEnvironmentThroughAliasesAndDefault(t *testing.T) {
	source := `import os
import os as o
from os import environ, getenv as ge
from os import environ as env
a = os.environ["A"]
b = os.environ.get("B", "x")
c = os.getenv("C")
d = os.environ.setdefault("D", "1")
e = "E" in os.environ
f = o.getenv("F")
g = environ["G"]
h = ge("H")
i = env.get("I")
j = "J" not in os.environ
k = os.environ.pop("K", None)
`
	scan := scanPython(t, source)
	want := []string{"A", "B", "C", "D", "F", "G", "H", "I", "K"}
	// Membership reads (`"E" in os.environ`) are not claimed by this bounded reader yet.
	if got := pythonFound(scan, FamilyEnv); !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
	for _, f := range scan.Found {
		if f.Family == FamilyEnv && f.Name == "B" && (f.Detail == nil || *f.Detail != `default "x"`) {
			t.Fatalf("B detail = %v", f.Detail)
		}
	}
}

func TestPythonEnvironmentNonLiteralIsUnresolved(t *testing.T) {
	scan := scanPython(t, `import os
os.getenv(NAME)
`)
	if got := pythonSites(scan, FamilyEnv); !reflect.DeepEqual(got, []string{"environment variable name is not a string literal"}) {
		t.Fatalf("env sites = %v", got)
	}
}

func TestPythonArgvDirectReadsAndParserConsumption(t *testing.T) {
	consumed := scanPython(t, `import sys, argparse
p = argparse.ArgumentParser()
p.parse_args(sys.argv[1:])
print(sys.argv[0])
`)
	if got := pythonSites(consumed, FamilyFlag); len(got) != 0 {
		t.Fatalf("consumed argv reported sites: %v", got)
	}
	direct := scanPython(t, `import sys
name = sys.argv[1]
`)
	if got := pythonSites(direct, FamilyFlag); !reflect.DeepEqual(got, []string{"sys.argv is read directly"}) {
		t.Fatalf("direct argv sites = %v", got)
	}
	if got := pythonSites(direct, FamilyCommand); !reflect.DeepEqual(got, []string{"sys.argv is read directly"}) {
		t.Fatalf("direct argv command sites = %v", got)
	}
}

func TestPythonFlaskAndFastAPIRoutes(t *testing.T) {
	flask := `from flask import Flask
app = Flask(__name__)

@app.route('/')
def index(): pass

@app.route('/users/<int:id>', methods=['GET', 'delete'])
def user(id): pass

@app.post('/users')
def create(): pass

app.add_url_rule('/health', 'health', health, methods=['GET', 'HEAD'])
`
	scan := scanPython(t, flask)
	want := []string{"DELETE /users/<int:id>", "GET /", "GET /health", "GET /users/<int:id>", "HEAD /health", "POST /users"}
	if got := pythonFound(scan, FamilyRoute); !reflect.DeepEqual(got, want) {
		t.Fatalf("routes = %v, want %v", got, want)
	}
	if !scan.HasServer {
		t.Fatal("Flask routes did not mark the server entry point")
	}

	fastapi := `import fastapi
from fastapi import FastAPI, APIRouter
app = FastAPI()
router = APIRouter()

@app.get('/items/{item_id}')
async def item(item_id: int): ...

@router.post('/items')
def new(): ...

@app.api_route('/multi', methods=['GET', 'POST'])
def multi(): ...

@app.websocket('/ws')
async def ws(sock): ...
`
	scan = scanPython(t, fastapi)
	want = []string{"GET /items/{item_id}", "GET /multi", "POST /items", "POST /multi", "WEBSOCKET /ws"}
	if got := pythonFound(scan, FamilyRoute); !reflect.DeepEqual(got, want) {
		t.Fatalf("FastAPI routes = %v, want %v", got, want)
	}
}

func TestPythonDynamicRoutesAndMountPrefixesAreUnresolved(t *testing.T) {
	scan := scanPython(t, `from flask import Flask
from fastapi import FastAPI, APIRouter
app = Flask(__name__)
fast = FastAPI(root_path='/api')
router = APIRouter(prefix='/users')
PATH = '/x'
@app.route(PATH)
def a(): pass
@app.route('/y', methods=METHODS)
def b(): pass
@router.get('/')
def c(): pass
fast.include_router(router, prefix='/v1')
`)
	if got := pythonFound(scan, FamilyRoute); !reflect.DeepEqual(got, []string{"GET /users/"}) {
		t.Fatalf("routes = %v", got)
	}
	if got := len(pythonSites(scan, FamilyRoute)); got < 3 {
		t.Fatalf("expected path, methods and mount sites, got %v", pythonSites(scan, FamilyRoute))
	}
}

func TestPythonClickGroupsCommandsOptionsAndEnvvar(t *testing.T) {
	source := `import click

@click.group()
@click.option('--debug', is_flag=True)
def cli():
    pass

@cli.command()
@click.option('--port', '-p', default=80, envvar='APP_PORT')
@click.option('--shout/--no-shout')
@click.argument('name')
def serve_now(port, shout, name):
    pass

@cli.command('wipe')
@click.option('--force')
def clean():
    pass

@cli.group()
def db():
    pass

@db.command()
@click.option('--dry-run')
def migrate():
    pass

def main():
    cli(obj={})

if __name__ == '__main__':
    main()
`
	scan := scanPython(t, source)
	if got, want := pythonFound(scan, FamilyCommand), []string{"db", "db migrate", "serve-now", "wipe"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
	want := []string{"--debug", "db migrate/--dry-run", "serve-now/--port", "serve-now/--shout", "serve-now/<name>", "wipe/--force"}
	if got := pythonFound(scan, FamilyFlag); !reflect.DeepEqual(got, want) {
		t.Fatalf("flags = %v, want %v", got, want)
	}
	if got, want := pythonFound(scan, FamilyEnv), []string{"APP_PORT"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
}

func TestPythonClickDynamicNamesAreUnresolved(t *testing.T) {
	scan := scanPython(t, `import click
@click.command(NAME)
@click.option(OPTION)
def run(): pass
`)
	if got := pythonSites(scan, FamilyCommand); len(got) != 1 {
		t.Fatalf("command sites = %v", got)
	}
	if got := pythonSites(scan, FamilyFlag); len(got) < 2 {
		t.Fatalf("flag sites = %v", got)
	}
}

func TestBuildAssemblesPythonSurfacesAndDetectorEvidence(t *testing.T) {
	dir := t.TempDir()
	source := `import argparse
import os
from flask import Flask

parser = argparse.ArgumentParser()
sub = parser.add_subparsers()
build = sub.add_parser('build')
build.add_argument('--force')

app = Flask(__name__)

@app.get('/health')
def health():
    return os.getenv('HEALTH_TOKEN', 'none')
`
	if err := os.WriteFile(filepath.Join(dir, "app.py"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	ledger, err := Build(dir)
	if err != nil {
		t.Fatal(err)
	}
	wantIDs := []string{
		"command:app.py#build",
		"env:HEALTH_TOKEN",
		"flag:app.py#build/--force",
		"route:app.py#GET /health",
	}
	ids := map[string]Obligation{}
	for _, o := range ledger.Obligations {
		ids[o.ID] = o
	}
	for _, id := range wantIDs {
		if _, ok := ids[id]; !ok {
			t.Errorf("missing obligation %q: %v", id, ids)
		}
	}
	if _, ok := ids["flag:app.py#build/--force"]; !ok {
		t.Errorf("scoped flag missing: %v", ids)
	}
	reports := map[Family]FamilyReport{}
	for _, r := range ledger.Families {
		reports[r.Family] = r
	}
	for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyRoute, FamilyEnv} {
		r := reports[family]
		if r.Completeness != Enumerated {
			t.Errorf("%s completeness = %s (%v), want enumerated", family, r.Completeness, r.Reason)
		}
		foundReader := false
		for _, d := range r.Detectors {
			if d == "py-surface" {
				foundReader = true
			}
		}
		if !foundReader {
			t.Errorf("%s detectors = %v, want py-surface", family, r.Detectors)
		}
	}
}

func TestUnsupportedImportsAreUnresolvedSites(t *testing.T) {
	scan := scanPython(t, `import typer
import tornado.web
import environs
`)
	for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyRoute, FamilyEnv} {
		if got := pythonSites(scan, family); len(got) == 0 {
			t.Errorf("%s: unsupported import left no unresolved site", family)
		}
	}
}

func TestPythonClickEntrypointInMainGuardAndAtLoad(t *testing.T) {
	base := `import click
@click.command()
@click.option('--name')
def hello(name):
    pass
`
	for name, call := range map[string]string{
		"main guard": `if __name__ == '__main__':
    hello()
`,
		"load": "hello()\n",
		"main method": `if __name__ == '__main__':
    hello.main()
`,
	} {
		t.Run(name, func(t *testing.T) {
			scan := scanPython(t, base+call)
			if !scan.HasCLI {
				t.Fatalf("entry point not recorded for %q: %+v", call, scan)
			}
		})
	}
	notExecuted := scanPython(t, base+`def wrapper():
    hello()
`)
	if notExecuted.HasCLI {
		t.Fatal("a click command called only inside an uncalled function is not a proven entry point")
	}
}

func TestPythonServerEntrypointAndUnsupportedMounters(t *testing.T) {
	scan := scanPython(t, `import fastapi
from fastapi import FastAPI, APIRouter
app = FastAPI(root_path='/api')
router = APIRouter(prefix='/users')
@app.get('/ping')
def ping(): pass
app.include_router(router, prefix='/v1')
app.mount('/static', files)
`)
	if !scan.HasServer {
		t.Fatal("FastAPI constructor did not record a server entry point")
	}
	sites := pythonSites(scan, FamilyRoute)
	if len(sites) < 3 {
		t.Fatalf("root_path, include_router and mount left too few sites: %v", sites)
	}
}

func TestPythonBlueprintIsUnresolvedNotSilentlyMissed(t *testing.T) {
	scan := scanPython(t, `from flask import Blueprint
api = Blueprint('api', __name__)
@api.route('/ping')
def ping(): pass
`)
	if got := pythonFound(scan, FamilyRoute); len(got) != 0 {
		t.Fatalf("Blueprint route was enumerated without its mount prefix: %v", got)
	}
	if got := pythonSites(scan, FamilyRoute); len(got) == 0 {
		t.Fatal("Blueprint route left no unresolved site")
	}
}

func TestPythonWholeEnvironmentUseIsUnresolved(t *testing.T) {
	scan := scanPython(t, `import os
values = os.environ.copy()
flag = 'X' in os.environ
`)
	if got := pythonFound(scan, FamilyEnv); len(got) != 0 {
		t.Fatalf("whole-environment use named variables: %v", got)
	}
	if got := pythonSites(scan, FamilyEnv); len(got) < 2 {
		t.Fatalf("whole-environment sites = %v", got)
	}
}

func TestPythonSyntaxErrorFailsClosedForAllSurfaceFamilies(t *testing.T) {
	scan := scanPython(t, `import argparse
parser = argparse.ArgumentParser()
parser.add_argument('--out')
def broken(:
    pass
`)
	if len(scan.Found) != 0 {
		t.Fatalf("bad syntax still enumerated findings: %+v", scan.Found)
	}
	for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyRoute, FamilyEnv} {
		if got := pythonSites(scan, family); len(got) != 1 {
			t.Errorf("%s syntax-error sites = %v, want one", family, got)
		}
	}
}

func TestPythonSurfaceIgnoresCommentsAndStrings(t *testing.T) {
	scan := scanPython(t, `# @app.route('/fake')
# parser.add_argument('--fake')
TEXT = "parser.add_argument('--fake')"
MORE = '''
@app.get("/fake")
def fake(): pass
'''
`)
	for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyRoute, FamilyEnv} {
		if got := pythonFound(scan, family); len(got) != 0 {
			t.Errorf("%s found surface in comments/strings: %v", family, got)
		}
	}
}
