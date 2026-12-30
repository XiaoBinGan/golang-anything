package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	// ConfigFile is the app recording's configuration, next to its cases.
	ConfigFile = "golang-anything.json"
	// ConfigSchema identifies the configuration written by NewConfig.
	ConfigSchema = "golang-anything/app-cases@1"
	// DefaultTimeoutSecs is used when a saved configuration has no timeout.
	DefaultTimeoutSecs uint64 = 30
	// NewAppDir is the app cases directory of a layout created by `new`.
	NewAppDir = "spec/cases"
)

// ErrorText says how error text is compared once the status or exit code matched.
type ErrorText string

const (
	// ErrorTextExact compares the text byte for byte.
	ErrorTextExact ErrorText = "exact"
	// ErrorTextStatusOnly only requires both sides to have text or both to be empty.
	ErrorTextStatusOnly ErrorText = "status-only"
)

// ParseErrorText parses the value of --stderr or --error-bodies.
func ParseErrorText(text string) (ErrorText, error) {
	switch ErrorText(text) {
	case ErrorTextExact, ErrorTextStatusOnly:
		return ErrorText(text), nil
	default:
		return "", fmt.Errorf("%q: use `exact` or `status-only`", text)
	}
}

// UnmarshalJSON rejects modes other than exact and status-only, as the Rust
// enum does.
func (e *ErrorText) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return fmt.Errorf("error text mode must be a string: %w", err)
	}
	mode, err := ParseErrorText(text)
	if err != nil {
		return err
	}
	*e = mode
	return nil
}

// IsExact reports whether the mode compares error text byte for byte. The zero
// value is exact, matching the Rust default.
func (e ErrorText) IsExact() bool {
	return e == "" || e == ErrorTextExact
}

// Config is the app recording's golang-anything.json. Fields that the port does
// not interpret yet are kept as raw JSON so a save does not discard them.
type Config struct {
	Schema         string              `json:"schema"`
	Name           string              `json:"name"`
	Run            []string            `json:"run"`
	Normalize      []string            `json:"normalize,omitempty"`
	Normalizers    map[string]string   `json:"normalizers,omitempty"`
	TimeoutSecs    uint64              `json:"timeout_secs"`
	HTTP           json.RawMessage     `json:"http,omitempty"`
	FloatTolerance *float64            `json:"float_tolerance,omitempty"`
	FloatFiles     map[string]string   `json:"float_files,omitempty"`
	Unordered      map[string][]string `json:"unordered,omitempty"`
	AcrossLines    map[string][]string `json:"across_lines,omitempty"`
	Effects        json.RawMessage     `json:"effects,omitempty"`
	Fresh          []string            `json:"fresh,omitempty"`
	Recorded       []string            `json:"recorded,omitempty"`
	Stderr         ErrorText           `json:"stderr,omitempty"`
	ErrorBodies    ErrorText           `json:"error_bodies,omitempty"`
}

// NewConfig returns the configuration written for a new app: the saved command
// is empty, the timeout is 30 seconds and error text is compared exactly.
func NewConfig(name string) Config {
	return Config{
		Schema:      ConfigSchema,
		Name:        name,
		Run:         []string{},
		TimeoutSecs: DefaultTimeoutSecs,
		Stderr:      ErrorTextExact,
		ErrorBodies: ErrorTextExact,
	}
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func compactJSON(raw json.RawMessage) (json.RawMessage, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || isJSONNull(raw) {
		return nil, nil
	}
	var out bytes.Buffer
	if err := json.Compact(&out, raw); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// marshalWithoutHTMLEscaping keeps paths and commands readable in the saved
// JSON, matching serde_json (which does not escape <, > or &).
func marshalWithoutHTMLEscaping(value any) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}

// UnmarshalJSON applies the Rust configuration's defaults and required fields.
func (c *Config) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw == nil {
		return errors.New("config must be a JSON object")
	}
	for _, key := range []string{"schema", "name", "run"} {
		value, ok := raw[key]
		if !ok {
			return fmt.Errorf("missing field %q", key)
		}
		if isJSONNull(value) {
			return fmt.Errorf("field %q must not be null", key)
		}
	}
	for _, key := range []string{
		"schema", "name", "run", "normalize", "normalizers", "timeout_secs",
		"float_files", "unordered", "fresh", "recorded", "stderr", "error_bodies",
	} {
		if value, ok := raw[key]; ok && isJSONNull(value) {
			return fmt.Errorf("field %q must not be null", key)
		}
	}
	type plain Config
	next := plain{
		TimeoutSecs: DefaultTimeoutSecs,
		Stderr:      ErrorTextExact,
		ErrorBodies: ErrorTextExact,
	}
	if err := json.Unmarshal(data, &next); err != nil {
		return err
	}
	if next.Run == nil {
		next.Run = []string{}
	}
	var err error
	if next.HTTP, err = compactJSON(next.HTTP); err != nil {
		return fmt.Errorf("http: %w", err)
	}
	if next.Effects, err = compactJSON(next.Effects); err != nil {
		return fmt.Errorf("effects: %w", err)
	}
	*c = Config(next)
	return nil
}

