package ts

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// json5Value is the small value tree needed by the tsconfig loader. Object
// members stay in source order because compilerOptions.paths is order-sensitive.
type json5Value struct {
	kind json5Kind
	str  string
	arr  []*json5Value
	obj  []json5Member
}

type json5Kind uint8

const (
	json5Null json5Kind = iota
	json5Bool
	json5Number
	json5String
	json5Array
	json5Object
)

type json5Member struct {
	key   string
	value *json5Value
}

func (v *json5Value) member(key string) (*json5Value, bool) {
	if v == nil || v.kind != json5Object {
		return nil, false
	}
	for _, m := range v.obj {
		if m.key == key {
			return m.value, true
		}
	}
	return nil, false
}

func parseJSON5(text string) (*json5Value, error) {
	if !utf8.ValidString(text) {
		return nil, errors.New("json5: invalid UTF-8")
	}
	p := json5Parser{src: text}
	if err := p.skipSpace(); err != nil {
		return nil, err
	}
	if p.pos == len(p.src) {
		return nil, errors.New("json5: empty input")
	}
	value, err := p.parseValue()
	if err != nil {
		return nil, err
	}
	if err := p.skipSpace(); err != nil {
		return nil, err
	}
	if p.pos != len(p.src) {
		return nil, errors.New("json5: trailing input")
	}
	return value, nil
}

type json5Parser struct {
	src string
	pos int
}

func (p *json5Parser) skipSpace() error {
	for p.pos < len(p.src) {
		switch p.src[p.pos] {
		case ' ', '\t', '\n', '\r', '\v', '\f':
			p.pos++
			continue
		case '/':
			if p.pos+1 >= len(p.src) {
				return nil
			}
			switch p.src[p.pos+1] {
			case '/':
				p.pos += 2
				for p.pos < len(p.src) && !isJSON5LineTerminator(p.src[p.pos:]) {
					_, size := utf8.DecodeRuneInString(p.src[p.pos:])
					p.pos += size
				}
				continue
			case '*':
				end := strings.Index(p.src[p.pos+2:], "*/")
				if end < 0 {
					return errors.New("json5: unterminated block comment")
				}
				p.pos += end + 4
				continue
			}
			return nil
		}
		r, size := utf8.DecodeRuneInString(p.src[p.pos:])
		if r == '\uFEFF' || r == '\u2028' || r == '\u2029' || unicode.Is(unicode.Zs, r) {
			p.pos += size
			continue
		}
		return nil
	}
	return nil
}

func isJSON5LineTerminator(s string) bool {
	return strings.HasPrefix(s, "\n") || strings.HasPrefix(s, "\r") ||
		strings.HasPrefix(s, "\u2028") || strings.HasPrefix(s, "\u2029")
}

func (p *json5Parser) parseValue() (*json5Value, error) {
	if err := p.skipSpace(); err != nil {
		return nil, err
	}
	if p.pos >= len(p.src) {
		return nil, errors.New("json5: expected value")
	}
	switch p.src[p.pos] {
	case '{':
		return p.parseObject()
	case '[':
		return p.parseArray()
	case '"', '\'':
		s, err := p.parseString()
		if err != nil {
			return nil, err
		}
		return &json5Value{kind: json5String, str: s}, nil
	}
	for _, literal := range []struct {
		text string
		kind json5Kind
	}{
		{"true", json5Bool}, {"false", json5Bool}, {"null", json5Null},
		{"Infinity", json5Number}, {"NaN", json5Number},
	} {
		if strings.HasPrefix(p.src[p.pos:], literal.text) {
			p.pos += len(literal.text)
			return &json5Value{kind: literal.kind}, nil
		}
	}
	return p.parseNumber()
}

func (p *json5Parser) parseObject() (*json5Value, error) {
	p.pos++ // {
	out := &json5Value{kind: json5Object}
	if err := p.skipSpace(); err != nil {
		return nil, err
	}
	if p.pos < len(p.src) && p.src[p.pos] == '}' {
		p.pos++
		return out, nil
	}
	for {
		if p.pos >= len(p.src) {
			return nil, errors.New("json5: unterminated object")
		}
		var key string
		var err error
		if p.src[p.pos] == '"' || p.src[p.pos] == '\'' {
			key, err = p.parseString()
		} else {
			key, err = p.parseIdentifier()
		}
		if err != nil {
			return nil, err
		}
		if err := p.skipSpace(); err != nil {
			return nil, err
		}
		if p.pos >= len(p.src) || p.src[p.pos] != ':' {
			return nil, errors.New("json5: expected ':'")
		}
		p.pos++
		value, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		out.setMember(key, value)
		if err := p.skipSpace(); err != nil {
			return nil, err
		}
		if p.pos >= len(p.src) {
			return nil, errors.New("json5: unterminated object")
		}
		switch p.src[p.pos] {
		case '}':
			p.pos++
			return out, nil
		case ',':
			p.pos++
			if err := p.skipSpace(); err != nil {
				return nil, err
			}
			if p.pos < len(p.src) && p.src[p.pos] == '}' {
				p.pos++
				return out, nil
			}
		default:
			return nil, errors.New("json5: expected ',' or '}'")
		}
	}
}

