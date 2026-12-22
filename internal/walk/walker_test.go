package walk

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

func writeFile(t *testing.T, root, rel, content string) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func makeDir(t *testing.T, root, rel string) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func collect(t *testing.T, results []Result) ([]string, []error) {
	t.Helper()
	var rels []string
	var errs []error
	for _, result := range results {
		if result.Err != nil {
			errs = append(errs, result.Err)
			continue
		}
		rels = append(rels, result.Entry.Rel)
	}
	return rels, errs
}

func assertRels(t *testing.T, results []Result, want []string) {
	t.Helper()
	got, errs := collect(t, results)
	if len(errs) != 0 {
		t.Fatalf("unexpected walk errors: %v", errs)
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("entries:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestWalkerNestedGitignoreAndGitBoundary(t *testing.T) {
	tmp := t.TempDir()
	home := makeDir(t, tmp, "home")
	repo := makeDir(t, home, "proj")
	makeDir(t, repo, ".git/info")
	writeFile(t, home, ".gitignore", "*.ts\n")
	writeFile(t, repo, ".gitignore", "*.log\n!keep.log\nout/\n**/generated/**\n")
	writeFile(t, repo, ".git/info/exclude", "*.tmp\n")

	src := makeDir(t, repo, "src")
	writeFile(t, src, ".gitignore", "!keep.log\nlocal/\n")
	for _, file := range []string{
		".hidden",
		"a.ts",
		"keep.log",
		"drop.log",
		"out/keep.ts",
		"local/hidden.ts",
		"generated/deep/child.ts",
		"deep/ok.ts",
		"deep/drop.tmp",
	} {
		writeFile(t, src, file, "")
	}

	// The repository root's .gitignore and .git/info/exclude apply when the
	// scanned folder is src, the deeper .gitignore can re-include keep.log,
	// and neither home/.gitignore nor out/ is consulted for keep.ts.
	assertRels(t, NewBuilder(src).Entries(), []string{
		".",
		"a.ts",
		"deep",
		"deep/ok.ts",
		"generated",
		"keep.log",
	})

	t.Run("nested repository resets outer git rules", func(t *testing.T) {
		outer := makeDir(t, tmp, "outer")
		makeDir(t, outer, ".git")
		writeFile(t, outer, ".gitignore", "*.txt\nouter.log\n")
		nested := makeDir(t, outer, "nested")
		makeDir(t, nested, ".git")
		writeFile(t, nested, ".gitignore", "!keep.txt\n")
		for _, name := range []string{"drop.txt", "keep.txt", "outer.log"} {
			writeFile(t, nested, name, "")
		}
		// drop.txt would be ignored by outer; outer Git rules stop at the
		// nested repository's .git boundary. Nested .gitignore re-includes
		// keep.txt, and outer.log is no longer seen by outer's rules.
		assertRels(t, NewBuilder(outer).Entries(), []string{
			".",
			"nested",
			"nested/drop.txt",
			"nested/keep.txt",
			"nested/outer.log",
		})
	})
}

func TestWalkerRepositoryRequirementAndHiddenFiles(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".gitignore", "*.txt\n")
	writeFile(t, root, "visible.go", "")
	writeFile(t, root, "hidden.txt", "")
	writeFile(t, root, ".env", "")
	writeFile(t, root, ".cache/entry.go", "")

	// Outside a repository .gitignore is not applied by default.
	assertRels(t, NewBuilder(root).Entries(), []string{".", "hidden.txt", "visible.go"})

	assertRels(t, NewBuilder(root).RequireGit(false).Entries(), []string{".", "visible.go"})

	assertRels(t, NewBuilder(root).Hidden(false).Entries(), []string{
		".",
		".cache",
		".cache/entry.go",
		".env",
		".gitignore",
		"hidden.txt",
		"visible.go",
	})
	assertRels(t, NewBuilder(root).Hidden(false).RequireGit(false).Entries(), []string{
		".",
		".cache",
		".cache/entry.go",
		".env",
		".gitignore",
		"visible.go",
	})
	assertRels(t, NewBuilder(root).Hidden(false).RequireGit(false).GitIgnore(false).Entries(), []string{
		".",
		".cache",
		".cache/entry.go",
		".env",
		".gitignore",
		"hidden.txt",
		"visible.go",
	})
}

func TestWalkerDotIgnoreAppliesWithoutRepository(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".ignore", "secret.txt\n*.gen\n!keep.gen\n")
	writeFile(t, root, "secret.txt", "")
	writeFile(t, root, "keep.gen", "")
	writeFile(t, root, "drop.gen", "")
	writeFile(t, root, "nested/.ignore", "!public.gen\n")
	writeFile(t, root, "nested/drop.txt", "")
	writeFile(t, root, "nested/public.gen", "")

	assertRels(t, NewBuilder(root).Entries(), []string{
		".",
		"keep.gen",
		"nested",
		"nested/drop.txt",
		"nested/public.gen",
	})
}

