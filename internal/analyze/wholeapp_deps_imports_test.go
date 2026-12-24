package analyze

import (
	"reflect"
	"strings"
	"testing"
)

func wholeAppDependenciesByName(plan *WholeApp) map[string]Dependency {
	out := map[string]Dependency{}
	for _, dep := range plan.Dependencies {
		out[dep.Name] = dep
	}
	return out
}

func TestPlanWholeAppScansNonTSSourceImports(t *testing.T) {
	t.Run("go", func(t *testing.T) {
		root := t.TempDir()
		writeWholeAppFile(t, root, "go.mod", `module example.com/demo

go 1.24

require github.com/acme/widget v1.2.3
`)
		writeWholeAppFile(t, root, "cmd/app/main.go", `package main

import (
	"C"
	"fmt"
	"example.com/demo/internal/core"
	"github.com/acme/widget"
	alias "github.com/acme/widget/sub"
	_ "github.com/acme/blank"
)

// import "github.com/acme/commented"
var text = `+"`"+`import "github.com/acme/stringfaker"`+"`"+`

func main() {
	fmt.Println(alias.Name, text)
}
`)
		plan := PlanWholeApp(root, &Report{
			Root: root, Language: "go",
			Units: []Unit{{ID: "cmd/app/main.go", Files: []string{"cmd/app/main.go"}, Status: "ready"}},
		})
		got := wholeAppDependencyNames(plan)
		want := []string{
			"github.com/acme/blank", "github.com/acme/widget", "github.com/acme/widget/sub",
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("dependencies = %v, want %v\nfull: %+v", got, want, plan.Dependencies)
		}
		deps := wholeAppDependenciesByName(plan)
		if widget := deps["github.com/acme/widget"]; !widget.Declared || widget.UsedBy != 1 {
			t.Errorf("widget dependency = %+v", widget)
		}
		for _, name := range got {
			dep := deps[name]
			if dep.UsedBy != 1 || dep.Fit != "unknown" || dep.Crates != "" {
				t.Errorf("imported Go dependency = %+v", dep)
			}
		}
	})

	t.Run("python", func(t *testing.T) {
		root := t.TempDir()
		writeWholeAppFile(t, root, "pyproject.toml", `[project]
name = "demo"
dependencies = ["requests>=2", "My_Pkg==1"]
`)
		writeWholeAppFile(t, root, "app.py", `import os, requests as r
import my_pkg.sub
from flask import Flask
from . import local
from __future__ import annotations
import localmod
import localpkg
# import ghostlib
text = """import stringghost
from also_ghost import x
"""
`)
		writeWholeAppFile(t, root, "helper.py", `import requests
import yaml
`)
		writeWholeAppFile(t, root, "localmod.py", "VALUE = 1\n")
		writeWholeAppFile(t, root, "localpkg/__init__.py", "VALUE = 1\n")
		plan := PlanWholeApp(root, &Report{
			Root: root, Language: "python",
			Units: []Unit{
				{ID: "app.py", Files: []string{"app.py"}, Status: "ready"},
				{ID: "helper.py", Files: []string{"helper.py"}, Status: "ready"},
			},
		})
		got := wholeAppDependencyNames(plan)
		want := []string{"requests", "flask", "my-pkg", "yaml"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("dependencies = %v, want %v\nfull: %+v", got, want, plan.Dependencies)
		}
		deps := wholeAppDependenciesByName(plan)
		if requests := deps["requests"]; !requests.Declared || requests.UsedBy != 2 {
			t.Errorf("requests dependency = %+v", requests)
		}
		if mypkg := deps["my-pkg"]; !mypkg.Declared || mypkg.UsedBy != 1 ||
			!reflect.DeepEqual(mypkg.Names, []string{"my-pkg"}) {
			t.Errorf("normalized my-pkg dependency = %+v", mypkg)
		}
		if flask := deps["flask"]; flask.Declared || flask.UsedBy != 1 {
			t.Errorf("flask dependency = %+v", flask)
		}
		for _, absent := range []string{
			"os", "__future__", "local", "localmod", "localpkg", "ghostlib",
			"stringghost", "also-ghost", "x",
		} {
			if dep, ok := deps[absent]; ok {
				t.Errorf("stdlib, local or decoy import %q was reported: %+v", absent, dep)
			}
		}
	})

	t.Run("ruby", func(t *testing.T) {
		root := t.TempDir()
		writeWholeAppFile(t, root, "Gemfile", `source "https://rubygems.org"
gem "rack"
gem "faraday"
`)
		writeWholeAppFile(t, root, "lib/app.rb", `require "json"
require "rack"
require "rack/test"
require 'faraday'
require_relative './local'
require "mylib/helper"
require "ghost" if false
# require "commented"
puts 'require "stringdecoy"'
pattern = /require "regexdecoy"/
`)
		writeWholeAppFile(t, root, "lib/mylib/helper.rb", "VALUE = 1\n")
		writeWholeAppFile(t, root, "lib/local.rb", "VALUE = 1\n")
		plan := PlanWholeApp(root, &Report{
			Root: root, Language: "ruby",
			Units: []Unit{{ID: "lib/app.rb", Files: []string{"lib/app.rb"}, Status: "ready"}},
		})
		got := wholeAppDependencyNames(plan)
		want := []string{"faraday", "ghost", "rack"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("dependencies = %v, want %v\nfull: %+v", got, want, plan.Dependencies)
		}
		deps := wholeAppDependenciesByName(plan)
		if rack := deps["rack"]; !rack.Declared || rack.UsedBy != 1 {
			t.Errorf("rack dependency = %+v", rack)
		}
		if faraday := deps["faraday"]; !faraday.Declared || faraday.UsedBy != 1 {
			t.Errorf("faraday dependency = %+v", faraday)
		}
		for _, absent := range []string{"json", "local", "mylib", "commented", "stringdecoy", "regexdecoy"} {
			if dep, ok := deps[absent]; ok {
				t.Errorf("stdlib, local or decoy import %q was reported: %+v", absent, dep)
			}
		}
	})

	t.Run("php", func(t *testing.T) {
		root := t.TempDir()
		writeWholeAppFile(t, root, "composer.json", `{
  "require": {
    "monolog/monolog": "^3",
    "symfony/yaml": "^6",
    "guzzlehttp/guzzle": "^7",
    "psr/log": "^3"
  },
  "autoload": {"psr-4": {"App\\": "src/"}}
}`)
		writeWholeAppFile(t, root, "src/App.php", `<?php
namespace App;

use Monolog\Logger as Log;
use Symfony\Component\Yaml\Yaml;
use GuzzleHttp\Client;
use Psr\Log\LoggerInterface;
use App\LocalThing;
use DateTime;
use Vendor\Library\{One, Two as Alias, function helpers\trim_value};
use function Other\helper;

// use Commented\Lib;
$s = "use String\Lib;";
$fn = function() use ($x) { return $x; };
class C { use SomeTrait; }
`)
		plan := PlanWholeApp(root, &Report{
			Root: root, Language: "php",
			Units: []Unit{{ID: "src/App.php", Files: []string{"src/App.php"}, Status: "ready"}},
		})
		got := wholeAppDependencyNames(plan)
		want := []string{
			"Other", "Vendor",
			"guzzlehttp/guzzle", "monolog/monolog", "psr/log", "symfony/yaml",
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("dependencies = %v, want %v\nfull: %+v", got, want, plan.Dependencies)
		}
		deps := wholeAppDependenciesByName(plan)
		for _, name := range want[2:] {
			if dep := deps[name]; !dep.Declared || dep.UsedBy != 1 {
				t.Errorf("declared PHP dependency = %+v", dep)
			}
		}
		for _, absent := range []string{
			"App", "DateTime", "Commented", "String", "SomeTrait", "Vendor\\Library\\One",
		} {
			if dep, ok := deps[absent]; ok {
				t.Errorf("global, local or decoy import %q was reported: %+v", absent, dep)
			}
		}
	})

	t.Run("java", func(t *testing.T) {
		root := t.TempDir()
		writeWholeAppFile(t, root, "src/main/java/com/example/App.java", `package com.example;

import com.acme.client.Client;
import com.acme.client.*;
import static com.acme.util.Strings.join;
import java.util.List;
import javax.annotation.Nullable;
import org.slf4j.Logger;
import com.example.LocalThing;

// import com.comment.Hidden;
/* import com.block.Hidden; */
class App {
    String s = "import com.stringfaker.Lib;";
    String t = """
        import com.textblock.Hidden;
        """;
}
`)
		writeWholeAppFile(t, root, "src/main/java/com/example/LocalThing.java", `package com.example;

class LocalThing {}
`)
		plan := PlanWholeApp(root, &Report{
			Root: root, Language: "java",
			Units: []Unit{{
				ID:    "src/main/java/com/example/App.java",
				Files: []string{"src/main/java/com/example/App.java"}, Status: "ready",
			}},
		})
		got := wholeAppDependencyNames(plan)
		want := []string{"com.acme", "org.slf4j"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("dependencies = %v, want %v\nfull: %+v", got, want, plan.Dependencies)
		}
		for _, dep := range plan.Dependencies {
			if dep.UsedBy != 1 || dep.Declared || dep.Fit != "unknown" {
				t.Errorf("imported Java dependency = %+v", dep)
			}
		}
		for _, absent := range []string{
			"com.example", "java", "javax", "com.comment", "com.block",
			"com.stringfaker", "com.textblock",
		} {
			if dep, ok := wholeAppDependenciesByName(plan)[absent]; ok {
				t.Errorf("local, stdlib or decoy import %q was reported: %+v", absent, dep)
			}
		}
	})
}

