//go:build cgo

package obligations

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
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
	if got := pythonFound(scan, FamilyRoute); !reflect.DeepEqual(got, []string{"GET /v1/users/"}) {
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

func TestBuildAssemblesTyperCommandsAndMountedBlueprint(t *testing.T) {
	dir := t.TempDir()
	source := `import typer
from flask import Flask, Blueprint
app = typer.Typer()

@app.command()
def build(force: bool = False):
    pass

@app.command()
def clean():
    pass

app()

web = Flask(__name__)
api = Blueprint('api', __name__, url_prefix='/api')

@api.get('/users')
def users():
    pass

web.register_blueprint(api, url_prefix='/v1')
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
		"command:app.py#clean",
		"flag:app.py#build/--force",
		"route:app.py#GET /v1/users",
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
	for _, r := range ledger.Families {
		if r.Family == FamilyCommand || r.Family == FamilyFlag || r.Family == FamilyRoute {
			if r.Completeness != Enumerated {
				t.Errorf("%s completeness = %s (%v), want enumerated", r.Family, r.Completeness, r.Reason)
			}
		}
	}
}

func TestUnsupportedImportsAreUnresolvedSites(t *testing.T) {
	scan := scanPython(t, `import docopt
import tornado.web
import dotenv
tornado.web.Application()
dotenv.load_dotenv()
`)
	for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyRoute, FamilyEnv} {
		if got := pythonSites(scan, family); len(got) == 0 {
			t.Errorf("%s: unsupported use left no unresolved site", family)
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
	if len(sites) < 2 {
		t.Fatalf("root_path and mount left too few sites: %v", sites)
	}
}

func TestPythonBlueprintIsRelativeWhenNotMounted(t *testing.T) {
	scan := scanPython(t, `from flask import Blueprint
api = Blueprint('api', __name__, url_prefix='/api')
@api.route('/ping')
def ping(): pass
`)
	if got := pythonFound(scan, FamilyRoute); !reflect.DeepEqual(got, []string{"GET /api/ping"}) {
		t.Fatalf("relative Blueprint route = %v", got)
	}
	for _, f := range scan.Found {
		if f.Family == FamilyRoute && (f.Detail == nil || !strings.Contains(*f.Detail, "relative to a mount prefix that was not read")) {
			t.Fatalf("relative route detail = %v", f.Detail)
		}
	}
	if got := pythonSites(scan, FamilyRoute); len(got) == 0 {
		t.Fatal("Blueprint route left no unresolved site")
	}
}

func TestPythonBlueprintAndRouterPrefixComposition(t *testing.T) {
	scan := scanPython(t, `from flask import Flask, Blueprint
from fastapi import FastAPI, APIRouter
from fastapi import APIRouter as Router
app = Flask(__name__)
bp = Blueprint('api', __name__, url_prefix='/api')
child = Blueprint('child', __name__, url_prefix='/child')
@bp.get('/users')
def users(): pass
@child.post('/items')
def items(): pass
bp.register_blueprint(child, url_prefix='/v2')
app.register_blueprint(bp, url_prefix='/v1')

fast = FastAPI()
router = Router(prefix='/users')
@router.get('/')
def list_users(): pass
fast.include_router(router, prefix='/v1')
`)
	want := []string{"GET /v1/users", "GET /v1/users/", "POST /v1/v2/items"}
	if got := pythonFound(scan, FamilyRoute); !reflect.DeepEqual(got, want) {
		t.Fatalf("routes = %v, want %v", got, want)
	}
	if got := pythonSites(scan, FamilyRoute); len(got) != 0 {
		t.Fatalf("mounted routes left sites: %v", got)
	}
}

func TestPythonDjangoPathIncludeSetsPrefixes(t *testing.T) {
	scan := scanPython(t, `from django.urls import path, include, re_path
def index(request): pass
def items_view(request): pass
def ping_view(request): pass
def regex_view(request): pass
api_patterns = [path('items/', items_view), path('ping/', ping_view)]
urlpatterns = [
    path('', index),
    path('api/', include(api_patterns)),
    path('blog/', include('blog.urls')),
    re_path(r'^re/', regex_view),
    path('admin/', admin.site.urls),
]
`)
	want := []string{"ANY /", "ANY /api/items/", "ANY /api/ping/"}
	if got := pythonFound(scan, FamilyRoute); !reflect.DeepEqual(got, want) {
		t.Fatalf("routes = %v, want %v", got, want)
	}
	sites := pythonSites(scan, FamilyRoute)
	for _, wantSite := range []string{"route is a regular expression", "mounts routes under a prefix", "admin.site.urls"} {
		found := false
		for _, s := range sites {
			if strings.Contains(s, wantSite) {
				found = true
			}
		}
		if !found {
			t.Errorf("missing Django site %q in %v", wantSite, sites)
		}
	}
	if !scan.HasServer {
		t.Fatal("Django routes did not mark the server entry point")
	}
}

func TestPythonStarletteRoutesAndInlineMount(t *testing.T) {
	scan := scanPython(t, `from starlette.applications import Starlette
from starlette.routing import Route, WebSocketRoute, Mount
async def homepage(request): pass
async def users(request): pass
async def ws(websocket): pass
async def ping(request): pass
routes = [
    Route('/', homepage),
    Route('/users/{id}', users, methods=['GET', 'POST']),
    WebSocketRoute('/ws', ws),
    Mount('/api', routes=[Route('/ping', ping)]),
]
app = Starlette(routes=routes)
`)
	want := []string{"GET /", "GET /api/ping", "GET /users/{id}", "POST /users/{id}", "WEBSOCKET /ws"}
	if got := pythonFound(scan, FamilyRoute); !reflect.DeepEqual(got, want) {
		t.Fatalf("routes = %v, want %v", got, want)
	}
	if got := pythonSites(scan, FamilyRoute); len(got) != 0 {
		t.Fatalf("inline Starlette routes left sites: %v", got)
	}
}

func TestPythonStarletteMountFromNameIsUnresolved(t *testing.T) {
	scan := scanPython(t, `from starlette.applications import Starlette
from starlette.routing import Mount
routes = []
app = Starlette(routes=[Mount('/api', routes=routes)])
`)
	if got := pythonFound(scan, FamilyRoute); len(got) != 0 {
		t.Fatalf("routes = %v", got)
	}
	if got := pythonSites(scan, FamilyRoute); len(got) == 0 {
		t.Fatal("Mount from a name left no site")
	}
}

func TestPythonAiohttpRoutes(t *testing.T) {
	scan := scanPython(t, `from aiohttp import web
routes = web.RouteTableDef()
app = web.Application()
@routes.get('/ping')
async def ping(request): pass
async def users(request): pass
async def create(request): pass
async def direct(request): pass
app.router.add_get('/users', users)
app.router.add_route('POST', '/items', create)
app.router.add_route('GET', '/direct', direct)
app.router.add_routes(routes)
other = web.get('/other', direct)
`)
	want := []string{"GET /direct", "GET /other", "GET /ping", "GET /users", "POST /items"}
	if got := pythonFound(scan, FamilyRoute); !reflect.DeepEqual(got, want) {
		t.Fatalf("routes = %v, want %v", got, want)
	}
	if !scan.HasServer {
		t.Fatal("aiohttp routes did not mark the server entry point")
	}
}

func TestPythonTyperSingleCommandRun(t *testing.T) {
	scan := scanPython(t, `import typer
from typing import Annotated
app = typer.Typer()
@app.command()
def serve(
    port: int = typer.Option(8000, '--port', '-p', envvar='APP_PORT'),
    shout: bool = False,
    name: Annotated[str, typer.Argument()],
):
    pass
if __name__ == '__main__':
    app()
`)
	if got := pythonFound(scan, FamilyCommand); len(got) != 0 {
		t.Fatalf("single Typer command was listed: %v", got)
	}
	want := []string{"--port", "--shout", "<name>"}
	if got := pythonFound(scan, FamilyFlag); !reflect.DeepEqual(got, want) {
		t.Fatalf("flags = %v, want %v", got, want)
	}
	if got := pythonFound(scan, FamilyEnv); !reflect.DeepEqual(got, []string{"APP_PORT"}) {
		t.Fatalf("env = %v", got)
	}
	if !scan.HasCLI {
		t.Fatal("run Typer app did not mark the CLI entry point")
	}
}

func TestPythonTyperCommandsCallbackAndSubApp(t *testing.T) {
	scan := scanPython(t, `import typer
app = typer.Typer()
sub = typer.Typer(name='admin')
@app.callback()
def main(ctx: typer.Context, debug: bool = False):
    pass
@app.command()
def hello(name: str, loud: bool = False):
    pass
@sub.command()
def users():
    pass
app.add_typer(sub, name='admin')
app()
`)
	wantCommands := []string{"admin", "admin users", "hello"}
	if got := pythonFound(scan, FamilyCommand); !reflect.DeepEqual(got, wantCommands) {
		t.Fatalf("commands = %v, want %v", got, wantCommands)
	}
	wantFlags := []string{"--debug", "hello/--loud", "hello/<name>"}
	got := pythonFound(scan, FamilyFlag)
	sort.Strings(wantFlags)
	if !reflect.DeepEqual(got, wantFlags) {
		t.Fatalf("flags = %v, want %v", got, wantFlags)
	}
}

func TestPythonTyperRun(t *testing.T) {
	scan := scanPython(t, `import typer
def main(port: int = 80, verbose: bool = False):
    pass
if __name__ == '__main__':
    typer.run(main)
`)
	want := []string{"--port", "--verbose"}
	if got := pythonFound(scan, FamilyFlag); !reflect.DeepEqual(got, want) {
		t.Fatalf("flags = %v, want %v", got, want)
	}
	if len(pythonFound(scan, FamilyCommand)) != 0 {
		t.Fatalf("typer.run listed commands")
	}
	if !scan.HasCLI {
		t.Fatal("typer.run did not mark the CLI entry point")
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
