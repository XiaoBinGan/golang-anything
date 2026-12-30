// Package effects ports the app effect sinks and their saved configuration from
// the upstream src/effects.rs. This bounded port covers effect configuration,
// HTTP response rules, the HTTP and SMTP sinks, environment setup, draining
// recorded events, and bounded database reset/dump commands with their effects
// text. App recording wires these sinks and uses --db-dump to compare the content of --dumped
// SQLite files.
package effects

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/replayjson"
)

// Ext is the file extension of a recorded effects stream.
const Ext = "effects"

var envKinds = [...]string{"http-url", "smtp-host", "smtp-port", "smtp-url"}

// EffectsConfig is the saved `effects` object of golang-anything.json. The
// flags that only describe the current command line are not serialized.
type EffectsConfig struct {
	HTTP          bool
	SMTP          bool
	SMTPParts     bool
	Env           map[string]string
	HTTPResponses []HttpResponseRule
	DBReset       *string
	DBDump        *string
	Dumped        []string

	// NamedDumped reports that --dumped was given, even when its list is empty.
	NamedDumped bool
	// ProbeDump marks the first recording pass that snapshots --dumped files before and after the
	// case so their dumps can be compared. It describes this run only and is not serialized.
	ProbeDump bool
	// NamedKinds reports that --effects named the kinds rather than inferring
	// them from --effect-env. It controls merging and is not serialized.
	NamedKinds bool
}

type effectsWire struct {
	HTTP          bool               `json:"http,omitempty"`
	SMTP          bool               `json:"smtp,omitempty"`
	SMTPParts     bool               `json:"smtp_parts,omitempty"`
	Env           map[string]string  `json:"env,omitempty"`
	HTTPResponses []HttpResponseRule `json:"http_responses,omitempty"`
	DBReset       *string            `json:"db_reset,omitempty"`
	DBDump        *string            `json:"db_dump,omitempty"`
	Dumped        []string           `json:"dumped,omitempty"`
}

// IsEmpty reports whether the config would enable nothing that is saved.
func (c EffectsConfig) IsEmpty() bool {
	return !c.HTTP && !c.SMTP && c.DBDump == nil && len(c.Dumped) == 0
}

// Serial reports whether the config runs upstream's serial database effects.
func (c EffectsConfig) Serial() bool {
	return c.DBReset != nil || c.DBDump != nil
}

// Equal compares the saved fields. NamedKinds, NamedDumped and ProbeDump only
// describe this invocation and do not take part.
func (c EffectsConfig) Equal(other EffectsConfig) bool {
	if c.HTTP != other.HTTP || c.SMTP != other.SMTP || c.SMTPParts != other.SMTPParts {
		return false
	}
	if c.DBDump == nil != (other.DBDump == nil) || c.DBReset == nil != (other.DBReset == nil) {
		return false
	}
	if c.DBDump != nil && *c.DBDump != *other.DBDump {
		return false
	}
	if c.DBReset != nil && *c.DBReset != *other.DBReset {
		return false
	}
	if len(c.Env) != len(other.Env) {
		return false
	}
	for key, value := range c.Env {
		if other.Env[key] != value {
			return false
		}
	}
	if len(c.HTTPResponses) != len(other.HTTPResponses) {
		return false
	}
	for i := range c.HTTPResponses {
		if !c.HTTPResponses[i].Equal(other.HTTPResponses[i]) {
			return false
		}
	}
	if len(c.Dumped) != len(other.Dumped) {
		return false
	}
	for i := range c.Dumped {
		if c.Dumped[i] != other.Dumped[i] {
			return false
		}
	}
	return true
}

