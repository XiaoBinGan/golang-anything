package cache

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// parseTOML parses the subset of TOML needed to read Cargo manifests. It accepts
// ordinary TOML values (including arrays, inline tables, and target-specific
// tables) so unrelated Cargo fields do not make a manifest look unreadable.
func parseTOML(data []byte) (map[string]any, error) {
	root, _, err := parseTOMLDocument(data)
	return root, err
}

// parseTOMLDocument also reports the dotted paths written as `[[table]]` headers. An inline
// array or a plain `[table]` is not marked, so callers that require an array of tables can tell
// the three shapes apart.
func parseTOMLDocument(data []byte) (map[string]any, map[string]bool, error) {
	p := &tomlParser{src: string(data), arrayTables: map[string]bool{}}
	root := map[string]any{}
	current := root
	p.skipBlank()
	for p.pos < len(p.src) {
		if p.src[p.pos] == '[' {
			table, err := p.parseTableHeader(root)
			if err != nil {
				return nil, nil, err
			}
			current = table
		} else if err := p.parseAssignment(current); err != nil {
			return nil, nil, err
		}
		p.skipBlank()
	}
	return root, p.arrayTables, nil
}

type tomlParser struct {
	src         string
	pos         int
	arrayTables map[string]bool
}

func (p *tomlParser) parseTableHeader(root map[string]any) (map[string]any, error) {
	p.pos++
	array := false
	if p.pos < len(p.src) && p.src[p.pos] == '[' {
		array = true
		p.pos++
	}
	path, err := p.parseKeyPath()
	if err != nil {
		return nil, err
	}
	p.skipInline()
	if p.pos >= len(p.src) || p.src[p.pos] != ']' {
		return nil, fmt.Errorf("missing ] after table name")
	}
	p.pos++
	if array {
		if p.pos >= len(p.src) || p.src[p.pos] != ']' {
			return nil, fmt.Errorf("missing ]] after array table name")
		}
		p.pos++
		if p.arrayTables != nil {
			p.arrayTables[strings.Join(path, ".")] = true
		}
	}
	table, err := tableAt(root, path, array)
	if err != nil {
		return nil, err
	}
	if err := p.finishLine(); err != nil {
		return nil, err
	}
	return table, nil
}

func tableAt(root map[string]any, path []string, array bool) (map[string]any, error) {
	current := root
	for i, part := range path {
		last := i == len(path)-1
		existing, ok := current[part]
		if last {
			if array {
				items, _ := existing.([]any)
				if ok && existing != nil {
					if _, isArray := existing.([]any); !isArray {
						return nil, fmt.Errorf("table %q is not an array", strings.Join(path, "."))
					}
				}
				child := map[string]any{}
				current[part] = append(items, child)
				return child, nil
			}
			switch value := existing.(type) {
			case map[string]any:
				return value, nil
			case []any:
				if len(value) > 0 {
					if table, ok := value[len(value)-1].(map[string]any); ok {
						return table, nil
					}
				}
			}
			if ok {
				return nil, fmt.Errorf("table %q conflicts with a value", strings.Join(path, "."))
			}
			child := map[string]any{}
			current[part] = child
			return child, nil
		}
		switch value := existing.(type) {
		case map[string]any:
			current = value
		case []any:
			if len(value) == 0 {
				return nil, fmt.Errorf("table %q is empty", strings.Join(path[:i], "."))
			}
			table, ok := value[len(value)-1].(map[string]any)
			if !ok {
				return nil, fmt.Errorf("table %q has no table entry", strings.Join(path[:i], "."))
			}
			current = table
		default:
			if ok {
				return nil, fmt.Errorf("table %q conflicts with a value", strings.Join(path[:i], "."))
			}
			child := map[string]any{}
			current[part] = child
			current = child
		}
	}
	return current, nil
}

func (p *tomlParser) parseAssignment(table map[string]any) error {
	path, err := p.parseKeyPath()
	if err != nil {
		return err
	}
	p.skipInline()
	if p.pos >= len(p.src) || p.src[p.pos] != '=' {
		return fmt.Errorf("missing = after key %q", strings.Join(path, "."))
	}
	p.pos++
	p.skipInline()
	value, err := p.parseValue()
	if err != nil {
		return err
	}
	if err := insertPath(table, path, value); err != nil {
		return err
	}
	return p.finishLine()
}

