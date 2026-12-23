//go:build cgo

package obligations

import (
	"reflect"
	"testing"
)

func TestPythonFlaskConfigFromEnvvarNamesItsVariable(t *testing.T) {
	source := `from flask import Flask
app = Flask(__name__)
app.config.from_envvar('APP_SETTINGS')
app.config.from_envvar(NAME, silent=True)
cfg = app.config
cfg.from_envvar(variable_name='OTHER')
`
	scan := scanPython(t, source)
	if got, want := pythonFound(scan, FamilyEnv), []string{"APP_SETTINGS", "OTHER"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
	for _, f := range scan.Found {
		if f.Family == FamilyEnv && f.Name == "APP_SETTINGS" &&
			(f.Detail == nil || *f.Detail != "path of a Flask config file (from_envvar)") {
			t.Fatalf("APP_SETTINGS detail = %v", f.Detail)
		}
	}
	if got, want := pythonSites(scan, FamilyEnv), []string{pythonConfigNotLiteral}; !reflect.DeepEqual(got, want) {
		t.Fatalf("env sites = %v, want %v", got, want)
	}
	if len(pythonFound(scan, FamilyRoute)) != 0 {
		t.Fatalf("config reads produced routes: %v", pythonFound(scan, FamilyRoute))
	}
}

func TestPythonFlaskConfigFromPrefixedEnvIsASite(t *testing.T) {
	source := `from flask import Flask
app = Flask(__name__)
app.config.from_prefixed_env()
app.config.from_prefixed_env('MYAPP')
app.config.from_prefixed_env(prefix=PREFIX)
`
	scan := scanPython(t, source)
	if got := pythonFound(scan, FamilyEnv); len(got) != 0 {
		t.Fatalf("prefixed configuration variables were enumerated: %v", got)
	}
	want := []string{
		"Flask reads every environment variable that starts with FLASK_ (from_prefixed_env); they are not enumerated",
		"Flask reads every environment variable that starts with MYAPP_ (from_prefixed_env); they are not enumerated",
		"Flask reads every environment variable under a prefix that is not a literal (PREFIX) (from_prefixed_env); they are not enumerated",
	}
	if got := pythonSites(scan, FamilyEnv); !reflect.DeepEqual(got, want) {
		t.Fatalf("env sites = %v, want %v", got, want)
	}
}

func TestPythonStarletteConfigReadsAreNamedWithTheirPrefix(t *testing.T) {
	source := `from starlette.config import Config
def build():
    return plain('LATE')
plain = Config('.env')
config = Config('.env', env_prefix='APP_')
DEBUG = config('DEBUG', cast=bool, default=False)
URL = config.get('DATABASE_URL')
HOST = plain('HOST', str, 'localhost')
DIRECT = Config(env_prefix='X_')('Y')
`
	scan := scanPython(t, source)
	want := []string{"APP_DATABASE_URL", "APP_DEBUG", "HOST", "LATE", "X_Y"}
	if got := pythonFound(scan, FamilyEnv); !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
	for _, f := range scan.Found {
		if f.Family != FamilyEnv {
			continue
		}
		switch f.Name {
		case "APP_DEBUG":
			if f.Detail == nil || *f.Detail != "default False" {
				t.Fatalf("APP_DEBUG detail = %v", f.Detail)
			}
		case "HOST":
			if f.Detail == nil || *f.Detail != "default 'localhost'" {
				t.Fatalf("HOST detail = %v", f.Detail)
			}
		}
	}
	if got := pythonSites(scan, FamilyEnv); len(got) != 0 {
		t.Fatalf("unexpected env sites: %v", got)
	}
}

func TestPythonStarletteConfigThatCannotBeNamedIsASite(t *testing.T) {
	source := `from starlette.config import Config
import settings
config = Config('.env', env_prefix=settings.PREFIX)
mapped = Config(environ={'A': '1'})
plain = Config()
A = config('A')
B = mapped('B')
C = plain(name)
setup(plain)
`
	scan := scanPython(t, source)
	if got := pythonFound(scan, FamilyEnv); len(got) != 0 {
		t.Fatalf("unnameable configuration variables were enumerated: %v", got)
	}
	want := []string{
		pythonConfigNotLiteral,
		"starlette Config plain is passed on; the variables read through it are not enumerated",
		"starlette Config reads its variables under a prefix that is not known (env_prefix=settings.PREFIX); they are not enumerated",
		"starlette Config reads its variables under a prefix that is not known (environ={'A': '1'}); they are not enumerated",
	}
	if got := pythonSites(scan, FamilyEnv); !reflect.DeepEqual(got, want) {
		t.Fatalf("env sites = %v, want %v", got, want)
	}
}

func TestPythonStarletteConfigUsesLexicalBindingAndImportShadowing(t *testing.T) {
	source := `from starlette.config import Config
config = Config(env_prefix='GLOBAL_')
A = config('A')

def local():
    config = Config(env_prefix='LOCAL_')
    return config('X')

def shadow(Config):
    return Config(env_prefix='SHADOW_')('Y')

def outer():
    config = Config(env_prefix='OUTER_')
    def inner():
        return config('Z')
    return inner()

class Holder:
    Config = object()
    skipped = Config(env_prefix='CLASS_')('NOPE')
`
	scan := scanPython(t, source)
	want := []string{"GLOBAL_A", "LOCAL_X", "OUTER_Z"}
	if got := pythonFound(scan, FamilyEnv); !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
	if got := pythonSites(scan, FamilyEnv); len(got) != 0 {
		t.Fatalf("unexpected env sites: %v", got)
	}
}

func TestPythonStarletteConfigRecognisesImportForms(t *testing.T) {
	source := `import starlette.config as sc
from starlette import config as from_config
import starlette.config
A = sc.Config(env_prefix='A_')('X')
B = from_config.Config(env_prefix='B_')('Y')
C = starlette.config.Config(env_prefix='C_')('Z')
`
	scan := scanPython(t, source)
	want := []string{"A_X", "B_Y", "C_Z"}
	if got := pythonFound(scan, FamilyEnv); !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
	if got := pythonSites(scan, FamilyEnv); len(got) != 0 {
		t.Fatalf("unexpected env sites: %v", got)
	}
}

func TestPythonStarletteConfigEscapeReportedOnceAndDirectGetDoesNotEscape(t *testing.T) {
	source := `from starlette.config import Config
one = Config(env_prefix='ONE_')
two = Config(env_prefix='TWO_')
A = one('A')
B = one.get('B')
consume(one)
consume(one)
alias = two
`
	scan := scanPython(t, source)
	if got, want := pythonFound(scan, FamilyEnv), []string{"ONE_A", "ONE_B"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
	want := []string{
		"starlette Config one is passed on; the variables read through it are not enumerated",
		"starlette Config two is passed on; the variables read through it are not enumerated",
	}
	if got := pythonSites(scan, FamilyEnv); !reflect.DeepEqual(got, want) {
		t.Fatalf("env sites = %v, want %v", got, want)
	}
}
