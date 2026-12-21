// Package canary ports the changed-answer planting core from rust-anything's src/canary.rs.
package canary

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/tolerance"
)

// Answer is the byte range of a plain `ok` answer in a case line.
type Answer struct{ Line, Start, End int }

func plainAnswer(line string) (int, int, bool) {
	if !strings.Contains(line, `"fn"`) {
		return 0, 0, false
	}
	i := strings.Index(line, `"ok"`)
	if i < 0 {
		return 0, 0, false
	}
	i = strings.IndexByte(line[i+4:], ':')
	if i < 0 {
		return 0, 0, false
	}
	pos := len(line) - len(line) + strings.Index(line, `"ok"`) + 4 + i + 1
	for pos < len(line) && (line[pos] == ' ' || line[pos] == '\t') {
		pos++
	}
	if pos >= len(line) {
		return 0, 0, false
	}
	c := line[pos]
	if c != '"' && c != '-' && !(c >= '0' && c <= '9') && !strings.HasPrefix(line[pos:], "true") && !strings.HasPrefix(line[pos:], "false") {
		return 0, 0, false
	}
	var raw json.RawMessage
	dec := json.NewDecoder(strings.NewReader(line[pos:]))
	if err := dec.Decode(&raw); err != nil {
		return 0, 0, false
	}
	return pos, pos + len(raw), true
}

func madeUp(token string) []string {
	if strings.HasSuffix(token, `"`) {
		return []string{strings.TrimSuffix(token, `"`) + `~"`}
	}
	if token == "true" || token == "false" {
		return []string{"true", "false"}
	}
	if strings.ContainsAny(token, ".eE") {
		return []string{"0.5", "1.5", "-1000.5", "1000.5"}
	}
	return []string{"0", "1"}
}

func differs(a, b string, tol float64) bool {
	var va, vb any
	if json.Unmarshal([]byte(a), &va) != nil || json.Unmarshal([]byte(b), &vb) != nil {
		return false
	}
	switch x := va.(type) {
	case string:
		y, ok := vb.(string)
		return ok && x != y
	case bool:
		y, ok := vb.(bool)
		return ok && x != y
	case float64:
		y, ok := vb.(float64)
		return ok && !tolerance.Near(x, y, tol)
	}
	return false
}

func another(token string, others []string, from int, tol float64) string {
	for i := range others {
		o := others[(from+i)%len(others)]
		if differs(token, o, tol) {
			return o
		}
	}
	for _, o := range madeUp(token) {
		if differs(token, o, tol) {
			return o
		}
	}
	return ""
}

// Plant replaces sampled plain answers with different ones from the same function or made-up values.
// It returns the new lines, changed line set, changed function count and uncovered export count.
func Plant(text string, tol float64, listed func(map[string]any) bool) ([]string, map[int]bool, int, int) {
	lines := make([]string, 0)
	for _, l := range strings.Split(text, "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	names := map[string]bool{}
	answers := map[string][]Answer{}
	for i, line := range lines {
		var c map[string]any
		if json.Unmarshal([]byte(line), &c) != nil {
			continue
		}
		name, _ := c["fn"].(string)
		if name == "" {
			if cl, ok := c["class"].(string); ok {
				name = cl
			}
		}
		if name == "" {
			continue
		}
		names[name] = true
		if listed != nil && listed(c) {
			continue
		}
		if s, e, ok := plainAnswer(line); ok {
			answers[name] = append(answers[name], Answer{i, s, e})
		}
	}
	var namesSorted []string
	for n := range names {
		namesSorted = append(namesSorted, n)
	}
	sort.Strings(namesSorted)
	var funcs []string
	for n := range answers {
		funcs = append(funcs, n)
	}
	sort.Strings(funcs)
	each := 0
	if len(answers) > 0 {
		each = 200 / len(answers)
	}
	if each < 1 {
		each = 1
	}
	if each > 8 {
		each = 8
	}
	changed := map[int]bool{}
	changedFunctions := 0
	for _, fn := range funcs {
		found := answers[fn]
		othersSet := map[string]bool{}
		for _, a := range found {
			othersSet[lines[a.Line][a.Start:a.End]] = true
		}
		var others []string
		for o := range othersSet {
			others = append(others, o)
		}
		sort.Strings(others)
		picked := each
		if picked > len(found) {
			picked = len(found)
		}
		before := len(changed)
		for i := 0; i < picked; i++ {
			a := found[i*len(found)/picked]
			token := lines[a.Line][a.Start:a.End]
			if o := another(token, others, i, tol); o != "" {
				lines[a.Line] = lines[a.Line][:a.Start] + o + lines[a.Line][a.End:]
				changed[a.Line] = true
			}
		}
		if len(changed) > before {
			changedFunctions++
		}
	}
	uncovered := len(namesSorted) - changedFunctions
	if uncovered < 0 {
		uncovered = 0
	}
	return lines, changed, changedFunctions, uncovered
}
