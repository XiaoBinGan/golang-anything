package walk

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func nonErrorRels(results []Result) []string {
	rels := make([]string, 0, len(results))
	for _, result := range results {
		if result.Err == nil {
			rels = append(rels, result.Entry.Rel)
		}
	}
	return rels
}

func TestParallelWalkMatchesSerialOrderAndFiltering(t *testing.T) {
	root := t.TempDir()
	makeDir(t, root, ".git")
	writeFile(t, root, ".gitignore", "*.log\n!keep.log\n/ignored/\nnode_modules/\n")
	writeFile(t, root, "ignored/a.py", "")
	writeFile(t, root, "node_modules/dep/index.js", "")
	writeFile(t, root, "keep.log", "")
	writeFile(t, root, "drop.log", "")
	writeFile(t, root, ".env", "")
	writeFile(t, root, ".cache/x.py", "")
	writeFile(t, root, "rust/x-rs/rust-anything.json", "{}")
	writeFile(t, root, "rust/x-rs/src/lib.py", "")
	writeFile(t, root, "a/inner.py", "")
	writeFile(t, root, "a-b/inner.py", "")
	writeFile(t, root, "a.b", "")
	writeFile(t, root, "A/upper.py", "")
	for i := 0; i < 90; i++ {
		writeFile(t, root, fmt.Sprintf("pkg%d/src/m%d.py", i, 90-i), "")
	}
	writeFile(t, root, "pkg3/.gitignore", "!*.log\n")
	writeFile(t, root, "pkg3/src/re.log", "")
	writeFile(t, root, "pkg5/.ignore", "secret.txt\n")
	writeFile(t, root, "pkg5/secret.txt", "")
	writeFile(t, root, "pkg5/open.txt", "")

	serial := NewBuilder(root).Threads(1).Entries()
	serialRels := nonErrorRels(serial)
	if len(serialRels) < 200 {
		t.Fatalf("tree is too small to exercise parallel walking: %d entries", len(serialRels))
	}
	parallel := NewBuilder(root).Threads(4).Entries()
	parallelRels := nonErrorRels(parallel)
	if strings.Join(parallelRels, "\n") != strings.Join(serialRels, "\n") {
		t.Fatalf("parallel order differs from serial:\n%s\nwant:\n%s", strings.Join(parallelRels, "\n"), strings.Join(serialRels, "\n"))
	}
	for _, want := range []string{
		"keep.log", "pkg3/src/re.log", "pkg5/open.txt", "a.b", "pkg0/src/m90.py",
	} {
		found := false
		for _, rel := range parallelRels {
			if rel == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("parallel walk dropped %q", want)
		}
	}
	for _, unwanted := range []string{
		"drop.log", "ignored/a.py", "node_modules/dep/index.js", "pkg5/secret.txt",
		".env", ".cache/x.py", "rust/x-rs", "rust/x-rs/src/lib.py",
	} {
		for _, rel := range parallelRels {
			if rel == unwanted || (unwanted == "rust/x-rs" && strings.HasPrefix(rel, unwanted+"/")) {
				t.Errorf("parallel walk included %q", rel)
				break
			}
		}
	}
	position := func(rel string) int {
		for i, got := range parallelRels {
			if got == rel {
				return i
			}
		}
		return -1
	}
	if position("a/inner.py") >= position("a-b") || position("a-b/inner.py") >= position("a.b") {
		t.Fatalf("depth-first name order lost: a/inner.py=%d a-b=%d a-b/inner.py=%d a.b=%d",
			position("a/inner.py"), position("a-b"), position("a-b/inner.py"), position("a.b"))
	}

	for i := 0; i < 4; i++ {
		again := nonErrorRels(NewBuilder(root).Threads(4).Entries())
		if strings.Join(again, "\n") != strings.Join(parallelRels, "\n") {
			t.Fatalf("parallel walk is not deterministic on run %d", i)
		}
	}
}