func (v *json5Value) setMember(key string, value *json5Value) {
	for i := range v.obj {
		if v.obj[i].key == key {
			v.obj[i].value = value
			return
		}
	}
	v.obj = append(v.obj, json5Member{key: key, value: value})
}

func (p *json5Parser) parseArray() (*json5Value, error) {
	p.pos++ // [
	out := &json5Value{kind: json5Array}
	if err := p.skipSpace(); err != nil {
		return nil, err
	}
	if p.pos < len(p.src) && p.src[p.pos] == ']' {
		p.pos++
		return out, nil
	}
	for {
		value, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		out.arr = append(out.arr, value)
		if err := p.skipSpace(); err != nil {
			return nil, err
		}
		if p.pos >= len(p.src) {
			return nil, errors.New("json5: unterminated array")
		}
		switch p.src[p.pos] {
		case ']':
			p.pos++
			return out, nil
		case ',':
			p.pos++
			if err := p.skipSpace(); err != nil {
				return nil, err
			}
			if p.pos < len(p.src) && p.src[p.pos] == ']' {
				p.pos++
				return out, nil
			}
		default:
			return nil, errors.New("json5: expected ',' or ']'")
		}
	}
}

func (p *json5Parser) parseString() (string, error) {
	quote := p.src[p.pos]
	p.pos++
	var b strings.Builder
	for {
		if p.pos >= len(p.src) {
			return "", errors.New("json5: unterminated string")
		}
		c := p.src[p.pos]
		if c == quote {
			p.pos++
			return b.String(), nil
		}
		if c == '\n' || c == '\r' {
			return "", errors.New("json5: newline in string")
		}
		if c != '\\' {
			r, size := utf8.DecodeRuneInString(p.src[p.pos:])
			b.WriteRune(r)
			p.pos += size
			continue
		}
		p.pos++
		if p.pos >= len(p.src) {
			return "", errors.New("json5: unterminated escape")
		}
		if isJSON5LineTerminator(p.src[p.pos:]) {
			p.consumeLineTerminator()
			continue
		}
		c = p.src[p.pos]
		p.pos++
		switch c {
		case '\'', '"', '\\', '/':
			b.WriteByte(c)
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'v':
			b.WriteByte('\v')
		case '0':
			if p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
				return "", errors.New("json5: invalid escape")
			}
			b.WriteByte(0)
		case 'x':
			r, err := p.parseHexRune(2)
			if err != nil {
				return "", err
			}
			b.WriteRune(r)
		case 'u':
			r, err := p.parseUnicodeEscape()
			if err != nil {
				return "", err
			}
			b.WriteRune(r)
		default:
			if c >= '1' && c <= '9' {
				return "", errors.New("json5: invalid escape")
			}
			r, size := utf8.DecodeRuneInString(p.src[p.pos-1:])
			b.WriteRune(r)
			p.pos += size - 1
		}
	}
}

func (p *json5Parser) consumeLineTerminator() {
	if strings.HasPrefix(p.src[p.pos:], "\r") {
		p.pos++
		if strings.HasPrefix(p.src[p.pos:], "\n") {
			p.pos++
		}
		return
	}
	_, size := utf8.DecodeRuneInString(p.src[p.pos:])
	p.pos += size
}

func (p *json5Parser) parseHexRune(digits int) (rune, error) {
	if p.pos+digits > len(p.src) {
		return 0, errors.New("json5: short hex escape")
	}
	var value uint32
	for i := 0; i < digits; i++ {
		c := p.src[p.pos+i]
		value <<= 4
		switch {
		case c >= '0' && c <= '9':
			value |= uint32(c - '0')
		case c >= 'a' && c <= 'f':
			value |= uint32(c-'a') + 10
		case c >= 'A' && c <= 'F':
			value |= uint32(c-'A') + 10
		default:
			return 0, errors.New("json5: invalid hex escape")
		}
	}
	p.pos += digits
	return rune(value), nil
}

