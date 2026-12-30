package analyze

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func wholeAppDependencyNames(plan *WholeApp) []string {
	out := make([]string, len(plan.Dependencies))
	for i, dep := range plan.Dependencies {
		out[i] = dep.Name
	}
	return out
}

func TestPlanWholeAppReadsPythonScriptManifests(t *testing.T) {
	root := t.TempDir()
	writeWholeAppFile(t, root, "pyproject.toml", `[project]
name = "demo"

[project.scripts]
demo = "demo.cli:main"
# commented = "demo.commented:main"

[project.gui-scripts]
demo-gui = "demo.gui:main"

[tool.poetry.scripts]
old = { reference = "old.cli:main", type = "console" }
older = { callable = "older.cli:main" }
empty = { type = "console" }
`)
	plan := PlanWholeApp(root, &Report{Root: root, Language: "python"})
	got := wholeAppEntryKinds(plan.EntryPoints)
	want := []string{"cli:demo.cli:main", "cli:old.cli:main", "cli:older.cli:main", "cli:", "cli:demo.gui:main"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %v, want %v\nfull: %+v", got, want, plan.EntryPoints)
	}
	wantNames := []string{"demo", "old", "older", "empty", "demo-gui"}
	for i, entry := range plan.EntryPoints {
		if entry.Name != wantNames[i] || entry.Kind != WholeAppCLI {
			t.Errorf("entry %d = %+v, want name %q", i, entry, wantNames[i])
		}
	}
	if plan.EntryPoints[0].Evidence != "pyproject.toml scripts" ||
		plan.EntryPoints[1].Evidence != "pyproject.toml scripts" ||
		plan.EntryPoints[4].Evidence != "pyproject.toml gui-scripts" {
		t.Errorf("evidence = %+v", plan.EntryPoints)
	}
	if plan.Shape != WholeAppCLI {
		t.Errorf("shape = %q, want cli", plan.Shape)
	}
}

func TestPlanWholeAppReadsRubyGemspecExecutables(t *testing.T) {
	t.Run("array with bindir", func(t *testing.T) {
		root := t.TempDir()
		writeWholeAppFile(t, root, "demo.gemspec", `Gem::Specification.new do |spec|
  spec.bindir = "exe/"
  spec.executables = ["demo", "demo-admin".freeze]
end
`)
		plan := PlanWholeApp(root, &Report{Root: root, Language: "ruby"})
		got := wholeAppEntryKinds(plan.EntryPoints)
		want := []string{"cli:exe/demo", "cli:exe/demo-admin"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("entries = %v, want %v", got, want)
		}
		if plan.EntryPoints[1].Name != "demo-admin" || plan.EntryPoints[0].Evidence != "gemspec `executables`" {
			t.Errorf("entries = %+v", plan.EntryPoints)
		}
	})
	t.Run("word list defaults to bin", func(t *testing.T) {
		root := t.TempDir()
		writeWholeAppFile(t, root, "demo.gemspec", "Gem::Specification.new do |s|\n  s.executables = %w[demo tool]\nend\n")
		plan := PlanWholeApp(root, &Report{Root: root, Language: "ruby"})
		if got, want := wholeAppEntryKinds(plan.EntryPoints), []string{"cli:bin/demo", "cli:bin/tool"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("entries = %v, want %v", got, want)
		}
	})
	t.Run("commented executables are ignored", func(t *testing.T) {
		root := t.TempDir()
		writeWholeAppFile(t, root, "demo.gemspec", "# spec.executables = ['ghost']\nGem::Specification.new do |spec|\nend\n")
		plan := PlanWholeApp(root, &Report{Root: root, Language: "ruby"})
		for _, entry := range plan.EntryPoints {
			if entry.Kind == WholeAppCLI {
				t.Errorf("commented gemspec produced %+v", entry)
			}
		}
	})
}