func TestWalkerDotIgnoreBeatsDeeperGitignore(t *testing.T) {
	root := t.TempDir()
	makeDir(t, root, ".git")
	writeFile(t, root, ".ignore", "!nested/keep.txt\n")
	writeFile(t, root, "nested/.gitignore", "*.txt\n")
	writeFile(t, root, "nested/keep.txt", "")
	writeFile(t, root, "nested/drop.txt", "")

	// .ignore has higher precedence than .gitignore even when the .gitignore
	// is in a deeper directory.
	assertRels(t, NewBuilder(root).Entries(), []string{
		".",
		"nested",
		"nested/keep.txt",
	})
}

func TestIgnoreRulePatterns(t *testing.T) {
	rules := parseIgnoreRules(strings.Join([]string{
		"# comment",
		"*.log",
		"!keep.log",
		"/root.txt",
		"dir/",
		"a/**/b.txt",
		"**/cache",
		"doc/*.md",
		"[ab].txt",
		"file?.md",
		`\#hash`,
		`space\ `,
		`literal\*`,
	}, "\n"))
	cases := []struct {
		rel   string
		isDir bool
		want  ignoreMatch
	}{
		{"x.log", false, ignoreExcluded},
		{"keep.log", false, ignoreIncluded},
		{"sub/keep.log", false, ignoreIncluded},
		{"root.txt", false, ignoreExcluded},
		{"sub/root.txt", false, ignoreNoMatch},
		{"dir", true, ignoreExcluded},
		{"dir", false, ignoreNoMatch},
		{"sub/dir", true, ignoreExcluded},
		{"a/b.txt", false, ignoreExcluded},
		{"a/x/b.txt", false, ignoreExcluded},
		{"a/x/y/b.txt", false, ignoreExcluded},
		{"a/x/c.txt", false, ignoreNoMatch},
		{"cache", true, ignoreExcluded},
		{"any/cache", true, ignoreExcluded},
		{"doc/a.md", false, ignoreExcluded},
		{"doc/a/b.md", false, ignoreNoMatch},
		{"a.txt", false, ignoreExcluded},
		{"c.txt", false, ignoreNoMatch},
		{"file1.md", false, ignoreExcluded},
		{"file10.md", false, ignoreNoMatch},
		{"#hash", false, ignoreExcluded},
		{"space ", false, ignoreExcluded},
		{"space", false, ignoreNoMatch},
		{"literal*", false, ignoreExcluded},
		{"literalx", false, ignoreNoMatch},
	}
	for _, tc := range cases {
		if got := rules.match(tc.rel, tc.isDir); got != tc.want {
			t.Errorf("match(%q, dir=%v) = %v, want %v", tc.rel, tc.isDir, got, tc.want)
		}
	}
}

func TestWalkerDepthFilterAndIterator(t *testing.T) {
	root := t.TempDir()
	for _, file := range []string{
		"a/one.txt",
		"a/skip.txt",
		"b/nested/three.txt",
		"b/two.txt",
		"root.txt",
	} {
		writeFile(t, root, file, "")
	}

	assertRels(t, NewBuilder(root).MaxDepth(1).Entries(), []string{".", "a", "b", "root.txt"})
	assertRels(t, NewBuilder(root).MaxDepth(0).Entries(), []string{"."})
	assertRels(t, NewBuilder(root).MaxDepth(-1).Filter(func(entry Entry) bool {
		return entry.Name != "b" && entry.Name != "skip.txt"
	}).Entries(), []string{".", "a", "a/one.txt", "root.txt"})

	walker := NewBuilder(root).MaxDepth(1).Build()
	first, ok := walker.Next()
	if !ok || first.Err != nil || first.Entry.Rel != "." || first.Entry.Depth != 0 || !first.Entry.IsDir() {
		t.Fatalf("first result = %+v, ok=%v", first, ok)
	}
	if first.Entry.Path != root || first.Entry.Name != filepath.Base(root) {
		t.Fatalf("root path/name = %q/%q", first.Entry.Path, first.Entry.Name)
	}
	rest := walker.Entries()
	got := make([]string, 0, len(rest))
	for _, result := range rest {
		if result.Err != nil {
			t.Fatal(result.Err)
		}
		got = append(got, result.Entry.Rel)
	}
	if strings.Join(got, ",") != "a,b,root.txt" {
		t.Fatalf("remaining entries = %v", got)
	}
	if _, ok := walker.Next(); ok {
		t.Fatal("walker yielded an entry after exhaustion")
	}
}

func TestWalkerSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs extra privileges on Windows")
	}
	root := t.TempDir()
	writeFile(t, root, "real/inside.txt", "")
	writeFile(t, root, "file.txt", "")
	outside := t.TempDir()
	outsideFile := writeFile(t, outside, "outside.txt", "")
	if err := os.Symlink("file.txt", filepath.Join(root, "linkfile")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(root, "linkdir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, filepath.Join(root, "loop")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", filepath.Join(root, "dangling")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(root, "outsidefile")); err != nil {
		t.Fatal(err)
	}

	t.Run("not followed", func(t *testing.T) {
		results := NewBuilder(root).Entries()
		assertRels(t, results, []string{
			".",
			"dangling",
			"file.txt",
			"linkdir",
			"linkfile",
			"loop",
			"outsidefile",
			"real",
			"real/inside.txt",
		})
		for _, result := range results {
			if result.Err != nil {
				t.Fatal(result.Err)
			}
			if result.Entry.Name == "linkfile" && (!result.Entry.IsSymlink() || result.Entry.IsRegular()) {
				t.Fatalf("unfollowed linkfile = %+v", result.Entry)
			}
		}
	})

	t.Run("followed with cycles and broken links", func(t *testing.T) {
		results := NewBuilder(root).FollowLinks(true).Entries()
		got, errs := collect(t, results)
		want := []string{
			".",
			"file.txt",
			"linkdir",
			"linkdir/inside.txt",
			"linkfile",
			"outsidefile",
			"real",
			"real/inside.txt",
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("entries:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		if len(errs) != 2 {
			t.Fatalf("errors = %v, want dangling link and loop", errs)
		}
		var loopErr error
		var sawDangling bool
		for _, err := range errs {
			var walkErr *WalkError
			if !errors.As(err, &walkErr) {
				t.Fatalf("error type = %T", err)
			}
			switch walkErr.Op {
			case "walk":
				loopErr = err
			case "stat":
				sawDangling = sawDangling || strings.HasSuffix(walkErr.Path, "dangling")
			}
		}
		if !sawDangling || !IsLoop(loopErr) {
			t.Fatalf("errors = %v; dangling=%v loop=%v", errs, sawDangling, IsLoop(loopErr))
		}
		for _, result := range results {
			if result.Err != nil {
				continue
			}
			if result.Entry.Name == "linkfile" && (!result.Entry.IsSymlink() || !result.Entry.IsRegular()) {
				t.Fatalf("followed linkfile = %+v", result.Entry)
			}
			if result.Entry.Name == "loop" {
				t.Fatalf("loop entry was yielded: %+v", result.Entry)
			}
		}
	})

	t.Run("hidden and ignored broken links are not statted", func(t *testing.T) {
		quiet := t.TempDir()
		writeFile(t, quiet, ".ignore", "ignored-broken\n")
		writeFile(t, quiet, "visible.txt", "")
		for _, name := range []string{".hidden-broken", "ignored-broken"} {
			if err := os.Symlink("missing", filepath.Join(quiet, name)); err != nil {
				t.Fatal(err)
			}
		}
		assertRels(t, NewBuilder(quiet).FollowLinks(true).Entries(), []string{".", "visible.txt"})
	})

	t.Run("root symlink is not traversed unless followed", func(t *testing.T) {
		target := t.TempDir()
		writeFile(t, target, "inside.txt", "")
		link := filepath.Join(t.TempDir(), "root-link")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		assertRels(t, NewBuilder(link).Entries(), []string{"."})
		assertRels(t, NewBuilder(link).FollowLinks(true).Entries(), []string{".", "inside.txt"})
	})
}

func TestWalkerErrorsAndContinuation(t *testing.T) {
	if runtime.GOOS != "windows" {
		root := t.TempDir()
		locked := makeDir(t, root, "locked")
		writeFile(t, locked, "secret.txt", "")
		writeFile(t, root, "open/file.txt", "")
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
		if _, err := os.ReadDir(locked); err != nil {
			results := NewBuilder(root).Entries()
			got, errs := collect(t, results)
			want := []string{".", "locked", "open", "open/file.txt"}
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Fatalf("entries:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			if len(errs) != 1 {
				t.Fatalf("errors = %v", errs)
			}
			var walkErr *WalkError
			if !errors.As(errs[0], &walkErr) || walkErr.Op != "readdir" || walkErr.Depth != 1 ||
				walkErr.Path != locked || !errors.Is(errs[0], fs.ErrPermission) {
				t.Fatalf("error = %#v", errs[0])
			}
		}

		ignoreRoot := t.TempDir()
		ignorePath := writeFile(t, ignoreRoot, ".gitignore", "*.txt\n")
		writeFile(t, ignoreRoot, "visible.txt", "")
		if err := os.Chmod(ignorePath, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(ignorePath, 0o644) })
		if _, err := os.ReadFile(ignorePath); err != nil {
			results := NewBuilder(ignoreRoot).RequireGit(false).Entries()
			got, errs := collect(t, results)
			if strings.Join(got, "\n") != ".\nvisible.txt" {
				t.Fatalf("entries = %v", got)
			}
			if len(errs) != 1 {
				t.Fatalf("errors = %v", errs)
			}
			var walkErr *WalkError
			if !errors.As(errs[0], &walkErr) || walkErr.Op != "read-ignore" || walkErr.Path != ignorePath {
				t.Fatalf("error = %#v", errs[0])
			}
		}
	}

	t.Run("missing root is one depth-zero error", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "missing")
		results := NewBuilder(missing).Entries()
		if len(results) != 1 || results[0].Err == nil || results[0].Entry != (Entry{}) {
			t.Fatalf("results = %#v", results)
		}
		var walkErr *WalkError
		if !errors.As(results[0].Err, &walkErr) || walkErr.Op != "lstat" || walkErr.Depth != 0 ||
			walkErr.Path != missing || !errors.Is(results[0].Err, fs.ErrNotExist) {
			t.Fatalf("error = %#v", results[0].Err)
		}
	})
}

