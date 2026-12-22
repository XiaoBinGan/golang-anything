package walk

import (
	"os"
	"path/filepath"
	"strings"
)

// loadGlobalIgnoreRules mirrors ignore::gitignore::GitignoreBuilder::build_global.
// Git's global excludes are rooted at the process working directory, as they
// are in the Rust crate; patterns without a slash still match by basename for
// walks elsewhere. Configuration and file read errors are deliberately quiet:
// a broken global config must not abort a repository walk.
func loadGlobalIgnoreRules() (*ignoreRuleSet, string) {
	cwd, err := os.Getwd()
	if err == nil {
		cwd = filepath.Clean(cwd)
	} else {
		cwd = ""
	}
	path, ok := gitGlobalExcludesPath()
	if !ok {
		return nil, cwd
	}
	rules, err := loadIgnoreRules(path)
	if err != nil {
		return nil, cwd
	}
	return rules, cwd
}

// gitGlobalExcludesPath resolves core.excludesFile with Git's precedence:
// GIT_CONFIG_GLOBAL, ~/.gitconfig, $XDG_CONFIG_HOME/git/config, the system
// config, then $XDG_CONFIG_HOME/git/ignore. GIT_CONFIG_GLOBAL replaces both
// user config files only when it yields an excludesFile value, matching the
// ignore crate's fallback chain.
func gitGlobalExcludesPath() (string, bool) {
	home := os.Getenv("HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	var candidates []string
	if path := os.Getenv("GIT_CONFIG_GLOBAL"); path != "" {
		candidates = append(candidates, path)
	}
	if home != "" {
		candidates = append(candidates, filepath.Join(home, ".gitconfig"))
	}
	xdg := os.Getenv("XDG_CONFIG_HOME")
	if xdg == "" && home != "" {
		xdg = filepath.Join(home, ".config")
	}
	if xdg != "" {
		candidates = append(candidates, filepath.Join(xdg, "git", "config"))
	}
	if path := os.Getenv("GIT_CONFIG_SYSTEM"); path != "" {
		candidates = append(candidates, path)
	} else {
		candidates = append(candidates, "/etc/gitconfig")
	}
	for _, config := range candidates {
		if value := excludesFileFromConfig(config); value != "" {
			return expandGlobalTilde(value, home), true
		}
	}
	if xdg == "" {
		return "", false
	}
	return filepath.Join(xdg, "git", "ignore"), true
}

func excludesFileFromConfig(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(line[:eq]), "excludesfile") {
			continue
		}
		value := strings.TrimSpace(line[eq+1:])
		if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
			value = strings.TrimSpace(value[1 : len(value)-1])
		}
		if value != "" {
			return value
		}
	}
	return ""
}

func expandGlobalTilde(path, home string) string {
	if home == "" || !strings.HasPrefix(path, "~") {
		return path
	}
	rest := path[1:]
	if rest != "" && rest[0] != '/' && rest[0] != '\\' {
		// Git's ~user form is not expanded by the ignore crate.
		return path
	}
	return filepath.Join(home, filepath.FromSlash(strings.TrimPrefix(rest, "/")))
}