func TestPlanWholeAppDeclaredDependenciesForRootManifests(t *testing.T) {
	tests := []struct {
		name     string
		language string
		files    map[string]string
		want     []string
	}{
		{
			name: "python pyproject poetry and requirements includes", language: "python",
			files: map[string]string{
				"pyproject.toml": `[project]
name = "demo"
dependencies = [
  "Requests>=2.0; python_version > '3'",
  "My_Pkg[extra]==1.0", # comment
  "git+https://example.invalid/repo.git",
]
[tool.poetry.dependencies]
python = "^3.11"
Flask = "^3"
requests = "^2"
`,
				"requirements.txt": "\ufeff-r extra.txt\r\nhttpx>=0.25 # comment\r\n./vendor/local.whl\r\n-e git+https://example.invalid/e.git#egg=e\r\n",
				"extra.txt":        "click==8\n-r requirements.txt\n",
			},
			want: []string{"click", "flask", "httpx", "my-pkg", "requests"},
		},
		{
			name: "ruby Gemfile groups and gemspec", language: "ruby",
			files: map[string]string{
				"Gemfile": `source "https://rubygems.org"
gem "rack", "~> 3"
gem 'json'
group :development, :test do
  gem "rspec"
end
gem "faraday", group: :test
group :production do
  gem "puma"
end
`,
				"demo.gemspec": `Gem::Specification.new do |spec|
  spec.add_dependency "rack", ">= 2"
  spec.add_runtime_dependency "sidekiq"
  spec.add_development_dependency "rubocop"
end
`,
			},
			want: []string{"json", "puma", "rack", "sidekiq"},
		},
		{
			name: "php composer requirements", language: "php",
			files: map[string]string{
				"composer.json": `{
  "require": {
    "php": ">=8.1",
    "ext-json": "*",
    "lib-curl": "*",
    "monolog/monolog": "^3",
    "symfony/console": "^6"
  },
  "require-dev": {"phpunit/phpunit": "^10"}
}`,
			},
			want: []string{"monolog/monolog", "symfony/console"},
		},
		{
			name: "java pom and gradle", language: "java",
			files: map[string]string{
				"pom.xml": `<project>
  <artifactId>demo</artifactId>
  <dependencies>
    <dependency><groupId>com.example</groupId><artifactId>core</artifactId><scope>compile</scope></dependency>
    <dependency><groupId>com.example</groupId><artifactId>test-only</artifactId><scope>test</scope></dependency>
    <!-- <dependency><groupId>com.example</groupId><artifactId>commented</artifactId></dependency> -->
  </dependencies>
  <dependencyManagement><dependencies>
    <dependency><groupId>com.example</groupId><artifactId>managed</artifactId></dependency>
  </dependencies></dependencyManagement>
  <build><plugins><plugin><dependencies>
    <dependency><groupId>com.example</groupId><artifactId>plugin-dep</artifactId></dependency>
  </dependencies></plugin></plugins></build>
</project>
`,
				"build.gradle": `dependencies {
  implementation 'org.slf4j:slf4j-api:2.0.9'
  api("com.google.guava:guava:33.0.0-jre")
  runtimeOnly(group: 'com.fasterxml.jackson.core', name: 'jackson-databind', version: '2.17.0')
  testImplementation 'junit:junit:4.13'
  // implementation 'commented:out:1'
  /* implementation 'block:out:1' */
  constraints {
    implementation 'org.constraint:only:1'
  }
}
`,
			},
			want: []string{"com.example:core", "com.fasterxml.jackson.core:jackson-databind", "com.google.guava:guava", "org.slf4j:slf4j-api"},
		},
		{
			name: "go direct requires", language: "go",
			files: map[string]string{
				"go.mod": `module example.com/demo
go 1.24
require (
	example.com/direct v1.0.0
	example.com/indirect v1.0.0 // indirect
	example.com/semicolon v1.0.0 // indirect; pinned
	"example.com/quoted" v1.0.0
)
require example.com/single v1.0.0
require (
	example.com/indirect2 v1.0.0 // indirect, pinned
)
`,
			},
			want: []string{"example.com/direct", "example.com/indirect2", "example.com/quoted", "example.com/single"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for rel, body := range tc.files {
				writeWholeAppFile(t, root, rel, body)
			}
			plan := PlanWholeApp(root, &Report{Root: root, Language: tc.language})
			if got := wholeAppDependencyNames(plan); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("dependencies = %v, want %v\nfull: %+v", got, tc.want, plan.Dependencies)
			}
			for _, dep := range plan.Dependencies {
				if !dep.Declared || dep.UsedBy != 0 || dep.Fit != "unknown" || dep.Crates != "" {
					t.Errorf("bounded manifest-only row = %+v, want declared unknown with no unit users", dep)
				}
			}
			for _, decision := range plan.Decisions {
				if strings.HasPrefix(decision.Topic, "dependency ") &&
					(!strings.Contains(decision.Question, "declared, no unit imports it") ||
						!strings.Contains(decision.Recommendation, "go/research/")) {
					t.Errorf("dependency decision = %+v", decision)
				}
			}
		})
	}
}

