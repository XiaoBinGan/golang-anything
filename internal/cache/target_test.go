package cache

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTargetLibraryNamesNeverShare(t *testing.T) {
	root := scratch(t)
	shared := filepath.Join(root, "shared")
	a, b, c := filepath.Join(root, "a"), filepath.Join(root, "b"), filepath.Join(root, "c")
	writeCrate(t, a, "foo-rs", "")
	writeCrate(t, b, "foo_rs", "")
	writeCrate(t, c, "bar-rs", "\n[lib]\nname = \"foo_rs\"\n")

	target, err := TargetIn(shared, a)
	if err != nil || !target.Shared {
		t.Fatalf("a=%+v err=%v", target, err)
	}
	if target, err = TargetIn(shared, b); err != nil || target.Shared {
		t.Fatalf("b shares foo_rs: %+v err=%v", target, err)
	}
	if target, err = TargetIn(shared, c); err != nil || target.Shared {
		t.Fatalf("c shares foo_rs: %+v err=%v", target, err)
	}
	if target, err = TargetIn(shared, a); err != nil || !target.Shared {
		t.Fatalf("owner lost its name: %+v err=%v", target, err)
	}

	if err := os.RemoveAll(a); err != nil {
		t.Fatal(err)
	}
	if target, err = TargetIn(shared, b); err != nil || !target.Shared {
		t.Fatalf("freed foo_rs not reusable: %+v err=%v", target, err)
	}
	if target, err = TargetIn(shared, c); err != nil || target.Shared {
		t.Fatalf("c shares b's foo_rs: %+v err=%v", target, err)
	}
}

func TestTargetInnerPathDependencyStaysLocal(t *testing.T) {
	root := scratch(t)
	shared := filepath.Join(root, "shared")
	for _, dir := range []string{"inner/helper", "inner-dev/helper", "inner-inline/helper", "outer/helper", "sibling/helper"} {
		writeCrate(t, filepath.Join(root, dir), "helper", "")
	}
	inner := filepath.Join(root, "inner")
	writeCrate(t, inner, "inner-rs", "\n[dependencies]\nhelper = { path = \"helper\" }\n")
	innerDev := filepath.Join(root, "inner-dev")
	writeCrate(t, innerDev, "inner-dev-rs", "\n[target.'cfg(unix)'.dev-dependencies.helper]\npath = \"./helper\"\n")
	innerInline := filepath.Join(root, "inner-inline")
	writeCrate(t, innerInline, "inner-inline-rs", "\n[target.\"cfg(windows)\".dependencies]\nhelper = { path = \"./helper\" }\n")
	outer := filepath.Join(root, "outer")
	writeCrate(t, outer, "outer-rs", "\n[dependencies]\nhelper = { path = \"../sibling/helper\" }\n")

	for _, dir := range []string{inner, innerDev, innerInline} {
		target, err := TargetIn(shared, dir)
		if err != nil {
			t.Fatal(err)
		}
		if target.Shared {
			t.Fatalf("%s shares a target despite an inner path dependency: %+v", dir, target)
		}
	}
	if target, err := TargetIn(shared, outer); err != nil || !target.Shared {
		t.Fatalf("outer path dependency was mistaken for an inner one: %+v err=%v", target, err)
	}
}

func TestTargetKeepsOwnerWhoseManifestIsBeingRewritten(t *testing.T) {
	root := scratch(t)
	shared := filepath.Join(root, "shared")
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	writeCrate(t, a, "fuzzy-rs", "")
	writeCrate(t, b, "fuzzy-rs", "")
	if target, err := TargetIn(shared, a); err != nil || !target.Shared {
		t.Fatalf("a=%+v err=%v", target, err)
	}

	mustWriteFile(t, filepath.Join(a, "Cargo.toml"), "")
	if target, err := TargetIn(shared, b); err != nil || target.Shared {
		t.Fatalf("unreadable manifest released its owner: %+v err=%v", target, err)
	}
	writeCrate(t, a, "fuzzy-rs", "")
	if target, err := TargetIn(shared, a); err != nil || !target.Shared {
		t.Fatalf("restored owner did not keep its name: %+v err=%v", target, err)
	}

	if err := os.Remove(filepath.Join(a, "Cargo.toml")); err != nil {
		t.Fatal(err)
	}
	if target, err := TargetIn(shared, b); err != nil || !target.Shared {
		t.Fatalf("removed manifest did not free its name: %+v err=%v", target, err)
	}
}

