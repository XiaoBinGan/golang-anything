package profile

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

// profileCompiled lists Python functions already compiled by a decorator. It uses the same
// detector as analyze's risk table, so the profile and the plan name the same functions.
func profileCompiled(root string, plan *analyze.Report) []Compiled {
	if plan == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []Compiled
	for _, unit := range plan.Units {
		for _, file := range unit.Files {
			if !strings.HasSuffix(strings.ToLower(file), ".py") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
			if err != nil {
				continue
			}
			for _, fn := range analyze.PythonCompiled(string(raw)) {
				key := fmt.Sprintf("%s\x00%d\x00%s", file, fn.Line, fn.Name)
				if seen[key] {
					continue
				}
				seen[key] = true
				out = append(out, Compiled{Name: fn.Name, File: file, Line: fn.Line, By: fn.By})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// profileBatchParam is the argument a caller passes once per loop item. It mirrors upstream's
// source window: the first call of callee in the caller's body and the argument that is a loop
// variable or an item indexed by one.
func profileBatchParam(root string, h *Hot) string {
	if len(h.Params) == 0 || len(h.Callers) == 0 {
		return ""
	}
	caller := h.Callers[0]
	if caller.File == "" || h.TotalMS <= 0 || caller.TotalMS < 0.5*h.TotalMS {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(caller.File)))
	if err != nil {
		return ""
	}
	lines := strings.Split(string(raw), "\n")
	start := caller.Line - 1
	if start < 0 {
		start = 0
	}
	end := start + 80
	if end > len(lines) {
		end = len(lines)
	}
	if start >= end {
		return ""
	}
	body := strings.Join(lines[start:end], "\n")
	call := profileCallOffset(body, h.Function)
	if call < 0 {
		return ""
	}
	args := profileCallArgs(body[call+len(h.Function)+1:])
	if len(args) == 0 {
		return ""
	}
	items, indexes := profileLoopVars(body)
	position := -1
	for i, arg := range args {
		arg = strings.TrimSpace(arg)
		if profileIsLoopItem(arg, items) || profileIsIndexedItem(arg, indexes) {
			position = i
		}
	}
	if position < 0 || position >= len(h.Params) || h.Params[position] == "" {
		return ""
	}
	return h.Function + ":" + h.Params[position]
}

// profileCallOffset finds callee( at an identifier boundary, so score() does not match
// rescore().
func profileCallOffset(body, callee string) int {
	if callee == "" {
		return -1
	}
	needle := callee + "("
	from := 0
	for {
		i := strings.Index(body[from:], needle)
		if i < 0 {
			return -1
		}
		i += from
		if i == 0 || !profileIdentChar(rune(body[i-1])) {
			return i
		}
		from = i + len(callee)
	}
}

func profileIdentChar(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// profileCallArgs splits the text after "callee(" at top-level commas until its closing ")".
func profileCallArgs(text string) []string {
	var args []string
	var b strings.Builder
	depth := 0
	for _, r := range text {
		switch r {
		case '(', '[', '{':
			depth++
			b.WriteRune(r)
		case ')', ']', '}':
			if depth == 0 {
				args = append(args, b.String())
				return args
			}
			depth--
			b.WriteRune(r)
		case ',':
			if depth == 0 {
				args = append(args, b.String())
				b.Reset()
				continue
			}
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	args = append(args, b.String())
	return args
}

var (
	profileArrowVarOnce  sync.Once
	profileArrowVarCache *regexp.Regexp
	profileForItemOnce   sync.Once
	profileForItemCache  *regexp.Regexp
	profilePyForOnce     sync.Once
	profilePyForCache    *regexp.Regexp
	profilePyEnumOnce    sync.Once
	profilePyEnumCache   *regexp.Regexp
	profileGoRangeOnce   sync.Once
	profileGoRangeCache  *regexp.Regexp
	profileRubyVarOnce   sync.Once
	profileRubyVarCache  *regexp.Regexp
)

func profileArrowVar() *regexp.Regexp {
	profileArrowVarOnce.Do(func() {
		profileArrowVarCache = regexp.MustCompile(`(?:^|[^A-Za-z0-9_$])([A-Za-z_$][A-Za-z0-9_$]*)\s*=>`)
	})
	return profileArrowVarCache
}

func profileForItem() *regexp.Regexp {
	profileForItemOnce.Do(func() {
		profileForItemCache = regexp.MustCompile(`\b(?:const|let|var)\s+([A-Za-z_$][A-Za-z0-9_$]*)\s+(?:of|in)\b`)
	})
	return profileForItemCache
}

func profilePyFor() *regexp.Regexp {
	profilePyForOnce.Do(func() { profilePyForCache = regexp.MustCompile(`\bfor\s+([A-Za-z_][A-Za-z0-9_]*)\s+in\b`) })
	return profilePyForCache
}

func profilePyEnum() *regexp.Regexp {
	profilePyEnumOnce.Do(func() {
		profilePyEnumCache = regexp.MustCompile(`\bfor\s+([A-Za-z_][A-Za-z0-9_]*)\s*,\s*([A-Za-z_][A-Za-z0-9_]*)\s+in\s+enumerate\s*\(`)
	})
	return profilePyEnumCache
}

func profileGoRange() *regexp.Regexp {
	profileGoRangeOnce.Do(func() {
		profileGoRangeCache = regexp.MustCompile(`\bfor\s+(?:([A-Za-z_][A-Za-z0-9_]*)\s*,\s*)?([A-Za-z_][A-Za-z0-9_]*)\s*:=\s*range\b`)
	})
	return profileGoRangeCache
}

func profileRubyVar() *regexp.Regexp {
	profileRubyVarOnce.Do(func() { profileRubyVarCache = regexp.MustCompile(`(?:\{|\bdo)\s*\|([A-Za-z_][A-Za-z0-9_]*)`) })
	return profileRubyVarCache
}

// profileLoopVars reads common loop forms in JavaScript, Python, Go, Java and Ruby. The item
// variables are values passed once per element; indexes are names used inside item[i].
func profileLoopVars(body string) (items, indexes []string) {
	for _, m := range profileArrowVar().FindAllStringSubmatch(body, -1) {
		items = append(items, m[1])
	}
	for _, m := range profileForItem().FindAllStringSubmatch(body, -1) {
		items = append(items, m[1])
	}
	for _, m := range profilePyEnum().FindAllStringSubmatch(body, -1) {
		indexes = append(indexes, m[1])
		items = append(items, m[2])
	}
	for _, m := range profilePyFor().FindAllStringSubmatch(body, -1) {
		items = append(items, m[1])
	}
	for _, m := range profileGoRange().FindAllStringSubmatch(body, -1) {
		if m[1] == "" {
			indexes = append(indexes, m[2])
			continue
		}
		indexes = append(indexes, m[1])
		items = append(items, m[2])
	}
	for _, m := range profileRubyVar().FindAllStringSubmatch(body, -1) {
		items = append(items, m[1])
	}
	return items, indexes
}

func profileIsLoopItem(arg string, items []string) bool {
	for _, item := range items {
		if item != "" && arg == item {
			return true
		}
	}
	return false
}

func profileIsIndexedItem(arg string, indexes []string) bool {
	open := strings.IndexByte(arg, '[')
	if open <= 0 || !strings.HasSuffix(arg, "]") {
		return false
	}
	index := strings.TrimSpace(arg[open+1 : len(arg)-1])
	for _, name := range indexes {
		if name != "" && index == name {
			return true
		}
	}
	return false
}

// profileShouldBatch mirrors the small-per-call gate in upstream's port_it. It needs a portable
// export and a caller that pays for at least half of the callee's inclusive time.
func profileShouldBatch(h *Hot, hasCommand bool) bool {
	if !h.Exported || !h.Portable || h.PortableReason != "" || len(h.Callers) == 0 || h.TotalMS <= 0 {
		return false
	}
	if h.Callers[0].TotalMS < 0.5*h.TotalMS {
		return false
	}
	if h.NsPerCall != nil && *h.NsPerCall < 20000 {
		return true
	}
	return hasCommand && h.Calls == 0
}

func profilePascal(name string) string {
	parts := strings.FieldsFunc(name, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r))
	})
	var b strings.Builder
	for _, part := range parts {
		runes := []rune(part)
		if len(runes) == 0 {
			continue
		}
		b.WriteString(strings.ToUpper(string(runes[0])))
		b.WriteString(string(runes[1:]))
	}
	if b.Len() == 0 {
		return "Fn"
	}
	return b.String()
}

// profileBatchAdvice recommends batching without naming a bridge flag this CLI does not expose.
func profileBatchAdvice(byFile map[string]analyze.Unit, h *Hot, unit analyze.Unit) string {
	caller := h.Callers[0]
	param := strings.TrimPrefix(h.Batch, h.Function+":")
	text := fmt.Sprintf("Called in a loop by `%s` (`%s:%d`): a call per item would cost more than the work. Batch it, keeping the items in Go and using all cores; prepare the items once in a `%sIndex` in port.go for `%s`, with parameter `%s`.",
		caller.Function, caller.File, caller.Line, profilePascal(h.Function), unit.ID, param)
	if callerUnit, ok := byFile[caller.File]; ok && profilePortableReason(callerUnit) == "" && !isProfileTopLevel(caller.Function, caller.Line) {
		if _, ok := profileExport(callerUnit, caller.Function, caller.Line); ok {
			text += fmt.Sprintf(" Better still, port `%s` with it.", caller.Function)
		}
	}
	return text
}

// compiledAdvice ports upstream's compiled_advice: a function a decorator already compiles, or a
// Python function that calls one, gets advice that accounts for the machine code already present.
func compiledAdvice(root string, h *Hot, compiled []Compiled) string {
	for _, c := range compiled {
		if c.File == h.File && c.Name == h.Function {
			return fmt.Sprintf("Already compiled by %s (`%s:%d`): a Go port is unlikely to run it much faster. Port it for a pure Go app, not for speed.", c.By, c.File, c.Line)
		}
	}
	if !strings.HasSuffix(strings.ToLower(h.File), ".py") {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(h.File)))
	if err != nil {
		return ""
	}
	body, ok := profilePythonBody(string(raw), h.Function, h.Line)
	if !ok {
		return ""
	}
	var called []Compiled
	for _, c := range compiled {
		if c.File == h.File && profileCallsName(body, c.Name) {
			called = append(called, c)
		}
	}
	if len(called) == 0 {
		return ""
	}
	names := make([]string, 0, len(called))
	for _, c := range called {
		names = append(names, "`"+c.Name+"`")
	}
	return fmt.Sprintf("%s It calls %s compiled by %s (`%s:%d`): the profiler counts that compiled time here, so porting this may gain little; port the Python around those calls, or measure without them.",
		h.Advice, strings.Join(names, ", "), called[0].By, called[0].File, called[0].Line)
}

// profilePythonBody returns the indented body after the def at or just after line.
func profilePythonBody(text, name string, line int) (string, bool) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	start := line - 1
	if start < 0 {
		start = 0
	}
	def := -1
	limit := start + 20
	if limit > len(lines) {
		limit = len(lines)
	}
	for i := start; i < limit; i++ {
		t := strings.TrimSpace(lines[i])
		t = strings.TrimPrefix(t, "async ")
		if !strings.HasPrefix(t, "def ") {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(t, "def "))
		if strings.HasPrefix(rest, name) && strings.HasPrefix(strings.TrimSpace(rest[len(name):]), "(") {
			def = i
			break
		}
	}
	if def < 0 {
		return "", false
	}
	indent := func(s string) int { return len(s) - len(strings.TrimLeftFunc(s, unicode.IsSpace)) }
	base := indent(lines[def])
	var body []string
	for _, l := range lines[def+1:] {
		if strings.TrimSpace(l) == "" {
			body = append(body, l)
			continue
		}
		if indent(l) <= base {
			break
		}
		body = append(body, l)
	}
	return strings.Join(body, "\n"), true
}

// profileCallsName reports whether body calls name as a function, not as part of a longer name.
func profileCallsName(body, name string) bool {
	if name == "" {
		return false
	}
	needle := name + "("
	from := 0
	for {
		i := strings.Index(body[from:], needle)
		if i < 0 {
			return false
		}
		i += from
		if i == 0 || !profileIdentChar(rune(body[i-1])) {
			return true
		}
		from = i + len(name)
	}
}
