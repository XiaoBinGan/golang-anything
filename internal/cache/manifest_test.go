package cache

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestParseTOMLManifest(t *testing.T) {
	raw := `# leading comment
[package]
name = "fuzzy-rs" # tail comment
version = "0.1.0"
edition.workspace = true

[lib]
name = 'foo_rs'
crate-type = [
  "cdylib", # comment inside the array
  'staticlib',
]

[dependencies]
helper = { path = "./helper", features = ["a", "b"] }

[target.'cfg(unix)'.dev-dependencies.helper]
path = "./helper"

[metadata]
note = """
hello
world"""
count = 1_000
enabled = true
when = 1979-05-27 07:32:00Z
time_only = 07:32:00
`
	doc, err := parseTOML([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	pkg := doc["package"].(map[string]any)
	if pkg["name"] != "fuzzy-rs" {
		t.Fatalf("package.name=%v", pkg["name"])
	}
	if pkg["edition"].(map[string]any)["workspace"] != true {
		t.Fatalf("package.edition=%v", pkg["edition"])
	}
	lib := doc["lib"].(map[string]any)
	if lib["name"] != "foo_rs" || !reflect.DeepEqual(lib["crate-type"], []any{"cdylib", "staticlib"}) {
		t.Fatalf("lib=%v", lib)
	}
	if got := doc["dependencies"].(map[string]any)["helper"].(map[string]any)["path"]; got != "./helper" {
		t.Fatalf("helper path=%v", got)
	}
	cfg := doc["target"].(map[string]any)["cfg(unix)"].(map[string]any)
	if got := cfg["dev-dependencies"].(map[string]any)["helper"].(map[string]any)["path"]; got != "./helper" {
		t.Fatalf("target dependency path=%v", got)
	}
	meta := doc["metadata"].(map[string]any)
	if meta["note"] != "hello\nworld" || meta["count"] != int64(1000) || meta["enabled"] != true {
		t.Fatalf("metadata=%v", meta)
	}
	if meta["when"] != "1979-05-27 07:32:00Z" || meta["time_only"] != "07:32:00" {
		t.Fatalf("metadata datetimes=%v", meta)
	}
}

func TestParseTOMLRejectsBrokenManifests(t *testing.T) {
	for name, raw := range map[string]string{
		"missing equals":       "this is not toml\n",
		"unclosed table":       "[package\nname = \"x\"\n",
		"unterminated string":  "name = \"unterminated\n",
		"unterminated array":   "name = [1, 2\n",
		"missing inline value": "name = { path = }\n",
		"unterminated inline":  "name = { path = \"x\"\n",
		"bad bare value":       "name = 01abc\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseTOML([]byte(raw)); err == nil {
				t.Fatalf("parseTOML accepted %q", raw)
			}
		})
	}
}

