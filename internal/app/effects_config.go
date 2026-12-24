package app

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/XiaoBinGan/golang-anything/internal/effects"
)

// EffectSettings decodes the saved effects object into the ported effects
// configuration. An absent or null effects field returns (nil, nil).
func (c *Config) EffectSettings() (*effects.EffectsConfig, error) {
	if c == nil {
		return nil, nil
	}
	raw := bytes.TrimSpace(c.Effects)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, nil
	}
	trimmed := bytes.TrimSpace(raw)
	var settings effects.EffectsConfig
	if err := json.Unmarshal(trimmed, &settings); err != nil {
		return nil, fmt.Errorf("effects: %w", err)
	}
	return &settings, nil
}

// SetEffectSettings replaces the saved effects object with settings. A nil
// settings clears it. The raw JSON field and the rest of Config's API stay
// unchanged.
func (c *Config) SetEffectSettings(settings *effects.EffectsConfig) error {
	if c == nil {
		return fmt.Errorf("effects: nil config")
	}
	if settings == nil {
		c.Effects = nil
		return nil
	}
	raw, err := settings.MarshalJSON()
	if err != nil {
		return fmt.Errorf("effects: %w", err)
	}
	c.Effects = json.RawMessage(raw)
	return nil
}