func TestWholeAppPHPLocalSourceWithoutAutoloadIsIgnored(t *testing.T) {
	root := t.TempDir()
	writeWholeAppFile(t, root, "src/App.php", "<?php\nuse App\\LocalThing;\nuse Vendor\\Thing;\n")
	writeWholeAppFile(t, root, "src/LocalThing.php", "<?php\nnamespace App;\nclass LocalThing {}\n")
	plan := PlanWholeApp(root, &Report{
		Root: root, Language: "php",
		Units: []Unit{{ID: "src/App.php", Files: []string{"src/App.php"}, Status: "ready"}},
	})
	if got, want := wholeAppDependencyNames(plan), []string{"Vendor"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("dependencies = %v, want %v\nfull: %+v", got, want, plan.Dependencies)
	}
}

func TestWholeAppSourceImportScannersIgnoreNonImportUse(t *testing.T) {
	if got := wholeAppPythonImportSpecs("def f():\n    import value\n    return value\n"); !reflect.DeepEqual(got, []string{"value"}) {
		t.Errorf("nested Python import = %v", got)
	}
	if got := wholeAppRubyImportSpecs("object.require 'receiver'\n%q{require 'percent'}\nrequire 'real'\n"); !reflect.DeepEqual(got, []string{"real"}) {
		t.Errorf("Ruby imports = %v", got)
	}
	if got := wholeAppPHPImportSpecs("<?php\nfunction f() { $x = function() use ($y) { return $y; }; }\nclass C { use TraitName; }\nuse Real\\Thing;\n"); !reflect.DeepEqual(got, []string{`Real\Thing`}) {
		t.Errorf("PHP imports = %v", got)
	}
}