func TestWithoutIgnoreRulesSkipsNeverFoldersAndKeepsProjectSkips(t *testing.T) {
	root := t.TempDir()
	makeDir(t, root, ".git")
	writeFile(t, root, ".gitignore", "*.log\n")
	writeFile(t, root, ".ignore", "secret.txt\n")
	writeFile(t, root, "secret.txt", "")
	writeFile(t, root, "keep.log", "")
	writeFile(t, root, "visible.go", "")
	writeFile(t, root, ".env", "")
	for _, dir := range []string{"node_modules", "target", "vendor", ".git", "dist", "build"} {
		writeFile(t, root, dir+"/inside.go", "")
	}
	writeFile(t, root, "src/keep.go", "")
	writeFile(t, root, "rust/x-rs/rust-anything.json", "{}")
	writeFile(t, root, "rust/x-rs/java/A.java", "")
	writeFile(t, root, "rust/app-cases/rust-anything.json", "{}")
	writeFile(t, root, "rust/app-cases/generated.go", "")
	writeFile(t, root, "plain/rust/keep.go", "")

	normal := nonErrorRels(NewBuilder(root).Entries())
	if strings.Join(normal, "\n") != ".\nbuild\nbuild/inside.go\ndist\ndist/inside.go\nnode_modules\nnode_modules/inside.go\nplain\nplain/rust\nplain/rust/keep.go\nsrc\nsrc/keep.go\ntarget\ntarget/inside.go\nvendor\nvendor/inside.go\nvisible.go" {
		t.Fatalf("normal walk = %v", normal)
	}

	scoped := nonErrorRels(WithoutIgnoreRules(func() []Result {
		return NewBuilder(root).Entries()
	}))
	want := ".\nkeep.log\nplain\nplain/rust\nplain/rust/keep.go\nsecret.txt\nsrc\nsrc/keep.go\nvisible.go"
	if strings.Join(scoped, "\n") != want {
		t.Fatalf("scoped walk:\n%s\nwant:\n%s", strings.Join(scoped, "\n"), want)
	}
	for _, rel := range scoped {
		for _, skipped := range []string{"build", "dist", "target", ".git", "rust"} {
			if rel == skipped || strings.HasPrefix(rel, skipped+"/") {
				t.Errorf("scoped walk entered %q", rel)
				break
			}
		}
	}

	// A root whose own name is in NEVER is still walked: only components
	// below the root count.
	underBuild := filepath.Join(t.TempDir(), "build", "proj")
	writeFile(t, underBuild, "src/keep.go", "")
	writeFile(t, underBuild, ".gitignore", "*.log\n")
	writeFile(t, underBuild, "drop.log", "")
	inside := nonErrorRels(WithoutIgnoreRules(func() []Result {
		return NewBuilder(underBuild).Entries()
	}))
	if strings.Join(inside, "\n") != ".\ndrop.log\nsrc\nsrc/keep.go" {
		t.Fatalf("walk rooted under build = %v", inside)
	}

	// Hidden files and custom filters still apply while ignore files do not.
	filtered := nonErrorRels(WithoutIgnoreRules(func() []Result {
		return NewBuilder(root).Filter(func(entry Entry) bool { return entry.Name != "src" }).Entries()
	}))
	if strings.Join(filtered, "\n") != ".\nkeep.log\nplain\nplain/rust\nplain/rust/keep.go\nsecret.txt\nvisible.go" {
		t.Fatalf("scoped filtered walk = %v", filtered)
	}

	after := nonErrorRels(NewBuilder(root).Entries())
	if strings.Join(after, "\n") != strings.Join(normal, "\n") {
		t.Fatalf("ignore rules after scope = %v, want %v", after, normal)
	}
}

func isolateGitConfigEnvironment(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_GLOBAL", "")
	t.Setenv("GIT_CONFIG_SYSTEM", filepath.Join(home, "missing-system-config"))
	return home
}

