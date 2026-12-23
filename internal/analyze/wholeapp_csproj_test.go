package analyze

import (
	"reflect"
	"testing"
)

func TestWholeAppCsprojOutputTypeIgnoresCommentsAndAcceptsConditions(t *testing.T) {
	cases := []struct {
		name    string
		project string
		want    []string
	}{
		{
			name:    "uppercase exe",
			project: `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><OutputType>Exe</OutputType></PropertyGroup></Project>`,
			want:    []string{"cli"},
		},
		{
			name:    "lowercase exe",
			project: `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><OutputType>exe</OutputType></PropertyGroup></Project>`,
			want:    []string{"cli"},
		},
		{
			name:    "exe with surrounding spaces",
			project: `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><OutputType> EXE </OutputType></PropertyGroup></Project>`,
			want:    []string{"cli"},
		},
		{
			name:    "commented out exe",
			project: `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><!-- <OutputType>Exe</OutputType> --></PropertyGroup></Project>`,
		},
		{
			name:    "library output",
			project: `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><OutputType>Library</OutputType></PropertyGroup></Project>`,
		},
		{
			name:    "commented out web sdk",
			project: `<Project Sdk="Microsoft.NET.Sdk"><!-- Microsoft.NET.Sdk.Web --></Project>`,
		},
		{
			name:    "web sdk",
			project: `<Project Sdk="Microsoft.NET.Sdk.Web"></Project>`,
			want:    []string{"server"},
		},
		{
			name:    "web sdk with version",
			project: `<Project Sdk="Microsoft.NET.Sdk.Web/8.0.100"></Project>`,
			want:    []string{"server"},
		},
		{
			name:    "WebAssembly is not web",
			project: `<Project Sdk="Microsoft.NET.Sdk.WebAssembly"></Project>`,
		},
		{
			name:    "worker sdk",
			project: `<Project Sdk="Microsoft.NET.Sdk.Worker"></Project>`,
			want:    []string{"cli"},
		},
		{
			name:    "sdk named by element",
			project: `<Project><Sdk Name="Microsoft.NET.Sdk.Web" /></Project>`,
			want:    []string{"server"},
		},
		{
			name:    "condition on output type",
			project: `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><OutputType Condition="'$(TargetFramework)' == 'net8.0'">Exe</OutputType></PropertyGroup></Project>`,
			want:    []string{"cli"},
		},
		{
			name:    "condition mentioning exe but library output",
			project: `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><OutputType Condition="'$(X)' == 'Exe'">Library</OutputType></PropertyGroup></Project>`,
		},
		{
			name:    "output type-like element name",
			project: `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><OutputTypeName>Exe</OutputTypeName></PropertyGroup></Project>`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeWholeAppFile(t, root, "App.csproj", tc.project)
			got := csprojManifestEntries(root)
			kinds := make([]string, len(got))
			for i, entry := range got {
				kinds[i] = entry.Kind
			}
			if len(kinds) != len(tc.want) || (len(kinds) > 0 && !reflect.DeepEqual(kinds, tc.want)) {
				t.Fatalf("kinds = %v, want %v (entries: %+v)", kinds, tc.want, got)
			}
		})
	}
}

func TestPlanWholeAppReadsNestedCsprojEntriesAndSkipsBuildDirs(t *testing.T) {
	root := t.TempDir()
	writeWholeAppFile(t, root, "src/Jobs/Jobs.csproj", `<Project Sdk="Microsoft.NET.Sdk.Worker"></Project>`)
	writeWholeAppFile(t, root, "src/Web/Web.csproj", `<Project Sdk="Microsoft.NET.Sdk.Web"></Project>`)
	writeWholeAppFile(t, root, "Tools/Tools.csproj", `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><OutputType Condition="'$(X)' == 'Exe'">Exe</OutputType></PropertyGroup></Project>`)
	writeWholeAppFile(t, root, "Lib/Lib.csproj", `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><OutputType>Library</OutputType></PropertyGroup></Project>`)
	writeWholeAppFile(t, root, "Browser/Browser.csproj", `<Project Sdk="Microsoft.NET.Sdk.WebAssembly"></Project>`)
	writeWholeAppFile(t, root, "obj/Ignored.csproj", `<Project Sdk="Microsoft.NET.Sdk.Web"></Project>`)
	writeWholeAppFile(t, root, "bin/Ignored.csproj", `<Project Sdk="Microsoft.NET.Sdk.Web"></Project>`)
	writeWholeAppFile(t, root, "node_modules/Ignored.csproj", `<Project Sdk="Microsoft.NET.Sdk.Web"></Project>`)

	plan := PlanWholeApp(root, &Report{Root: root, Language: "csharp"})
	if plan.Shape != WholeAppServer {
		t.Fatalf("shape = %q, want server: %+v", plan.Shape, plan.EntryPoints)
	}
	want := []string{"cli:Tools", "cli:src/Jobs", "server:src/Web"}
	if got := wholeAppEntryKinds(plan.EntryPoints); !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %v, want %v", got, want)
	}
	wantNames := []string{"Tools", "Jobs", "Web"}
	for i, entry := range plan.EntryPoints {
		if entry.Name != wantNames[i] {
			t.Errorf("entry %d name = %q, want %q", i, entry.Name, wantNames[i])
		}
	}
	if got := plan.EntryPoints[0].Evidence; got != "`Tools/Tools.csproj` builds an executable" {
		t.Errorf("exe evidence = %q", got)
	}
	if got := plan.EntryPoints[1].Evidence; got != "`src/Jobs/Jobs.csproj` uses the worker SDK" {
		t.Errorf("worker evidence = %q", got)
	}
	if got := plan.EntryPoints[2].Evidence; got != "`src/Web/Web.csproj` uses the web SDK" {
		t.Errorf("web evidence = %q", got)
	}
}