func (p *json5Parser) parseUnicodeEscape() (rune, error) {
	first, err := p.parseHexRune(4)
	if err != nil {
		return 0, err
	}
	if first >= 0xD800 && first <= 0xDBFF {
		if !strings.HasPrefix(p.src[p.pos:], "\\u") {
			return 0, errors.New("json5: unpaired high surrogate")
		}
		p.pos += 2
		second, err := p.parseHexRune(4)
		if err != nil {
			return 0, err
		}
		if second < 0xDC00 || second > 0xDFFF {
			return 0, errors.New("json5: invalid surrogate pair")
		}
		return 0x10000 + (first-0xD800)<<10 + (second - 0xDC00), nil
	}
	if first >= 0xDC00 && first <= 0xDFFF {
		return 0, errors.New("json5: unpaired low surrogate")
	}
	return first, nil
}

func (p *json5Parser) parseIdentifier() (string, error) {
	var b strings.Builder
	first := true
	for p.pos < len(p.src) {
		if p.src[p.pos] == '\\' {
			if !strings.HasPrefix(p.src[p.pos:], "\\u") {
				return "", errors.New("json5: invalid identifier escape")
			}
			p.pos += 2
			r, err := p.parseUnicodeEscape()
			if err != nil {
				return "", err
			}
			if first && !isIDStart(r) || !first && !isIDContinue(r) {
				return "", errors.New("json5: invalid identifier")
			}
			b.WriteRune(r)
			first = false
			continue
		}
		r, size := utf8.DecodeRuneInString(p.src[p.pos:])
		if first && !isIDStart(r) || !first && !isIDContinue(r) {
			break
		}
		b.WriteRune(r)
		p.pos += size
		first = false
	}
	if first {
		return "", errors.New("json5: expected object key")
	}
	return b.String(), nil
}

func isIDStart(r rune) bool {
	return r == '$' || r == '_' || unicode.IsLetter(r) || unicode.Is(unicode.Nl, r)
}

func isIDContinue(r rune) bool {
	return isIDStart(r) || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r) ||
		unicode.Is(unicode.Nd, r) || unicode.Is(unicode.Pc, r) || r == 0x200C || r == 0x200D
}

func (p *json5Parser) parseNumber() (*json5Value, error) {
	if p.pos < len(p.src) && (p.src[p.pos] == '+' || p.src[p.pos] == '-') {
		p.pos++
	}
	if strings.HasPrefix(p.src[p.pos:], "Infinity") {
		p.pos += len("Infinity")
		return &json5Value{kind: json5Number}, nil
	}
	if strings.HasPrefix(p.src[p.pos:], "NaN") {
		p.pos += len("NaN")
		return &json5Value{kind: json5Number}, nil
	}
	if strings.HasPrefix(p.src[p.pos:], "0x") || strings.HasPrefix(p.src[p.pos:], "0X") {
		p.pos += 2
		start := p.pos
		var hi, lo uint64
		for p.pos < len(p.src) && isHexDigit(p.src[p.pos]) {
			if hi>>60 != 0 {
				return nil, errors.New("json5: hex number overflow")
			}
			hi = hi<<4 | lo>>60
			lo = lo<<4 | uint64(hexValue(p.src[p.pos]))
			p.pos++
		}
		if p.pos == start {
			return nil, errors.New("json5: invalid hex number")
		}
		return &json5Value{kind: json5Number}, nil
	}
	if p.pos < len(p.src) && p.src[p.pos] == '0' && p.pos+1 < len(p.src) &&
		p.src[p.pos+1] >= '0' && p.src[p.pos+1] <= '9' {
		return nil, errors.New("json5: leading zero in number")
	}
	digitsBefore := 0
	for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
		p.pos++
		digitsBefore++
	}
	digitsAfter := 0
	dot := false
	if p.pos < len(p.src) && p.src[p.pos] == '.' {
		dot = true
		p.pos++
		for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
			p.pos++
			digitsAfter++
		}
	}
	if digitsBefore == 0 && (!dot || digitsAfter == 0) {
		return nil, errors.New("json5: expected number")
	}
	if p.pos < len(p.src) && (p.src[p.pos] == 'e' || p.src[p.pos] == 'E') {
		p.pos++
		if p.pos < len(p.src) && (p.src[p.pos] == '+' || p.src[p.pos] == '-') {
			p.pos++
		}
		start := p.pos
		for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
			p.pos++
		}
		if p.pos == start {
			return nil, errors.New("json5: invalid exponent")
		}
	}
	return &json5Value{kind: json5Number}, nil
}

func isHexDigit(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func hexValue(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	default:
		return c - 'A' + 10
	}
}