func TestWholeAppPHPPackageMapping(t *testing.T) {
	for spec, want := range map[string]string{
		`Symfony\Component\Yaml\Yaml`:      "symfony/yaml",
		`Symfony\Component\HttpFoundation`: "symfony/http-foundation",
		`Psr\Log\LoggerInterface`:          "psr/log",
		`Vendor\Library\Thing`:             "Vendor",
	} {
		if got := wholeAppPHPPackageOf(spec); got != want {
			t.Errorf("packageOf(%q) = %q, want %q", spec, got, want)
		}
	}
}

func TestWholeAppImportDecisionsCountEachUnitOnce(t *testing.T) {
	root := t.TempDir()
	writeWholeAppFile(t, root, "a.py", strings.Join([]string{
		`import requests`,
		`from requests import Session`,
		`def get(): return requests, Session`,
	}, "\n")+"\n")
	writeWholeAppFile(t, root, "b.py", "import requests\n")
	plan := PlanWholeApp(root, &Report{
		Root: root, Language: "python",
		Units: []Unit{
			{ID: "a.py", Files: []string{"a.py"}, Status: "ready"},
			{ID: "b.py", Files: []string{"b.py"}, Status: "ready"},
		},
	})
	if len(plan.Dependencies) != 1 || plan.Dependencies[0].UsedBy != 2 {
		t.Fatalf("dependencies = %+v, want one row used by two units", plan.Dependencies)
	}
	var question string
	for _, decision := range plan.Decisions {
		if decision.Topic == "dependency requests" {
			question = decision.Question
		}
	}
	if !strings.Contains(question, "used by 2 units") {
		t.Fatalf("dependency decision question = %q", question)
	}
}

