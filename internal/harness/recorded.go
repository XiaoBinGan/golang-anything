package harness

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/XiaoBinGan/golang-anything/internal/recording"
)

// This file ports the recorded-line diagnostics that upstream keeps beside the
// drivers. Case parsing accepts deep pretty-printer trees, names the function
// or class in a malformed line, and explains how to encode a lone surrogate
// instead of leaving the user to edit cases.jsonl by hand.

// jsonSyntaxFault is a parser diagnostic with an absolute, one-based byte
// offset in the line. It carries the surrogate hint through recordedParseError.
type jsonSyntaxFault struct {
	offset    int
	what      string
	surrogate bool
}

func (e *jsonSyntaxFault) Error() string { return e.what }

// parseDeep parses one JSON value with its numeric spelling preserved. Go's
// decoder already reads well past serde's default 128-level limit; this adds
// one-value validation and the lone-surrogate rejection serde performs.
func parseDeep(text string) (any, error) {
	if !utf8.ValidString(text) {
		return nil, errors.New("invalid UTF-8")
	}
	fault := loneSurrogateFault(text)
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		if fault != nil && fault.offset <= jsonErrorOffset(err, len(text)) {
			return nil, fault
		}
		return nil, err
	}

	firstEnd := int(decoder.InputOffset())
	var extra any
	err := decoder.Decode(&extra)
	if err == io.EOF {
		if fault != nil {
			return nil, fault
		}
		return value, nil
	}
	if err == nil {
		offset := firstEnd
		for offset < len(text) && isJSONSpace(text[offset]) {
			offset++
		}
		trailing := &jsonSyntaxFault{offset: offset + 1, what: "trailing characters"}
		if fault != nil && fault.offset <= trailing.offset {
			return nil, fault
		}
		return nil, trailing
	}
	if fault != nil && fault.offset <= jsonErrorOffset(err, len(text)) {
		return nil, fault
	}
	return nil, err
}

func isJSONSpace(b byte) bool {
	switch b {
	case ' ', '\t', '\r', '\n':
		return true
	}
	return false
}

// loneSurrogateFault finds a \uD800–\uDFFF escape that is not part of a
// high-surrogate/low-surrogate pair. encoding/json silently replaces a lone
// surrogate with U+FFFD, while serde_json refuses it.
func loneSurrogateFault(text string) *jsonSyntaxFault {
	inString := false
	for i := 0; i < len(text); {
		c := text[i]
		if !inString {
			if c == '"' {
				inString = true
			}
			i++
			continue
		}
		if c == '"' {
			inString = false
			i++
			continue
		}
		if c != '\\' {
			i++
			continue
		}
		if i+1 >= len(text) {
			break
		}
		if text[i+1] != 'u' || i+6 > len(text) {
			i += 2
			continue
		}
		code, ok := hexQuad(text[i+2 : i+6])
		if !ok {
			i += 2
			continue
		}
		if code >= 0xd800 && code <= 0xdbff {
			if i+12 <= len(text) && text[i+6] == '\\' && text[i+7] == 'u' {
				if low, ok := hexQuad(text[i+8 : i+12]); ok && low >= 0xdc00 && low <= 0xdfff {
					i += 12
					continue
				}
			}
			return &jsonSyntaxFault{offset: i + 1, what: "lone UTF-16 surrogate", surrogate: true}
		}
		if code >= 0xdc00 && code <= 0xdfff {
			return &jsonSyntaxFault{offset: i + 1, what: "lone UTF-16 surrogate", surrogate: true}
		}
		i += 6
	}
	return nil
}

func hexQuad(text string) (uint16, bool) {
	if len(text) != 4 {
		return 0, false
	}
	var value uint16
	for i := 0; i < 4; i++ {
		value <<= 4
		switch c := text[i]; {
		case c >= '0' && c <= '9':
			value |= uint16(c - '0')
		case c >= 'a' && c <= 'f':
			value |= uint16(c-'a') + 10
		case c >= 'A' && c <= 'F':
			value |= uint16(c-'A') + 10
		default:
			return 0, false
		}
	}
	return value, true
}

func jsonErrorOffset(err error, lineLength int) int {
	var fault *jsonSyntaxFault
	if errors.As(err, &fault) {
		return fault.offset
	}
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) && syntax.Offset > 0 {
		return int(syntax.Offset)
	}
	return lineLength + 1
}

