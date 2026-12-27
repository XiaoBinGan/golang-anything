package diff

import (
	"fmt"
	"sort"
	"strings"
)

// Group is one kind of difference shared by several recorded cases. It is the bounded Go
// counterpart of upstream's mismatch::Group: report lists the first few so a red card says what
// is still wrong, not only how many cases differ.
type Group struct {
	ID       string `json:"id"`
	Function string `json:"fn,omitempty"`
	Channel  string `json:"channel"`
	Path     string `json:"path,omitempty"`
	Kind     string `json:"kind"`
	Cause    string `json:"cause,omitempty"`
	Cases    int    `json:"cases"`
	Example  any    `json:"example"`
}

// Label is the human sentence report puts in its remaining-differences table:
// `count: return $.items[] (value)`.
func (g Group) Label() string {
	var out strings.Builder
	if g.Function != "" {
		out.WriteString(g.Function)
		out.WriteString(": ")
	}
	out.WriteString(g.Channel)
	if g.Path != "" {
		out.WriteString(" ")
		out.WriteString(g.Path)
	}
	out.WriteString(" (")
	out.WriteString(g.Kind)
	if g.Cause != "" {
		out.WriteString(", ")
		out.WriteString(g.Cause)
	}
	out.WriteString(")")
	return out.String()
}

// groupBuilder collects mismatches by their stable key. A Group's ID is the first eight hex
// digits of the FNV-64 of `function\0channel\0path\0kind[\0cause]`, the same identity upstream
// uses for grouping; the path drops array indices so one shape at several positions stays one
// row.
type groupBuilder struct {
	byID  map[string]*Group
	order []string
}

func newGroupBuilder() *groupBuilder {
	return &groupBuilder{byID: map[string]*Group{}}
}

func (b *groupBuilder) add(m Mismatch) {
	channel, path, kind, cause := describeMismatch(m)
	path = withoutIndices(path)
	id := groupID(m.Fn, channel, path, kind, cause)
	g, ok := b.byID[id]
	if !ok {
		g = &Group{
			ID: id, Function: m.Fn, Channel: channel, Path: path, Kind: kind, Cause: cause,
			Example: map[string]any{"fn": m.Fn, "args": m.Args, "expected": m.Expected, "got": m.Got},
		}
		b.byID[id] = g
		b.order = append(b.order, id)
	}
	g.Cases++
}

func (b *groupBuilder) finish() []Group {
	out := make([]Group, 0, len(b.order))
	for _, id := range b.order {
		out = append(out, *b.byID[id])
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Cases > out[j].Cases
	})
	return out
}

// describeMismatch maps diff's first-difference sentence to the channel/path/kind vocabulary a
// report group displays. It is intentionally a bounded reading: Go's comparator keeps the
// human sentence, not upstream's structured At, so the common return, type, length and error
// shapes are named and anything else keeps its sentence as the kind.
func describeMismatch(m Mismatch) (channel, path, kind, cause string) {
	why := m.Why
	channel = "return"
	switch {
	case why == "error type" || why == "error type (from a panic)":
		return "throw", "", "type", ""
	case why == "error message":
		return "throw", "", "value", ""
	case why == "one side failed and the other did not":
		return "return vs throw", "", "type", ""
	case strings.HasPrefix(why, "error") || strings.HasPrefix(why, "panic"):
		return "throw", "", why, ""
	}
	rest := why
	if strings.HasPrefix(rest, "the answer ") {
		rest = strings.TrimPrefix(rest, "the answer ")
		path = ""
	} else if i := strings.Index(rest, " "); i > 0 {
		path = rest[:i]
		rest = rest[i+1:]
	}
	switch {
	case strings.HasPrefix(rest, "has no key "):
		key := strings.Trim(strings.TrimPrefix(rest, "has no key "), `"`)
		return channel, joinPath(path, key), "missing key", ""
	case strings.HasPrefix(rest, "has an extra key "):
		key := strings.Trim(strings.TrimPrefix(rest, "has an extra key "), `"`)
		return channel, joinPath(path, key), "extra key", ""
	case strings.HasPrefix(rest, "has ") && strings.Contains(rest, " elements "):
		return channel, path, "length", ""
	case strings.HasPrefix(rest, "differs in sign of zero"):
		return channel, path, "value", "negative zero"
	case strings.HasPrefix(rest, "differs as text"):
		return channel, path, "value", textCause(m)
	case strings.HasPrefix(rest, "differs"):
		return channel, path, "value", ""
	case strings.HasPrefix(rest, "is "):
		return channel, path, "type", ""
	}
	return channel, path, why, ""
}

