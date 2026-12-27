//go:build cgo

package obligations

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPythonEnvironmentLibrariesCountOnlyWhenUsed(t *testing.T) {
	for _, pkg := range []string{"dotenv", "envparse", "dynaconf", "environ"} {
		t.Run(pkg, func(t *testing.T) {
			imported := scanPython(t, "import "+pkg+"\n")
			if got := pythonSites(imported, FamilyEnv); len(got) != 0 {
				t.Fatalf("import alone left sites: %v", got)
			}
			used := scanPython(t, "import "+pkg+"\n\n"+pkg+".thing()\n"+pkg+".other()\n")
			reasons := pythonSites(used, FamilyEnv)
			if len(reasons) != 1 || !strings.Contains(reasons[0], pkg) {
				t.Fatalf("used %s sites = %v, want one naming the package", pkg, reasons)
			}
		})
	}
	load := scanPython(t, "from dotenv import load_dotenv\n\nload_dotenv()\n")
	if got := pythonSites(load, FamilyEnv); len(got) != 1 {
		t.Fatalf("load_dotenv sites = %v, want 1", got)
	}
	// Negative control: Csv is a named option of decouple.config, not an unenumerated read.
	negative := scanPython(t, "from decouple import Csv, config\nX = config('X', cast=Csv())\n")
	if got := pythonSites(negative, FamilyEnv); len(got) != 0 {
		t.Fatalf("named decouple reads left sites: %v", got)
	}
}

func TestPythonDecoupleAndEnvironsNameTheirVariables(t *testing.T) {
	decouple := scanPython(t, `from decouple import config, Csv

PORT = config('PORT', default=80, cast=int)
HOSTS = config('HOSTS', cast=Csv())
OTHER = config(name_of_it)
`)
	if got, want := pythonFound(decouple, FamilyEnv), []string{"HOSTS", "PORT"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("decouple env = %v, want %v", got, want)
	}
	if got := pythonSites(decouple, FamilyEnv); !reflect.DeepEqual(got, []string{pyEnvNameNotLiteral}) {
		t.Fatalf("decouple sites = %v, want %q", got, pyEnvNameNotLiteral)
	}
	var portDetail string
	for _, f := range decouple.Found {
		if f.Family == FamilyEnv && f.Name == "PORT" && f.Detail != nil {
			portDetail = *f.Detail
		}
	}
	if portDetail != "default 80" {
		t.Fatalf("PORT detail = %q, want default 80", portDetail)
	}

	environs := scanPython(t, `from environs import Env

env = Env()
env.read_env()
PORT = env.int('PORT')
DEBUG = env.bool('DEBUG', False)
with env.prefixed('APP_'):
    NAME = env.str('NAME')
`)
	if got, want := pythonFound(environs, FamilyEnv), []string{"APP_NAME", "DEBUG", "PORT"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("environs env = %v, want %v", got, want)
	}
	if got := pythonSites(environs, FamilyEnv); len(got) != 0 {
		t.Fatalf("environs sites = %v, want none", got)
	}

	nested := scanPython(t, `from environs import Env
env = Env()
with env.prefixed('A_'):
    with env.prefixed('B_') as inner:
        X = env.int('X')
    with env.prefixed(PREFIX):
        Y = env.str('Y')
holder = env.prefixed('C_')
`)
	if got, want := pythonFound(nested, FamilyEnv), []string{"A_B_X"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("nested environs env = %v, want %v", got, want)
	}
	wantSites := []string{
		"environs reads its variables under a prefix; they are not enumerated",
		"environs reads its variables under a prefix; they are not enumerated",
		"environs reads this variable under a prefix that is not a string literal; it is not enumerated",
	}
	if got := pythonSites(nested, FamilyEnv); !reflect.DeepEqual(got, wantSites) {
		t.Fatalf("nested environs sites = %v, want %v", got, wantSites)
	}

	direct := scanPython(t, "import environs\nPORT = environs.Env().int('PORT')\n")
	if got, want := pythonFound(direct, FamilyEnv), []string{"PORT"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("direct environs env = %v, want %v", got, want)
	}
	if got := pythonSites(direct, FamilyEnv); len(got) != 0 {
		t.Fatalf("direct environs sites = %v, want none", got)
	}
}

func TestPythonOtherServersCountOnlyWhenUsedOnce(t *testing.T) {
	imported := scanPython(t, "import tornado.web\n")
	if got := pythonSites(imported, FamilyRoute); len(got) != 0 {
		t.Fatalf("import alone left route sites: %v", got)
	}
	used := scanPython(t, `import tornado.web
import bottle
app = tornado.web.Application()
app.listen(port)
bottle.route('/x')
bottle.run()
`)
	want := []string{
		"requests are handled by bottle, which has no detector",
		"requests are handled by tornado, which has no detector",
	}
	if got := pythonSites(used, FamilyRoute); !reflect.DeepEqual(got, want) {
		t.Fatalf("other server sites = %v, want %v", got, want)
	}
	// Negative control: a shadowed import name is not a reference through that package.
	shadowed := scanPython(t, "import tornado.web\ndef f(tornado):\n    return tornado.web.Application()\n")
	if got := pythonSites(shadowed, FamilyRoute); len(got) != 0 {
		t.Fatalf("shadowed import left sites: %v", got)
	}
}

func TestPythonDecoupleAliasesAndKeywordNames(t *testing.T) {
	scan := scanPython(t, `from decouple import config as cfg

A = cfg(option='A', default='fallback')
B = cfg('B', default=ALSO_COMPUTED)
`)
	if got, want := pythonFound(scan, FamilyEnv), []string{"A", "B"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("aliased decouple env = %v, want %v", got, want)
	}
	if got := pythonSites(scan, FamilyEnv); len(got) != 0 {
		t.Fatalf("aliased decouple sites = %v, want none", got)
	}
}

func TestBuildPythonEnvironmentLibrariesAndExpansion(t *testing.T) {
	dir := t.TempDir()
	source := `from decouple import config
import os

SECRET = config("SECRET_KEY")
DEBUG = config("DEBUG", default=False, cast=bool)
CACHE = os.path.expandvars("$CACHE_DIR/app")
`
	if err := os.WriteFile(filepath.Join(dir, "settings.py"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	ledger, err := Build(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0)
	for _, obligation := range ledger.Obligations {
		if obligation.Family == FamilyEnv {
			got = append(got, obligation.ID)
		}
	}
	want := []string{"env:CACHE_DIR", "env:DEBUG", "env:SECRET_KEY"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("env obligations = %v, want %v", got, want)
	}
	for _, report := range ledger.Families {
		if report.Family == FamilyEnv && report.Completeness != Enumerated {
			t.Fatalf("env completeness = %s (%v), want enumerated", report.Completeness, report.Reason)
		}
	}
}
