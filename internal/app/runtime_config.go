package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Equal reports whether two error texts agree under the configured comparison
// mode. The zero value compares byte for byte, as upstream does.
func (e ErrorText) Equal(want, got string) bool {
	if e.IsExact() {
		return want == got
	}
	return (want == "") == (got == "")
}

// Timeout resolves an explicit per-run override, then the saved configuration,
// and finally the package default.
func (c *Config) Timeout(override time.Duration) time.Duration {
	if override > 0 {
		return override
	}
	if c != nil && c.TimeoutSecs > 0 {
		maxSeconds := uint64(math.MaxInt64 / int64(time.Second))
		seconds := c.TimeoutSecs
		if seconds > maxSeconds {
			seconds = maxSeconds
		}
		return time.Duration(seconds) * time.Second
	}
	return time.Duration(DefaultTimeoutSecs) * time.Second
}

// RunCommand returns the command line to execute. An explicit command wins;
// without one, the saved configuration's run array supplies the program and
// its leading arguments.
func (c *Config) RunCommand(command string, args []string) (string, []string) {
	if command != "" || c == nil || len(c.Run) == 0 {
		return command, args
	}
	merged := append([]string{}, c.Run[1:]...)
	merged = append(merged, args...)
	return c.Run[0], merged
}

// OutputNormalizer applies the configuration's normalization steps to a text
// stream before recording decides whether it is stable, or before replay
// compares an expected and an observed stream. Recorded bytes stay untouched.
type OutputNormalizer struct {
	steps []func(string) string
}

var timestampNormalizerOnce sync.Once
var timestampNormalizerCache *regexp.Regexp

func timestampNormalizer() *regexp.Regexp {
	timestampNormalizerOnce.Do(func() {
		timestampNormalizerCache = regexp.MustCompile(`\b(?:Mon|Tue|Wed|Thu|Fri|Sat|Sun) (?:Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec) \d{2} \d{4} \d{2}:\d{2}:\d{2} GMT[+-]\d{4}(?: \([^)\n]*\))?|\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}(?::\d{2}(?:[.,]\d+)?)?(?:Z|[+-]\d{2}:?\d{2})?|\b\d{2}:\d{2}:\d{2}(?:[.,]\d+)?\b`)
	})
	return timestampNormalizerCache
}

var uuidNormalizerOnce sync.Once
var uuidNormalizerCache *regexp.Regexp

func uuidNormalizer() *regexp.Regexp {
	uuidNormalizerOnce.Do(func() {
		uuidNormalizerCache = regexp.MustCompile(`\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b`)
	})
	return uuidNormalizerCache
}

// NewOutputNormalizer compiles the named normalization steps listed in the
// configuration. Built-in steps are "timestamps", "uuids", "key-order" and
// "json" (an alias of key-order); other names must name a regular expression
// in normalizers, whose matches become <name>.
func NewOutputNormalizer(config *Config) (*OutputNormalizer, error) {
	normalizer := &OutputNormalizer{}
	if config == nil {
		return normalizer, nil
	}
	for _, name := range config.Normalize {
		switch name {
		case "timestamps":
			normalizer.steps = append(normalizer.steps, func(text string) string {
				return timestampNormalizer().ReplaceAllString(text, "<timestamp>")
			})
		case "uuids":
			normalizer.steps = append(normalizer.steps, func(text string) string {
				return uuidNormalizer().ReplaceAllString(text, "<uuids>")
			})
		case "key-order", "json":
			// encoding/json orders object keys, recursively, with arrays kept in
			// their original order. "json" remains an alias, as upstream's
			// builtin normalizer list defines it.
			normalizer.steps = append(normalizer.steps, normalizeJSONText)
		default:
			pattern, ok := config.Normalizers[name]
			if !ok {
				return nil, fmt.Errorf("normalize: unknown normalizer %q", name)
			}
			if pattern == "" {
				return nil, fmt.Errorf("normalize: normalizer %q has an empty pattern", name)
			}
			re, err := regexp.Compile(pattern)
			if err != nil {
				return nil, fmt.Errorf("normalize: normalizer %q: %w", name, err)
			}
			replacement := "<" + name + ">"
			normalizer.steps = append(normalizer.steps, func(text string) string {
				return re.ReplaceAllString(text, replacement)
			})
		}
	}
	return normalizer, nil
}

// Apply returns text after every configured step, in configuration order.
func (n *OutputNormalizer) Apply(text string) string {
	if n == nil {
		return text
	}
	for _, step := range n.steps {
		text = step(text)
	}
	return text
}

