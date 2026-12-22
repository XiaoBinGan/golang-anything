package cache

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestHumanBoundaries(t *testing.T) {
	cases := map[uint64]string{
		0:                      "0 B",
		512:                    "512 B",
		1023:                   "1023 B",
		1024:                   "1.0 KB",
		1536:                   "1.5 KB",
		1048000:                "1023.4 KB",
		1048575:                "1.0 MB",
		3 * 1024 * 1024 * 1024: "3.0 GB",
		1073741823:             "1.0 GB",
		(1 << 40) - 1:          "1.0 TB",
		1 << 50:                "1.0 PB",
		^uint64(0):             "16.0 EB",
	}
	for bytes, want := range cases {
		if got := Human(bytes); got != want {
			t.Errorf("Human(%d)=%q want %q", bytes, got, want)
		}
	}
}

func TestSizeCountsFilesNotDirectoryEntries(t *testing.T) {
	root := scratch(t)
	mustWriteFile(t, filepath.Join(root, "hello"), "hello")
	mustWriteFile(t, filepath.Join(root, "sub", "seven"), "1234567")
	if got := Size(root); got != 12 {
		t.Fatalf("Size=%d, want 12", got)
	}
	if got := Size(filepath.Join(root, "missing")); got != 0 {
		t.Fatalf("Size(missing)=%d", got)
	}
}

func TestCleanInMissingFolder(t *testing.T) {
	root := scratch(t)
	missing := filepath.Join(root, "missing")
	for _, tc := range []struct {
		name                   string
		fromEnv, dryRun, force bool
	}{
		{name: "normal"},
		{name: "env and force", fromEnv: true, force: true},
		{name: "dry run", dryRun: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := cleanIn(missing, tc.fromEnv, tc.dryRun, tc.force)
			if err != nil {
				t.Fatal(err)
			}
			if out.Dir != missing || out.Bytes != 0 || out.Exists || out.Removed || out.DryRun != tc.dryRun || out.FromEnv != tc.fromEnv || out.Next != "" {
				t.Fatalf("out=%+v", out)
			}
		})
	}
}

func TestCleanInRespectsDryRunAndEnvForce(t *testing.T) {
	cases := []struct {
		name        string
		fromEnv     bool
		dryRun      bool
		force       bool
		wantRemoved bool
		wantNext    string
		wantFile    bool
	}{
		{name: "env without force", fromEnv: true, wantNext: "rust-anything clean --force", wantFile: true},
		{name: "dry run with env", fromEnv: true, dryRun: true, wantFile: true},
		{name: "dry run with force", dryRun: true, force: true, wantFile: true},
		{name: "normal clean", wantRemoved: true},
		{name: "env clean with force", fromEnv: true, force: true, wantRemoved: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := scratch(t)
			target := filepath.Join(root, "target")
			payload := filepath.Join(target, "file.txt")
			mustWriteFile(t, payload, "hello")
			out, err := cleanIn(target, tc.fromEnv, tc.dryRun, tc.force)
			if err != nil {
				t.Fatal(err)
			}
			if out.Dir != target || out.Bytes != 5 || !out.Exists || out.DryRun != tc.dryRun || out.FromEnv != tc.fromEnv {
				t.Fatalf("out=%+v", out)
			}
			if out.Removed != tc.wantRemoved || out.Next != tc.wantNext {
				t.Fatalf("out=%+v, want removed=%v next=%q", out, tc.wantRemoved, tc.wantNext)
			}
			if _, err := os.Stat(target); err != nil {
				t.Fatalf("cache folder itself was removed: %v", err)
			}
			_, fileErr := os.Stat(payload)
			if exists := fileErr == nil; exists != tc.wantFile {
				t.Fatalf("payload exists=%v, want %v (err=%v)", exists, tc.wantFile, fileErr)
			}
			if tc.wantRemoved {
				if got := dirNames(t, target); !reflect.DeepEqual(got, []string{ownersLock}) {
					t.Fatalf("after clean left %v", got)
				}
			}
		})
	}
}