// joinPath appends a key to the path already taken from diff's sentence.
func joinPath(path, key string) string {
	if path == "" {
		return "." + key
	}
	return path + "." + key
}

// textCause names the common near-misses of two strings, as upstream's string_cause does.
func textCause(m Mismatch) string {
	expected, got := m.Expected, m.Got
	// Mismatch values are clipped for display; a shared prefix can make two different long
	// strings look equal after clipping, so only unclipped values can name a near-miss.
	if strings.Contains(expected, " … (") || strings.Contains(got, " … (") {
		return ""
	}
	if strings.EqualFold(expected, got) {
		return "letter case"
	}
	if strings.Join(strings.Fields(expected), " ") == strings.Join(strings.Fields(got), " ") {
		return "whitespace"
	}
	for i := 0; i < len(expected) && i < len(got); i++ {
		if expected[i] != got[i] && (expected[i] >= utf8RuneSelf || got[i] >= utf8RuneSelf) {
			return "unicode"
		}
	}
	return ""
}

const utf8RuneSelf = 0x80

// withoutIndices turns `$.items[2].name` into `$.items[].name`; digits inside a quoted key are
// part of the key and stay. This is the grouped path shape, not the case's exact index.
func withoutIndices(path string) string {
	var out strings.Builder
	quoted := false
	escaped := false
	for i := 0; i < len(path); i++ {
		c := path[i]
		if escaped {
			out.WriteByte(c)
			escaped = false
			continue
		}
		if c == '\\' && quoted {
			out.WriteByte(c)
			escaped = true
			continue
		}
		if c == '"' {
			quoted = !quoted
			out.WriteByte(c)
			continue
		}
		if !quoted && c == '[' {
			j := i + 1
			for j < len(path) && path[j] >= '0' && path[j] <= '9' {
				j++
			}
			if j > i+1 && j < len(path) && path[j] == ']' {
				out.WriteString("[]")
				i = j
				continue
			}
		}
		out.WriteByte(c)
	}
	return out.String()
}

func groupID(function, channel, path, kind, cause string) string {
	key := function + "\x00" + channel + "\x00" + path + "\x00" + kind
	if cause != "" {
		key += "\x00" + cause
	}
	var h uint64 = 0xcbf29ce484222325
	for i := 0; i < len(key); i++ {
		h ^= uint64(key[i])
		h *= 0x100000001b3
	}
	return fmt.Sprintf("%08x", h>>32)
}

// MismatchesInGroup returns up to show mismatches from the group named by id (full id or the
// short prefix the text output prints). It works over the complete mismatch list when the
// caller keeps it, which diff does when --group is set.
func MismatchesInGroup(out Outcome, id string, show int) ([]Mismatch, bool) {
	var target *Group
	for i := range out.Groups {
		if out.Groups[i].ID == id || strings.HasPrefix(out.Groups[i].ID, id) {
			target = &out.Groups[i]
			break
		}
	}
	if target == nil {
		return nil, false
	}
	selected := make([]Mismatch, 0, show)
	for _, mismatch := range out.Mismatch {
		b := newGroupBuilder()
		b.add(mismatch)
		groups := b.finish()
		if len(groups) == 0 || groups[0].ID != target.ID {
			continue
		}
		selected = append(selected, mismatch)
		if len(selected) >= show {
			break
		}
	}
	return selected, true
}

// Redact hides values and arguments in an outcome while keeping the locations and kinds a
// person needs to act on. It is the Go counterpart of mismatch::redact_diff.
func Redact(out *Outcome) {
	if out == nil {
		return
	}
	for i := range out.Mismatch {
		m := &out.Mismatch[i]
		m.Args = nil
		m.Expected = "<redacted>"
		m.Got = "<redacted>"
	}
	for i := range out.Groups {
		g := &out.Groups[i]
		g.Example = map[string]any{"fn": g.Function, "redacted": true}
	}
}
