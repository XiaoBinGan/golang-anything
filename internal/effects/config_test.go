package effects

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func ptr(text string) *string { return &text }

func TestEffectArgumentsAreChecked(t *testing.T) {
	empty, err := FromArgs(nil, nil, nil, nil)
	if err != nil || empty != nil {
		t.Fatalf("no arguments = %#v, %v; want nil, nil", empty, err)
	}
	if _, err := FromArgs([]string{"ftp"}, nil, nil, nil); err == nil {
		t.Fatal("unknown effect accepted")
	}
	if _, err := FromArgs(nil, []string{"X"}, nil, nil); err == nil {
		t.Fatal("effect env without = accepted")
	}
	config, err := FromArgs(nil, []string{"URL=smtp-url"}, nil, ptr("cat db"))
	if err != nil || config == nil {
		t.Fatalf("FromArgs: %#v, %v", config, err)
	}
	if !config.SMTP || config.HTTP || !config.Serial() {
		t.Fatalf("unexpected config: %#v", config)
	}
	httpOnly, err := FromArgs([]string{" , http ,"}, nil, nil, nil)
	if err != nil || httpOnly == nil || !httpOnly.HTTP || !httpOnly.NamedKinds {
		t.Fatalf("split/trim kinds: %#v, %v", httpOnly, err)
	}
}

