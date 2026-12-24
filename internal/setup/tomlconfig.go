package setup

import (
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cache"
)

// setupCodex updates [mcp_servers.golang-anything] in Codex's config.toml. The edit is bounded to
// that entry: other keys, tables, comments, and formatting stay in place. A following setup run
// leaves the file byte-for-byte unchanged when the entry already points at this executable and
// argument vector.
func setupCodex(path string, run launcher, opts Options) (Change, error) {
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return Change{}, fmt.Errorf("reading %s: %w", path, err)
	}
	if os.IsNotExist(err) {
		raw = nil
	}
	text := string(raw)
	doc, err := cache.ParseTOMLDocument(raw)
	if err != nil {
		return Change{}, fmt.Errorf("%s is not valid TOML; fix it or add the server by hand: %v", path, err)
	}
	servers := map[string]any(nil)
	if value, ok := doc.Values["mcp_servers"]; ok {
		switch table := value.(type) {
		case map[string]any:
			servers = table
		default:
			return Change{}, fmt.Errorf("`mcp_servers` in %s is not a table; add the server by hand", path)
		}
	}
	entry, had := servers[Name]
	same := codexEntrySame(entry, run)
	action := ""
	if opts.Remove {
		if had {
			action = "removed"
		} else {
			action = "absent"
		}
	} else if had && same {
		action = "unchanged"
	} else if had {
		action = "updated"
	} else {
		action = "added"
	}
	backup := ""
	if !opts.DryRun && changedAction(action) {
		ranges, found, scanErr := tomlEntryRanges(text, []string{"mcp_servers", Name})
		if scanErr != nil {
			return Change{}, scanErr
		}
		if had && !found {
			return Change{}, fmt.Errorf("%s keeps `mcp_servers` in an inline root value that setup cannot edit safely; add or remove the server by hand", path)
		}
		updated := text
		if opts.Remove {
			updated = removeTOMLRanges(text, ranges)
		} else {
			updated = removeTOMLRanges(text, ranges)
			updated = appendTOMLBlock(updated, codexEntryBlock(run, entry))
		}
		if _, err := cache.ParseTOMLDocument([]byte(updated)); err != nil {
			return Change{}, fmt.Errorf("editing %s would produce invalid TOML; file left unchanged: %v", path, err)
		}
		if opts.Backup {
			backup, err = backupFile(path)
			if err != nil {
				return Change{}, err
			}
		}
		if err := writeFileAtomically(path, []byte(updated)); err != nil {
			return Change{}, err
		}
	}
	return Change{Agent: Codex, File: path, Action: action, Backup: backup}, nil
}

func codexEntrySame(value any, run launcher) bool {
	entry, ok := value.(map[string]any)
	if !ok {
		return false
	}
	command, ok := entry["command"].(string)
	if !ok || command != run.command {
		return false
	}
	if _, hasURL := entry["url"]; hasURL {
		return false
	}
	args, ok := entry["args"].([]any)
	if !ok || len(args) != len(run.args) {
		return false
	}
	for i, want := range run.args {
		have, ok := args[i].(string)
		if !ok || have != want {
			return false
		}
	}
	return true
}

// codexEntryBlock keeps custom options of an existing entry while replacing the keys setup owns.
func codexEntryBlock(run launcher, previous any) string {
	var out strings.Builder
	fmt.Fprintf(&out, "[mcp_servers.%s]\n", Name)
	fmt.Fprintf(&out, "command = %s\n", tomlString(run.command))
	args := make([]string, len(run.args))
	for i, arg := range run.args {
		args[i] = tomlString(arg)
	}
	fmt.Fprintf(&out, "args = [%s]\n", strings.Join(args, ", "))
	existing, _ := previous.(map[string]any)
	keys := make([]string, 0, len(existing))
	for key := range existing {
		if key == "command" || key == "args" || key == "url" {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		fmt.Fprintf(&out, "%s = %s\n", tomlKey(key), tomlValue(existing[key]))
	}
	return out.String()
}

func tomlKey(key string) string {
	if key == "" {
		return `""`
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return tomlString(key)
		}
	}
	return key
}

func tomlString(text string) string {
	var out strings.Builder
	out.WriteByte('"')
	for _, r := range text {
		switch r {
		case '\\':
			out.WriteString(`\\`)
		case '"':
			out.WriteString(`\"`)
		case '\b':
			out.WriteString(`\b`)
		case '\t':
			out.WriteString(`\t`)
		case '\n':
			out.WriteString(`\n`)
		case '\f':
			out.WriteString(`\f`)
		case '\r':
			out.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&out, `\u%04X`, r)
			} else {
				out.WriteRune(r)
			}
		}
	}
	out.WriteByte('"')
	return out.String()
}

