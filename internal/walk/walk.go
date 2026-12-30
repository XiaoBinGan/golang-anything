// Package walk ports rust-anything's src/walk.rs: path identity helpers, root
// resolution, recursive and parallel directory walks that respect ignore
// files (including Git's global excludes and .jj boundaries), source-folder
// filtering, and generated bridge/port exclusions.
package walk

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Canonical resolves symlinks and makes the path absolute like Rust's
// walk::Canonical helper. Windows' \\?\ verbatim prefix is removed so the
// result can be passed to tools such as java -cp or -D.
func Canonical(path string) (string, error) {
	p, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	p, err = filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	return stripVerbatimPrefix(p), nil
}

func stripVerbatimPrefix(path string) string {
	rest, ok := strings.CutPrefix(path, `\\?\`)
	if !ok || strings.HasPrefix(rest, `UNC\`) {
		return path
	}
	return rest
}

// ResolveRoot resolves an existing folder for analyze/log/rules commands. A
// missing path is reported as "no folder <path>", not as an OS error; other
// failures, such as a permission error, keep their cause.
func ResolveRoot(root string) (string, error) {
	if err := requireExistingPath(root, ""); err != nil {
		return "", err
	}
	p, err := Canonical(root)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", root, err)
	}
	return p, nil
}

func requireExistingPath(path, hint string) error {
	_, err := os.Stat(path)
	if err == nil {
		return nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("no folder %s%s", path, hint)
	}
	return fmt.Errorf("reading %s: %w", path, err)
}

// ResolveWorkloadRoot is ResolveRoot for commands that run a workload in the folder.
func ResolveWorkloadRoot(root, command string) (string, error) {
	p, err := ResolveRoot(root)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(p)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", fmt.Errorf("%s is a file; `%s` takes the folder of the repository", root, command)
	}
	return p, nil
}

// IsFileURL reports whether url uses the case-insensitive file:// scheme.
func IsFileURL(s string) bool {
	return len(s) >= 7 && strings.EqualFold(s[:7], "file://")
}

// IsLocalFileURL reports whether a file URL has an empty or localhost authority.
func IsLocalFileURL(s string) bool {
	if !IsFileURL(s) {
		return false
	}
	rest := s[7:]
	host := rest
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		host = rest[:i]
	}
	if host == "" || strings.EqualFold(host, "localhost") {
		return true
	}
	if strings.Contains(rest, "/") || !strings.Contains(rest, "%") {
		return false
	}
	decoded, err := url.PathUnescape(rest)
	if err != nil {
		return false
	}
	return (strings.HasPrefix(decoded, "/") && !strings.HasPrefix(decoded, "//")) || HasDrive(decoded)
}

// HasDrive reports whether a path starts with C:/ or C:\.
func HasDrive(p string) bool {
	return len(p) >= 3 && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) && p[1] == ':' && (p[2] == '/' || p[2] == '\\')
}

// FileURLPath extracts a local file URL path, percent-decoded; the bool is false for remote URLs.
func FileURLPath(raw, root string) (string, bool) {
	if !IsLocalFileURL(raw) {
		return "", false
	}
	p := raw[7:]
	if i := strings.IndexByte(p, '/'); i >= 0 && strings.EqualFold(p[:i], "localhost") {
		p = p[i:]
	} else if strings.EqualFold(p, "localhost") {
		p = "/"
	}
	decoded, err := url.PathUnescape(p)
	if err != nil {
		return "", false
	}
	if strings.HasPrefix(decoded, "/") && HasDrive(decoded[1:]) && HasDrive(root) {
		return decoded[1:], true
	}
	return decoded, true
}

const neverDirsList = "node_modules target vendor .git dist build"

// NeverHoldsSource reports whether a directory name is never a source root. The
// switch avoids a package-level map, so linking walk adds no init task.
func NeverHoldsSource(name string) bool {
	switch name {
	case "node_modules", "target", "vendor", ".git", "dist", "build":
		return true
	}
	return false
}

// NeverHoldsSource reports whether a folder name is a dependency, output or VCS folder.
