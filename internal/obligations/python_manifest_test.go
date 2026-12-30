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

const pythonLeakyScript = "#!/usr/bin/env python3\nimport argparse, os\np = argparse.ArgumentParser()\np.add_argument(\"--leaked\")\np.parse_args()\nos.environ[\"OUTSIDE_HOME\"]\n"

func pythonManifestRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, text := range files {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func pythonManifestLedger(t *testing.T, root string) *Ledger {
	t.Helper()
	ledger, err := Build(root)
	if err != nil {
		t.Fatal(err)
	}
	return ledger
}

func pythonManifestIDs(ledger *Ledger, family Family) []string {
	var ids []string
	for _, obligation := range ledger.Obligations {
		if obligation.Family == family {
			ids = append(ids, obligation.ID)
		}
	}
	sort.Strings(ids)
	return ids
}

func pythonManifestSites(ledger *Ledger, family Family, needle string) []string {
	var out []string
	for _, unresolved := range ledger.Unresolved {
		if unresolved.Family == family && strings.Contains(unresolved.Reason, needle) {
			out = append(out, unresolved.Site+"\x00"+unresolved.Reason)
		}
	}
	return out
}

func pythonNothingLeaked(t *testing.T, ledger *Ledger) {
	t.Helper()
	for _, obligation := range ledger.Obligations {
		if strings.Contains(obligation.ID, "leaked") || strings.Contains(obligation.ID, "OUTSIDE_HOME") {
			t.Fatalf("outside script read into the ledger: %#v", obligation)
		}
	}
}

func TestPythonSetupPyScriptsAreReadAndSitesOtherwise(t *testing.T) {
	root := pythonManifestRepo(t, map[string]string{
		"setup.py":      "from setuptools import setup\nsetup(name=\"x\", packages=[\"x\"],\n      scripts=[\"bin/xtool\", \"bin/run.sh\", \"bin/gone\"])\n",
		"bin/xtool":     "#!/usr/bin/env python3\nimport sys, os\nif sys.argv[1] == \"run\":\n    print(os.environ[\"XTOOL_HOME\"])\n",
		"bin/run.sh":    "#!/bin/sh\necho \"$HOME\"\n",
		"x/__init__.py": "def lib():\n    return 1\n",
	})
	ledger := pythonManifestLedger(t, root)
	if ledger.Shape != "library" {
		t.Fatalf("shape = %q, want library", ledger.Shape)
	}
	if got, want := pythonManifestIDs(ledger, FamilyEnv), []string{"env:XTOOL_HOME"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
	want := []string{
		"setup.py:3\x00setup() `scripts` lists `bin/gone`, which is not in the repository: the command it installs is not read",
		"setup.py:3\x00setup() `scripts` lists `bin/run.sh`, which is not Python: the commands, flags and environment variables it reads are not read",
	}
	for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyEnv} {
		if got := pythonManifestSites(ledger, family, "setup()"); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s sites = %v, want %v", family, got, want)
		}
	}
}

