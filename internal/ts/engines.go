package ts

import (
	"encoding/json"
	"os"
	"os/exec"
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

// ParseVersion parses a three-component Node version (v prefix and prerelease/build suffix allowed).
func ParseVersion(text string) ([3]uint64, bool) {
	p, ok := partialVersion(strings.TrimSpace(text))
	if !ok || len(p) != 3 {
		return [3]uint64{}, false
	}
	return padVersion(p), true
}

// Satisfies reports whether version matches a Node semver range. ok is false for unreadable ranges.
func Satisfies(version [3]uint64, rangeText string) (bool, bool) {
	any := false
	for _, alt := range strings.Split(rangeText, "||") {
		holds, ok := alternativeHolds(version, strings.TrimSpace(alt))
		if !ok {
			return false, false
		}
		any = any || holds
	}
	return any, true
}

func satisfiesToolVersions(version [3]uint64, rangeText string) (bool, bool) {
	allReadable := true
	for _, alt := range strings.Split(rangeText, " || ") {
		holds, ok := alternativeHolds(version, alt)
		if !ok {
			allReadable = false
			continue
		}
		if holds {
			return true, true
		}
	}
	return false, allReadable
}

func hasPrerelease(s string) bool { return strings.ContainsAny(s, "-+") }

func alternativeHolds(v [3]uint64, text string) (bool, bool) {
	if low, high, ok := strings.Cut(text, " - "); ok {
		lp, ok1 := partialVersion(strings.TrimSpace(low))
		if !ok1 {
			return false, false
		}
		hp, ok2 := partialVersion(strings.TrimSpace(high))
		if !ok2 {
			return false, false
		}
		if !versionGE(v, padVersion(lp)) {
			return false, true
		}
		if len(hp) == 3 {
			if hasPrerelease(strings.TrimSpace(high)) {
				return versionLT(v, padVersion(hp)), true
			}
			return versionLE(v, padVersion(hp)), true
		}
		if len(hp) == 0 {
			return true, true
		}
		if b, ok := bumpVersion(hp); ok {
			return versionLT(v, b), true
		}
		return true, true
	}
	tokens := []string{}
	pending := ""
	for _, word := range strings.Fields(text) {
		if onlyOps(word) {
			pending += word
			continue
		}
		tokens = append(tokens, pending+word)
		pending = ""
	}
	if pending != "" {
		return false, false
	}
	holds := true
	for _, tok := range tokens {
		h, ok := comparatorHolds(v, tok)
		if !ok {
			return false, false
		}
		holds = holds && h
	}
	return holds, true
}

func onlyOps(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !strings.ContainsRune("<>=", r) && r != '^' && r != '~' {
			return false
		}
	}
	return true
}

func comparatorHolds(v [3]uint64, token string) (bool, bool) {
	split := 0
	for split < len(token) && strings.ContainsRune("<=>^~", rune(token[split])) {
		split++
	}
	op, rest := token[:split], token[split:]
	p, ok := partialVersion(rest)
	if !ok {
		return false, false
	}
	low := padVersion(p)
	if len(p) == 3 && v == low && hasPrerelease(rest) {
		switch op {
		case ">", ">=", "~", "~>", "^":
			return true, true
		case "<", "<=", "", "=":
			return false, true
		}
		return false, false
	}
	switch op {
	case ">=":
		return versionGE(v, low), true
	case ">":
		if len(p) == 3 {
			return versionGT(v, low), true
		}
		return len(p) > 0 && func() bool { b, ok := bumpVersion(p); return ok && versionGE(v, b) }(), true
	case "<":
		return len(p) > 0 && versionLT(v, low), true
	case "<=":
		if len(p) == 3 {
			return versionLE(v, low), true
		}
		if len(p) == 0 {
			return true, true
		}
		if b, ok := bumpVersion(p); ok {
			return versionLT(v, b), true
		}
		return true, true
	case "", "=":
		if len(p) == 3 {
			return v == low, true
		}
		if len(p) == 0 {
			return true, true
		}
		if b, ok := bumpVersion(p); ok {
			return versionGE(v, low) && versionLT(v, b), true
		}
		return versionGE(v, low), true
	case "~", "~>":
		if len(p) == 0 {
			return true, true
		}
		n := len(p)
		if n > 2 {
			n = 2
		}
		if b, ok := bumpVersion(p[:n]); ok {
			return versionGE(v, low) && versionLT(v, b), true
		}
		return versionGE(v, low), true
	case "^":
		if len(p) == 0 {
			return true, true
		}
		keep := len(p)
		for i, x := range p {
			if x != 0 {
				keep = i + 1
				break
			}
		}
		if keep > len(p) {
			keep = len(p)
		}
		if b, ok := bumpVersion(p[:keep]); ok {
			return versionGE(v, low) && versionLT(v, b), true
		}
		return versionGE(v, low), true
	}
	return false, false
}

