// Package cache ports rust-anything's shared Cargo target cache. It keeps one
// target folder for every crate whose package and library names are free, and
// builds a crate with a conflicting name in its own target folder instead.
package cache

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	ownersFile = "owners.json"
	ownersLock = "owners.lock"
)

// UserCache returns the user's cache root on the current platform. Empty
// environment variables are ignored, matching the upstream resolver.
func UserCache() string {
	home := func() string {
		for _, name := range []string{"HOME", "USERPROFILE"} {
			if value := os.Getenv(name); value != "" {
				return value
			}
		}
		return os.TempDir()
	}
	if runtime.GOOS == "windows" {
		if value := os.Getenv("LOCALAPPDATA"); value != "" {
			return value
		}
		return home()
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home(), "Library", "Caches")
	}
	if value := os.Getenv("XDG_CACHE_HOME"); value != "" {
		return value
	}
	return filepath.Join(home(), ".cache")
}

// SharedDir is the shared Cargo target directory.
func SharedDir() string {
	if value := os.Getenv("CARGO_TARGET_DIR"); value != "" {
		if abs, err := filepath.Abs(value); err == nil {
			return abs
		}
		return value
	}
	return filepath.Join(UserCache(), "rust-anything", "target")
}

// Size sums file sizes under path without following symbolic links, including
// a symbolic link at path itself.
func Size(path string) uint64 {
	info, err := os.Lstat(path)
	if err != nil {
		return 0
	}
	if !info.IsDir() {
		return uint64(info.Size())
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return 0
	}
	var total uint64
	for _, entry := range entries {
		total += Size(filepath.Join(path, entry.Name()))
	}
	return total
}

// Human formats bytes with decimal units chosen so a rounded value moves to
// the next unit.
func Human(bytes uint64) string {
	units := []string{"B", "KB", "MB", "GB", "TB", "PB", "EB"}
	value := float64(bytes)
	unit := 0
	for (unit == 0 && value >= 1023.5) || (unit > 0 && value >= 1023.95) {
		if unit == len(units)-1 {
			break
		}
		value /= 1024
		unit++
	}
	if unit == 0 {
		return fmt.Sprintf("%d B", bytes)
	}
	return fmt.Sprintf("%.1f %s", value, units[unit])
}

// Target is the Cargo target directory chosen for a crate.
type Target struct {
	Dir    string `json:"dir"`
	Shared bool   `json:"shared"`
}

// TargetFor returns TargetIn(SharedDir(), crateDir).
func TargetFor(crateDir string) (Target, error) { return TargetIn(SharedDir(), crateDir) }

// TargetIn chooses the shared target when the crate's package/library names
// are free, otherwise its own target. Names are reserved under an owners lock;
// an unreadable owners file is left untouched and never lends its names out.
func TargetIn(shared, crateDir string) (out Target, err error) {
	abs, err := filepath.Abs(crateDir)
	if err != nil {
		return Target{}, err
	}
	abs = canonicalFallback(abs)
	own := Target{Dir: filepath.Join(abs, "target"), Shared: false}
	names, ok := crateNames(abs)
	if !ok || len(names) == 0 {
		return own, nil
	}
	if err := os.MkdirAll(shared, 0o755); err != nil {
		return Target{}, fmt.Errorf("creating %s: %w", shared, err)
	}
	held, err := lockShared(shared)
	if err != nil {
		return Target{}, err
	}
	defer func() {
		if unlockErr := held.unlock(); err == nil {
			err = unlockErr
			if err != nil {
				out = Target{}
			}
		}
	}()

	path := filepath.Join(shared, ownersFile)
	owners := map[string]string{}
	raw, err := os.ReadFile(path)
	if err == nil {
		var parsed map[string]string
		jsonErr := json.Unmarshal(raw, &parsed)
		if jsonErr == nil && parsed == nil {
			jsonErr = fmt.Errorf("expected an owners object")
		}
		if jsonErr != nil {
			// An unreadable list is not an empty one: handing its names to a
			// second crate would let both builds write the same artifacts.
			fmt.Fprintf(os.Stderr, "warning: %s does not read back (%v), so %s builds in its own target: delete that file to start the list over\n", path, jsonErr, abs)
			return own, nil
		}
		owners = parsed
	} else if !os.IsNotExist(err) {
		return Target{}, fmt.Errorf("reading %s: %w", path, err)
	}

	// Keep an owner whose manifest exists but cannot be read right now (Cargo
	// or an editor may be rewriting it). A missing manifest frees its names.
	for name, dir := range owners {
		keys, readable := crateNames(dir)
		if !readable {
			if info, statErr := os.Stat(filepath.Join(dir, "Cargo.toml")); statErr == nil && info.Mode().IsRegular() {
				continue
			}
			delete(owners, name)
			continue
		}
		if !containsString(keys, name) {
			delete(owners, name)
		}
	}

	mine := true
	for _, name := range names {
		if owner, taken := owners[name]; taken && !sameOwner(owner, abs) {
			mine = false
			break
		}
	}
	if mine {
		if _, existed := owners[names[0]]; !existed {
			// A new owner must not inherit the previous owner's build artifacts.
			forgetBuilds(shared, names[0])
		}
		for _, name := range names {
			owners[name] = abs
		}
	}
	if err := writeOwners(shared, owners); err != nil {
		return Target{}, err
	}
	if mine {
		return Target{Dir: shared, Shared: true}, nil
	}
	return own, nil
}

