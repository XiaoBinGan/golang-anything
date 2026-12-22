// Package cache ports the size/human helpers from rust-anything's src/cache.rs.
package cache

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// UserCache returns the user's cache root on the current platform.
func UserCache() string {
	if runtime.GOOS == "windows" {
		if v := os.Getenv("LOCALAPPDATA"); v != "" {
			return v
		}
	} else if runtime.GOOS == "darwin" {
		if h := os.Getenv("HOME"); h != "" {
			return filepath.Join(h, "Library", "Caches")
		}
	} else if v := os.Getenv("XDG_CACHE_HOME"); v != "" {
		return v
	}
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	return os.TempDir()
}

// SharedDir is the shared Cargo target directory.
func SharedDir() string {
	if v := os.Getenv("CARGO_TARGET_DIR"); v != "" {
		if abs, err := filepath.Abs(v); err == nil {
			return abs
		}
		return v
	}
	return filepath.Join(UserCache(), "rust-anything", "target")
}

// Size sums regular-file sizes under path.
func Size(path string) uint64 {
	var total uint64
	_ = filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			if info, err := d.Info(); err == nil {
				total += uint64(info.Size())
			}
		}
		return nil
	})
	return total
}

// Human formats bytes with decimal units chosen so a rounded value moves to the next unit.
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

// TargetIn chooses the shared target when the crate's package/lib names are free, otherwise its own target.
func TargetIn(shared, crateDir string) (Target, error) {
	abs, err := filepath.Abs(crateDir)
	if err != nil {
		return Target{}, err
	}
	own := Target{Dir: filepath.Join(abs, "target"), Shared: false}
	names := crateNames(abs)
	if len(names) == 0 {
		return own, nil
	}
	if err := os.MkdirAll(shared, 0o755); err != nil {
		return Target{}, err
	}
	path := filepath.Join(shared, "owners.json")
	owners := map[string]string{}
	if raw, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(raw, &owners) != nil {
			return own, nil
		}
	}
	for name, dir := range owners {
		if _, err := os.Stat(filepath.Join(dir, "Cargo.toml")); err != nil && !sameOwner(dir, abs) {
			delete(owners, name)
		}
	}
	for _, name := range names {
		if owner, ok := owners[name]; ok && !sameOwner(owner, abs) {
			return own, nil
		}
	}
	for _, name := range names {
		owners[name] = abs
	}
	raw, _ := json.MarshalIndent(owners, "", "  ")
	raw = append(raw, '\n')
	tmp := filepath.Join(shared, fmt.Sprintf("owners.json.%d.tmp", os.Getpid()))
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return Target{}, err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return Target{}, err
	}
	return Target{Dir: shared, Shared: true}, nil
}

func sameOwner(a, b string) bool {
	x, _ := filepath.Abs(a)
	y, _ := filepath.Abs(b)
	return filepath.Clean(x) == filepath.Clean(y)
}

func crateNames(dir string) []string {
	raw, err := os.ReadFile(filepath.Join(dir, "Cargo.toml"))
	if err != nil {
		return nil
	}
	section, pkg, lib := "", "", ""
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(strings.SplitN(line, "#", 2)[0])
		if strings.HasPrefix(line, "[") {
			section = strings.Trim(line, "[]")
			continue
		}
		if key, val, ok := strings.Cut(line, "="); ok {
			val = strings.Trim(strings.TrimSpace(val), `"'`)
			if strings.TrimSpace(key) == "name" {
				if section == "package" {
					pkg = val
				}
				if section == "lib" {
					lib = val
				}
			}
			if strings.TrimSpace(key) == "path" && strings.Contains(section, "dependencies") {
				if strings.Contains(val, ".") { /* internal path decided by caller */
				}
			}
		}
	}
	if pkg == "" {
		return nil
	}
	if lib == "" {
		lib = strings.ReplaceAll(pkg, "-", "_")
	}
	if lib == pkg {
		return []string{pkg}
	}
	return []string{pkg, lib}
}

// Publish copies built library artifacts from release into the crate's own target/release.
// Shared-target builds are copied; a crate-local target returns its own release directory.
func Publish(target Target, crateDir, lib, release string) (string, error) {
	own := filepath.Join(crateDir, "target", "release")
	if !target.Shared {
		return own, nil
	}
	if err := os.MkdirAll(own, 0o755); err != nil {
		return "", err
	}
	names := []string{
		"lib" + lib + ".so", "lib" + lib + ".dylib", lib + ".dll", lib + ".dll.lib",
		"lib" + lib + ".a", lib + ".lib",
	}
	for _, name := range names {
		src := filepath.Join(release, name)
		st, err := os.Stat(src)
		if err != nil || st.IsDir() {
			continue
		}
		raw, err := os.ReadFile(src)
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(own, name), raw, 0o644); err != nil {
			return "", err
		}
	}
	return own, nil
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

// Clean empties the shared target folder while preserving owners/lock, unless CARGO_TARGET_DIR is
// in use without force. Dry-run only measures.
func Clean(dryRun, force bool) (Cleaned, error) {
	dir := SharedDir()
	fromEnv := os.Getenv("CARGO_TARGET_DIR") != ""
	st, err := os.Stat(dir)
	if os.IsNotExist(err) {
		return Cleaned{Dir: dir, FromEnv: fromEnv, DryRun: dryRun}, nil
	}
	if err != nil {
		return Cleaned{}, err
	}
	out := Cleaned{Dir: dir, Bytes: Size(dir), FromEnv: fromEnv, Exists: st.IsDir(), DryRun: dryRun}
	if dryRun {
		return out, nil
	}
	if fromEnv && !force {
		out.Next = "pass --force to clear CARGO_TARGET_DIR"
		return out, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return Cleaned{}, err
	}
	for _, e := range entries {
		if e.Name() == "owners.json" || e.Name() == "owners.lock" {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return Cleaned{}, err
		}
	}
	out.Removed = true
	return out, nil
}

// Forget removes cached artifact directories for packages so Cargo rebuilds them.
func Forget(target Target, packages []string) error {
	if st, err := os.Stat(target.Dir); err != nil || !st.IsDir() {
		return nil
	}
	for _, name := range packages {
		entries, _ := os.ReadDir(target.Dir)
		for _, profile := range entries {
			if !profile.IsDir() {
				continue
			}
			pdir := filepath.Join(target.Dir, profile.Name())
			for _, folder := range []string{".fingerprint", "build"} {
				dir := filepath.Join(pdir, folder)
				if folder == "build" {
					old := filepath.Join(dir, name)
					if st, err := os.Lstat(old); err == nil && st.IsDir() {
						_ = os.RemoveAll(old)
					}
				}
				subs, _ := os.ReadDir(dir)
				for _, sub := range subs {
					if !sub.IsDir() {
						continue
					}
					n := sub.Name()
					if strings.HasPrefix(n, name+"-") {
						rest := strings.TrimPrefix(n, name+"-")
						if rest != "" && isHex(rest) {
							_ = os.RemoveAll(filepath.Join(dir, n))
						}
					}
				}
			}
		}
	}
	return nil
}
func isHex(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return false
		}
	}
	return true
}