// ParseRecorded parses one recorded case line and, when it is malformed,
// reports the file, physical line, column and owning function or class. Lone
// surrogates and malformed hexadecimal escapes get the $utf16 hint. It is the
// Go form of upstream's parse_recorded.
func ParseRecorded(file string, number int, line string) (any, error) {
	value, err := parseDeep(line)
	if err != nil {
		return nil, recordedParseError(file, number, line, err)
	}
	return value, nil
}

func recordedParseError(file string, number int, line string, err error) error {
	what := err.Error()
	surrogate := false
	var fault *jsonSyntaxFault
	if errors.As(err, &fault) {
		what = fault.what
		surrogate = fault.surrogate
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || what == "unexpected EOF" {
		what = "unexpected end of JSON input"
	}
	if before, _, ok := strings.Cut(what, " at line "); ok {
		what = before
	}
	if strings.Contains(what, "surrogate") ||
		strings.Contains(what, "hex escape") ||
		strings.Contains(what, "hexadecimal character escape") {
		surrogate = true
	}
	owner := "a case whose function could not be read"
	if kind, name, ok := recordedOwner(line); ok {
		word := "function"
		if kind == "class" {
			word = "class"
		}
		owner = fmt.Sprintf("a case of %s `%s`", word, name)
	}
	column := columnAt(line, jsonErrorOffset(err, len(line)))
	hint := ""
	if surrogate {
		hint = `; a string with a lone surrogate is written {"$utf16": [code units]}`
	}
	return fmt.Errorf(
		"%s:%d:%d (%s) is not valid JSON: %s%s. Record again rather than editing the recording",
		file, number, column, owner, what, hint)
}

// columnAt converts a one-based byte offset into a one-based character column.
func columnAt(line string, offset int) int {
	if offset < 1 {
		offset = 1
	}
	if offset > len(line)+1 {
		offset = len(line) + 1
	}
	prefixEnd := offset - 1
	for prefixEnd > 0 && prefixEnd < len(line) && !utf8.RuneStart(line[prefixEnd]) {
		prefixEnd--
	}
	return utf8.RuneCountInString(line[:prefixEnd]) + 1
}

var recordedOwnerPatternOnce sync.Once
var recordedOwnerPatternRE *regexp.Regexp

// recordedOwnerPattern compiles once on first use; zero-value vars keep this package init-task free.
func recordedOwnerPattern() *regexp.Regexp {
	recordedOwnerPatternOnce.Do(func() { recordedOwnerPatternRE = regexp.MustCompile(`"(fn|class)"\s*:\s*"((?:[^"\\]|\\.)*)"`) })
	return recordedOwnerPatternRE
}

// recordedOwner reads the first fn or class name from a line, even when the
// rest of the JSON is malformed. It returns "fn" or "class", the unescaped name
// when possible, and whether either was present.
func recordedOwner(line string) (kind, name string, ok bool) {
	found := recordedOwnerPattern().FindStringSubmatch(line)
	if found == nil {
		return "", "", false
	}
	kind = "fn"
	if found[1] == "class" {
		kind = "class"
	}
	name = found[2]
	quoted := `"` + found[2] + `"`
	var unescaped string
	if loneSurrogateFault(quoted) == nil {
		if err := json.Unmarshal([]byte(quoted), &unescaped); err == nil {
			name = unescaped
		}
	}
	return kind, name, true
}

// CheckRecorded reads and validates every nonblank line of a recording. A
// missing file is not an error: text and invalid are nil, because each driver
// supplies its own missing-recording diagnostic. When the file exists, text is
// its contents even if invalid names the first case that parses but is not a
// valid outcome. A malformed JSON line is returned as an error immediately.
func CheckRecorded(file string) (text *string, invalid *string, err error) {
	raw, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("reading %s: %w", file, err)
	}
	if !utf8.Valid(raw) {
		return nil, nil, fmt.Errorf("reading %s: invalid UTF-8", file)
	}
	contents := string(raw)
	firstInvalid := ""
	for index, line := range rustLines(contents) {
		if strings.TrimSpace(line) == "" {
			continue
		}
		value, parseErr := ParseRecorded(file, index+1, line)
		if parseErr != nil {
			return nil, nil, parseErr
		}
		if firstInvalid != "" {
			continue
		}
		problem := ""
		if object, ok := value.(map[string]any); ok {
			problem = recording.OutcomeProblem(object)
		} else {
			problem = "expected a case with one function or class name"
		}
		if problem != "" {
			firstInvalid = fmt.Sprintf("%s:%d: %s", file, index+1, problem)
		}
	}
	if firstInvalid != "" {
		return &contents, &firstInvalid, nil
	}
	return &contents, nil, nil
}