func TestPlanWholeAppScansKotlinAndCSharpImports(t *testing.T) {
	t.Run("kotlin", func(t *testing.T) {
		root := t.TempDir()
		writeWholeAppFile(t, root, "build.gradle.kts", `dependencies {
    implementation("com.google.code.gson:gson:2.11.0")
}
`)
		writeWholeAppFile(t, root, "src/main/kotlin/com/example/app/App.kt", `package com.example.app

import com.google.gson.Gson
import com.google.gson.*
import com.example.local.LocalThing
import java.util.List
import kotlin.collections.List
import kotlinx.coroutines.Dispatchers
import com.acme.client.Client as C
import com.acme.client.*
// import com.comment.Hidden
val text = "import com.stringfaker.Lib"
`)
		writeWholeAppFile(t, root, "src/main/kotlin/com/example/local/Local.kt", `package com.example.local

class LocalThing
`)
		plan := PlanWholeApp(root, &Report{
			Root: root, Language: "kotlin",
			Units: []Unit{{ID: "src/main/kotlin/com/example/app/App.kt", Files: []string{"src/main/kotlin/com/example/app/App.kt"}, Status: "ready"}},
		})
		got := wholeAppDependencyNames(plan)
		want := []string{"com.acme", "com.google", "kotlinx.coroutines", "com.google.code.gson:gson"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("dependencies = %v, want %v\nfull: %+v", got, want, plan.Dependencies)
		}
		for _, dep := range plan.Dependencies {
			if dep.Name == "com.google.code.gson:gson" {
				if !dep.Declared || dep.UsedBy != 0 {
					t.Errorf("declared Gradle dependency = %+v", dep)
				}
				continue
			}
			if dep.UsedBy != 1 || dep.Fit != "unknown" || dep.Declared {
				t.Errorf("imported Kotlin dependency = %+v", dep)
			}
		}
		for _, absent := range []string{
			"java", "kotlin", "com.example", "com.example.local", "kotlinx",
			"com.comment", "com.stringfaker",
		} {
			if dep, ok := wholeAppDependenciesByName(plan)[absent]; ok {
				t.Errorf("stdlib, local or decoy import %q was reported: %+v", absent, dep)
			}
		}
	})

	t.Run("csharp", func(t *testing.T) {
		root := t.TempDir()
		writeWholeAppFile(t, root, "App.csproj", `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup><OutputType>Exe</OutputType></PropertyGroup>
  <ItemGroup>
    <PackageReference Include='Newtonsoft.Json' Version="13.0.3" />
    <PackageReference Include="Microsoft.Extensions.Logging" Version="8.0.0" />
    <PackageReference Include="Serilog" Version="3.0.0" PrivateAssets="all" />
    <PackageReference Include="Microsoft.SourceLink.GitHub" Version="8.0.0" />
  </ItemGroup>
</Project>
`)
		writeWholeAppFile(t, root, "Tests/Tests.csproj", `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup><IsTestProject>true</IsTestProject></PropertyGroup>
  <ItemGroup>
    <PackageReference Include="xunit" Version="2.0.0" />
    <PackageReference Include="Bogus" Version="35.0.0" />
  </ItemGroup>
</Project>
`)
		writeWholeAppFile(t, root, "src/App.cs", `using System;
using System.Text.Json;
using System.Collections.Generic;
using Newtonsoft.Json;
using Newtonsoft.Json.Linq;
using Microsoft.Extensions.Logging;
using Acme.Tools;
using static System.Math;
using J = Newtonsoft.Json.JsonConvert;
using Local = Acme.Tools.Helper;

// using Commented.Lib;
namespace Acme.App
{
    class App
    {
        string text = "using StringFake.Lib;";
    }
}
`)
		writeWholeAppFile(t, root, "src/Helper.cs", `namespace Acme.Tools
{
    class Helper {}
}
`)
		plan := PlanWholeApp(root, &Report{
			Root: root, Language: "csharp",
			Units: []Unit{{ID: "src/App.cs", Files: []string{"src/App.cs"}, Status: "ready"}},
		})
		got := wholeAppDependencyNames(plan)
		want := []string{"Microsoft.Extensions", "Newtonsoft.Json", "Microsoft.Extensions.Logging"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("dependencies = %v, want %v\nfull: %+v", got, want, plan.Dependencies)
		}
		deps := wholeAppDependenciesByName(plan)
		if json := deps["Newtonsoft.Json"]; !json.Declared || json.UsedBy != 1 || json.Fit != "unknown" {
			t.Errorf("Newtonsoft.Json dependency = %+v", json)
		}
		if ext := deps["Microsoft.Extensions"]; ext.Declared || ext.UsedBy != 1 {
			t.Errorf("Microsoft.Extensions dependency = %+v", ext)
		}
		if logging := deps["Microsoft.Extensions.Logging"]; !logging.Declared || logging.UsedBy != 0 {
			t.Errorf("declared Microsoft.Extensions.Logging dependency = %+v", logging)
		}
		for _, absent := range []string{
			"System", "Acme", "Acme.Tools", "Acme.App", "Commented",
			"StringFake", "Serilog", "Bogus", "xunit", "Microsoft.SourceLink",
		} {
			if dep, ok := deps[absent]; ok {
				t.Errorf("platform, local, test or decoy import %q was reported: %+v", absent, dep)
			}
		}
	})
}
