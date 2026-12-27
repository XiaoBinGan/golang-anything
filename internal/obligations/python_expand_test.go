//go:build cgo

package obligations

import (
	"reflect"
	"sort"
	"testing"
)

func TestPythonShellAndExpandvarsEnvironmentReads(t *testing.T) {
	source := `import os, subprocess
a = os.path.expandvars('$HOME/${CACHE_DIR}/x')
os.system('echo $GREETING')
os.popen('ls $LS_DIR')
subprocess.run('make $TARGET', shell=True)
subprocess.run(['echo', '$NOT_EXPANDED'])
subprocess.run('echo $1 $? $$ $(date) && X=1 && echo $X', shell=True)
`
	scan := scanPython(t, source)
	if got, want := pythonFound(scan, FamilyEnv), []string{"CACHE_DIR", "GREETING", "HOME", "LS_DIR", "TARGET"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("expanded env = %v, want %v", got, want)
	}
	if got := pythonSites(scan, FamilyEnv); len(got) != 0 {
		t.Fatalf("expanded env sites = %v, want none", got)
	}
	computed := scanPython(t, "import os\nos.system(cmd)\nos.path.expandvars(p)\n")
	if got := pythonSites(computed, FamilyEnv); len(got) != 2 {
		t.Fatalf("computed sites = %v, want 2", got)
	}
	if got := pythonFound(computed, FamilyEnv); len(got) != 0 {
		t.Fatalf("computed env names = %v, want none", got)
	}
}

func TestPythonShellExpansionIsLiteralOnly(t *testing.T) {
	scan := scanPython(t, `import subprocess
subprocess.run(['echo', '$NOT_EXPANDED'])
subprocess.run('echo $IN_LIST', shell=False)
subprocess.run(['/bin/sh', '-c', 'echo $IN_SH'])
subprocess.run('echo $IN_TRUE', shell=True)
`)
	if got, want := pythonFound(scan, FamilyEnv), []string{"IN_SH", "IN_TRUE"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("shell env = %v, want %v", got, want)
	}
	if got := pythonSites(scan, FamilyEnv); len(got) != 0 {
		t.Fatalf("shell sites = %v, want none", got)
	}
}

func TestPythonStdlibEnvironmentReadsAndExpanduser(t *testing.T) {
	scan := scanPython(t, `import getpass, gettext, locale, os, pathlib, shutil, tempfile, time, webbrowser
A = getpass.getuser()
B = tempfile.gettempdir()
C = tempfile.mkdtemp(prefix='x')
D = webbrowser.open('https://example.test')
E = shutil.get_terminal_size()
F = locale.getdefaultlocale()
G = gettext.translation('app', localedir='locale')
H = time.tzset()
I = shutil.which('tool')
J = os.path.expanduser('~/config')
K = pathlib.Path('~/cache').expanduser()
`)
	got := pythonFound(scan, FamilyEnv)
	unique := make([]string, 0, len(got))
	for _, name := range got {
		if len(unique) == 0 || unique[len(unique)-1] != name {
			unique = append(unique, name)
		}
	}
	want := []string{
		"BROWSER", "COLUMNS", "HOME", "LC_ALL", "LC_CTYPE", "LANG", "LANGUAGE", "LC_MESSAGES",
		"LINES", "LOGNAME", "LNAME", "PATHEXT", "PATH", "TMP", "TEMP", "TMPDIR", "TZ", "USER", "USERNAME", "USERPROFILE",
	}
	sort.Strings(want)
	if !reflect.DeepEqual(unique, want) {
		t.Fatalf("stdlib env = %v, want %v", unique, want)
	}
	if got := pythonSites(scan, FamilyEnv); len(got) != 0 {
		t.Fatalf("stdlib env sites = %v, want none", got)
	}
	overridden := scanPython(t, `import locale, os, pathlib, shutil, tempfile
tempfile.mkdtemp(prefix='x', dir='/tmp')
shutil.which('/usr/bin/tool')
os.path.expanduser('relative/path')
pathlib.Path('/already/absolute').expanduser()
locale.getdefaultlocale(envvars='C')
T = tempfile.mkdtemp(prefix='x', dir=None)
`)
	if got, want := pythonFound(overridden, FamilyEnv), []string{"TEMP", "TMP", "TMPDIR"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("overridden stdlib env = %v, want %v", got, want)
	}
	if got := pythonSites(overridden, FamilyEnv); len(got) != 0 {
		t.Fatalf("overridden stdlib sites = %v, want none", got)
	}
	computed := scanPython(t, "import os, pathlib\nA = os.path.expanduser(where)\nB = pathlib.Path(where).expanduser()\n")
	if got := pythonSites(computed, FamilyEnv); !reflect.DeepEqual(got, []string{pyExpanduserNotLiteral, pyExpanduserNotLiteral}) {
		t.Fatalf("computed expanduser sites = %v", got)
	}
}