func insertPath(table map[string]any, path []string, value any) error {
	current := table
	for i, part := range path {
		if i == len(path)-1 {
			if _, exists := current[part]; exists {
				return fmt.Errorf("duplicate key %q", strings.Join(path, "."))
			}
			current[part] = value
			return nil
		}
		existing, ok := current[part]
		if !ok {
			child := map[string]any{}
			current[part] = child
			current = child
			continue
		}
		child, ok := existing.(map[string]any)
		if !ok {
			return fmt.Errorf("key %q conflicts with a value", strings.Join(path[:i], "."))
		}
		current = child
	}
	return nil
}

func (p *tomlParser) parseKeyPath() ([]string, error) {
	var path []string
	for {
		p.skipInline()
		part, err := p.parseKey()
		if err != nil {
			return nil, err
		}
		path = append(path, part)
		p.skipInline()
		if p.pos >= len(p.src) || p.src[p.pos] != '.' {
			return path, nil
		}
		p.pos++
	}
}

func (p *tomlParser) parseKey() (string, error) {
	if p.pos >= len(p.src) {
		return "", fmt.Errorf("missing key")
	}
	if p.src[p.pos] == '"' {
		if strings.HasPrefix(p.src[p.pos:], `"""`) {
			return "", fmt.Errorf("multiline key")
		}
		return p.parseBasicString()
	}
	if p.src[p.pos] == '\'' {
		if strings.HasPrefix(p.src[p.pos:], `'''`) {
			return "", fmt.Errorf("multiline key")
		}
		return p.parseLiteralString()
	}
	start := p.pos
	for p.pos < len(p.src) && isBareKeyByte(p.src[p.pos]) {
		p.pos++
	}
	if start == p.pos {
		return "", fmt.Errorf("missing key")
	}
	return p.src[start:p.pos], nil
}

func (p *tomlParser) parseValue() (any, error) {
	if p.pos >= len(p.src) {
		return nil, fmt.Errorf("missing value")
	}
	switch {
	case strings.HasPrefix(p.src[p.pos:], `"""`):
		return p.parseMultilineString(true)
	case strings.HasPrefix(p.src[p.pos:], `'''`):
		return p.parseMultilineString(false)
	case p.src[p.pos] == '"':
		return p.parseBasicString()
	case p.src[p.pos] == '\'':
		return p.parseLiteralString()
	case p.src[p.pos] == '[':
		return p.parseArray()
	case p.src[p.pos] == '{':
		return p.parseInlineTable()
	default:
		return p.parseBareValue()
	}
}

func (p *tomlParser) parseArray() ([]any, error) {
	p.pos++
	values := []any{}
	for {
		p.skipValueSpace()
		if p.pos >= len(p.src) {
			return nil, fmt.Errorf("unterminated array")
		}
		if p.src[p.pos] == ']' {
			p.pos++
			return values, nil
		}
		value, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		values = append(values, value)
		p.skipValueSpace()
		if p.pos >= len(p.src) {
			return nil, fmt.Errorf("unterminated array")
		}
		switch p.src[p.pos] {
		case ',':
			p.pos++
		case ']':
			p.pos++
			return values, nil
		default:
			return nil, fmt.Errorf("expected , or ] in array")
		}
	}
}

func (p *tomlParser) parseInlineTable() (map[string]any, error) {
	p.pos++
	table := map[string]any{}
	for {
		p.skipValueSpace()
		if p.pos >= len(p.src) {
			return nil, fmt.Errorf("unterminated inline table")
		}
		if p.src[p.pos] == '}' {
			p.pos++
			return table, nil
		}
		path, err := p.parseKeyPath()
		if err != nil {
			return nil, err
		}
		p.skipValueSpace()
		if p.pos >= len(p.src) || p.src[p.pos] != '=' {
			return nil, fmt.Errorf("missing = after key %q", strings.Join(path, "."))
		}
		p.pos++
		p.skipValueSpace()
		value, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		if err := insertPath(table, path, value); err != nil {
			return nil, err
		}
		p.skipValueSpace()
		if p.pos >= len(p.src) {
			return nil, fmt.Errorf("unterminated inline table")
		}
		switch p.src[p.pos] {
		case ',':
			p.pos++
		case '}':
			p.pos++
			return table, nil
		default:
			return nil, fmt.Errorf("expected , or } in inline table")
		}
	}
}