func TestTargetDamagedOwnersListIsNeverReused(t *testing.T) {
	damaged := []struct {
		name string
		cut  func([]byte) []byte
	}{
		{"truncated", func(raw []byte) []byte { return raw[:len(raw)/2] }},
		{"null", func([]byte) []byte { return []byte("null\n") }},
		{"wrong value type", func([]byte) []byte { return []byte("{\"fuzzy-rs\": 7}\n") }},
	}
	for _, tc := range damaged {
		t.Run(tc.name, func(t *testing.T) {
			root := scratch(t)
			shared := filepath.Join(root, "shared")
			a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
			writeCrate(t, a, "fuzzy-rs", "")
			writeCrate(t, b, "fuzzy-rs", "")
			if target, err := TargetIn(shared, a); err != nil || !target.Shared {
				t.Fatalf("a=%+v err=%v", target, err)
			}
			path := filepath.Join(shared, ownersFile)
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			broken := tc.cut(raw)
			if err := os.WriteFile(path, broken, 0o644); err != nil {
				t.Fatal(err)
			}
			target, err := TargetIn(shared, b)
			if err != nil {
				t.Fatal(err)
			}
			if target.Shared {
				t.Fatalf("damaged owners list lent fuzzy-rs to b: %+v", target)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != string(broken) {
				t.Fatalf("damaged list was rewritten:\nwant %q\ngot  %q", broken, after)
			}
		})
	}
}

func TestTargetDeletedOwnersListStartsOver(t *testing.T) {
	root := scratch(t)
	shared := filepath.Join(root, "shared")
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	writeCrate(t, a, "fuzzy-rs", "")
	writeCrate(t, b, "fuzzy-rs", "")
	if target, err := TargetIn(shared, a); err != nil || !target.Shared {
		t.Fatalf("a=%+v err=%v", target, err)
	}
	if err := os.Remove(filepath.Join(shared, ownersFile)); err != nil {
		t.Fatal(err)
	}
	if target, err := TargetIn(shared, b); err != nil || !target.Shared {
		t.Fatalf("deleted owners list did not start over: %+v err=%v", target, err)
	}
}

func TestTargetUsesCanonicalCratePath(t *testing.T) {
	root := scratch(t)
	shared := filepath.Join(root, "shared")
	actual := filepath.Join(root, "actual")
	link := filepath.Join(root, "link")
	writeCrate(t, actual, "linked-rs", "")
	if err := os.Symlink(actual, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	target, err := TargetIn(shared, link)
	if err != nil || !target.Shared {
		t.Fatalf("target=%+v err=%v", target, err)
	}
	if got := readOwners(t, shared)["linked-rs"]; got != actual {
		t.Fatalf("owner=%q, want canonical %q", got, actual)
	}
	if target.Dir != shared {
		t.Fatalf("shared target dir=%q, want %q", target.Dir, shared)
	}
}

func TestTargetTakeoverForgetsOnlyTheOldOwnersBuilds(t *testing.T) {
	root := scratch(t)
	shared := filepath.Join(root, "shared")
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	writeCrate(t, a, "fuzzy-rs", "")
	writeCrate(t, b, "fuzzy-rs", "")
	if target, err := TargetIn(shared, a); err != nil || !target.Shared {
		t.Fatalf("a=%+v err=%v", target, err)
	}
	old := []string{
		"release/build/fuzzy-rs/babdbbd54a0ea4bc/fingerprint",
		"release/.fingerprint/fuzzy-rs-0123abcd",
		"release/build/fuzzy-rs-0123abcd/out",
		"wasm32-unknown-unknown/release/build/fuzzy-rs/9f/out",
	}
	kept := []string{
		"release/build/slug-rs/77/fingerprint",
		"release/.fingerprint/fuzzy-rs-extra-0123abcd",
		"release/.fingerprint/fuzzy-0123abcd",
		"release/deps",
	}
	for _, path := range append(append([]string{}, old...), kept...) {
		mustMkdirAll(t, filepath.Join(shared, filepath.FromSlash(path)))
	}
	if target, err := TargetIn(shared, a); err != nil || !target.Shared {
		t.Fatalf("owner lost its build: %+v err=%v", target, err)
	}
	if _, err := os.Stat(filepath.Join(shared, old[0])); err != nil {
		t.Fatalf("owner's own build disappeared: %v", err)
	}
	if err := os.RemoveAll(a); err != nil {
		t.Fatal(err)
	}
	if target, err := TargetIn(shared, b); err != nil || !target.Shared {
		t.Fatalf("b did not take over: %+v err=%v", target, err)
	}
	for _, path := range old {
		if _, err := os.Lstat(filepath.Join(shared, path)); !os.IsNotExist(err) {
			t.Errorf("old build %s survived takeover (err=%v)", path, err)
		}
	}
	for _, path := range kept {
		if _, err := os.Lstat(filepath.Join(shared, path)); err != nil {
			t.Errorf("unrelated path %s was removed: %v", path, err)
		}
	}
}

func TestTargetWithoutManifestKeepsOwnTarget(t *testing.T) {
	root := scratch(t)
	target, err := TargetIn(filepath.Join(root, "shared"), filepath.Join(root, "crate"))
	if err != nil {
		t.Fatal(err)
	}
	if target.Shared || target.Dir != filepath.Join(root, "crate", "target") {
		t.Fatalf("target=%+v", target)
	}
}