func TestGitGlobalExcludesAndPrecedence(t *testing.T) {
	home := isolateGitConfigEnvironment(t)
	global := writeFile(t, home, "global-ignore", "*.global\n!keep.global\n")
	global = filepath.ToSlash(global)
	writeFile(t, home, ".gitconfig", "[core]\n\texcludesFile = "+global+"\n")

	root := t.TempDir()
	makeDir(t, root, ".git")
	writeFile(t, root, ".gitignore", "!keep.global\n")
	writeFile(t, root, "drop.global", "")
	writeFile(t, root, "nested/also.global", "")
	writeFile(t, root, "keep.global", "")
	writeFile(t, root, "keep.go", "")

	assertRels(t, NewBuilder(root).Entries(), []string{".", "keep.global", "keep.go", "nested"})
	assertRels(t, NewBuilder(root).GitGlobal(false).Entries(), []string{
		".", "drop.global", "keep.global", "keep.go", "nested", "nested/also.global",
	})

	outside := t.TempDir()
	writeFile(t, outside, "a.global", "")
	writeFile(t, outside, "keep.go", "")
	assertRels(t, NewBuilder(outside).Entries(), []string{".", "a.global", "keep.go"})
	assertRels(t, NewBuilder(outside).RequireGit(false).Entries(), []string{".", "keep.go"})

	t.Run("GIT_CONFIG_GLOBAL wins over home config", func(t *testing.T) {
		other := writeFile(t, home, "other-ignore", "*.other\n")
		otherConfig := writeFile(t, home, "other-config", "[core]\nexcludesFile = "+filepath.ToSlash(other)+"\n")
		t.Setenv("GIT_CONFIG_GLOBAL", otherConfig)
		writeFile(t, root, "a.global", "")
		writeFile(t, root, "b.other", "")
		assertRels(t, NewBuilder(root).Entries(), []string{
			".", "a.global", "drop.global", "keep.global", "keep.go", "nested", "nested/also.global",
		})
	})

	t.Run("default XDG ignore when configs have no excludesFile", func(t *testing.T) {
		isolateGitConfigEnvironment(t)
		xdg := filepath.Join(os.Getenv("HOME"), ".config")
		writeFile(t, xdg, "git/ignore", "*.xdg\n")
		root := t.TempDir()
		makeDir(t, root, ".git")
		writeFile(t, root, "a.xdg", "")
		writeFile(t, root, "keep.go", "")
		assertRels(t, NewBuilder(root).Entries(), []string{".", "keep.go"})
	})
}

func TestJJBoundaryAndLinkedWorktreeExclude(t *testing.T) {
	t.Run("jj activates ignore files and resets outer git rules", func(t *testing.T) {
		root := t.TempDir()
		makeDir(t, root, ".jj")
		writeFile(t, root, ".gitignore", "*.txt\nouter.log\n")
		nested := makeDir(t, root, "nested")
		makeDir(t, nested, ".jj")
		writeFile(t, nested, ".gitignore", "!keep.txt\n")
		for _, name := range []string{"drop.txt", "keep.txt", "outer.log"} {
			writeFile(t, nested, name, "")
		}
		writeFile(t, root, "root.txt", "")
		writeFile(t, root, "root.go", "")
		assertRels(t, NewBuilder(root).Entries(), []string{
			".", "nested", "nested/drop.txt", "nested/keep.txt", "nested/outer.log", "root.go",
		})
	})

	t.Run("linked worktree reads common git info exclude", func(t *testing.T) {
		tmp := t.TempDir()
		repo := makeDir(t, tmp, "repo")
		makeDir(t, repo, ".git/worktrees/wt")
		writeFile(t, repo, ".git/info/exclude", "*.tmp\n")
		writeFile(t, repo, ".git/worktrees/wt/commondir", "../..\n")
		wt := makeDir(t, tmp, "wt")
		writeFile(t, wt, ".git", "gitdir: "+filepath.ToSlash(filepath.Join(repo, ".git/worktrees/wt"))+"\n")
		writeFile(t, wt, "drop.tmp", "")
		writeFile(t, wt, "keep.go", "")
		writeFile(t, wt, "sub/also.tmp", "")
		assertRels(t, NewBuilder(wt).Entries(), []string{".", "keep.go", "sub"})
	})
}