func normalizeJSONText(text string) string {
	value, ok := parseJSONValue(text)
	if !ok {
		return text
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return text
	}
	return string(bytes.TrimSuffix(out.Bytes(), []byte("\n")))
}

// parseJSONValue decodes exactly one JSON value and rejects duplicate object
// members. A normalizer that silently keeps the last duplicate would hide a
// difference the replay is supposed to report.
func parseJSONValue(text string) (any, bool) {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	value, err := decodeJSONMember(decoder)
	if err != nil {
		return nil, false
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, false
	}
	return value, true
}

func decodeJSONMember(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	delim, isDelim := token.(json.Delim)
	if !isDelim {
		return token, nil
	}
	switch delim {
	case '{':
		object := map[string]any{}
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			key, ok := keyToken.(string)
			if !ok {
				return nil, fmt.Errorf("object member is not a string")
			}
			if _, duplicate := object[key]; duplicate {
				return nil, fmt.Errorf("duplicate object member %q", key)
			}
			value, err := decodeJSONMember(decoder)
			if err != nil {
				return nil, err
			}
			object[key] = value
		}
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}
		return object, nil
	case '[':
		var values []any
		for decoder.More() {
			value, err := decodeJSONMember(decoder)
			if err != nil {
				return nil, err
			}
			values = append(values, value)
		}
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}
		return values, nil
	default:
		return nil, fmt.Errorf("unexpected delimiter %q", delim)
	}
}

// sameStructuredJSON reports whether two texts are the same JSON object or
// array written differently. Strings, numbers and malformed JSON are not
// formatting differences, and duplicate members are never hidden.
func sameStructuredJSON(want, got string) bool {
	if want == got {
		return false
	}
	parse := func(text string) (any, bool) {
		value, ok := parseJSONValue(text)
		if !ok || (reflect.TypeOf(value) != reflect.TypeOf(map[string]any{}) && reflect.TypeOf(value) != reflect.TypeOf([]any{})) {
			return nil, false
		}
		return value, true
	}
	wantValue, ok := parse(want)
	if !ok {
		return false
	}
	gotValue, ok := parse(got)
	return ok && reflect.DeepEqual(wantValue, gotValue)
}

// lineEndingDifference names the line endings when two texts differ only in
// CRLF versus LF. Empty when the texts are not such a pair.
func lineEndingDifference(want, got string) string {
	if want == got || strings.ReplaceAll(want, "\r\n", "\n") != strings.ReplaceAll(got, "\r\n", "\n") {
		return ""
	}
	ending := func(text string) string {
		crlf := strings.Count(text, "\r\n")
		lf := strings.Count(text, "\n") - crlf
		switch {
		case crlf == 0:
			return "LF"
		case lf == 0:
			return "CRLF"
		default:
			return "mixed CRLF and LF"
		}
	}
	return fmt.Sprintf("line endings: expected %s, got %s", ending(want), ending(got))
}

// applyRecordErrorText saves the error-text comparison a recording's kind uses.
// A setting for the other kind is validated but left out, with the line that
// says why, matching upstream's save_error_text.
func applyRecordErrorText(config *Config, stderr, errorBodies string, server bool) ([]string, error) {
	var lines []string
	if stderr != "" {
		mode, err := ParseErrorText(stderr)
		if err != nil {
			return nil, fmt.Errorf("stderr: %w", err)
		}
		if server {
			lines = append(lines, "--stderr applies to a CLI, and this recording is a server's, so it was not saved: use --error-bodies for the bodies of error answers.")
		} else {
			config.Stderr = mode
			if mode == ErrorTextStatusOnly {
				lines = append(lines, "Saved: when a case fails with the original's exit code, its standard error only has to be there (or be empty) as the original's is. `--stderr exact` compares it byte for byte again.")
			} else {
				lines = append(lines, "Saved: standard error is compared byte for byte.")
			}
		}
	}
	if errorBodies != "" {
		mode, err := ParseErrorText(errorBodies)
		if err != nil {
			return nil, fmt.Errorf("error_bodies: %w", err)
		}
		if server {
			config.ErrorBodies = mode
			if mode == ErrorTextStatusOnly {
				lines = append(lines, "Saved: when an answer has the original's status, 400 or above, its body only has to be there (or be empty) as the original's is. `--error-bodies exact` compares it byte for byte again.")
			} else {
				lines = append(lines, "Saved: the bodies of error answers are compared byte for byte.")
			}
		} else {
			lines = append(lines, "--error-bodies applies to a server, and this recording is a CLI's, so it was not saved: use --stderr for a failing command's standard error.")
		}
	}
	return lines, nil
}
