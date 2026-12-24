package ts

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cache"
)

// Wanted is a Node version range declared by project metadata.
type Wanted struct {
	Source string
	Range  string
}

func isAlias(rangeText string) bool {
	if strings.Contains(rangeText, "||") {
		return false
	}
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

// Requirement is one Node version pin found in a project file. Source is the
// metadata kind (for example "engines.node" or ".tool-versions"), while File is
// the file that supplied it.
type Requirement struct {
	File   string
	Source string
	Spec   string
}

// MetBy reports whether version is one the requirement accepts. ok is false
// when the version or the declared range cannot be read.
func (r Requirement) MetBy(version string) (bool, bool) {
	v, ok := ParseVersion(version)
	if !ok {
		return false, false
	}
	if r.Source == ".tool-versions" {
		return satisfiesToolVersions(v, r.Spec)
	}
	return Satisfies(v, r.Spec)
}

// RequirementStatus is how one declared Node requirement compares with a running version.
type RequirementStatus string

const (
	RequirementMet        RequirementStatus = "met"
	RequirementMissed     RequirementStatus = "missed"
	RequirementUnreadable RequirementStatus = "unreadable"
)

// RequirementResult pairs one Requirement with its verdict for a running Node version.
// It is the structured form of doctor's project check and analyze's warning.
type RequirementResult struct {
	Requirement
	Status RequirementStatus
}

// CheckRequirements compares version with every nearest Node requirement under dir.
// It returns nil when the project declares no Node requirement. A version or range
// that cannot be read is reported as RequirementUnreadable, not as a mismatch.
func CheckRequirements(dir, version string) []RequirementResult {
	requirements := Requirements(dir)
	if len(requirements) == 0 {
		return nil
	}
	results := make([]RequirementResult, 0, len(requirements))
	for _, requirement := range requirements {
		met, readable := requirement.MetBy(version)
		status := RequirementUnreadable
		if readable {
			if met {
				status = RequirementMet
			} else {
				status = RequirementMissed
			}
		}
		results = append(results, RequirementResult{Requirement: requirement, Status: status})
	}
	return results
}

// Requirements reads the nearest pin of each kind from dir and its ancestors.
// A file that exists without a Node version is skipped, so an outer pin still
// applies; once a kind is found, an outer file of the same kind is ignored.
func Requirements(dir string) []Requirement {
	var out []Requirement
	for folder := dir; ; folder = filepath.Dir(folder) {
		for _, kind := range []struct{ source, name string }{
			{"engines.node", "package.json"},
			{".nvmrc", ".nvmrc"},
			{".node-version", ".node-version"},
			{"mise.toml", "mise.toml"},
			{"mise.toml", ".mise.toml"},
			{".tool-versions", ".tool-versions"},
		} {
			if requirementKnown(out, kind.source) {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(folder, kind.name))
			if err != nil {
				continue
			}
			text := string(raw)
			var spec string
			var ok bool
			switch kind.source {
			case "engines.node":
				spec, ok = enginesNode(text)
			case "mise.toml":
				spec, ok = miseNode(text)
			case ".tool-versions":
				spec, ok = toolVersions(text)
			default:
				spec, ok = versionFile(text)
			}
			if ok {
				out = append(out, Requirement{File: filepath.Join(folder, kind.name), Source: kind.source, Spec: spec})
			}
		}
		parent := filepath.Dir(folder)
		if parent == folder {
			break
		}
	}
	return out
}

func requirementKnown(found []Requirement, source string) bool {
	for _, r := range found {
		if r.Source == source {
			return true
		}
	}
	return false
}

func enginesNode(text string) (string, bool) {
	var packageJSON struct {
		Engines struct {
			Node json.RawMessage `json:"node"`
		} `json:"engines"`
	}
	if json.Unmarshal([]byte(stripBOM(text)), &packageJSON) != nil || len(packageJSON.Engines.Node) == 0 {
		return "", false
	}
	var node *string
	if json.Unmarshal(packageJSON.Engines.Node, &node) != nil || node == nil {
		return "", false
	}
	return strings.TrimSpace(*node), true
}

func versionFile(text string) (string, bool) {
	for _, line := range strings.Split(stripBOM(text), "\n") {
		if k := strings.IndexByte(line, '#'); k >= 0 {
			line = line[:k]
		}
		if line = strings.TrimSpace(line); line != "" {
			return line, true
		}
	}
	return "", false
}

func toolVersions(text string) (string, bool) {
	for _, line := range strings.Split(stripBOM(text), "\n") {
		if k := strings.IndexByte(line, '#'); k >= 0 {
			line = line[:k]
		}
		words := strings.Fields(line)
		if len(words) == 0 || (words[0] != "nodejs" && words[0] != "node") {
			continue
		}
		if len(words) == 1 {
			continue
		}
		return strings.Join(words[1:], " || "), true
	}
	return "", false
}

func miseNode(text string) (string, bool) {
	doc, err := cache.ParseTOMLDocument([]byte(stripBOM(text)))
	if err != nil {
		return "", false
	}
	tools, ok := doc.Values["tools"].(map[string]any)
	if !ok {
		return "", false
	}
	node, ok := tools["node"]
	if !ok {
		return "", false
	}
	switch value := node.(type) {
	case string:
		return strings.TrimSpace(value), true
	case []any:
		if len(value) == 0 {
			return "", false
		}
		switch first := value[0].(type) {
		case string:
			return strings.TrimSpace(first), true
		case map[string]any:
			version, ok := first["version"].(string)
			return strings.TrimSpace(version), ok
		}
	case map[string]any:
		version, ok := value["version"].(string)
		return strings.TrimSpace(version), ok
	}
	return "", false
}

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
		if r, ok := enginesNode(string(raw)); ok {
			add("package.json `engines.node`", r)
		}
	}
	for _, file := range []string{".nvmrc", ".node-version"} {
		if raw, err := os.ReadFile(filepath.Join(root, file)); err == nil {
			if r, ok := versionFile(string(raw)); ok {
				add("`"+file+"`", r)
			}
		}
	}
	for _, file := range []string{"mise.toml", ".mise.toml"} {
		if raw, err := os.ReadFile(filepath.Join(root, file)); err == nil {
			if v, ok := miseNode(string(raw)); ok {
				add("`"+file+"` `tools.node`", v)
			}
		}
	}
	if raw, err := os.ReadFile(filepath.Join(root, ".tool-versions")); err == nil {
		if versions, ok := toolVersions(string(raw)); ok {
			add("`.tool-versions`", versions)
		}
	}
	return out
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
		if alt == "system" {
			return true, true
		}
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