func TestCleanKeepsOwnersAndLock(t *testing.T) {
	root := scratch(t)
	target := filepath.Join(root, "target")
	owners := "{\n  \"fuzzy-rs\": \"/somewhere\"\n}\n"
	mustWriteFile(t, filepath.Join(target, ownersFile), owners)
	mustWriteFile(t, filepath.Join(target, ownersLock), "")
	mustWriteFile(t, filepath.Join(target, "release", ".fingerprint", "x"), "x")
	out, err := cleanIn(target, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Removed || !out.Exists || out.Bytes == 0 {
		t.Fatalf("out=%+v", out)
	}
	if got := dirNames(t, target); !reflect.DeepEqual(got, []string{ownersFile, ownersLock}) {
		t.Fatalf("after clean left %v", got)
	}
	raw, err := os.ReadFile(filepath.Join(target, ownersFile))
	if err != nil || string(raw) != owners {
		t.Fatalf("owners changed: %q err=%v", raw, err)
	}
}

func TestForgetHashedBuildFolders(t *testing.T) {
	root := scratch(t)
	target := filepath.Join(root, "target")
	removed := []string{
		"release/build/demo",
		"release/build/demo-abc123",
		"release/build/demo-A1B2",
		"release/.fingerprint/demo-abc123",
		"release/.fingerprint/demo-A1B2",
		"wasm32-unknown-unknown/release/build/demo-abc123",
		"wasm32-unknown-unknown/release/.fingerprint/demo-abc123",
	}
	kept := []string{
		"release/.fingerprint/demo",
		"release/.fingerprint/demo-nothex",
		"release/.fingerprint/demo-extra-abc",
		"release/.fingerprint/other-abc",
		"release/build/demo-nothex",
		"release/build/demo-extra-abc",
		"release/build/other-abc",
	}
	for _, path := range append(append([]string{}, removed...), kept...) {
		mustMkdirAll(t, filepath.Join(target, filepath.FromSlash(path)))
	}
	if err := Forget(Target{Dir: target, Shared: true}, []string{"demo"}); err != nil {
		t.Fatal(err)
	}
	for _, path := range removed {
		if _, err := os.Lstat(filepath.Join(target, filepath.FromSlash(path))); !os.IsNotExist(err) {
			t.Errorf("%s survived forget (err=%v)", path, err)
		}
	}
	for _, path := range kept {
		if _, err := os.Lstat(filepath.Join(target, filepath.FromSlash(path))); err != nil {
			t.Errorf("%s was removed: %v", path, err)
		}
	}
	if _, err := os.Stat(filepath.Join(target, ownersLock)); err != nil {
		t.Fatalf("forget did not use the owners lock: %v", err)
	}
	if err := Forget(Target{Dir: filepath.Join(root, "missing"), Shared: true}, []string{"demo"}); err != nil {
		t.Fatalf("missing target: %v", err)
	}
}

func TestUserCacheIgnoresEmptyFallbacks(t *testing.T) {
	root := scratch(t)
	profile := filepath.Join(root, "profile")
	var want string
	switch runtime.GOOS {
	case "windows":
		t.Setenv("LOCALAPPDATA", "")
		t.Setenv("HOME", "")
		t.Setenv("USERPROFILE", profile)
		want = profile
	case "darwin":
		t.Setenv("HOME", "")
		t.Setenv("USERPROFILE", profile)
		want = filepath.Join(profile, "Library", "Caches")
	default:
		t.Setenv("XDG_CACHE_HOME", "")
		t.Setenv("HOME", "")
		t.Setenv("USERPROFILE", profile)
		want = filepath.Join(profile, ".cache")
	}
	if got := UserCache(); got != want {
		t.Fatalf("UserCache=%q, want %q", got, want)
	}
}
