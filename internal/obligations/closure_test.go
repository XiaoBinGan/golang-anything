package obligations

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeClosureFile(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func wantFollow(t *testing.T, got Followed, kind FollowKind, file, reasonPart string) {
	t.Helper()
	if got.Kind != kind {
		t.Fatalf("follow = %+v (kind %d), want kind %d", got, got.Kind, kind)
	}
	if file != "" && got.File != file {
		t.Fatalf("file = %q, want %q", got.File, file)
	}
	if reasonPart != "" && !strings.Contains(got.Reason, reasonPart) {
		t.Fatalf("reason = %q, want it to contain %q", got.Reason, reasonPart)
	}
	if kind == FollowUnfollowed && got.Reason == "" {
		t.Fatalf("unfollowed import has no reason: %+v", got)
	}
}

func TestNormalizePathRewritesAndRejectsEscape(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
		ok   bool
	}{
		{"a/./b/../c.ts", "a/c.ts", true},
		{"../x", "", false},
		{"a/../../x", "", false},
		{"", "", true},
		{"/a//b", "a/b", true},
	} {
		got, ok := normalizePath(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Fatalf("normalizePath(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestTSClosureFollowsReadableAndRewrittenSpecifiers(t *testing.T) {
	root := t.TempDir()
	writeClosureFile(t, root, "a.ts", "export const a = 1\n")
	writeClosureFile(t, root, "b.ts", "export const b = 1\n")
	writeClosureFile(t, root, "dir/index.ts", "export const d = 1\n")
	writeClosureFile(t, root, "data.json", "{}\n")
	writeClosureFile(t, root, "types.d.ts", "export type T = string\n")
	writeClosureFile(t, root, "ui.tsx", "export const UI = () => null\n")
	r := &Resolver{Root: root, Lang: LangTS}

	wantFollow(t, r.Follow("a.ts", "./b.js", false), FollowFile, "b.ts", "")
	wantFollow(t, r.Follow("a.ts", "./dir", false), FollowFile, "dir/index.ts", "")
	wantFollow(t, r.Follow("a.ts", "./data.json", false), FollowIgnored, "", "")
	wantFollow(t, r.Follow("a.ts", "./types", false), FollowIgnored, "", "")
	wantFollow(t, r.Follow("a.ts", "node:fs", false), FollowIgnored, "", "")
	wantFollow(t, r.Follow("a.ts", "./ui", false), FollowUnfollowed, "", "loads ui.tsx")
	wantFollow(t, r.Follow("a.ts", "./missing", false), FollowUnfollowed, "", "generated file?")
	wantFollow(t, r.Follow("a.ts", "./missing", true), FollowIgnored, "", "")
}

func TestTSClosureFollowsSkippedConfigAndHonorsAliasesAndPackages(t *testing.T) {
	root := t.TempDir()
	writeClosureFile(t, root, "tsconfig.json", `{"compilerOptions":{"baseUrl":".","paths":{"@/*":["src/*"]}}}`)
	writeClosureFile(t, root, "src/app.ts", "export const app = 1\n")
	writeClosureFile(t, root, "src/lib/util.ts", "export const util = 1\n")
	writeClosureFile(t, root, "config/database.config.ts", "export const db = 1\n")
	writeClosureFile(t, root, "node_modules/pkg/index.ts", "export const p = 1\n")
	r := &Resolver{Root: root, Lang: LangTS, Declared: map[string]bool{"react": true}, HasDependencies: true}

	wantFollow(t, r.Follow("src/app.ts", "../config/database.config", false), FollowFile, "config/database.config.ts", "")
	wantFollow(t, r.Follow("src/app.ts", "@/lib/util", false), FollowFile, "src/lib/util.ts", "")
	wantFollow(t, r.Follow("src/app.ts", "@/missing", false), FollowUnfollowed, "", "neither a relative path")
	wantFollow(t, r.Follow("src/app.ts", "@/missing", true), FollowIgnored, "", "")
	wantFollow(t, r.Follow("src/app.ts", "react", false), FollowIgnored, "", "")
	wantFollow(t, r.Follow("src/app.ts", "react/jsx-runtime", false), FollowIgnored, "", "")
	wantFollow(t, r.Follow("src/app.ts", "unknown-pkg", false), FollowUnfollowed, "", "neither a relative path")
	wantFollow(t, r.Follow("src/app.ts", "#internal", false), FollowUnfollowed, "", "neither a relative path")
	wantFollow(t, r.Follow("src/app.ts", "../node_modules/pkg/index", false), FollowUnfollowed, "", "loads node_modules/pkg/index.ts")

	r.HasDependencies = false
	wantFollow(t, r.Follow("src/app.ts", "unknown-pkg", false), FollowIgnored, "", "")

	r.Workspace = map[string]bool{"@scope/pkg": true}
	if !r.Owns("src/app.ts", "@scope/pkg", nil) {
		t.Fatal("a workspace package should be owned")
	}
	if r.Owns("src/app.ts", "not-owned", nil) {
		t.Fatal("an undeclared package should not be owned")
	}
	if !r.Owns("src/app.ts", "@/lib/util", []string{"@/lib/util"}) {
		t.Fatal("an alias that reaches a readable file should be owned")
	}
}

func TestPythonClosureFollowsRelativeAndAbsoluteModules(t *testing.T) {
	root := t.TempDir()
	writeClosureFile(t, root, "pkg/__init__.py", "")
	writeClosureFile(t, root, "pkg/mod.py", "def f():\n    return 1\n")
	writeClosureFile(t, root, "pkg/data.txt", "not code\n")
	writeClosureFile(t, root, "ns/mod.py", "def g():\n    return 1\n")
	writeClosureFile(t, root, "examples/generated.py", "def h():\n    return 1\n")
	r := &Resolver{Root: root, Lang: LangPython, Bases: []string{""}}

	wantFollow(t, r.Follow("pkg/app.py", ".mod", false), FollowFile, "pkg/mod.py", "")
	wantFollow(t, r.Follow("pkg/app.py", ".", false), FollowFile, "pkg/__init__.py", "")
	wantFollow(t, r.Follow("pkg/app.py", "pkg.mod", false), FollowFile, "pkg/mod.py", "")
	wantFollow(t, r.Follow("pkg/app.py", "pkg", false), FollowFile, "pkg/__init__.py", "")
	wantFollow(t, r.Follow("pkg/app.py", ".missing", false), FollowUnfollowed, "", "compiled or generated module?")
	wantFollow(t, r.Follow("pkg/app.py", ".missing", true), FollowIgnored, "", "")
	wantFollow(t, r.Follow("pkg/app.py", "requests", false), FollowIgnored, "", "")
	wantFollow(t, r.Follow("pkg/app.py", "..examples.generated", false), FollowUnfollowed, "", "loads examples/generated.py")

	if !r.Owns("app.py", "ns", nil) {
		t.Fatal("a folder under the search roots without __init__.py is a namespace package")
	}
	outside := &Resolver{Root: root, Lang: LangPython, Bases: []string{"src"}}
	if outside.Owns("src/app.py", "ns", nil) {
		t.Fatal("a folder outside every search root and the importer's folder should not be owned")
	}
	if !r.Owns("pkg/app.py", "ns", []string{"ns"}) {
		t.Fatal("the importer's own folder is a search root for Python packages")
	}
	if r.Owns("pkg/app.py", "missing", []string{"missing"}) {
		t.Fatal("a missing package should not be owned")
	}
}

func TestPythonClosurePackageRootsAndInlinePackage(t *testing.T) {
	root := t.TempDir()
	files := []string{
		"packages/a/__init__.py",
		"packages/a/x.py",
		"tools/b/__init__.py",
		"examples/c/__init__.py",
	}
	if got, want := packageRoots(root, LangPython, files), []string{"packages", "tools"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("packageRoots = %v, want %v", got, want)
	}
	writeClosureFile(t, root, "pkg/__init__.py", "")
	writeClosureFile(t, root, "pkg/mod.py", "")
	r := &Resolver{Root: root, Lang: LangPython, Bases: []string{""}}
	wantFollow(t, r.Follow("pkg/app.py", ".mod", false), FollowFile, "pkg/mod.py", "")
}

func TestOtherLanguagesIgnoreImports(t *testing.T) {
	r := &Resolver{Root: t.TempDir(), Lang: LangGo}
	wantFollow(t, r.Follow("main.go", "./x", false), FollowIgnored, "", "")
	if r.Owns("main.go", "x", nil) {
		t.Fatal("a language without an import reader owns no package")
	}
}
