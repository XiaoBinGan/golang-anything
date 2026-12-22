//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd

package cache

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSizeAndCleanDoNotFollowChildLinks(t *testing.T) {
	root := scratch(t)
	actual := filepath.Join(root, "actual")
	link := filepath.Join(root, "cache")
	outside := filepath.Join(root, "outside")
	mustWriteFile(t, filepath.Join(actual, "payload"), string(make([]byte, 2048)))
	mustWriteFile(t, outside, string(make([]byte, 4096)))
	child := filepath.Join(actual, "child")
	if err := os.Symlink(outside, child); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(actual, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	childInfo, err := os.Lstat(child)
	if err != nil {
		t.Fatal(err)
	}
	linkedBytes := uint64(childInfo.Size())
	if got := Size(actual); got != 2048+linkedBytes {
		t.Fatalf("Size(actual)=%d, want %d", got, 2048+linkedBytes)
	}
	rootInfo, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if got := Size(link); got != uint64(rootInfo.Size()) {
		t.Fatalf("Size(root link)=%d, want link size %d", got, rootInfo.Size())
	}

	measured, err := cleanIn(link, true, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if measured.Bytes != 2048+linkedBytes || !measured.Exists || measured.Removed || !measured.DryRun || measured.Next != "" {
		t.Fatalf("dry run on linked root=%+v", measured)
	}

	cleaned, err := cleanIn(link, true, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if !cleaned.Removed || cleaned.Bytes != 2048+linkedBytes {
		t.Fatalf("clean on linked root=%+v", cleaned)
	}
	info, err := os.Stat(outside)
	if err != nil || info.Size() != 4096 {
		t.Fatalf("outside file was touched: info=%v err=%v", info, err)
	}
	if got := dirNames(t, actual); !reflect.DeepEqual(got, []string{ownersLock}) {
		t.Fatalf("linked cache left %v", got)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("cache root symlink was removed: info=%v err=%v", info, err)
	}
}

func TestForgetDoesNotFollowSymlinksInsideCache(t *testing.T) {
	t.Run("profile symlink", func(t *testing.T) {
		root := scratch(t)
		target := filepath.Join(root, "target")
		outside := filepath.Join(root, "outside")
		mustWriteFile(t, filepath.Join(outside, "build", "demo", "marker"), "kept")
		mustMkdirAll(t, target)
		if err := os.Symlink(outside, filepath.Join(target, "release")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if err := Forget(Target{Dir: target, Shared: true}, []string{"demo"}); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(outside, "build", "demo", "marker")); err != nil {
			t.Fatalf("forget followed a profile symlink out of the cache: %v", err)
		}
	})

	t.Run("hashed build symlink", func(t *testing.T) {
		root := scratch(t)
		target := filepath.Join(root, "target")
		outside := filepath.Join(root, "outside")
		mustWriteFile(t, filepath.Join(outside, "marker"), "kept")
		fingerprints := filepath.Join(target, "release", ".fingerprint")
		mustMkdirAll(t, fingerprints)
		if err := os.Symlink(outside, filepath.Join(fingerprints, "demo-dead")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if err := Forget(Target{Dir: target, Shared: true}, []string{"demo"}); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(outside, "marker")); err != nil {
			t.Fatalf("forget followed a hashed build symlink: %v", err)
		}
	})

	t.Run("target directory symlink", func(t *testing.T) {
		root := scratch(t)
		actual := filepath.Join(root, "actual")
		link := filepath.Join(root, "target-link")
		old := filepath.Join(actual, "release", "build", "demo")
		mustMkdirAll(t, old)
		if err := os.Symlink(actual, link); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if err := Forget(Target{Dir: link, Shared: true}, []string{"demo"}); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(old); !os.IsNotExist(err) {
			t.Fatalf("target-dimension symlink was not cleaned through: %v", err)
		}
		if _, err := os.Stat(filepath.Join(actual, ownersLock)); err != nil {
			t.Fatalf("lock was not taken in the linked target: %v", err)
		}
		if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("target symlink was removed: info=%v err=%v", info, err)
		}
	})
}