func TestBridgeCratesAndPortFolderAreNotSource(t *testing.T) {
	t.Run("bridge crate skipped but directly walked", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, root, "src/A.java", "")
		writeFile(t, root, "rust/x-rs/rust-anything.json", "{}")
		writeFile(t, root, "rust/x-rs/java/A.java", "")
		assertRels(t, NewBuilder(root).Entries(), []string{".", "rust", "src", "src/A.java"})
		crate := filepath.Join(root, "rust", "x-rs")
		assertRels(t, NewBuilder(crate).Entries(), []string{".", "java", "java/A.java", "rust-anything.json"})
	})

	t.Run("port folder only after app state exists", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, root, "src/a.go", "")
		writeFile(t, root, "rust/app/rust-anything.json", "{}")
		writeFile(t, root, "rust/app/generated.go", "")
		writeFile(t, root, "rust/src/also.go", "")
		assertRels(t, NewBuilder(root).Entries(), []string{".", "src", "src/a.go"})

		plain := t.TempDir()
		writeFile(t, plain, "rust/src/keep.go", "")
		assertRels(t, NewBuilder(plain).Entries(), []string{".", "rust", "rust/src", "rust/src/keep.go"})
	})
}

func TestParallelWalkKeepsErrorsOffTheEntryStream(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs extra privileges on Windows")
	}
	root := t.TempDir()
	for i := 0; i < 70; i++ {
		writeFile(t, root, fmt.Sprintf("pkg%02d/src/file.go", i), "")
	}
	writeFile(t, root, "a/inner.go", "")
	writeFile(t, root, "a-b/inner.go", "")
	if err := os.Symlink(root, filepath.Join(root, "loop")); err != nil {
		t.Fatal(err)
	}
	serial := NewBuilder(root).Threads(1).FollowLinks(true).Entries()
	parallel := NewBuilder(root).Threads(4).FollowLinks(true).Entries()
	if strings.Join(nonErrorRels(parallel), "\n") != strings.Join(nonErrorRels(serial), "\n") {
		t.Fatalf("entry streams differ")
	}
	var serialErrs, parallelErrs int
	for _, result := range serial {
		if result.Err != nil {
			serialErrs++
		}
	}
	seenError := false
	for _, result := range parallel {
		if result.Err != nil {
			parallelErrs++
			seenError = true
		} else if seenError {
			t.Fatalf("parallel walk placed an entry after an error: %+v", result.Entry)
		}
	}
	if serialErrs != 1 || parallelErrs != 1 {
		t.Fatalf("errors: serial=%d parallel=%d", serialErrs, parallelErrs)
	}
}

func TestWithoutIgnoreRulesIsScopedToGoroutine(t *testing.T) {
	root := t.TempDir()
	makeDir(t, root, ".git")
	writeFile(t, root, ".gitignore", "*.txt\n")
	writeFile(t, root, "keep.txt", "")
	writeFile(t, root, "keep.go", "")

	contains := func(rels []string, want string) bool {
		for _, rel := range rels {
			if rel == want {
				return true
			}
		}
		return false
	}
	const taskCount = 32
	start := make(chan struct{})
	failures := make(chan string, taskCount)
	var workers sync.WaitGroup
	for i := 0; i < taskCount; i++ {
		workers.Add(1)
		scoped := i%2 == 0
		go func() {
			defer workers.Done()
			<-start
			want := scoped
			var got bool
			if scoped {
				got = WithoutIgnoreRules(func() bool {
					return contains(nonErrorRels(NewBuilder(root).Entries()), "keep.txt")
				})
			} else {
				got = contains(nonErrorRels(NewBuilder(root).Entries()), "keep.txt")
			}
			if got != want {
				failures <- fmt.Sprintf("scoped=%v saw keep.txt=%v", scoped, got)
			}
		}()
	}
	close(start)
	workers.Wait()
	close(failures)
	for failure := range failures {
		t.Error(failure)
	}
}