func tomlValue(value any) string {
	switch v := value.(type) {
	case string:
		return tomlString(v)
	case bool:
		if v {
			return "true"
		}
		return "false"
	case int64:
		return strconv.FormatInt(v, 10)
	case int:
		return strconv.Itoa(v)
	case float64:
		switch {
		case math.IsNaN(v):
			return "nan"
		case math.IsInf(v, 1):
			return "inf"
		case math.IsInf(v, -1):
			return "-inf"
		default:
			return strconv.FormatFloat(v, 'g', -1, 64)
		}
	case []any:
		items := make([]string, len(v))
		for i, item := range v {
			items[i] = tomlValue(item)
		}
		return "[" + strings.Join(items, ", ") + "]"
	case map[string]any:
		keys := make([]string, 0, len(v))
		for key := range v {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		items := make([]string, len(keys))
		for i, key := range keys {
			items[i] = tomlKey(key) + " = " + tomlValue(v[key])
		}
		return "{ " + strings.Join(items, ", ") + " }"
	case nil:
		return `""`
	default:
		return tomlString(fmt.Sprint(v))
	}
}

func appendTOMLBlock(text, block string) string {
	if text == "" {
		return block
	}
	var out strings.Builder
	out.WriteString(text)
	if !strings.HasSuffix(text, "\n") {
		out.WriteByte('\n')
	}
	if strings.TrimSpace(text) != "" && !strings.HasSuffix(out.String(), "\n\n") {
		out.WriteByte('\n')
	}
	out.WriteString(block)
	return out.String()
}

type tomlTextRange struct {
	start int
	end   int
}

type tomlHeader struct {
	path  []string
	start int
}

// tomlEntryRanges finds the top-level TOML declarations that define or extend target. It removes
// a [target] header and all its subtables as one range, and separate dotted or inline entries
// assigned in a parent table by their own statement ranges.
func tomlEntryRanges(text string, target []string) ([]tomlTextRange, bool, error) {
	var headers []tomlHeader
	var ranges []tomlTextRange
	currentTable := []string(nil)
	pos := 0
	for pos < len(text) {
		lineStart := pos
		lineEnd := strings.IndexByte(text[pos:], '\n')
		if lineEnd < 0 {
			lineEnd = len(text)
		} else {
			lineEnd += pos
		}
		line := text[lineStart:lineEnd]
		trimmed := strings.TrimLeft(line, " \t\r")
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			if lineEnd < len(text) {
				pos = lineEnd + 1
			} else {
				pos = len(text)
			}
			continue
		}
		if strings.HasPrefix(trimmed, "[") {
			arrayTable := strings.HasPrefix(trimmed, "[[")
			offset := 1
			if arrayTable {
				offset = 2
			}
			keyText := strings.TrimLeft(trimmed[offset:], " \t")
			path, rest, ok := parseTOMLKeyPath(keyText)
			if !ok {
				return nil, false, fmt.Errorf("malformed TOML table header")
			}
			rest = strings.TrimLeft(rest, " \t")
			closing := "]"
			if arrayTable {
				closing = "]]"
			}
			if !strings.HasPrefix(rest, closing) {
				return nil, false, fmt.Errorf("malformed TOML table header")
			}
			rest = rest[len(closing):]
			rest = strings.TrimSpace(rest)
			if rest != "" && !strings.HasPrefix(rest, "#") {
				return nil, false, fmt.Errorf("unexpected text after TOML table header")
			}
			currentTable = path
			// Every header ends the previous section. An array table that belongs to our entry is
			// removed with it; an unrelated one remains a boundary so its contents are untouched.
			headers = append(headers, tomlHeader{path: path, start: lineStart})
			if lineEnd < len(text) {
				pos = lineEnd + 1
			} else {
				pos = len(text)
			}
			continue
		}
		equals := findTOMLAssignmentEquals(line)
		if equals < 0 {
			return nil, false, fmt.Errorf("malformed TOML statement")
		}
		keyPath, rest, ok := parseTOMLKeyPath(line[:equals])
		if !ok || strings.TrimSpace(rest) != "" {
			return nil, false, fmt.Errorf("malformed TOML key")
		}
		fullPath := append(append([]string(nil), currentTable...), keyPath...)
		valueStart := lineStart + equals + 1
		valueEnd := scanTOMLValueEnd(text, valueStart)
		stmtEnd := valueEnd
		if stmtEnd < len(text) && text[stmtEnd] == '\n' {
			stmtEnd++
		}
		if !pathHasPrefix(currentTable, target) && pathHasPrefix(fullPath, target) {
			ranges = append(ranges, tomlTextRange{start: lineStart, end: stmtEnd})
		}
		pos = stmtEnd
	}
	for i, header := range headers {
		if !pathHasPrefix(header.path, target) {
			continue
		}
		end := len(text)
		if i+1 < len(headers) {
			end = headers[i+1].start
		}
		ranges = append(ranges, tomlTextRange{start: header.start, end: end})
	}
	merged := mergeTOMLRanges(ranges)
	return merged, len(merged) > 0, nil
}

func pathHasPrefix(path, prefix []string) bool {
	if len(path) < len(prefix) {
		return false
	}
	for i := range prefix {
		if path[i] != prefix[i] {
			return false
		}
	}
	return true
}

