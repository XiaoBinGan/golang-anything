// Package freshmissing ports the missing-repository-path analysis from rust-anything's src/fresh_missing.rs.
package freshmissing

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

// Failed is one case failure and the paths already held by its fresh folder.
type Failed struct {
	Name  string
	Error string
	Held  []string
}

// FreshMissing lists cases that name repository files and the paths they name.
type FreshMissing struct {
	Cases []string `json:"cases"`
	Paths []string `json:"paths"`
	Fresh []string `json:"fresh"`
}

var notFound = []string{"no such file", "enoent", "cannot find the file", "cannot find the path", "failed to open stream"}
var interpreters = map[string]bool{"python": true, "pypy": true, "node": true, "nodejs": true, "deno": true, "bun": true, "ruby": true, "php": true, "perl": true, "java": true, "sh": true, "bash": true, "zsh": true, "dash": true, "pwsh": true, "powershell": true, "tsx": true}
var scripts = map[string]bool{"py": true, "js": true, "mjs": true, "cjs": true, "ts": true, "mts": true, "cts": true, "tsx": true, "rb": true, "php": true, "go": true, "jar": true, "sh": true, "ps1": true}

// Find returns cases whose errors name existing repository paths not already held.
func Find(repo string, run []string, failed []Failed) *FreshMissing {
	out := &FreshMissing{}
	paths := map[string]bool{}
	for _, f := range failed {
		var named []string
		for p := range namedPaths(f.Error, run) {
			clean := filepath.ToSlash(filepath.Clean(p))
			if strings.HasPrefix(clean, "../") || clean == ".." || filepath.IsAbs(clean) {
				continue
			}
			if _, err := os.Stat(filepath.Join(repo, filepath.FromSlash(clean))); err != nil {
				continue
			}
			skip := false
			for _, h := range f.Held {
				h = filepath.ToSlash(filepath.Clean(h))
				if h == "" || h == "." {
					continue
				}
				if strings.HasPrefix(clean, h+"/") || strings.HasPrefix(h, clean+"/") {
					skip = true
					break
				}
			}
			if !skip {
				named = append(named, clean)
			}
		}
		if len(named) > 0 {
			out.Cases = append(out.Cases, f.Name)
			for _, p := range named {
				paths[p] = true
			}
		}
	}
	if len(out.Cases) == 0 {
		return nil
	}
	for p := range paths {
		out.Paths = append(out.Paths, p)
	}
	sort.Strings(out.Paths)
	fresh := map[string]bool{}
	for _, p := range out.Paths {
		if i := strings.IndexByte(p, '/'); i > 0 {
			fresh[p[:i]] = true
		} else {
			fresh[p] = true
		}
	}
	for p := range fresh {
		out.Fresh = append(out.Fresh, p)
	}
	sort.Strings(out.Fresh)
	return out
}

func namedPaths(errorText string, run []string) map[string]bool {
	own := map[string]bool{}
	for _, w := range run[:programEnd(run)] {
		if base := filepath.Base(w); base != "." && base != "/" {
			own[base] = true
		}
	}
	usage, lines := []string{}, []string{}
	for _, line := range strings.Split(errorText, "\n") {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "usage") {
			usage = append(usage, line)
		} else {
			lines = append(lines, line)
		}
	}
	for _, line := range usage {
		for _, w := range words(line) {
			own[w] = true
		}
	}
	found := map[string]bool{}
	for _, line := range lines {
		lower := strings.ToLower(line)
		missing := false
		for _, phrase := range notFound {
			if strings.Contains(lower, phrase) {
				missing = true
				break
			}
		}
		for _, w := range append(quoted(line), words(line)...) {
			if p, ok := asPath(w); ok && (missing || strings.Contains(p, "/") || strings.Contains(p, ".")) && !own[p] {
				found[p] = true
			}
		}
	}
	return found
}

func programEnd(run []string) int {
	if len(run) == 0 {
		return 0
	}
	name := strings.ToLower(filepath.Base(run[0]))
	name = strings.TrimSuffix(name, ".exe")
	name = strings.TrimRightFunc(name, func(r rune) bool { return unicode.IsDigit(r) || r == '.' })
	if !interpreters[name] {
		for i := 1; i < len(run); i++ {
			ext := strings.TrimPrefix(filepath.Ext(run[i]), ".")
			if scripts[ext] {
				return min(i+2, len(run))
			}
		}
		return min(1, len(run))
	}
	for i := 1; i < len(run); i++ {
		if !strings.HasPrefix(run[i], "-") {
			return min(i+2, len(run))
		}
	}
	return len(run)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func quoted(line string) []string {
	var out []string
	for i := 0; i < len(line); i++ {
		if line[i] != '\'' && line[i] != '"' && line[i] != '`' {
			continue
		}
		q := line[i]
		if i > 0 {
			r := []rune(line[:i])
			if len(r) > 0 && (unicode.IsLetter(r[len(r)-1]) || unicode.IsDigit(r[len(r)-1])) {
				continue
			}
		}
		j := strings.IndexByte(line[i+1:], q)
		if j < 0 {
			continue
		}
		end := i + 1 + j
		inner := line[i+1 : end]
		if strings.Contains(inner, " ") && strings.ContainsAny(inner, "/\\.") {
			out = append(out, inner)
		}
		i = end
	}
	return out
}

func words(line string) []string {
	return strings.FieldsFunc(line, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("\"'`(){}<>,;=|", r) })
}

func asPath(word string) (string, bool) {
	word = strings.ReplaceAll(word, "\\", "/")
	if strings.HasPrefix(word, "[REPO]") {
		return "", false
	}
	word = strings.TrimPrefix(word, "[CWD]/")
	word = strings.TrimLeft(word, "[")
	word = strings.TrimRight(word, ":.!?]/")
	if strings.Contains(word, ":") {
		parts := strings.SplitN(word, ":", 2)
		if len(parts[1]) > 0 && parts[1][0] >= '0' && parts[1][0] <= '9' {
			return "", false
		}
	}
	if word == "" || word == "." || strings.HasPrefix(word, "/") || strings.HasPrefix(word, "../") {
		return "", false
	}
	clean := filepath.ToSlash(filepath.Clean(word))
	if clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, ":") {
		return "", false
	}
	return clean, true
}

// Warning renders the fresh-missing warning.
func Warning(m *FreshMissing) string {
	if m == nil {
		return ""
	}
	shown := m.Paths
	more := 0
	if len(shown) > 5 {
		more = len(shown) - 5
		shown = shown[:5]
	}
	paths := strings.Join(shown, ", ")
	if more > 0 {
		paths += fmt.Sprintf(" and %d more", more)
	}
	flags := make([]string, len(m.Fresh))
	for i, p := range m.Fresh {
		flags[i] = "--fresh " + p
	}
	cases, errors := "cases", "errors that name"
	if len(m.Cases) == 1 {
		cases, errors = "case", "an error that names"
	}
	return fmt.Sprintf("Warning: %d %s failed with %s a path in the repository (%s), and --fresh was not given: each case runs in its own folder without the repository's files, so the recording may hold the app failing to open them. Record again with the same command plus `%s`, before the `--`.", len(m.Cases), cases, errors, paths, strings.Join(flags, " "))
}