func TestPlanWholeAppRootCsprojCoversCSharpCodeEntry(t *testing.T) {
	t.Run("exe", func(t *testing.T) {
		root := t.TempDir()
		writeWholeAppFile(t, root, "App.csproj", `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><OutputType>Exe</OutputType></PropertyGroup></Project>`)
		writeWholeAppFile(t, root, "Program.cs", "public class Program { public static void Main(string[] args) {} }\n")
		report := &Report{
			Root: root, Language: "csharp",
			Units: []Unit{{ID: "Program.cs", Files: []string{"Program.cs"}, Loc: 2, Status: "ready"}},
		}
		plan := PlanWholeApp(root, report)
		if plan.Shape != WholeAppCLI {
			t.Fatalf("shape = %q, want cli", plan.Shape)
		}
		if got, want := wholeAppEntryKinds(plan.EntryPoints), []string{"cli:."}; !reflect.DeepEqual(got, want) {
			t.Fatalf("entries = %v, want %v (a root project covers its code entry)", got, want)
		}
		if plan.EntryPoints[0].Name != "App" {
			t.Errorf("name = %q, want App", plan.EntryPoints[0].Name)
		}
	})

	t.Run("web", func(t *testing.T) {
		root := t.TempDir()
		writeWholeAppFile(t, root, "WebApp.csproj", `<Project Sdk="Microsoft.NET.Sdk.Web"></Project>`)
		writeWholeAppFile(t, root, "Program.cs", "class Program { static void Main(string[] args) { var app = WebApplication.CreateBuilder(args); } }\n")
		report := &Report{
			Root: root, Language: "csharp",
			Units: []Unit{{ID: "Program.cs", Files: []string{"Program.cs"}, Loc: 2, Status: "ready"}},
		}
		plan := PlanWholeApp(root, report)
		if plan.Shape != WholeAppServer {
			t.Fatalf("shape = %q, want server", plan.Shape)
		}
		if got, want := wholeAppEntryKinds(plan.EntryPoints), []string{"server:."}; !reflect.DeepEqual(got, want) {
			t.Fatalf("entries = %v, want %v (a root project covers its code entry)", got, want)
		}
		if plan.EntryPoints[0].Name != "WebApp" {
			t.Errorf("name = %q, want WebApp", plan.EntryPoints[0].Name)
		}
	})
}

func TestPlanWholeAppNestedCsprojCoversCSharpCodeEntry(t *testing.T) {
	root := t.TempDir()
	writeWholeAppFile(t, root, "src/Jobs/Jobs.csproj", `<Project Sdk="Microsoft.NET.Sdk.Worker"></Project>`)
	writeWholeAppFile(t, root, "src/Jobs/Program.cs", "class Program { public static void Main(string[] args) {} }\n")
	report := &Report{
		Root: root, Language: "csharp",
		Units: []Unit{{ID: "src/Jobs", Files: []string{"src/Jobs/Program.cs"}, Loc: 2, Status: "ready"}},
	}
	plan := PlanWholeApp(root, report)
	if got, want := wholeAppEntryKinds(plan.EntryPoints), []string{"cli:src/Jobs"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %v, want %v (the project covers its Program.cs)", got, want)
	}
}