// writeOwners replaces the owners list atomically, under the same lock readers
// take. A partial write on the list itself would make every name unavailable
// until a human deleted it.
func writeOwners(shared string, owners map[string]string) error {
	path := filepath.Join(shared, ownersFile)
	var raw bytes.Buffer
	encoder := json.NewEncoder(&raw)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(owners); err != nil {
		return fmt.Errorf("encoding %s: %w", path, err)
	}
	tmp := filepath.Join(shared, fmt.Sprintf("%s.%d.tmp", ownersFile, os.Getpid()))
	if err := os.WriteFile(tmp, raw.Bytes(), 0o644); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// Cleaned describes cache cleanup in a force/dry-run-aware form.
type Cleaned struct {
	Dir     string `json:"dir"`
	Bytes   uint64 `json:"bytes"`
	Removed bool   `json:"removed"`
	FromEnv bool   `json:"from_env"`
	Exists  bool   `json:"exists"`
	DryRun  bool   `json:"dry_run"`
	Next    string `json:"next,omitempty"`
}

// Clean empties the shared target folder while preserving owners/lock, unless
// CARGO_TARGET_DIR is in use without force. Dry-run only measures.
func Clean(dryRun, force bool) (Cleaned, error) {
	fromEnv := os.Getenv("CARGO_TARGET_DIR") != ""
	return cleanIn(SharedDir(), fromEnv, dryRun, force)
}

func cleanIn(dir string, fromEnv, dryRun, force bool) (Cleaned, error) {
	measured := dir
	if canonical, err := filepath.EvalSymlinks(dir); err == nil {
		// The cache path may itself link to another volume; only the root is
		// followed, never links inside the cache.
		measured = canonical
	}
	bytes := Size(measured)
	_, statErr := os.Stat(dir)
	exists := statErr == nil
	removed := !dryRun && (!fromEnv || force) && exists
	next := ""
	if !dryRun && exists && fromEnv && !force {
		next = "rust-anything clean --force"
	}
	out := Cleaned{
		Dir:     dir,
		Bytes:   bytes,
		Removed: removed,
		FromEnv: fromEnv,
		Exists:  exists,
		DryRun:  dryRun,
		Next:    next,
	}
	if !removed {
		return out, nil
	}

	held, err := lockShared(dir)
	if err != nil {
		return Cleaned{}, err
	}
	if err := cleanEntries(dir); err != nil {
		_ = held.unlock()
		return Cleaned{}, err
	}
	if err := held.unlock(); err != nil {
		return Cleaned{}, err
	}
	return out, nil
}

func cleanEntries(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() == ownersFile || entry.Name() == ownersLock {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if isRealDirEntry(entry) {
			err = os.RemoveAll(path)
		} else {
			err = os.Remove(path)
		}
		if err != nil {
			return fmt.Errorf("removing %s: %w", path, err)
		}
	}
	return nil
}

// Forget removes cached artifact directories for packages so Cargo rebuilds
// them. A shared target is locked for the cleanup; symbolic links inside the
// cache are never followed.
func Forget(target Target, packages []string) error {
	if info, err := os.Stat(target.Dir); err != nil || !info.IsDir() {
		return nil
	}
	var held *heldLock
	if target.Shared {
		var err error
		held, err = lockShared(target.Dir)
		if err != nil {
			return err
		}
	}
	for _, name := range packages {
		forgetBuilds(target.Dir, name)
	}
	if held != nil {
		return held.unlock()
	}
	return nil
}

func forgetBuilds(shared, name string) {
	top := dirs(shared)
	profiles := append([]string{}, top...)
	for _, profile := range top {
		profiles = append(profiles, dirs(profile)...)
	}
	for _, profile := range profiles {
		for _, folder := range []string{".fingerprint", "build"} {
			dir := filepath.Join(profile, folder)
			if !realDir(dir) {
				continue
			}
			if folder == "build" {
				old := filepath.Join(dir, name)
				if realDir(old) {
					_ = os.RemoveAll(old)
				}
			}
			for _, entry := range dirs(dir) {
				base := filepath.Base(entry)
				if hashedBuildName(name, base) {
					_ = os.RemoveAll(entry)
				}
			}
		}
	}
}

func dirs(path string) []string {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil
	}
	var out []string
	for _, entry := range entries {
		if isRealDirEntry(entry) {
			out = append(out, filepath.Join(path, entry.Name()))
		}
	}
	return out
}