func (p *tomlParser) parseBareValue() (any, error) {
	start := p.pos
	for p.pos < len(p.src) && !isBareValueDelimiter(p.src[p.pos]) {
		p.pos++
	}
	token := p.src[start:p.pos]
	if !isDateOnly(token) {
		return bareValue(token)
	}
	// A TOML local or offset date-time may put one space between the date and
	// the time. Look past horizontal whitespace for the second half.
	next := p.pos
	for next < len(p.src) && (p.src[next] == ' ' || p.src[next] == '\t') {
		next++
	}
	if next >= len(p.src) || isBareValueDelimiter(p.src[next]) {
		return token, nil
	}
	p.pos = next
	timeStart := p.pos
	for p.pos < len(p.src) && !isBareValueDelimiter(p.src[p.pos]) {
		p.pos++
	}
	combined := token + " " + p.src[timeStart:p.pos]
	if looksLikeTOMLDateTime(combined) {
		return combined, nil
	}
	return nil, fmt.Errorf("invalid value %q", combined)
}

func isBareValueDelimiter(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', '#', ',', ']', '}':
		return true
	}
	return false
}

func isDateOnly(token string) bool {
	if len(token) != 10 || token[4] != '-' || token[7] != '-' {
		return false
	}
	for i := 0; i < len(token); i++ {
		if i != 4 && i != 7 && !isASCIIDigit(token[i]) {
			return false
		}
	}
	return true
}