func hasPrerelease(s string) bool {
	core, _, _ := strings.Cut(s, "+")
	return strings.Contains(core, "-")
}

func alternativeHolds(v [3]uint64, text string) (bool, bool) {
	words := strings.Fields(text)
	if len(words) == 3 && words[1] == "-" {
		low, ok1 := partialVersion(words[0])
		if !ok1 {
			return false, false
		}
		high, ok2 := partialVersion(words[2])
		if !ok2 {
			return false, false
		}
		holds := versionGE(v, padVersion(low))
		switch len(high) {
		case 0:
			// Any upper endpoint accepts every version above the floor.
		case 3:
			if hasPrerelease(words[2]) {
				holds = holds && versionLT(v, padVersion(high))
			} else {
				holds = holds && versionLE(v, padVersion(high))
			}
		default:
			if b, ok := bumpVersion(high); ok {
				holds = holds && versionLT(v, b)
			}
		}
		return holds, true
	}
	var tokens []string
	pending := ""
	for _, word := range words {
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
	if rest == "" {
		return false, false
	}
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
		if len(p) == 0 {
			return false, true
		}
		if len(p) == 3 {
			return versionGT(v, low), true
		}
		if b, ok := bumpVersion(p); ok {
			return versionGE(v, b), true
		}
		return false, true
	case "<":
		if len(p) == 0 {
			return false, true
		}
		return versionLT(v, low), true
	case "<=":
		if len(p) == 0 {
			return true, true
		}
		if len(p) == 3 {
			return versionLE(v, low), true
		}
		if b, ok := bumpVersion(p); ok {
			return versionLT(v, b), true
		}
		return true, true
	case "", "=":
		if len(p) == 0 {
			return true, true
		}
		if len(p) == 3 {
			return v == low, true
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
		return nil, false
	}
	parts := strings.Split(text, ".")
	if len(parts) > 3 {
		return nil, false
	}
	var out []uint64
	wildcard := false
	for _, part := range parts {
		if part == "x" || part == "X" || part == "*" {
			wildcard = true
			continue
		}
		n, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return nil, false
		}
		// Components after a wildcard are still read and validated, but do
		// not refine the lower bound (so 22.x.4 is the same range as 22.x).
		if !wildcard {
			out = append(out, n)
		}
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