func (c EffectsConfig) clone() EffectsConfig {
	out := c
	out.Env = make(map[string]string, len(c.Env))
	for key, value := range c.Env {
		out.Env[key] = value
	}
	out.HTTPResponses = make([]HttpResponseRule, len(c.HTTPResponses))
	for i, rule := range c.HTTPResponses {
		copyRule := rule
		out.HTTPResponses[i] = copyRule
	}
	out.Dumped = append([]string{}, c.Dumped...)
	if c.DBReset != nil {
		value := *c.DBReset
		out.DBReset = &value
	}
	if c.DBDump != nil {
		value := *c.DBDump
		out.DBDump = &value
	}
	return out
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// UnmarshalJSON follows serde's defaults: every field is optional, absent maps
// and lists stay empty, and wrong or null types are rejected.
func (c *EffectsConfig) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := replayjson.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw == nil {
		return errors.New("effects config must be a JSON object")
	}
	var next EffectsConfig
	if value, ok := raw["http"]; ok {
		if isJSONNull(value) {
			return errors.New("effects.http must not be null")
		}
		if err := json.Unmarshal(value, &next.HTTP); err != nil {
			return fmt.Errorf("effects.http: %w", err)
		}
	}
	if value, ok := raw["smtp"]; ok {
		if isJSONNull(value) {
			return errors.New("effects.smtp must not be null")
		}
		if err := json.Unmarshal(value, &next.SMTP); err != nil {
			return fmt.Errorf("effects.smtp: %w", err)
		}
	}
	if value, ok := raw["smtp_parts"]; ok {
		if isJSONNull(value) {
			return errors.New("effects.smtp_parts must not be null")
		}
		if err := json.Unmarshal(value, &next.SMTPParts); err != nil {
			return fmt.Errorf("effects.smtp_parts: %w", err)
		}
	}
	if value, ok := raw["env"]; ok {
		if isJSONNull(value) {
			return errors.New("effects.env must not be null")
		}
		if err := json.Unmarshal(value, &next.Env); err != nil {
			return fmt.Errorf("effects.env: %w", err)
		}
	}
	if value, ok := raw["http_responses"]; ok {
		if isJSONNull(value) {
			return errors.New("effects.http_responses must not be null")
		}
		if err := json.Unmarshal(value, &next.HTTPResponses); err != nil {
			return fmt.Errorf("effects.http_responses: %w", err)
		}
	}
	for name, target := range map[string]**string{"db_reset": &next.DBReset, "db_dump": &next.DBDump} {
		value, ok := raw[name]
		if !ok || isJSONNull(value) {
			continue
		}
		var text string
		if err := json.Unmarshal(value, &text); err != nil {
			return fmt.Errorf("effects.%s: %w", name, err)
		}
		*target = &text
	}
	if value, ok := raw["dumped"]; ok {
		if isJSONNull(value) {
			return errors.New("effects.dumped must not be null")
		}
		if err := json.Unmarshal(value, &next.Dumped); err != nil {
			return fmt.Errorf("effects.dumped: %w", err)
		}
	}
	*c = next
	return nil
}

// MarshalJSON omits defaults and false values like upstream's serde attributes,
// and keeps <, > and & unescaped like serde_json.
func (c EffectsConfig) MarshalJSON() ([]byte, error) {
	return replayjson.Marshal(effectsWire{
		HTTP:          c.HTTP,
		SMTP:          c.SMTP,
		SMTPParts:     c.SMTPParts,
		Env:           c.Env,
		HTTPResponses: c.HTTPResponses,
		DBReset:       c.DBReset,
		DBDump:        c.DBDump,
		Dumped:        c.Dumped,
	})
}

// FromArgs parses --effects without response specs, matching upstream's
// from_args helper.
func FromArgs(kinds, env []string, dbReset, dbDump *string) (*EffectsConfig, error) {
	return FromArgsWithResponses(kinds, env, nil, ".", dbReset, dbDump)
}

// FromArgsWithResponses parses --effects, --effect-env and --effect-response.
// It returns nil when no sink or database effect was named.
func FromArgsWithResponses(kinds, env, responses []string, repo string, dbReset, dbDump *string) (*EffectsConfig, error) {
	config := EffectsConfig{}
	raw := false
	for _, group := range kinds {
		for _, kind := range strings.Split(group, ",") {
			kind = strings.TrimSpace(kind)
			config.NamedKinds = config.NamedKinds || kind != ""
			switch kind {
			case "http":
				config.HTTP = true
			case "smtp":
				config.SMTP = true
			case "smtp-raw":
				config.SMTP = true
				raw = true
			case "":
			default:
				return nil, fmt.Errorf("unknown effect `%s`: use http, smtp or smtp-raw", kind)
			}
		}
	}
	for _, pair := range env {
		index := strings.Index(pair, "=")
		if index < 0 {
			return nil, fmt.Errorf("--effect-env `%s`: give VAR=KIND", pair)
		}
		name, kind := pair[:index], pair[index+1:]
		valid := false
		for _, candidate := range envKinds {
			valid = valid || kind == candidate
		}
		if !valid {
			return nil, fmt.Errorf("--effect-env `%s`: KIND is one of %s", pair, strings.Join(envKinds[:], ", "))
		}
		if strings.HasPrefix(kind, "http") {
			config.HTTP = true
		} else {
			config.SMTP = true
		}
		if config.Env == nil {
			config.Env = map[string]string{}
		}
		config.Env[name] = kind
	}
	for _, spec := range responses {
		rule, err := ParseHTTPResponseRule(spec, repo)
		if err != nil {
			return nil, err
		}
		config.HTTPResponses = append(config.HTTPResponses, rule)
		config.HTTP = true
	}
	config.SMTPParts = config.SMTP && !raw
	if dbReset != nil {
		value := *dbReset
		config.DBReset = &value
	}
	if dbDump != nil {
		value := *dbDump
		config.DBDump = &value
	}
	if config.IsEmpty() && config.DBReset == nil {
		return nil, nil
	}
	return &config, nil
}