func bareValue(token string) (any, error) {
	switch token {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	clean := strings.ReplaceAll(token, "_", "")
	if strings.HasPrefix(clean, "0x") {
		if n, err := strconv.ParseInt(clean[2:], 16, 64); err == nil {
			return n, nil
		}
	} else if strings.HasPrefix(clean, "0o") {
		if n, err := strconv.ParseInt(clean[2:], 8, 64); err == nil {
			return n, nil
		}
	} else if strings.HasPrefix(clean, "0b") {
		if n, err := strconv.ParseInt(clean[2:], 2, 64); err == nil {
			return n, nil
		}
	} else if n, err := strconv.ParseInt(clean, 10, 64); err == nil {
		return n, nil
	}
	if value, err := strconv.ParseFloat(clean, 64); err == nil {
		return value, nil
	}
	if looksLikeTOMLDateTime(token) {
		return token, nil
	}
	return nil, fmt.Errorf("invalid value %q", token)
}

func looksLikeTOMLDateTime(token string) bool {
	if len(token) >= 8 && token[2] == ':' && token[5] == ':' {
		return looksLikeTOMLTime(token)
	}
	if len(token) < 10 || token[4] != '-' || token[7] != '-' {
		return false
	}
	for i := 0; i < 10; i++ {
		if i != 4 && i != 7 && !isASCIIDigit(token[i]) {
			return false
		}
	}
	if len(token) == 10 {
		return true
	}
	if token[10] != 'T' && token[10] != 't' && token[10] != ' ' {
		return false
	}
	return looksLikeTOMLTime(token[11:])
}

func looksLikeTOMLTime(token string) bool {
	if len(token) < 8 || token[2] != ':' || token[5] != ':' {
		return false
	}
	for i := 0; i < 8; i++ {
		if i != 2 && i != 5 && !isASCIIDigit(token[i]) {
			return false
		}
	}
	pos := 8
	if pos < len(token) && token[pos] == '.' {
		pos++
		start := pos
		for pos < len(token) && isASCIIDigit(token[pos]) {
			pos++
		}
		if pos == start {
			return false
		}
	}
	if pos == len(token) {
		return true
	}
	if token[pos] == 'Z' || token[pos] == 'z' {
		return pos+1 == len(token)
	}
	if token[pos] == '+' || token[pos] == '-' {
		pos++
		if pos+5 != len(token) || token[pos+2] != ':' {
			return false
		}
		for i := 0; i < 5; i++ {
			if i != 2 && !isASCIIDigit(token[pos+i]) {
				return false
			}
		}
		return true
	}
	return false
}

func isASCIIDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func (p *tomlParser) parseBasicString() (string, error) {
	p.pos++
	var out strings.Builder
	for p.pos < len(p.src) {
		switch p.src[p.pos] {
		case '"':
			p.pos++
			return out.String(), nil
		case '\n', '\r':
			return "", fmt.Errorf("newline in string")
		case '\\':
			p.pos++
			if err := p.parseEscape(&out); err != nil {
				return "", err
			}
		default:
			out.WriteByte(p.src[p.pos])
			p.pos++
		}
	}
	return "", fmt.Errorf("unterminated string")
}

func (p *tomlParser) parseLiteralString() (string, error) {
	p.pos++
	start := p.pos
	for p.pos < len(p.src) {
		switch p.src[p.pos] {
		case '\'':
			value := p.src[start:p.pos]
			p.pos++
			return value, nil
		case '\n', '\r':
			return "", fmt.Errorf("newline in literal string")
		default:
			p.pos++
		}
	}
	return "", fmt.Errorf("unterminated literal string")
}

func (p *tomlParser) parseMultilineString(escaped bool) (string, error) {
	quote := byte('\'')
	if escaped {
		quote = '"'
	}
	p.pos += 3
	if p.pos < len(p.src) && p.src[p.pos] == '\r' {
		p.pos++
	}
	if p.pos < len(p.src) && p.src[p.pos] == '\n' {
		p.pos++
	}
	var out strings.Builder
	for p.pos < len(p.src) {
		if p.src[p.pos] == quote && strings.HasPrefix(p.src[p.pos:], strings.Repeat(string(quote), 3)) {
			n := 0
			for p.pos+n < len(p.src) && p.src[p.pos+n] == quote {
				n++
			}
			extra := n - 3
			if extra > 2 {
				extra = 2
			}
			for i := 0; i < extra; i++ {
				out.WriteByte(quote)
			}
			p.pos += n
			return out.String(), nil
		}
		if escaped && p.src[p.pos] == '\\' {
			at := p.pos + 1
			for at < len(p.src) && (p.src[at] == ' ' || p.src[at] == '\t') {
				at++
			}
			if at < len(p.src) && (p.src[at] == '\n' || p.src[at] == '\r') {
				p.pos = at
				if p.src[p.pos] == '\r' {
					p.pos++
				}
				if p.pos < len(p.src) && p.src[p.pos] == '\n' {
					p.pos++
				}
				for p.pos < len(p.src) && (p.src[p.pos] == ' ' || p.src[p.pos] == '\t' || p.src[p.pos] == '\r' || p.src[p.pos] == '\n') {
					p.pos++
				}
				continue
			}
			p.pos++
			if err := p.parseEscape(&out); err != nil {
				return "", err
			}
			continue
		}
		out.WriteByte(p.src[p.pos])
		p.pos++
	}
	return "", fmt.Errorf("unterminated multiline string")
}

func (p *tomlParser) parseEscape(out *strings.Builder) error {
	if p.pos >= len(p.src) {
		return fmt.Errorf("unfinished escape")
	}
	c := p.src[p.pos]
	p.pos++
	switch c {
	case 'b':
		out.WriteByte('\b')
	case 't':
		out.WriteByte('\t')
	case 'n':
		out.WriteByte('\n')
	case 'f':
		out.WriteByte('\f')
	case 'r':
		out.WriteByte('\r')
	case '"':
		out.WriteByte('"')
	case '\\':
		out.WriteByte('\\')
	case 'u', 'U':
		width := 4
		if c == 'U' {
			width = 8
		}
		if p.pos+width > len(p.src) {
			return fmt.Errorf("short unicode escape")
		}
		value, err := strconv.ParseUint(p.src[p.pos:p.pos+width], 16, 32)
		if err != nil {
			return fmt.Errorf("invalid unicode escape")
		}
		r := rune(value)
		if !utf8.ValidRune(r) || (r >= 0xD800 && r <= 0xDFFF) {
			return fmt.Errorf("invalid unicode scalar")
		}
		out.WriteRune(r)
		p.pos += width
	default:
		return fmt.Errorf("invalid escape \\%c", c)
	}
	return nil
}

func (p *tomlParser) skipBlank() {
	for p.pos < len(p.src) {
		switch p.src[p.pos] {
		case ' ', '\t', '\r', '\n':
			p.pos++
		case '#':
			p.skipComment()
		default:
			return
		}
	}
}

func (p *tomlParser) skipValueSpace() {
	for p.pos < len(p.src) {
		switch p.src[p.pos] {
		case ' ', '\t', '\r', '\n':
			p.pos++
		case '#':
			p.skipComment()
		default:
			return
		}
	}
}

func (p *tomlParser) skipInline() {
	for p.pos < len(p.src) {
		switch p.src[p.pos] {
		case ' ', '\t', '\r':
			p.pos++
		default:
			return
		}
	}
}

func (p *tomlParser) skipComment() {
	for p.pos < len(p.src) && p.src[p.pos] != '\n' {
		p.pos++
	}
}

func (p *tomlParser) finishLine() error {
	p.skipInline()
	if p.pos < len(p.src) && p.src[p.pos] == '#' {
		p.skipComment()
	}
	if p.pos >= len(p.src) {
		return nil
	}
	if p.src[p.pos] != '\n' {
		return fmt.Errorf("unexpected text after value")
	}
	p.pos++
	return nil
}

func isBareKeyByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}