func TestPythonShellCommandEnvOverrideAndTilde(t *testing.T) {
	scan := scanPython(t, `import os
os.system('echo $READ $DROPPED', env={'DROPPED': '1'})
`)
	// A literal env= replaces the shell environment, so no variable is read from the application.
	if got := pythonFound(scan, FamilyEnv); len(got) != 0 {
		t.Fatalf("literal env override = %v, want none", got)
	}
	inherited := scanPython(t, `import os
environ = {}
os.system('echo $INHERITED', env={**environ, 'DROPPED': '1'})
`)
	if got, want := pythonFound(inherited, FamilyEnv), []string{"INHERITED"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("inherited env override = %v, want %v", got, want)
	}
	computedEnv := scanPython(t, `import os
os.system('echo $X', env=environ)
`)
	if got := pythonSites(computedEnv, FamilyEnv); !reflect.DeepEqual(got, []string{pyShellEnv}) {
		t.Fatalf("computed env sites = %v, want %q", got, pyShellEnv)
	}
	tilde := scanPython(t, "import os\nos.system('ls ~/x ~user')\n")
	if got, want := pythonFound(tilde, FamilyEnv), []string{"HOME"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tilde env = %v, want %v", got, want)
	}
}

func TestPythonShellNameScannerParagraphs(t *testing.T) {
	cases := map[string][]string{
		"pg_dump $DATABASE_URL":                   {"DATABASE_URL"},
		"echo ${GREETING}":                        {"GREETING"},
		"echo ${PORT:-80} ${#NAME}":               {"PORT", "NAME"},
		"echo $1 $? $$ $! $# $@ $* $0 $-":         nil,
		"echo '$QUOTED' \"$DOUBLE\"":              {"DOUBLE"},
		`echo \$ESCAPED`:                          nil,
		"X=1; echo $X $Y":                         {"Y"},
		"for f in *; do echo $f; done":            nil,
		"read -r line; echo $line":                nil,
		"echo $(date) $(echo $INNER)":             {"INNER"},
		"ls ~/x ~user":                            {"HOME"},
		"echo ${FOO:-$BAR}":                       {"FOO", "BAR"},
		"echo ${PORT:-${DEFAULT_PORT:-8080}}":     {"PORT", "DEFAULT_PORT"},
		"echo ${CACHE:+${FALLBACK}}":              {"CACHE", "FALLBACK"},
		"getopts ab OPTS; echo $OPTS":             nil,
		"select item in a b; do echo $item; done": nil,
	}
	for command, want := range cases {
		if got := pyShellScanNames(command).names; !reflect.DeepEqual(got, want) {
			t.Errorf("shell names %q = %v, want %v", command, got, want)
		}
	}
	for _, command := range []string{"echo $((COUNT + 1))", "echo %GREETING%", "echo ${!REF}"} {
		if pyShellScanNames(command).opaque == "" {
			t.Errorf("shell names %q left no opaque reason", command)
		}
	}
	if got, want := pyExpandvarsNames("$APP_HOME/config.toml", false), []string{"APP_HOME"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("expandvars = %v, want %v", got, want)
	}
	if got, want := pyExpandvarsNames("${A}/$B/$1/${C:-x}", false), []string{"A", "B"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("expandvars forms = %v, want %v", got, want)
	}
	if got := pyExpandvarsNames("%USERPROFILE%\\x", false); len(got) != 0 {
		t.Fatalf("posix percent expansion = %v, want none", got)
	}
	if got, want := pyExpandvarsNames("%USERPROFILE%\\x", true), []string{"USERPROFILE"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("windows percent expansion = %v, want %v", got, want)
	}
}