func TestCargoLockfileLocations(t *testing.T) {
	t.Run("listed by glob", func(t *testing.T) {
		root := scratch(t)
		workspace := filepath.Join(root, "ws")
		mustWriteFile(t, filepath.Join(workspace, "Cargo.toml"), "[workspace]\nmembers = [\"crates/*\"]\n")
		member := filepath.Join(workspace, "crates", "member")
		writeCrate(t, member, "member", "")
		wantLockfile(t, member, filepath.Join(workspace, "Cargo.lock"))
	})

	t.Run("excluded", func(t *testing.T) {
		root := scratch(t)
		workspace := filepath.Join(root, "ws")
		mustWriteFile(t, filepath.Join(workspace, "Cargo.toml"), "[workspace]\nmembers = [\"crates/*\"]\nexclude = [\"crates/excluded\"]\n")
		member := filepath.Join(workspace, "crates", "excluded")
		writeCrate(t, member, "excluded", "")
		wantLockfile(t, member, filepath.Join(member, "Cargo.lock"))
	})

	t.Run("literal member overrides exclusion prefix", func(t *testing.T) {
		root := scratch(t)
		workspace := filepath.Join(root, "ws")
		mustWriteFile(t, filepath.Join(workspace, "Cargo.toml"), "[workspace]\nmembers = [\"crates/excluded\"]\nexclude = [\"crates\"]\n")
		member := filepath.Join(workspace, "crates", "excluded")
		writeCrate(t, member, "excluded", "")
		wantLockfile(t, member, filepath.Join(workspace, "Cargo.lock"))
	})

	t.Run("unlisted", func(t *testing.T) {
		root := scratch(t)
		workspace := filepath.Join(root, "ws")
		mustWriteFile(t, filepath.Join(workspace, "Cargo.toml"), "[workspace]\nmembers = [\"other\"]\n")
		member := filepath.Join(workspace, "crates", "member")
		writeCrate(t, member, "member", "")
		wantLockfile(t, member, filepath.Join(member, "Cargo.lock"))
	})

	t.Run("explicit package workspace", func(t *testing.T) {
		root := scratch(t)
		workspace := filepath.Join(root, "ws")
		mustWriteFile(t, filepath.Join(workspace, "Cargo.toml"), "[workspace]\nmembers = []\n")
		external := filepath.Join(root, "external")
		mustWriteFile(t, filepath.Join(external, "Cargo.toml"), "[package]\nname = \"ext\"\nworkspace = \"../ws\"\n")
		wantLockfile(t, external, filepath.Join(workspace, "Cargo.lock"))
	})

	t.Run("implicit path dependency", func(t *testing.T) {
		root := scratch(t)
		workspace := filepath.Join(root, "ws")
		mustWriteFile(t, filepath.Join(workspace, "Cargo.toml"), "[package]\nname = \"root\"\nversion = \"0.1.0\"\n\n[workspace]\nmembers = []\n\n[dependencies]\nchild = { path = \"child\" }\n")
		child := filepath.Join(workspace, "child")
		writeCrate(t, child, "child", "")
		wantLockfile(t, child, filepath.Join(workspace, "Cargo.lock"))
	})

	t.Run("inherited settings require workspace", func(t *testing.T) {
		root := scratch(t)
		workspace := filepath.Join(root, "ws")
		mustWriteFile(t, filepath.Join(workspace, "Cargo.toml"), "[workspace]\nmembers = []\n")
		member := filepath.Join(workspace, "member")
		mustWriteFile(t, filepath.Join(member, "Cargo.toml"), "[package]\nname = \"member\"\nversion.workspace = true\n")
		wantLockfile(t, member, filepath.Join(workspace, "Cargo.lock"))
	})

	t.Run("nested workspace is its own root", func(t *testing.T) {
		root := scratch(t)
		outer := filepath.Join(root, "outer")
		mustWriteFile(t, filepath.Join(outer, "Cargo.toml"), "[workspace]\nmembers = [\"inner\"]\n")
		inner := filepath.Join(outer, "inner")
		mustWriteFile(t, filepath.Join(inner, "Cargo.toml"), "[workspace]\nmembers = [\"crate\"]\n")
		crate := filepath.Join(inner, "crate")
		writeCrate(t, crate, "nested", "")
		wantLockfile(t, crate, filepath.Join(inner, "Cargo.lock"))
	})

	t.Run("missing manifest uses crate-local lockfile", func(t *testing.T) {
		root := scratch(t)
		crate := filepath.Join(root, "empty")
		mustMkdirAll(t, crate)
		wantLockfile(t, crate, filepath.Join(crate, "Cargo.lock"))
	})
}

func wantLockfile(t *testing.T, crate, want string) {
	t.Helper()
	got, err := cargoLockfile(crate)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("cargoLockfile(%s)=%s, want %s", crate, got, want)
	}
}