func TestHTTPResponsesRoundTripAndEnvironment(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "fixtures"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "fixtures/charge.json"), []byte(`{"id":"ch_123","ok":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	config, err := FromArgsWithResponses(nil,
		[]string{"API_URL=http-url", "HOOK=http-url"},
		[]string{
			"POST /v1/charges=201 @fixtures/charge.json",
			"POST /hooks/ok=202 accepted",
			"POST /hooks/*=500",
			"GET /token=200 {\"token\":\"abc\"}",
		}, repo, nil, nil)
	if err != nil || config == nil {
		t.Fatalf("FromArgsWithResponses: %#v, %v", config, err)
	}
	if !config.HTTP || len(config.HTTPResponses) != 4 {
		t.Fatalf("unexpected config: %#v", config)
	}
	if got := *config.HTTPResponses[0].ContentType; got != "application/json" {
		t.Fatalf("fixture content type = %q", got)
	}
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	var saved EffectsConfig
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatalf("round trip: %v\n%s", err, raw)
	}
	if !saved.Equal(*config) {
		t.Fatalf("round trip changed config:\n%s\n%#v\n%#v", raw, saved, *config)
	}
	if strings.Contains(string(raw), "smtp_raw") || strings.Contains(string(raw), "named_kinds") {
		t.Fatalf("skipped fields were serialized: %s", raw)
	}
}

func TestSavedConfigDefaultsAndRejectsNulls(t *testing.T) {
	var config EffectsConfig
	if err := json.Unmarshal([]byte(`{"http_responses":[{"method":"GET","path":"/x","status":204}]}`), &config); err != nil {
		t.Fatal(err)
	}
	if len(config.HTTPResponses) != 1 || config.HTTPResponses[0].Body != "" || config.HTTPResponses[0].ContentType != nil {
		t.Fatalf("rule defaults: %#v", config.HTTPResponses)
	}
	for _, text := range []string{
		`{"http":null}`, `{"env":null}`, `{"http_responses":null}`, `{"dumped":null}`,
		`{"http_responses":[{"path":"/x","status":200}]}`,
		`{"http_responses":[{"method":"GET","path":"/x","status":70000}]}`,
		`[]`,
	} {
		var bad EffectsConfig
		if err := json.Unmarshal([]byte(text), &bad); err == nil {
			t.Fatalf("accepted invalid config %s", text)
		}
	}
	var rule HttpResponseRule
	if err := json.Unmarshal([]byte(`{"method":"GET","path":"/x","status":200,"body_base64":true}`), &rule); err != nil {
		t.Fatal(err)
	}
	if !rule.BodyBase64 {
		t.Fatalf("body_base64 default: %#v", rule)
	}
}

func TestSavedEffectsJSONRejectsDuplicateMembersAndUnpairedSurrogates(t *testing.T) {
	// serde rejects a repeated field before the last value can overwrite the
	// first. The same applies to fields inside a saved HTTP response rule.
	for _, text := range []string{
		`{"http":true,"http":false}`,
		`{"env":{"HOOK":"http-url","HOOK":"smtp-host"}}`,
		`{"http_responses":[{"method":"GET","method":"POST","path":"/x","status":200}]}`,
		`{"env":{"HOOK":"http-url","\u0048OOK":"smtp-host"}}`,
		`{"env":{"HOOK":"\ud800"}}`,
	} {
		var config EffectsConfig
		if err := json.Unmarshal([]byte(text), &config); err == nil {
			t.Fatalf("accepted non-serde JSON %s", text)
		}
	}
	var rule HttpResponseRule
	if err := json.Unmarshal([]byte(`{"method":"GET","path":"/x","status":200,"body":"a","body":"b"}`), &rule); err == nil {
		t.Fatal("response rule accepted duplicate body")
	}

	// serde_json leaves U+2028/U+2029 as UTF-8; Go's default encoder escapes
	// them for inline scripts. Saved effects must compare byte for byte.
	config := EffectsConfig{Env: map[string]string{"TEXT": "a\u2028b\u2029c"}}
	raw, err := config.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "\u2028") || !strings.Contains(string(raw), "\u2029") ||
		strings.Contains(string(raw), `\u202`) {
		t.Fatalf("effects JSON escaped line separators: %s", raw)
	}
}

func TestEmptyAndSerial(t *testing.T) {
	if !(EffectsConfig{}).IsEmpty() {
		t.Fatal("zero config is not empty")
	}
	if !(EffectsConfig{DBReset: ptr("rm x")}).IsEmpty() {
		t.Fatal("db_reset-only config reported non-empty, unlike upstream is_empty")
	}
	if !(EffectsConfig{DBReset: ptr("rm x")}).Serial() || !(EffectsConfig{DBDump: ptr("dump")}).Serial() {
		t.Fatal("database effects not serial")
	}
	if (EffectsConfig{HTTP: true}).Serial() {
		t.Fatal("HTTP sink reported serial")
	}
}

func TestMergeKeepsUnspecifiedEffects(t *testing.T) {
	saved, _ := FromArgs([]string{"http"}, []string{"HOOK=http-url"}, nil, nil)
	given, _ := FromArgs(nil, nil, nil, ptr("echo x"))
	merged := Merge(saved, given)
	if merged == nil || !merged.HTTP || merged.Env["HOOK"] != "http-url" || *merged.DBDump != "echo x" {
		t.Fatalf("merge kept nothing: %#v", merged)
	}
	if saved.DBDump != nil {
		t.Fatal("merge mutated its saved input")
	}

	saved, _ = FromArgs([]string{"http", "smtp"}, nil, nil, nil)
	given, _ = FromArgs([]string{"smtp"}, nil, nil, nil)
	merged = Merge(saved, given)
	if merged.HTTP || !merged.SMTP {
		t.Fatalf("named kinds did not replace: %#v", merged)
	}

	saved, _ = FromArgs([]string{"http", "smtp-raw"}, nil, nil, nil)
	saved.Env = map[string]string{"MAIL": "smtp-host"}
	given, _ = FromArgs(nil, []string{"HOOK=http-url"}, nil, nil)
	merged = Merge(saved, given)
	if !merged.HTTP || !merged.SMTP || merged.SMTPParts || len(merged.Env) != 2 || merged.Env["HOOK"] != "http-url" {
		t.Fatalf("environment-only update changed saved sinks: %#v", merged)
	}
}

func TestMergeEnvironmentTurnsOnAndUpdatesOnlyItsSink(t *testing.T) {
	// A saved HTTP recording plus an smtp-host mapping turns SMTP on with decoded parts.
	saved, _ := FromArgs([]string{"http"}, nil, nil, nil)
	given, _ := FromArgs(nil, []string{"MAIL=smtp-host"}, nil, nil)
	merged := Merge(saved, given)
	if merged == nil || !merged.HTTP || !merged.SMTP || !merged.SMTPParts {
		t.Fatalf("environment mapping did not add its sink: %#v", merged)
	}
	// Updating one variable keeps the other mappings and both sinks.
	saved, _ = FromArgs([]string{"http"}, []string{"HOOK=http-url", "MAIL=smtp-host"}, nil, nil)
	given, _ = FromArgs(nil, []string{"HOOK=smtp-url"}, nil, nil)
	merged = Merge(saved, given)
	if merged == nil || len(merged.Env) != 2 || merged.Env["HOOK"] != "smtp-url" || merged.Env["MAIL"] != "smtp-host" || !merged.HTTP || !merged.SMTP {
		t.Fatalf("environment update changed unrelated mappings: %#v", merged)
	}
	// A saved raw mail mode survives an environment-only update that names no kind.
	saved, _ = FromArgs([]string{"http", "smtp-raw"}, nil, nil, nil)
	given, _ = FromArgs(nil, []string{"HOOK=http-url"}, nil, nil)
	merged = Merge(saved, given)
	if merged == nil || !merged.HTTP || !merged.SMTP || merged.SMTPParts {
		t.Fatalf("environment-only update changed the saved raw mail mode: %#v", merged)
	}
}

func TestMergeResponsesReplaceAndOtherFlagsSurvive(t *testing.T) {
	saved, _ := FromArgsWithResponses([]string{"http"}, nil, []string{"GET /a=404"}, ".", nil, nil)
	envOnly, _ := FromArgs(nil, []string{"HOOK=http-url"}, nil, nil)
	kept := Merge(saved, envOnly)
	if !reflect.DeepEqual(kept.HTTPResponses, saved.HTTPResponses) {
		t.Fatalf("env-only merge replaced rules: %#v", kept.HTTPResponses)
	}
	replacement, _ := FromArgsWithResponses(nil, nil, []string{"POST /b=500"}, ".", nil, nil)
	replaced := Merge(saved, replacement)
	if len(replaced.HTTPResponses) != 1 || replaced.HTTPResponses[0].Path != "/b" {
		t.Fatalf("rules not replaced: %#v", replaced.HTTPResponses)
	}
	dbReset, _ := FromArgs(nil, nil, ptr("rm x"), nil)
	both := Merge(replaced, dbReset)
	if !both.HTTP || *both.DBReset != "rm x" || len(both.HTTPResponses) != 1 {
		t.Fatalf("db flag dropped saved effects: %#v", both)
	}
	if Merge(nil, nil) != nil {
		t.Fatal("merge of nothing was not nil")
	}
}

func TestWithDumpedValidatesAndDeduplicates(t *testing.T) {
	config, err := WithDumped(nil, []string{"./data/app.db", "data//app.db"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(config.Dumped) != 1 || config.Dumped[0] != "data/app.db" || !config.NamedDumped {
		t.Fatalf("dumped paths: %#v", config.Dumped)
	}
	for _, bad := range []string{"", ".", "/etc/passwd", "../x", "a/../b", `data\app.db`, `..\app.db`, `C:\tmp\x`} {
		if _, err := WithDumped(nil, []string{bad}, true); err == nil {
			t.Fatalf("accepted dumped path %q", bad)
		}
	}
	given, _ := FromArgs([]string{"http"}, nil, nil, nil)
	kept, err := WithDumped(given, nil, false)
	if err != nil || kept != given {
		t.Fatalf("absent dumped changed config: %#v, %v", kept, err)
	}
}