func mergeTOMLRanges(ranges []tomlTextRange) []tomlTextRange {
	if len(ranges) < 2 {
		return ranges
	}
	sort.Slice(ranges, func(i, j int) bool {
		if ranges[i].start == ranges[j].start {
			return ranges[i].end < ranges[j].end
		}
		return ranges[i].start < ranges[j].start
	})
	out := make([]tomlTextRange, 0, len(ranges))
	for _, r := range ranges {
		if len(out) == 0 || r.start > out[len(out)-1].end {
			out = append(out, r)
			continue
		}
		if r.end > out[len(out)-1].end {
			out[len(out)-1].end = r.end
		}
	}
	return out
}

func removeTOMLRanges(text string, ranges []tomlTextRange) string {
	if len(ranges) == 0 {
		return text
	}
	var out strings.Builder
	pos := 0
	for _, r := range ranges {
		if r.start < pos {
			continue
		}
		out.WriteString(text[pos:r.start])
		pos = r.end
	}
	out.WriteString(text[pos:])
	return out.String()
}

// parseTOMLKeyPath parses a dotted TOML key at the start of text and returns the rest.
func parseTOMLKeyPath(text string) ([]string, string, bool) {
	var path []string
	i := 0
	for {
		for i < len(text) && (text[i] == ' ' || text[i] == '\t') {
			i++
		}
		if i >= len(text) {
			return nil, "", false
		}
		switch text[i] {
		case '"':
			start := i
			i++
			escaped := false
			for i < len(text) {
				c := text[i]
				i++
				if escaped {
					escaped = false
					continue
				}
				if c == '\\' {
					escaped = true
					continue
				}
				if c == '"' {
					break
				}
			}
			if i > len(text) || text[i-1] != '"' {
				return nil, "", false
			}
			value, err := strconv.Unquote(text[start:i])
			if err != nil {
				return nil, "", false
			}
			path = append(path, value)
		case '\'':
			start := i
			i++
			for i < len(text) && text[i] != '\'' {
				i++
			}
			if i >= len(text) {
				return nil, "", false
			}
			path = append(path, text[start+1:i])
			i++
		default:
			start := i
			for i < len(text) {
				c := text[i]
				if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
					break
				}
				i++
			}
			if i == start {
				return nil, "", false
			}
			path = append(path, text[start:i])
		}
		for i < len(text) && (text[i] == ' ' || text[i] == '\t') {
			i++
		}
		if i < len(text) && text[i] == '.' {
			i++
			continue
		}
		return path, text[i:], true
	}
}

func findTOMLAssignmentEquals(line string) int {
	inBasic, inLiteral, escaped := false, false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if inBasic {
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inBasic = false
			}
			continue
		}
		if inLiteral {
			if c == '\'' {
				inLiteral = false
			}
			continue
		}
		switch c {
		case '"':
			inBasic = true
		case '\'':
			inLiteral = true
		case '#':
			return -1
		case '=':
			return i
		}
	}
	return -1
}

// scanTOMLValueEnd returns the offset of the newline ending the value that starts at start. It
// understands comments, quoted strings, multiline strings, arrays, and inline tables so a value
// that spans lines is not mistaken for several statements.
func scanTOMLValueEnd(text string, start int) int {
	i := start
	depth := 0
	for i < len(text) {
		for i < len(text) {
			c := text[i]
			if c == ' ' || c == '\t' || c == '\r' {
				i++
				continue
			}
			break
		}
		if i >= len(text) {
			return len(text)
		}
		c := text[i]
		if strings.HasPrefix(text[i:], `"""`) {
			i += 3
			for i < len(text) {
				if text[i] == '\\' {
					i += 2
					continue
				}
				if strings.HasPrefix(text[i:], `"""`) {
					i += 3
					break
				}
				i++
			}
			continue
		}
		if strings.HasPrefix(text[i:], `'''`) {
			i += 3
			if end := strings.Index(text[i:], `'''`); end >= 0 {
				i += end + 3
			} else {
				return len(text)
			}
			continue
		}
		if c == '"' {
			i++
			escaped := false
			for i < len(text) {
				c = text[i]
				i++
				if escaped {
					escaped = false
				} else if c == '\\' {
					escaped = true
				} else if c == '"' {
					break
				}
			}
			continue
		}
		if c == '\'' {
			i++
			for i < len(text) && text[i] != '\'' {
				i++
			}
			if i < len(text) {
				i++
			}
			continue
		}
		if c == '#' {
			for i < len(text) && text[i] != '\n' {
				i++
			}
			if depth == 0 {
				return i
			}
			continue
		}
		if c == '\n' {
			if depth == 0 {
				return i
			}
			i++
			continue
		}
		if c == '[' || c == '{' {
			depth++
			i++
			continue
		}
		if c == ']' || c == '}' {
			if depth > 0 {
				depth--
			}
			i++
			continue
		}
		i++
	}
	return len(text)
}