func TestWholeAppManifestReadersDoNotInventDependencies(t *testing.T) {
	root := t.TempDir()
	writeWholeAppFile(t, root, "pyproject.toml", "[project]\ndependencies = [\"local-only\"]\n")
	writeWholeAppFile(t, root, "requirements.txt", "-r ../outside.txt\n")
	writeWholeAppFile(t, root, "demo.gemspec", "Gem::Specification.new do |s|\n  s.add_development_dependency 'rspec'\nend\n")
	writeWholeAppFile(t, root, "composer.json", `{"require": {"php": ">=8", "ext-json": "*", "only/a": "^1"}, "require-dev": {"dev/only": "^1"}}`)
	writeWholeAppFile(t, root, "pom.xml", `<project><dependencies>
  <dependency><groupId>g</groupId><artifactId>a</artifactId><scope>test</scope></dependency>
</dependencies></project>`)
	plan := PlanWholeApp(root, &Report{Root: root, Language: "python+ruby+php+java"})
	want := []string{"local-only", "only/a"}
	if got := wholeAppDependencyNames(plan); !reflect.DeepEqual(got, want) {
		t.Fatalf("dependencies = %v, want %v\nfull: %+v", got, want, plan.Dependencies)
	}
}

func TestWholeAppDependencyGroupKeepsDeclaredSpelling(t *testing.T) {
	root := t.TempDir()
	writeWholeAppFile(t, root, "package.json", `{"dependencies": {"yaml": "^2"}}`)
	writeWholeAppFile(t, root, "a.ts", "import yaml from 'js-yaml'\nexport const value = yaml\n")
	plan := PlanWholeApp(root, &Report{
		Root: root, Language: "typescript",
		Units: []Unit{{ID: "a.ts", Files: []string{"a.ts"}, Status: "ready"}},
	})
	if len(plan.Dependencies) != 1 {
		t.Fatalf("dependencies = %+v, want one grouped row", plan.Dependencies)
	}
	dep := plan.Dependencies[0]
	if dep.Name != "yaml" || !reflect.DeepEqual(dep.Names, []string{"js-yaml", "yaml"}) || !dep.Declared || dep.UsedBy != 1 {
		t.Fatalf("grouped dependency = %+v, want the manifest spelling yaml with both names", dep)
	}
}

func TestWholeAppPythonRequirementsRejectParentTraversalAndKeepSiblings(t *testing.T) {
	outer := t.TempDir()
	repo := filepath.Join(outer, "repo")
	writeWholeAppFile(t, outer, "secret.txt", "leaked-pkg==1.0\n")
	writeWholeAppFile(t, repo, "requirements.txt", "-r ../secret.txt\nrequests==2.31.0\n")
	writeWholeAppFile(t, repo, "app.py", "import requests\n")
	plan := PlanWholeApp(repo, &Report{Root: repo, Language: "python"})
	got := wholeAppDependencyNames(plan)
	if !reflect.DeepEqual(got, []string{"requests"}) {
		t.Fatalf("dependencies = %v, want only the in-repo requirement (parent traversal must stay out)", got)
	}
}