func partialVersion(text string) ([]uint64, bool) {
	text = strings.TrimPrefix(strings.TrimPrefix(text, "v"), "V")
	if i := strings.IndexAny(text, "-+"); i >= 0 {
		text = text[:i]
	}
	if text == "" {
		return nil, true
	}
	parts := strings.Split(text, ".")
	if len(parts) > 3 {
		return nil, false
	}
	var out []uint64
	for _, part := range parts {
		if part == "x" || part == "X" || part == "*" {
			break
		}
		var n uint64
		if part == "" {
			return nil, false
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return nil, false
			}
			n = n*10 + uint64(r-'0')
		}
		out = append(out, n)
	}
	return out, true
}

func padVersion(p []uint64) [3]uint64 {
	var out [3]uint64
	for i := 0; i < len(p) && i < 3; i++ {
		out[i] = p[i]
	}
	return out
}
func versionGE(a, b [3]uint64) bool {
	return a[0] > b[0] || (a[0] == b[0] && (a[1] > b[1] || (a[1] == b[1] && a[2] >= b[2])))
}
func versionGT(a, b [3]uint64) bool { return !versionLE(a, b) }
func versionLE(a, b [3]uint64) bool { return versionGE(b, a) }
func versionLT(a, b [3]uint64) bool { return !versionGE(a, b) }
func bumpVersion(p []uint64) ([3]uint64, bool) {
	out := padVersion(p)
	max := ^uint64(0)
	if len(p) == 0 {
		return [3]uint64{max, max, max}, true
	}
	n := len(p)
	if out[n-1] == max {
		carried := false
		for i := n - 2; i >= 0; i-- {
			if out[i] != max {
				out[i]++
				for j := i + 1; j < 3; j++ {
					out[j] = 0
				}
				carried = true
				break
			}
		}
		if !carried {
			return [3]uint64{}, false
		}
	} else {
		out[n-1]++
	}
	for i := n; i < 3; i++ {
		out[i] = 0
	}
	return out, true
}

// Mismatches compares the running Node version with project-declared ranges.
func Mismatches(root, running string) []string {
	version, ok := ParseVersion(running)
	if !ok {
		return nil
	}
	var out []string
	for _, w := range WantedFor(root) {
		satisfies, readable := Satisfies(version, w.Range)
		if w.Source == "`.tool-versions`" {
			satisfies, readable = satisfiesToolVersions(version, w.Range)
		}
		if !readable {
			out = append(out, w.Source+" asks for Node `"+w.Range+"`, which this check cannot read: compare it with this machine's Node "+strings.TrimSpace(running)+" by hand")
			continue
		}
		if !satisfies {
			out = append(out, "this machine runs Node "+strings.TrimSpace(running)+" and "+w.Source+" asks for `"+w.Range+"`: `npm ci` may refuse it, and `record`, `diff`, `gate` and `bench` would run the original under another Node than the project's. Switch Node (`nvm use`, `mise use`) before recording")
		}
	}
	return out
}

// Check probes node --version and reports version mismatches; no node means no checks.
func Check(root string) []string {
	if len(WantedFor(root)) == 0 {
		return nil
	}
	raw, err := exec.Command("node", "--version").Output()
	if err != nil {
		return nil
	}
	return Mismatches(root, strings.TrimSpace(string(raw)))
}