func TestResolveRootErrorsAndCanonical(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-folder")
	if _, err := ResolveRoot(missing); err == nil || err.Error() != "no folder "+missing {
		t.Fatalf("missing error = %v", err)
	}
	dir := t.TempDir()
	resolved, err := ResolveRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if resolved != want {
		t.Fatalf("ResolveRoot = %q, want %q", resolved, want)
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(dir, link); err != nil {
			t.Fatal(err)
		}
		got, err := ResolveRoot(link)
		if err != nil || got != want {
			t.Fatalf("symlink root = %q, %v; want %q", got, err, want)
		}
	}
	file := writeFile(t, dir, "package.json", "{}")
	if _, err := ResolveWorkloadRoot(file, "profile"); err == nil ||
		err.Error() != file+" is a file; `profile` takes the folder of the repository" {
		t.Fatalf("workload root error = %v", err)
	}
	if stripVerbatimPrefix(`\\?\C:\repo`) != `C:\repo` {
		t.Fatal("drive verbatim prefix not stripped")
	}
	if got := stripVerbatimPrefix(`\\?\UNC\server\share`); got != `\\?\UNC\server\share` {
		t.Fatalf("UNC prefix changed to %q", got)
	}
}

func TestWalkerResultOrderIsSortedDepthFirst(t *testing.T) {
	root := t.TempDir()
	names := []string{"zeta", "alpha", "mid", "beta", "omega", "gamma", "delta", "A", "a-b", "a.b"}
	for _, name := range names {
		writeFile(t, root, name, "")
	}
	results := NewBuilder(root).Entries()
	got, errs := collect(t, results)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	sorted := append([]string(nil), names...)
	sort.Strings(sorted)
	want := append([]string{"."}, sorted...)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("entries:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