// LoadConfig reads <cases-dir>/golang-anything.json from repo. A missing file
// returns (nil, nil); unreadable or malformed files name the path in the error.
func LoadConfig(repo string) (*Config, error) {
	path := ConfigPath(repo)
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	var config Config
	if err := json.Unmarshal(raw, &config); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	return &config, nil
}

// MarshalJSON omits exact error-text modes, as upstream's
// skip_serializing_if does, and always writes the run command (an empty array
// rather than null).
func (c Config) MarshalJSON() ([]byte, error) {
	type wire struct {
		Schema         string              `json:"schema"`
		Name           string              `json:"name"`
		Run            []string            `json:"run"`
		Normalize      []string            `json:"normalize,omitempty"`
		Normalizers    map[string]string   `json:"normalizers,omitempty"`
		TimeoutSecs    uint64              `json:"timeout_secs"`
		HTTP           json.RawMessage     `json:"http,omitempty"`
		FloatTolerance *float64            `json:"float_tolerance,omitempty"`
		FloatFiles     map[string]string   `json:"float_files,omitempty"`
		Unordered      map[string][]string `json:"unordered,omitempty"`
		AcrossLines    map[string][]string `json:"across_lines,omitempty"`
		Effects        json.RawMessage     `json:"effects,omitempty"`
		Fresh          []string            `json:"fresh,omitempty"`
		Recorded       []string            `json:"recorded,omitempty"`
		Stderr         *ErrorText          `json:"stderr,omitempty"`
		ErrorBodies    *ErrorText          `json:"error_bodies,omitempty"`
	}
	run := c.Run
	if run == nil {
		run = []string{}
	}
	wireValue := wire{
		Schema:         c.Schema,
		Name:           c.Name,
		Run:            run,
		Normalize:      c.Normalize,
		Normalizers:    c.Normalizers,
		TimeoutSecs:    c.TimeoutSecs,
		HTTP:           c.HTTP,
		FloatTolerance: c.FloatTolerance,
		FloatFiles:     c.FloatFiles,
		Unordered:      c.Unordered,
		AcrossLines:    c.AcrossLines,
		Effects:        c.Effects,
		Fresh:          c.Fresh,
		Recorded:       c.Recorded,
	}
	if c.Stderr != "" && !c.Stderr.IsExact() {
		if c.Stderr != ErrorTextStatusOnly {
			return nil, fmt.Errorf("stderr: invalid error text mode %q", c.Stderr)
		}
		mode := c.Stderr
		wireValue.Stderr = &mode
	}
	if c.ErrorBodies != "" && !c.ErrorBodies.IsExact() {
		if c.ErrorBodies != ErrorTextStatusOnly {
			return nil, fmt.Errorf("error_bodies: invalid error text mode %q", c.ErrorBodies)
		}
		mode := c.ErrorBodies
		wireValue.ErrorBodies = &mode
	}
	return marshalWithoutHTMLEscaping(wireValue)
}

// configBytes encodes the configuration as indented JSON with a final newline.
func configBytes(c Config) ([]byte, error) {
	if c.Stderr != "" && c.Stderr != ErrorTextExact && c.Stderr != ErrorTextStatusOnly {
		return nil, fmt.Errorf("stderr: invalid error text mode %q", c.Stderr)
	}
	if c.ErrorBodies != "" && c.ErrorBodies != ErrorTextExact && c.ErrorBodies != ErrorTextStatusOnly {
		return nil, fmt.Errorf("error_bodies: invalid error text mode %q", c.ErrorBodies)
	}
	if c.Run == nil {
		c.Run = []string{}
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(c); err != nil {
		return nil, fmt.Errorf("encoding %s: %w", ConfigFile, err)
	}
	return out.Bytes(), nil
}

// Save writes the configuration as indented JSON with a final newline into the
// cases directory dir. It does not create dir, matching write_config upstream.
func (c Config) Save(dir string) error {
	path := filepath.Join(dir, ConfigFile)
	raw, err := configBytes(c)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// SaveConfig writes config into repo's resolved cases directory.
func SaveConfig(repo string, config Config) error {
	return config.Save(CasesDir(repo))
}

// CasesDir is where a repository's app recording lives: spec/cases for an app
// started with `new`, otherwise golang-anything-cases. As upstream's cases_dir,
// the new layout needs spec/cases/golang-anything.json and the legacy folder
// must not exist.
func CasesDir(repo string) string {
	legacy := filepath.Join(repo, Dir)
	if info, err := os.Stat(filepath.Join(repo, filepath.FromSlash(NewAppDir), ConfigFile)); err == nil && !info.IsDir() {
		if info, err := os.Stat(legacy); err != nil || !info.IsDir() {
			return filepath.Join(repo, filepath.FromSlash(NewAppDir))
		}
	}
	return legacy
}

// ConfigPath is the configuration file that CasesDir resolves for repo.
func ConfigPath(repo string) string {
	return filepath.Join(CasesDir(repo), ConfigFile)
}
