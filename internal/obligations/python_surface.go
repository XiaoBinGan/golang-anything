package obligations

// This file is a bounded port of upstream src/obligations/python.rs and its surface readers. It
// reads Python with tree-sitter and reports four families: argparse, click and Typer commands and
// flags, Flask/FastAPI/Starlette/Django/aiohttp routes (including Blueprint and include_router
// prefixes), and os environment reads. It also records the CLI/server entry-point evidence the
// registry uses when a family found nothing. Remaining parsers, servers and mount forms are not
// claimed here; imports of what the reader does not follow become unresolved sites instead.

import "strings"

// Known parser, route and environment modules. argparse and click are followed by this bounded
// reader; the rest become unresolved sites for the families they can declare. Keeping the lists
// here makes the remaining detector gap visible to the next porter.
var pythonUnsupportedParsers = []string{
	"argparse", "click", "typer", "docopt", "fire", "optparse", "getopt", "cleo", "cement",
	"plac", "cyclopts", "tap", "configargparse", "jsonargparse", "clize", "arguably", "cappa",
	"simple_parsing", "hydra",
}

var pythonUnsupportedRoutes = []string{
	"django", "starlette", "aiohttp", "tornado", "bottle", "falcon", "pyramid", "cherrypy",
	"litestar", "hug", "responder", "connexion", "sanic", "pecan",
}

var pythonUnsupportedEnv = []string{"environs", "decouple", "dotenv", "envparse", "environ", "dynaconf"}

func pythonModuleHead(module string) string {
	module = strings.TrimLeft(module, ".")
	if i := strings.IndexByte(module, '.'); i >= 0 {
		return module[:i]
	}
	return module
}

// pythonUnresolved is one site in a Python file that the bounded detector saw but did not name.
// The public registry shape (Site) is assembled only when a scan enters an Inventory.
type pythonUnresolved struct {
	Family Family
	Line   uint32
	Reason string
}

// pythonScan is the surface one Python file declares, plus the entry-point evidence for Context.
type pythonScan struct {
	Found       []Found
	Unresolved  []pythonUnresolved
	Recognised  []Recognition
	PackageUses []pythonPackageUse
	HasCLI      bool
	HasServer   bool
}

// addPythonScan merges a bounded Python scan into an inventory, using the same stable ids as the
// upstream registry. Environment ids are global; command, flag and route ids carry the file.
func addPythonScan(inv *Inventory, file string, scan pythonScan) {
	for _, f := range scan.Found {
		id := SurfaceID(f, file)
		if id == "" {
			continue
		}
		scope := f.Scope
		detail := f.Detail
		inv.Surface = append(inv.Surface, NewDraft(f.Family, id, f.Name, file, f.Line, scope, detail))
	}
	for _, u := range scan.Unresolved {
		inv.Sites = append(inv.Sites, Site{Family: u.Family, File: file, Line: u.Line, Reason: u.Reason})
	}
	for _, r := range scan.Recognised {
		inv.Recognised = append(inv.Recognised, r)
	}
}