func TestPythonSetupPyEntryPointsNameMissingModulesAndComputedValues(t *testing.T) {
	root := pythonManifestRepo(t, map[string]string{
		"setup.py":      "from setuptools import setup\nSCRIPTS = []\nsetup(\n    name=\"y\",\n    entry_points={\n        \"console_scripts\": [\"ytool=y.gone:main\", \"yok = y.cli:main\"],\n        \"gui_scripts\": SCRIPTS,\n        \"pytest11\": [\"plug = y.plugin\"],\n    },\n)\n",
		"y/__init__.py": "def lib():\n    return 1\n",
		"y/cli.py":      "import os\n\ndef main():\n    return os.getenv(\"Y_HOME\")\n",
	})
	ledger := pythonManifestLedger(t, root)
	if got, want := pythonManifestIDs(ledger, FamilyEnv), []string{"env:Y_HOME"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
	want := []string{
		"setup.py:6\x00setup() `entry_points` `console_scripts` entry `ytool` points at `y.gone:main`, whose module `y.gone` is not in the repository",
		"setup.py:7\x00setup() `entry_points` `gui_scripts` is not a list of string literals: the commands it declares are not known",
	}
	if got := pythonManifestSites(ledger, FamilyCommand, "setup()"); !reflect.DeepEqual(got, want) {
		t.Fatalf("command sites = %v, want %v", got, want)
	}
	if got := pythonManifestSites(ledger, FamilyCommand, "plug"); len(got) != 0 {
		t.Fatalf("a plugin group was treated as a command: %v", got)
	}
}

func TestPythonSetupCfgScriptsAndEntryPointsAreRead(t *testing.T) {
	root := pythonManifestRepo(t, map[string]string{
		"setup.cfg":     "[metadata]\nname = z\n\n[options]\npackages = z\nscripts =\n    bin/xtool\n    bin/tool.sh\n\n[options.entry_points]\nconsole_scripts =\n    zz = z.missing:main\n",
		"bin/xtool":     "#!/usr/bin/env python3\nimport sys, os\nif sys.argv[1] == \"run\":\n    print(os.environ[\"XTOOL_HOME\"])\n",
		"bin/tool.sh":   "#!/bin/sh\n",
		"z/__init__.py": "",
	})
	ledger := pythonManifestLedger(t, root)
	if got, want := pythonManifestIDs(ledger, FamilyEnv), []string{"env:XTOOL_HOME"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
	want := []string{
		"setup.cfg:8\x00setup.cfg `[options] scripts` lists `bin/tool.sh`, which is not Python: the commands, flags and environment variables it reads are not read",
		"setup.cfg:12\x00setup.cfg `[options.entry_points] console_scripts` entry `zz` points at `z.missing:main`, whose module `z.missing` is not in the repository",
	}
	if got := pythonManifestSites(ledger, FamilyFlag, "setup.cfg"); !reflect.DeepEqual(got, want) {
		t.Fatalf("flag sites = %v, want %v", got, want)
	}
}

func TestPythonPyprojectEntryPointsAndScriptFilesAreRead(t *testing.T) {
	root := pythonManifestRepo(t, map[string]string{
		"pyproject.toml":   "[project]\nname = \"ep\"\nversion = \"1\"\n[project.scripts]\nep = \"ep.missing_cli:main\"\n[project.entry-points.console_scripts]\nep2 = \"ep.cli2:main\"\n[project.gui-scripts]\ndemo = \"examples.demo:main\"\n[tool.setuptools]\nscript-files = [\"bin/run.sh\"]\n",
		"ep/__init__.py":   "def lib():\n    return 1\n",
		"examples/demo.py": "import os\n\ndef main():\n    return os.environ[\"DEMO_TOKEN\"]\n",
		"bin/run.sh":       "#!/bin/sh\n",
	})
	ledger := pythonManifestLedger(t, root)
	if ledger.Shape != "cli" {
		t.Fatalf("shape = %q, want cli", ledger.Shape)
	}
	if got, want := pythonManifestIDs(ledger, FamilyEnv), []string{"env:DEMO_TOKEN"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
	want := []string{
		"pyproject.toml:5\x00`[project.scripts]` entry `ep` points at `ep.missing_cli:main`, whose module `ep.missing_cli` is not in the repository",
		"pyproject.toml:7\x00`[project.entry-points.console_scripts]` entry `ep2` points at `ep.cli2:main`, whose module `ep.cli2` is not in the repository",
		"pyproject.toml:11\x00`[tool.setuptools] script-files` lists `bin/run.sh`, which is not Python: the commands, flags and environment variables it reads are not read",
	}
	if got := pythonManifestSites(ledger, FamilyEnv, "`["); !reflect.DeepEqual(got, want) {
		t.Fatalf("env sites = %v, want %v", got, want)
	}
}

func TestPythonExtensionlessShebangScriptIsReadOutsideTests(t *testing.T) {
	root := pythonManifestRepo(t, map[string]string{
		"lib.py":       "def a():\n    return 1\n",
		"tool":         "#!/usr/bin/env python3\nimport argparse\np = argparse.ArgumentParser()\np.add_argument(\"--zz\")\np.parse_args()\n",
		"tests/helper": "#!/usr/bin/env python3\nimport os\nos.environ[\"TEST_ONLY\"]\n",
		"notes":        "#!/bin/sh\n",
	})
	ledger := pythonManifestLedger(t, root)
	if got, want := pythonManifestIDs(ledger, FamilyFlag), []string{"flag:tool#--zz"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("flags = %v, want %v", got, want)
	}
	if got := pythonManifestIDs(ledger, FamilyEnv); len(got) != 0 {
		t.Fatalf("env = %v, want empty", got)
	}
}

func TestPythonPywScriptWithoutShebangIsRead(t *testing.T) {
	root := pythonManifestRepo(t, map[string]string{
		"setup.py":             "from setuptools import setup\nsetup(name=\"w\", scripts=[\"scripts/launcher.pyw\", \"scripts/notes.txt\"])\n",
		"scripts/launcher.pyw": "import os\nos.environ[\"PYW_HOME\"]\n",
		"scripts/notes.txt":    "import os\nos.environ[\"TXT_HOME\"]\n",
	})
	ledger := pythonManifestLedger(t, root)
	if got, want := pythonManifestIDs(ledger, FamilyEnv), []string{"env:PYW_HOME"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
}

func TestPythonSubPackageScriptPathsAreBroughtBackToTheRoot(t *testing.T) {
	root := pythonManifestRepo(t, map[string]string{
		"sub/setup.py":     "from setuptools import setup\nsetup(name=\"sub\",\n      scripts=[\"/usr/bin/fake\", \"../sibling/tool.py\", \"../../gone/tool\", \"bin/ok.py\"])\n",
		"sub/usr/bin/fake": "import os\nos.environ[\"FAKE_HOME\"]\n",
		"sub/bin/ok.py":    "import os\nos.environ[\"OK_HOME\"]\n",
		"sibling/tool.py":  "import os\nos.environ[\"SIBLING_HOME\"]\n",
	})
	ledger := pythonManifestLedger(t, root)
	if got, want := pythonManifestIDs(ledger, FamilyEnv), []string{"env:OK_HOME", "env:SIBLING_HOME"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
	want := []string{
		"sub/setup.py:3\x00setup() `scripts` lists `../../gone/tool`, which is outside the repository: it is not read",
		"sub/setup.py:3\x00setup() `scripts` lists `/usr/bin/fake`, which is outside the repository: it is not read",
	}
	for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyEnv} {
		if got := pythonManifestSites(ledger, family, "setup()"); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s sites = %v, want %v", family, got, want)
		}
	}
}

func TestPythonManifestScriptOutsideTheRepositoryIsNeverRead(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "repo")
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(path, text string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(parent, "outside", "bin", "pytool"), pythonLeakyScript)
	write(filepath.Join(root, "setup.py"), "from setuptools import setup\nsetup(name=\"x\", scripts=[\"../outside/bin/pytool\", \"bin/linkout\", \"bin/missing\"])\n")
	if err := os.Symlink(filepath.Join(parent, "outside", "bin", "pytool"), filepath.Join(root, "bin", "linkout")); err != nil {
		t.Fatal(err)
	}
	ledger := pythonManifestLedger(t, root)
	pythonNothingLeaked(t, ledger)
	want := []string{
		"setup.py:2\x00setup() `scripts` lists `../outside/bin/pytool`, which is outside the repository: it is not read",
		"setup.py:2\x00setup() `scripts` lists `bin/linkout`, which is outside the repository: it is not read",
		"setup.py:2\x00setup() `scripts` lists `bin/missing`, which is not in the repository: the command it installs is not read",
	}
	if got := pythonManifestSites(ledger, FamilyCommand, "setup()"); !reflect.DeepEqual(got, want) {
		t.Fatalf("sites = %v, want %v", got, want)
	}
}

func TestPythonManifestUnsupportedFormsBecomeSites(t *testing.T) {
	root := pythonManifestRepo(t, map[string]string{
		"setup.py":       "from setuptools import setup\nSCRIPTS = [\"bin/xtool\"]\nsetup(\n    name=\"x\",\n    scripts=SCRIPTS,\n    entry_points={\"console_scripts\": SCRIPTS},\n)\n",
		"setup.cfg":      "[options]\nscripts = file: scripts.txt\n\n[options.entry_points]\nconsole_scripts = attr: pkg.eps\n",
		"pyproject.toml": "[project]\nname = \"x\"\ngui-scripts = \"not a table\"\n[tool.setuptools]\nscript-files = \"bin/tool\"\n[project.entry-points.console_scripts]\nbad = 3\n",
		"bin/xtool":      "#!/usr/bin/env python3\nimport os\nos.environ[\"XTOOL_HOME\"]\n",
		"x/__init__.py":  "",
	})
	ledger := pythonManifestLedger(t, root)
	reasons := map[string]bool{}
	for _, site := range ledger.Unresolved {
		reasons[site.Reason] = true
	}
	want := []string{
		"setup() `scripts` is not a list of string literals: the scripts it installs are not known",
		"setup() `entry_points` `console_scripts` is not a list of string literals: the commands it declares are not known",
		"setup.cfg `[options] scripts` is read from `file: scripts.txt`: what it declares is not known",
		"setup.cfg `[options.entry_points] console_scripts` is read from `attr: pkg.eps`: what it declares is not known",
		"`[tool.setuptools] script-files` is not a list of strings: the scripts it installs are not known",
		"`[project.gui-scripts]` is not a table: the commands it declares are not known",
		"`[project.entry-points.console_scripts]` entry `bad` is not a string: its target is not known",
	}
	for _, reason := range want {
		if !reasons[reason] {
			t.Errorf("missing unresolved reason %q in %v", reason, reasons)
		}
	}
}

func TestPythonSetupStarArgsIsASite(t *testing.T) {
	root := pythonManifestRepo(t, map[string]string{
		"setup.py":      "from setuptools import setup\nsetup(*args, **kwargs)\n",
		"x/__init__.py": "",
	})
	ledger := pythonManifestLedger(t, root)
	want := "setup() takes *args or **kwargs: the scripts and entry points it declares are not known"
	found := false
	for _, site := range ledger.Unresolved {
		if site.Reason == want && site.Family == FamilyCommand {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing %q in %#v", want, ledger.Unresolved)
	}
}

func TestPythonManifestThatIsALinkOutsideIsNotOpened(t *testing.T) {
	parent := t.TempDir()
	outside := filepath.Join(parent, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"setup.py":       "from setuptools import setup\nsetup(name=\"o\", scripts=[\"bin/pygone\"])\n",
		"setup.cfg":      "[options]\nscripts = bin/cfggone\n",
		"pyproject.toml": "[project]\nname = \"o\"\n[project.scripts]\nleak = \"leak.cli:main\"\n[tool.setuptools]\nscript-files = [\"bin/tomlgone\"]\n",
	} {
		if err := os.WriteFile(filepath.Join(outside, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.Join(parent, "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.py"), []byte("import os\n\nos.environ[\"MAIN_HOME\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"setup.py", "setup.cfg", "pyproject.toml"} {
		if err := os.Symlink(filepath.Join(outside, name), filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	ledger := pythonManifestLedger(t, root)
	if got, want := pythonManifestIDs(ledger, FamilyEnv), []string{"env:MAIN_HOME"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
	for _, unresolved := range ledger.Unresolved {
		if strings.Contains(unresolved.Reason, "gone") || strings.Contains(unresolved.Reason, "leak") {
			t.Fatalf("a manifest outside the repository was read: %#v", unresolved)
		}
	}
	want := []string{
		"pyproject.toml:1\x00`pyproject.toml` is a link that leaves the repository: the commands it declares are not read",
		"setup.cfg:1\x00`setup.cfg` is a link that leaves the repository: the commands it declares are not read",
		"setup.py:1\x00`setup.py` is a link that leaves the repository: the commands it declares are not read",
	}
	if got := pythonManifestSites(ledger, FamilyCommand, "leaves the repository"); !reflect.DeepEqual(got, want) {
		t.Fatalf("sites = %v, want %v", got, want)
	}
}

func TestPythonSetupPyEntryPointsINIStringIsRead(t *testing.T) {
	root := pythonManifestRepo(t, map[string]string{
		"setup.py":      "from setuptools import setup\nsetup(name=\"x\", entry_points=\"\"\"\n[console_scripts]\nxtool = x.cli:main\n\"\"\")\n",
		"x/__init__.py": "def lib():\n    return 1\n",
		"x/cli.py":      "import os\n\ndef main():\n    return os.environ[\"INI_HOME\"]\n",
	})
	ledger := pythonManifestLedger(t, root)
	if got, want := pythonManifestIDs(ledger, FamilyEnv), []string{"env:INI_HOME"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
}

func TestPythonProjectEntryPointsGUIAndPoetryScriptsAreRead(t *testing.T) {
	root := pythonManifestRepo(t, map[string]string{
		"pyproject.toml": "[project]\nname = \"g\"\n[project.entry-points.gui_scripts]\ngui = \"g.gui:main\"\n[tool.poetry.scripts]\npoetry = \"g.poetry:main\"\n",
		"g/__init__.py":  "def lib():\n    return 1\n",
		"g/gui.py":       "import os\n\ndef main():\n    return os.environ[\"GUI_HOME\"]\n",
		"g/poetry.py":    "import os\n\ndef main():\n    return os.environ[\"POETRY_HOME\"]\n",
	})
	ledger := pythonManifestLedger(t, root)
	if got, want := pythonManifestIDs(ledger, FamilyEnv), []string{"env:GUI_HOME", "env:POETRY_HOME"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
}