func parseDumped(paths []string) ([]string, error) {
	out := []string{}
	for _, given := range paths {
		// A backslash or a Windows volume is a separator on another host even
		// where this host would treat it as an ordinary filename. Refuse it
		// everywhere so the saved setting means the same path on replay.
		if strings.HasPrefix(given, "/") || strings.ContainsRune(given, '\\') ||
			filepath.IsAbs(given) || filepath.VolumeName(given) != "" {
			return nil, fmt.Errorf("--dumped `%s`: give a relative path inside the folder the case runs in, such as data/app.db", given)
		}
		parts := []string{}
		for _, part := range strings.Split(given, "/") {
			switch part {
			case "", ".":
				continue
			case "..":
				return nil, fmt.Errorf("--dumped `%s`: give a relative path inside the folder the case runs in, such as data/app.db", given)
			default:
				parts = append(parts, part)
			}
		}
		if len(parts) == 0 {
			return nil, fmt.Errorf("--dumped `%s`: give a relative path inside the folder the case runs in, such as data/app.db", given)
		}
		path := strings.Join(parts, "/")
		seen := false
		for _, existing := range out {
			seen = seen || existing == path
		}
		if !seen {
			out = append(out, path)
		}
	}
	return out, nil
}

// WithDumped attaches the --dumped paths to a parsed config.
func WithDumped(given *EffectsConfig, dumped []string, present bool) (*EffectsConfig, error) {
	if !present {
		return given, nil
	}
	var config EffectsConfig
	if given != nil {
		config = given.clone()
	}
	paths, err := parseDumped(dumped)
	if err != nil {
		return nil, err
	}
	config.Dumped = paths
	config.NamedDumped = true
	return &config, nil
}

// Merge combines a saved config with one parsed from this invocation. A flag
// replaces only what it names, matching upstream's effects merge.
func Merge(saved, given *EffectsConfig) *EffectsConfig {
	if saved == nil || given == nil {
		var only *EffectsConfig
		if saved != nil {
			only = saved
		} else {
			only = given
		}
		if only == nil || (only.IsEmpty() && only.DBReset == nil) {
			return nil
		}
		copyValue := only.clone()
		return &copyValue
	}
	merged := saved.clone()
	if given.NamedKinds {
		merged.HTTP = given.HTTP
		merged.SMTP = given.SMTP
		merged.SMTPParts = given.SMTPParts
	} else {
		if given.SMTP && !merged.SMTP {
			merged.SMTPParts = given.SMTPParts
		}
		merged.HTTP = merged.HTTP || given.HTTP
		merged.SMTP = merged.SMTP || given.SMTP
	}
	if len(given.Env) > 0 {
		if merged.Env == nil {
			merged.Env = map[string]string{}
		}
		for name, kind := range given.Env {
			merged.Env[name] = kind
		}
	}
	if len(given.HTTPResponses) > 0 {
		merged.HTTPResponses = make([]HttpResponseRule, len(given.HTTPResponses))
		for i, rule := range given.HTTPResponses {
			copyRule := rule
			merged.HTTPResponses[i] = copyRule
		}
	}
	if given.DBReset != nil {
		value := *given.DBReset
		merged.DBReset = &value
	}
	if given.DBDump != nil {
		value := *given.DBDump
		merged.DBDump = &value
	}
	if given.NamedDumped {
		merged.Dumped = append([]string{}, given.Dumped...)
	}
	if merged.IsEmpty() && merged.DBReset == nil {
		return nil
	}
	return &merged
}

func sortedEnvNames(env map[string]string) []string {
	names := make([]string, 0, len(env))
	for name := range env {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
