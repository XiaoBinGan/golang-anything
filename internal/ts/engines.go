package ts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// Wanted is a Node version range declared by project metadata.
type Wanted struct {
	Source string
	Range  string
}

func isAlias(rangeText string) bool {
	lower := strings.ToLower(strings.TrimSpace(rangeText))
	if strings.HasPrefix(lower, "lts") {
		return true
	}
	switch lower {
	case "node", "stable", "latest", "current", "system", "iojs":
		return true
	}
	return false
}

func stripBOM(s string) string { return strings.TrimPrefix(s, "\ufeff") }

// WantedFor reads package.json engines.node, .nvmrc/.node-version, mise.toml and .tool-versions.
func WantedFor(root string) []Wanted {
	var out []Wanted
	add := func(source, r string) {
		r = strings.TrimSpace(r)
		if r != "" && !isAlias(r) {
			out = append(out, Wanted{source, r})
		}
	}
	if raw, err := os.ReadFile(filepath.Join(root, "package.json")); err == nil {
		var p struct {
			Engines struct {
				Node string `json:"node"`
			} `json:"engines"`
		}
		if json.Unmarshal([]byte(stripBOM(string(raw))), &p) == nil {
			add("package.json `engines.node`", p.Engines.Node)
		}
	}
	for _, file := range []string{".nvmrc", ".node-version"} {
		if raw, err := os.ReadFile(filepath.Join(root, file)); err == nil {
			for _, line := range strings.Split(stripBOM(string(raw)), "\n") {
				if k := strings.IndexByte(line, '#'); k >= 0 {
					line = line[:k]
				}
				if line = strings.TrimSpace(line); line != "" {
					add("`"+file+"`", line)
					break
				}
			}
		}
	}
	for _, file := range []string{"mise.toml", ".mise.toml"} {
		if raw, err := os.ReadFile(filepath.Join(root, file)); err == nil {
			if v := miseNodeVersion(string(raw)); v != "" {
				add("`"+file+"` `tools.node`", v)
			}
		}
	}
	if raw, err := os.ReadFile(filepath.Join(root, ".tool-versions")); err == nil {
		for _, line := range strings.Split(stripBOM(string(raw)), "\n") {
			if k := strings.IndexByte(line, '#'); k >= 0 {
				line = line[:k]
			}
			words := strings.Fields(line)
			if len(words) > 0 && (words[0] == "nodejs" || words[0] == "node") {
				versions := words[1:]
				hasSystem := false
				for _, v := range versions {
					if v == "system" {
						hasSystem = true
					}
				}
				if len(versions) > 0 && !hasSystem && (len(versions) > 1 || !isAlias(versions[0])) {
					out = append(out, Wanted{"`.tool-versions`", strings.Join(versions, " || ")})
				}
				break
			}
		}
	}
	return out
}

func miseNodeVersion(text string) string {
	// Minimal [tools] node parsing: string, array[0], or inline { version = "..." }.
	section := ""
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			section = strings.Trim(line, "[]")
			continue
		}
		if section != "tools" {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(key) != "node" {
			continue
		}
		val = strings.TrimSpace(val)
		if strings.HasPrefix(val, `"`) || strings.HasPrefix(val, `'`) {
			return strings.Trim(val, `"'`)
		}
		if strings.HasPrefix(val, "[") {
			var list []string
			if json.Unmarshal([]byte(strings.ReplaceAll(val, "'", `"`)), &list) == nil && len(list) > 0 {
				return list[0]
			}
		}
		if strings.Contains(val, "version") {
			if i := strings.Index(val, "="); i >= 0 {
				v := strings.TrimSpace(val[i+1:])
				return strings.Trim(v, `"'{},`)
			}
		}
	}
	return ""
}
