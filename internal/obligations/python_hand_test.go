//go:build cgo

package obligations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pythonRouteSitesContaining(scan pythonScan, needle string) []string {
	var out []string
	for _, u := range scan.Unresolved {
		if u.Family == FamilyRoute && strings.Contains(u.Reason, needle) {
			out = append(out, u.Reason)
		}
	}
	return out
}

func TestPythonRawHTTPHandlerAndHandMatchedPath(t *testing.T) {
	source := `from http.server import BaseHTTPRequestHandler

class H(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path == '/health':
            self.send_response(200)
`
	scan := scanPython(t, source)
	sites := pythonSites(scan, FamilyRoute)
	if len(sites) != 2 {
		t.Fatalf("route sites = %v, want raw handler and hand-matched path", sites)
	}
	if got := pythonRouteSitesContaining(scan, "matched by hand"); len(got) != 1 {
		t.Fatalf("hand-matched sites = %v, want one", got)
	}
	if got := pythonRouteSitesContaining(scan, "raw http server"); len(got) != 1 {
		t.Fatalf("raw server sites = %v, want one", got)
	}
}

func TestPythonHandMatchedPathIsOneSitePerFunction(t *testing.T) {
	source := `from http.server import BaseHTTPRequestHandler
from urllib.parse import urlparse

class H(BaseHTTPRequestHandler):
    def do_POST(self):
        path = urlparse(self.path).path
        if path.startswith('/api'):
            pass
        elif path in ('/a', '/b'):
            pass
`
	scan := scanPython(t, source)
	if got := pythonRouteSitesContaining(scan, "matched by hand"); len(got) != 1 {
		t.Fatalf("hand-matched sites = %v, want one for the function", got)
	}
}

func TestPythonHandMatchedWSGIAndASGIPaths(t *testing.T) {
	wsgi := `def app(environ, start_response):
    path = environ['PATH_INFO']
    if path == '/ping':
        pass
    if environ.get('PATH_INFO', '').endswith('.json'):
        pass
`
	scan := scanPython(t, wsgi)
	if got := pythonRouteSitesContaining(scan, "matched by hand"); len(got) != 1 {
		t.Fatalf("WSGI hand-matched sites = %v, want one for the function", got)
	}
	if got := pythonRouteSitesContaining(scan, "raw WSGI or ASGI callable"); len(got) != 1 {
		t.Fatalf("WSGI raw callable sites = %v, want one", got)
	}

	asgi := `async def app(scope, receive, send):
    if scope['path'] == '/ws':
        pass
`
	scan = scanPython(t, asgi)
	if got := pythonRouteSitesContaining(scan, "matched by hand"); len(got) != 1 {
		t.Fatalf("ASGI hand-matched sites = %v, want one", got)
	}
}

func TestPythonHandMatchedMatchStatement(t *testing.T) {
	source := `from http.server import BaseHTTPRequestHandler

class H(BaseHTTPRequestHandler):
    def do_GET(self):
        match self.path:
            case '/x':
                pass
`
	scan := scanPython(t, source)
	if got := pythonRouteSitesContaining(scan, "matched by hand"); len(got) != 1 {
		t.Fatalf("match-statement hand sites = %v, want one", got)
	}
}

func TestPythonHandMatchersThatAreNotTheRequestPath(t *testing.T) {
	files := `import os

class Store:
    def check(self):
        if self.path == '/tmp/x':
            return True
        return os.path.join('/a', self.path).startswith('/a')
`
	scan := scanPython(t, files)
	if got := pythonRouteSitesContaining(scan, "matched by hand"); len(got) != 0 {
		t.Fatalf("non-handler self.path sites = %v, want none", got)
	}

	method := `def app(environ, start_response):
    if environ['REQUEST_METHOD'] == 'GET':
        pass
`
	scan = scanPython(t, method)
	if got := pythonRouteSitesContaining(scan, "matched by hand"); len(got) != 0 {
		t.Fatalf("REQUEST_METHOD sites = %v, want none", got)
	}
}

func TestPythonHandStartswithOnEnvironAndVariable(t *testing.T) {
	source := `def app(environ, start_response):
    path = environ['PATH_INFO']
    if path.startswith('/api'):
        pass
    if environ.get('PATH_INFO', '').endswith('.json'):
        pass
`
	scan := scanPython(t, source)
	if got := pythonRouteSitesContaining(scan, "matched by hand"); len(got) != 1 {
		t.Fatalf("hand matcher sites = %v, want one", got)
	}
}

func TestPythonRawHandlersAndCallables(t *testing.T) {
	socket := "import socketserver\nclass H(socketserver.BaseRequestHandler): pass\n"
	scan := scanPython(t, socket)
	if got := pythonRouteSitesContaining(scan, "raw http server"); len(got) != 1 {
		t.Fatalf("socketserver raw sites = %v, want one", got)
	}

	wsgi := "def application(environ, start_response):\n    return []\n"
	scan = scanPython(t, wsgi)
	if got := pythonRouteSitesContaining(scan, "raw WSGI or ASGI callable"); len(got) != 1 {
		t.Fatalf("WSGI callable sites = %v, want one", got)
	}

	asgi := "async def app(scope, receive, send):\n    pass\n"
	scan = scanPython(t, asgi)
	if got := pythonRouteSitesContaining(scan, "raw WSGI or ASGI callable"); len(got) != 1 {
		t.Fatalf("ASGI callable sites = %v, want one", got)
	}

	flask := "from flask import Flask\napp = Flask(__name__)\ndef middleware(environ, start_response): pass\n"
	scan = scanPython(t, flask)
	if got := pythonRouteSitesContaining(scan, "raw WSGI or ASGI callable"); len(got) != 0 {
		t.Fatalf("framework middleware raw sites = %v, want none", got)
	}
}

func TestBuildKeepsHandMatchedRoutesUnresolved(t *testing.T) {
	dir := t.TempDir()
	source := `from http.server import BaseHTTPRequestHandler

class H(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path == '/health':
            pass
`
	if err := os.WriteFile(filepath.Join(dir, "app.py"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	ledger, err := Build(dir)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, u := range ledger.Unresolved {
		if u.Family == FamilyRoute && strings.Contains(u.Reason, "matched by hand") {
			found = true
		}
	}
	if !found {
		t.Fatalf("hand-matched route missing from unresolved: %+v", ledger.Unresolved)
	}
	for _, report := range ledger.Families {
		if report.Family != FamilyRoute {
			continue
		}
		if report.Completeness != Unknown {
			t.Fatalf("route completeness = %s (%v), want unknown for unenumerated routes", report.Completeness, report.Reason)
		}
		return
	}
	t.Fatal("route family missing from ledger")
}
