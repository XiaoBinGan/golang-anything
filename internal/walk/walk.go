// Package walk ports the path-identity helpers from rust-anything's src/walk.rs.
// The full ignore-rule walker is tracked as remaining migration work.
package walk

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Canonical resolves symlinks like Rust's walk::Canonical helper.
func Canonical(path string) (string, error) {
	p, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	p, err = filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	return p, nil
}

// ResolveRoot resolves an existing folder for analyze/log/rules commands.
func ResolveRoot(root string) (string, error) {
	if _, err := os.Stat(root); err != nil {
		return "", fmt.Errorf("no folder %s", root)
	}
	p, err := Canonical(root)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", root, err)
	}
	return p, nil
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

var neverDirs = map[string]bool{"node_modules": true, "target": true, "vendor": true, ".git": true, "dist": true, "build": true}

// NeverHoldsSource reports whether a folder name is a dependency, output or VCS folder.
func NeverHoldsSource(name string) bool { return neverDirs[name] }