func TestPublishDatedFiltersByCrateType(t *testing.T) {
	all := []string{"fx_rs.dll", "fx_rs.dll.lib", "fx_rs.lib", "libfx_rs.a", "libfx_rs.dylib", "libfx_rs.so"}
	cases := []struct {
		name     string
		manifest string
		missing  bool
		wantErr  bool
		want     []string
	}{
		{name: "cdylib", manifest: "[package]\nname = \"fx-rs\"\n\n[lib]\ncrate-type = [\"cdylib\"]\n", want: []string{"fx_rs.dll", "fx_rs.dll.lib", "libfx_rs.dylib", "libfx_rs.so"}},
		{name: "staticlib", manifest: "[package]\nname = \"fx-rs\"\n\n[lib]\ncrate-type = [\"staticlib\", \"rlib\"]\n", want: []string{"fx_rs.lib", "libfx_rs.a"}},
		{name: "default lib", manifest: "[package]\nname = \"fx-rs\"\n", want: []string{}},
		{name: "invalid manifest fails when installing", manifest: "[package\nname = \"fx-rs\"\n", wantErr: true},
		{name: "missing manifest publishes all", missing: true, want: all},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := scratch(t)
			shared := filepath.Join(root, "shared")
			release := filepath.Join(shared, "release")
			for _, name := range all {
				mustWriteFile(t, filepath.Join(release, name), name)
			}
			crate := filepath.Join(root, "crate")
			if !tc.missing {
				mustWriteFile(t, filepath.Join(crate, "Cargo.toml"), tc.manifest)
			}
			own, err := PublishDated(Target{Dir: shared, Shared: true}, crate, "fx_rs", release, time.Now())
			if tc.wantErr {
				if err == nil {
					t.Fatal("PublishDated succeeded with an invalid manifest")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if own != filepath.Join(crate, "target", "release") {
				t.Fatalf("own=%s", own)
			}
			if got := dirNames(t, own); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("published %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPublishLocalTargetCopiesNothing(t *testing.T) {
	root := scratch(t)
	release := filepath.Join(root, "release")
	mustWriteFile(t, filepath.Join(release, "libdemo.so"), "lib")
	crate := filepath.Join(root, "crate")
	own, err := Publish(Target{Dir: filepath.Join(root, "shared"), Shared: false}, crate, "demo", release)
	if err != nil {
		t.Fatal(err)
	}
	if own != filepath.Join(crate, "target", "release") {
		t.Fatalf("own=%s", own)
	}
	if _, err := os.Stat(own); !os.IsNotExist(err) {
		t.Fatalf("local target was copied into: %v", err)
	}
}

func TestPublishDatedUsesStartAndLockfile(t *testing.T) {
	now := time.Now()
	started := now.Add(-time.Hour)
	cases := []struct {
		name   string
		lockAt time.Time
		want   time.Time
	}{
		{name: "no lockfile", want: started},
		{name: "lock written during build", lockAt: started.Add(30 * time.Minute), want: started.Add(30 * time.Minute)},
		{name: "older lockfile", lockAt: started.Add(-10 * time.Minute), want: started},
		{name: "future lockfile", lockAt: now.Add(time.Hour), want: started},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := scratch(t)
			shared := filepath.Join(root, "shared")
			release := filepath.Join(shared, "release")
			mustWriteFile(t, filepath.Join(release, "libdated_rs.so"), "so")
			crate := filepath.Join(root, "crate")
			writeCrate(t, crate, "dated-rs", "\n[lib]\ncrate-type = [\"cdylib\"]\n")
			if !tc.lockAt.IsZero() {
				lock := filepath.Join(crate, "Cargo.lock")
				mustWriteFile(t, lock, "version = 3\n")
				if err := os.Chtimes(lock, tc.lockAt, tc.lockAt); err != nil {
					t.Fatal(err)
				}
			}
			own, err := PublishDated(Target{Dir: shared, Shared: true}, crate, "dated_rs", release, started)
			if err != nil {
				t.Fatal(err)
			}
			requireModTime(t, filepath.Join(own, "libdated_rs.so"), tc.want)
		})
	}
}

func TestPublishDatedNeverDatesAnArtifactInTheFuture(t *testing.T) {
	root := scratch(t)
	shared := filepath.Join(root, "shared")
	release := filepath.Join(shared, "release")
	mustWriteFile(t, filepath.Join(release, "libfuture_rs.so"), "so")
	crate := filepath.Join(root, "crate")
	writeCrate(t, crate, "future-rs", "\n[lib]\ncrate-type = [\"cdylib\"]\n")
	started := time.Now().Add(time.Hour)
	before := time.Now()
	own, err := PublishDated(Target{Dir: shared, Shared: true}, crate, "future_rs", release, started)
	if err != nil {
		t.Fatal(err)
	}
	after := time.Now()
	info, err := os.Stat(filepath.Join(own, "libfuture_rs.so"))
	if err != nil {
		t.Fatal(err)
	}
	if info.ModTime().After(after.Add(2 * time.Second)) {
		t.Fatalf("artifact dated in the future: %v (now %v)", info.ModTime(), after)
	}
	requireModTime(t, filepath.Join(own, "libfuture_rs.so"), before.Add(after.Sub(before)/2))
}

func TestPublishDatedUsesWorkspaceLockfileTimestamp(t *testing.T) {
	root := scratch(t)
	workspace := filepath.Join(root, "ws")
	mustWriteFile(t, filepath.Join(workspace, "Cargo.toml"), "[workspace]\nmembers = [\"member\"]\n")
	member := filepath.Join(workspace, "member")
	writeCrate(t, member, "member", "\n[lib]\ncrate-type = [\"cdylib\"]\n")
	shared := filepath.Join(root, "shared")
	mustWriteFile(t, filepath.Join(shared, "release", "libmember.so"), "member")

	now := time.Now()
	started := now.Add(-2 * time.Hour)
	workspaceLock := now.Add(-90 * time.Minute)
	localLock := now.Add(-30 * time.Minute)
	wsLockfile := filepath.Join(workspace, "Cargo.lock")
	mustWriteFile(t, wsLockfile, "version = 3\n")
	if err := os.Chtimes(wsLockfile, workspaceLock, workspaceLock); err != nil {
		t.Fatal(err)
	}
	localLockfile := filepath.Join(member, "Cargo.lock")
	mustWriteFile(t, localLockfile, "version = 3\n")
	if err := os.Chtimes(localLockfile, localLock, localLock); err != nil {
		t.Fatal(err)
	}

	own, err := PublishDated(Target{Dir: shared, Shared: true}, member, "member", filepath.Join(shared, "release"), started)
	if err != nil {
		t.Fatal(err)
	}
	requireModTime(t, filepath.Join(own, "libmember.so"), workspaceLock)
}
