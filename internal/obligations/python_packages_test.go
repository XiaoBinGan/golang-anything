//go:build cgo

package obligations

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func pythonUnknownAt(scan pythonScan) []string {
	var out []string
	for _, use := range pythonUnknownPackages(scan) {
		out = append(out, use.PackageName+":"+strconv.Itoa(int(use.Line)))
	}
	return out
}

func TestPythonUnknownPackagesKeepFirstLine(t *testing.T) {
	scan := scanPython(t, `import os, sys, json
import argparse
import requests
import numpy as np
from . import local
from .sibling import thing
from mystery.sub import x
import mystery
def f():
    import otherpkg.inner
    import importlib
    importlib.import_module('plugin_pkg.cmds')
    __import__('legacy')
    importlib.import_module('.relative', __package__)
import click
import flask
import dotenv
import fire
`)
	want := []string{"legacy:13", "mystery:7", "otherpkg:10", "plugin_pkg:12"}
	if got := pythonUnknownAt(scan); !reflect.DeepEqual(got, want) {
		t.Fatalf("unknown packages = %v, want %v", got, want)
	}
}

func TestPythonPackageExclusionsFollowUpstreamLists(t *testing.T) {
	scan := scanPython(t, `import os, sys, json, pathlib, typing
import argparse, click, typer, pydantic, rest_framework, flask_restful
import flask, fastapi, starlette, aiohttp, django, quart
import requests, numpy, yaml
import docopt, tornado.web, environs
from . import local
from .sibling import thing
`)
	if got := pythonUnknownAt(scan); len(got) != 0 {
		t.Fatalf("excluded imports became unknown packages: %v", got)
	}
	unclassified := scanPython(t, `import pandas
import psycopg2
import sqlalchemy
`)
	want := []string{"pandas:1", "psycopg2:2", "sqlalchemy:3"}
	if got := pythonUnknownAt(unclassified); !reflect.DeepEqual(got, want) {
		t.Fatalf("surface-hiding packages = %v, want %v", got, want)
	}
}

func TestPythonComputedImportsAndEntryPointsAreSites(t *testing.T) {
	computed := scanPython(t, `import importlib
for name in ['a', 'b']:
    importlib.import_module('cmds.' + name)
`)
	reason := "a module is imported by a computed name; what it declares is not enumerated"
	for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyRoute, FamilyEnv} {
		if got := pythonSites(computed, family); !reflect.DeepEqual(got, []string{reason}) {
			t.Fatalf("%s sites = %v, want %q", family, got, reason)
		}
	}
	plugins := scanPython(t, `from importlib.metadata import entry_points
for ep in entry_points(group='app.commands'):
    ep.load()
`)
	want := []string{"commands may be loaded from installed plugins (entry points); they are not enumerated"}
	if got := pythonSites(plugins, FamilyCommand); !reflect.DeepEqual(got, want) {
		t.Fatalf("entry point command sites = %v, want %v", got, want)
	}
	if got := pythonSites(plugins, FamilyFlag); !reflect.DeepEqual(got, want) {
		t.Fatalf("entry point flag sites = %v, want %v", got, want)
	}
}

func TestPythonUnknownPackagesBecomeEvidenceSites(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, text string) {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("mylib/__init__.py", "VALUE = 1\n")
	write("nsdir/tool.py", "def tool():\n    return 1\n")
	write("solo.py", "def solo():\n    return 1\n")
	write("a.py", `import os
import mylib
import nsdir.tool
import solo
import mystery_pkg.sub
import requests
from mystery_pkg import cmd
`)
	write("b.py", `import mystery_pkg
import mystery_pkg.sub
`)

	ledger, err := Build(dir)
	if err != nil {
		t.Fatal(err)
	}
	type unresolvedSite struct {
		family string
		site   string
		reason string
	}
	var got []unresolvedSite
	for _, u := range ledger.Unresolved {
		switch u.Family {
		case FamilyCommand, FamilyFlag, FamilyRoute, FamilyEnv:
			if strings.Contains(u.Reason, "is not one rust-anything knows") {
				got = append(got, unresolvedSite{string(u.Family), u.Site, u.Reason})
			}
		}
	}
	sort.Slice(got, func(i, j int) bool { return got[i].family < got[j].family })
	reason := pythonUnknownPackageReason("mystery_pkg", 2)
	want := []unresolvedSite{
		{"command", "a.py:5", reason},
		{"env", "a.py:5", reason},
		{"flag", "a.py:5", reason},
		{"route", "a.py:5", reason},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unknown package evidence = %#v, want %#v", got, want)
	}
	for _, r := range ledger.Families {
		switch r.Family {
		case FamilyCommand, FamilyFlag, FamilyRoute, FamilyEnv:
			if !r.Completeness.IsOpen() {
				t.Errorf("%s completeness = %s, want open after an unknown package site", r.Family, r.Completeness)
			}
		}
	}
}
