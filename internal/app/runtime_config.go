package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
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
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return text
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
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