func hashedBuildName(name, entry string) bool {
	hash, ok := strings.CutPrefix(entry, name+"-")
	return ok && hash != "" && isHex(hash)
}

func isHex(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return false
		}
	}
	return true
}

// Install copies built to dest by renaming, dating the installed file now: a
// copy that kept its source's time would look older than a port written after
// the build it came from. It is upstream's harness::install.
func Install(built, dest string) error {
	return copyDated(built, dest, time.Now())
}

// InstallDated copies built to dest by renaming, dating it when the build that
// produced it began, or when Cargo.lock was written if that came later.
func InstallDated(built, dest, crateDir string, started time.Time) error {
	finished := time.Now()
	dated := started
	if started.After(finished) {
		dated = finished
	}
	lockPath, err := cargoLockfile(crateDir)
	if err != nil {
		return err
	}
	if info, err := os.Stat(lockPath); err == nil {
		locked := info.ModTime()
		if locked.After(started) && !locked.After(finished) {
			dated = locked
		}
	}
	return copyDated(built, dest, dated)
}

func copyDated(built, dest string, at time.Time) error {
	src, err := os.Open(built)
	if err != nil {
		return fmt.Errorf("copying %s: %w", built, err)
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return fmt.Errorf("copying %s: %w", built, err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), filepath.Base(dest)+".tmp-*")
	if err != nil {
		return fmt.Errorf("installing %s: %w", dest, err)
	}
	tmpName := tmp.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("copying %s: %w", built, err)
	}
	if _, err := io.Copy(tmp, src); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("copying %s: %w", built, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("copying %s: %w", built, err)
	}
	_ = os.Chtimes(tmpName, time.Now(), at)
	if err := os.Rename(tmpName, dest); err != nil {
		return fmt.Errorf("installing %s: %w", dest, err)
	}
	keep = true
	return nil
}

// Publish copies built library artifacts from release into the crate's own
// target/release using the current time. Shared-target builds are copied; a
// crate-local target returns its own release directory.
func Publish(target Target, crateDir, lib, release string) (string, error) {
	return PublishDated(target, crateDir, lib, release, time.Now())
}

// PublishDated is Publish with files dated to started, or to Cargo.lock when
// Cargo wrote it later during the build. Only the artifact kinds declared by
// the crate's [lib] crate-type are published; an unreadable manifest publishes
// every candidate kind.
func PublishDated(target Target, crateDir, lib, release string, started time.Time) (string, error) {
	own := filepath.Join(crateDir, "target", "release")
	if !target.Shared {
		return own, nil
	}
	if err := os.MkdirAll(own, 0o755); err != nil {
		return "", err
	}
	types, known := crateTypes(crateDir)
	builds := func(kinds ...string) bool {
		if !known {
			return true
		}
		for _, kind := range types {
			if containsString(kinds, kind) {
				return true
			}
		}
		return false
	}
	var names []string
	if builds("cdylib", "dylib") {
		names = append(names, "lib"+lib+".so", "lib"+lib+".dylib", lib+".dll", lib+".dll.lib")
	}
	if builds("staticlib") {
		names = append(names, "lib"+lib+".a", lib+".lib")
	}
	for _, name := range names {
		from := filepath.Join(release, name)
		info, err := os.Stat(from)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if err := InstallDated(from, filepath.Join(own, name), crateDir, started); err != nil {
			return "", err
		}
	}
	return own, nil
}

func canonicalFallback(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}

func sameOwner(a, b string) bool {
	x, err := filepath.Abs(a)
	if err != nil {
		x = filepath.Clean(a)
	}
	y, err := filepath.Abs(b)
	if err != nil {
		y = filepath.Clean(b)
	}
	return canonicalFallback(x) == canonicalFallback(y)
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func realDir(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir()
}

func isRealDirEntry(entry os.DirEntry) bool {
	if entry.Type()&os.ModeSymlink != 0 {
		return false
	}
	info, err := entry.Info()
	return err == nil && info.IsDir()
}

type heldLock struct {
	file    *os.File
	release func() error
}

func (l *heldLock) unlock() error {
	err := l.release()
	if closeErr := l.file.Close(); err == nil {
		err = closeErr
	}
	return err
}

func lockShared(dir string) (*heldLock, error) {
	path := filepath.Join(dir, ownersLock)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", path, err)
	}
	release, err := lockFile(f)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("locking %s: %w", path, err)
	}
	return &heldLock{file: f, release: release}, nil
}
