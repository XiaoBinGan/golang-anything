package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/effects"
)

func TestConfigEffectSettingsRoundTrip(t *testing.T) {
	repo := t.TempDir()
	dir := filepath.Join(repo, Dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	config := NewConfig("effects")
	config.Run = []string{"python3", "app.py"}
	settings := &effects.EffectsConfig{
		HTTP: true,
		Env:  map[string]string{"HOOK": "http-url"},
		HTTPResponses: []effects.HttpResponseRule{{
			Method: "GET", Path: "/page", Status: 200, Body: "<b>ok &amp;</b>",
		}},
		NamedKinds: true,
	}
	ct := "text/html; charset=utf-8"
	settings.HTTPResponses[0].ContentType = &ct
	if err := config.SetEffectSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(dir); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, ConfigFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `<b>ok &amp;</b>`) || !strings.Contains(string(raw), `"http": true`) {
		t.Fatalf("saved effects were escaped or omitted:\n%s", raw)
	}
	if strings.Contains(string(raw), "named_kinds") {
		t.Fatalf("invocation-only flag was saved:\n%s", raw)
	}
	loaded, err := LoadConfig(repo)
	if err != nil {
		t.Fatal(err)
	}
	got, err := loaded.EffectSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || !got.Equal(*settings) {
		t.Fatalf("loaded settings = %#v, want %#v", got, settings)
	}
	if got.NamedKinds {
		t.Fatal("invocation-only flag survived a save")
	}
	if err := loaded.SetEffectSettings(nil); err != nil {
		t.Fatal(err)
	}
	if loaded.Effects != nil {
		t.Fatalf("clearing settings left %s", loaded.Effects)
	}
}

func TestConfigEffectSettingsAbsentMalformedAndRawPreserved(t *testing.T) {
	config := NewConfig("plain")
	if settings, err := config.EffectSettings(); err != nil || settings != nil {
		t.Fatalf("absent effects = %#v, %v", settings, err)
	}
	config.Effects = json.RawMessage(`{"http":`)
	if _, err := config.EffectSettings(); err == nil {
		t.Fatal("malformed saved effects were accepted")
	}
	config.Effects = json.RawMessage(`{"future_field":true,"http":true}`)
	settings, err := config.EffectSettings()
	if err != nil || settings == nil || !settings.HTTP {
		t.Fatalf("unknown fields blocked decoding: %#v, %v", settings, err)
	}
	// Reading does not rewrite the raw field, so unknown saved fields survive.
	if !strings.Contains(string(config.Effects), "future_field") {
		t.Fatalf("raw effects were rewritten: %s", config.Effects)
	}
	var nilConfig *Config
	if settings, err := nilConfig.EffectSettings(); err != nil || settings != nil {
		t.Fatalf("nil config = %#v, %v", settings, err)
	}
	if err := nilConfig.SetEffectSettings(nil); err == nil {
		t.Fatal("nil config accepted a write")
	}
}
