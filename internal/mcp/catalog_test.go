//go:build cgo

package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/rules"
)

func frame(t *testing.T, id int, method string, params any) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	})
	if err != nil {
		t.Fatalf("marshal %s: %v", method, err)
	}
	return string(raw)
}

func statelessParams(extra map[string]any) map[string]any {
	params := map[string]any{
		"_meta": map[string]any{
			"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		},
	}
	for key, value := range extra {
		params[key] = value
	}
	return params
}

func resultAt(t *testing.T, replies []map[string]any, i int) map[string]any {
	t.Helper()
	if i >= len(replies) {
		t.Fatalf("reply %d missing; got %d replies", i, len(replies))
	}
	result, ok := replies[i]["result"].(map[string]any)
	if !ok {
		t.Fatalf("reply %d has no result: %+v", i, replies[i])
	}
	return result
}

func errorCodeAt(t *testing.T, replies []map[string]any, i int) float64 {
	t.Helper()
	if i >= len(replies) {
		t.Fatalf("reply %d missing; got %d replies", i, len(replies))
	}
	protocolError, ok := replies[i]["error"].(map[string]any)
	if !ok {
		t.Fatalf("reply %d has no protocol error: %+v", i, replies[i])
	}
	return protocolError["code"].(float64)
}

func TestPromptCatalogAndRendering(t *testing.T) {
	dir := t.TempDir()
	replies := run(t,
		frame(t, 1, "initialize", map[string]any{}),
		frame(t, 2, "prompts/list", map[string]any{}),
		frame(t, 3, "prompts/get", map[string]any{
			"name":      "port_unit",
			"arguments": map[string]any{"path": dir, "unit": "src/slug.ts", "language": "python"},
		}),
		frame(t, 4, "prompts/get", map[string]any{
			"name":      "port_whole_app",
			"arguments": map[string]any{"path": dir},
		}),
		frame(t, 5, "prompts/get", map[string]any{
			"name":      "port_unit",
			"arguments": map[string]any{"path": dir, "language": "ts"},
		}),
	)
	if len(replies) != 5 {
		t.Fatalf("want 5 replies, got %d: %+v", len(replies), replies)
	}
	init := resultAt(t, replies, 0)
	caps := init["capabilities"].(map[string]any)
	if caps["prompts"] == nil || caps["resources"] == nil {
		t.Errorf("initialize does not advertise prompts and resources: %+v", caps)
	}
	if caps["extensions"].(map[string]any)[skillsExtension] == nil {
		t.Errorf("initialize does not advertise the skills extension: %+v", caps)
	}
	if init["instructions"] == nil || init["instructions"] == "" {
		t.Errorf("initialize has no instructions: %+v", init)
	}

	list := resultAt(t, replies, 1)["prompts"].([]any)
	if len(list) != 2 {
		t.Fatalf("want two prompts, got %+v", list)
	}
	var names []string
	for _, entry := range list {
		prompt := entry.(map[string]any)
		names = append(names, prompt["name"].(string))
		if prompt["title"] == "" || prompt["description"] == "" || prompt["arguments"] == nil {
			t.Errorf("prompt without title, description or arguments: %+v", prompt)
		}
	}
	if strings.Join(names, ",") != "port_unit,port_whole_app" {
		t.Errorf("prompt names: %v", names)
	}
	languageDescription := list[0].(map[string]any)["arguments"].([]any)[2].(map[string]any)["description"].(string)
	for _, name := range languageNames() {
		if !strings.Contains(languageDescription, name) {
			t.Errorf("language argument does not list %q: %s", name, languageDescription)
		}
	}

	unit := resultAt(t, replies, 2)
	unitText := unit["messages"].([]any)[0].(map[string]any)["content"].(map[string]any)["text"].(string)
	if !strings.Contains(unitText, "`src/slug.ts`") || !strings.Contains(unitText, dir) {
		t.Errorf("unit prompt does not name its target: %s", unitText)
	}
	if !strings.Contains(unitText, "# Porting to Go with golang-anything") || strings.HasPrefix(unitText, "---") {
		t.Errorf("unit prompt did not carry the skill body without frontmatter: %s", unitText)
	}
	if !strings.Contains(unitText, strings.TrimSpace(skillByName("languages/python.md"))) {
		t.Errorf("unit prompt omitted the requested python guide: %s", unitText)
	}

	whole := resultAt(t, replies, 3)
	wholeText := whole["messages"].([]any)[0].(map[string]any)["content"].(map[string]any)["text"].(string)
	if !strings.Contains(wholeText, "# Whole app to Go") || !strings.Contains(wholeText, dir) {
		t.Errorf("whole-app prompt does not carry its guide and target: %s", wholeText)
	}
	if !strings.Contains(wholeText, "golang-anything obligations "+dir+" --json") {
		t.Errorf("whole-app prompt does not ask for the obligation inventory: %s", wholeText)
	}
	if !strings.Contains(wholeText, "Each unit goes through the per-unit loop:") ||
		!strings.Contains(wholeText, "# Porting to Go with golang-anything") {
		t.Errorf("whole-app prompt does not include the per-unit loop: %s", wholeText)
	}

	typescript := resultAt(t, replies, 4)
	typescriptText := typescript["messages"].([]any)[0].(map[string]any)["content"].(map[string]any)["text"].(string)
	if !strings.Contains(typescriptText, "TypeScript and JavaScript to Go") {
		t.Errorf("the ts alias did not select typescript.md: %s", typescriptText)
	}
}

func TestPromptErrorsAreInvalidParams(t *testing.T) {
	dir := t.TempDir()
	replies := run(t,
		frame(t, 1, "prompts/get", map[string]any{"name": "port_unti", "arguments": map[string]any{"path": dir}}),
		frame(t, 2, "prompts/get", map[string]any{"name": "port_unit", "arguments": map[string]any{}}),
		frame(t, 3, "prompts/get", map[string]any{
			"name":      "port_unit",
			"arguments": map[string]any{"path": dir, "language": "cobol"},
		}),
	)
	if len(replies) != 3 {
		t.Fatalf("want 3 replies, got %d: %+v", len(replies), replies)
	}
	for i := range replies {
		if got := errorCodeAt(t, replies, i); got != -32602 {
			t.Errorf("reply %d: error code %v, want -32602", i, got)
		}
	}
	unknown := replies[0]["error"].(map[string]any)["message"].(string)
	if unknown != "unknown prompt `port_unti`: the prompts are `port_unit` and `port_whole_app`" {
		t.Errorf("unknown prompt message: %s", unknown)
	}
	language := replies[2]["error"].(map[string]any)["message"].(string)
	if !strings.HasPrefix(language, "`language` is one of ts, python,") || !strings.HasSuffix(language, ", not `cobol`") {
		t.Errorf("language error: %s", language)
	}
}

func TestPromptOptionalArgumentsMustBeNonemptyStrings(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		key   string
		value any
	}{
		{"unit", nil},
		{"unit", 42},
		{"unit", " \t"},
		{"language", nil},
		{"language", []string{"ts"}},
		{"language", ""},
	}
	frames := make([]string, 0, len(cases))
	for i, c := range cases {
		frames = append(frames, frame(t, i+1, "prompts/get", map[string]any{
			"name":      "port_unit",
			"arguments": map[string]any{"path": dir, c.key: c.value},
		}))
	}
	replies := run(t, frames...)
	if len(replies) != len(cases) {
		t.Fatalf("want %d replies, got %d: %+v", len(cases), len(replies), replies)
	}
	for i, c := range cases {
		if got := errorCodeAt(t, replies, i); got != -32602 {
			t.Errorf("reply %d: error code %v, want -32602", i, got)
		}
		got := replies[i]["error"].(map[string]any)["message"].(string)
		want := "prompt `port_unit` needs a nonempty string for `" + c.key + "`"
		if got != want {
			t.Errorf("reply %d: message %q, want %q", i, got, want)
		}
	}
}

func TestPromptsAppendProjectRules(t *testing.T) {
	dir := t.TempDir()
	rule := "Keep `\\r\\n` line endings in output."
	if _, err := rules.Add(dir, []string{rule}); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	replies := run(t,
		frame(t, 1, "prompts/get", map[string]any{"name": "port_unit", "arguments": map[string]any{"path": dir}}),
		frame(t, 2, "prompts/get", map[string]any{"name": "port_whole_app", "arguments": map[string]any{"path": dir}}),
	)
	for i := range replies {
		text := resultAt(t, replies, i)["messages"].([]any)[0].(map[string]any)["content"].(map[string]any)["text"].(string)
		if !strings.Contains(text, "## Project rules") || !strings.HasSuffix(text, "- "+rule) {
			t.Errorf("prompt %d did not append the repository rule: %s", i, text)
		}
	}
}

func TestSkillResourcesAndDigests(t *testing.T) {
	replies := run(t,
		frame(t, 1, "initialize", map[string]any{}),
		frame(t, 2, "skills/list", map[string]any{}),
		frame(t, 3, "skills/get", map[string]any{"uri": skillRoot + "SKILL.md"}),
		frame(t, 4, "resources/list", map[string]any{}),
		frame(t, 5, "resources/read", map[string]any{"uri": skillRoot + "languages/python.md"}),
		frame(t, 6, "resources/read", map[string]any{"uri": skillRoot + "nope.md"}),
		frame(t, 7, "skills/get", map[string]any{"uri": skillRoot + "nope.md"}),
	)
	init := resultAt(t, replies, 0)
	caps := init["capabilities"].(map[string]any)
	if caps["resources"] == nil || caps["extensions"].(map[string]any)[skillsExtension] == nil {
		t.Errorf("initialize does not advertise resources and skills: %+v", caps)
	}

	list := resultAt(t, replies, 1)
	if list["resultType"] != "complete" || list["ttlMs"] == nil || list["cacheScope"] == nil {
		t.Errorf("skills/list lacks cache fields: %+v", list)
	}
	skills := list["skills"].([]any)
	if len(skills) != 1 {
		t.Fatalf("want one skill, got %+v", skills)
	}
	skill := skills[0].(map[string]any)
	if skill["uri"] != skillRoot+"SKILL.md" {
		t.Errorf("skill uri: %v", skill["uri"])
	}
	frontmatter := skill["frontmatter"].(map[string]any)
	if frontmatter["name"] != "golang-anything" {
		t.Errorf("frontmatter name: %+v", frontmatter)
	}
	if description, _ := frontmatter["description"].(string); !strings.HasPrefix(description, "Port existing code to Go") {
		t.Errorf("frontmatter description: %+v", frontmatter)
	}
	files := skill["resources"].([]any)
	if len(files) != len(skillCatalog()) {
		t.Fatalf("skill lists %d resources, catalog has %d", len(files), len(skillCatalog()))
	}
	byURI := map[string]map[string]any{}
	for _, entry := range files {
		resource := entry.(map[string]any)
		byURI[resource["uri"].(string)] = resource
	}
	python := byURI[skillRoot+"languages/python.md"]
	if python == nil {
		t.Fatal("skill does not list languages/python.md")
	}
	if int(python["size"].(float64)) != len(skillByName("languages/python.md")) {
		t.Errorf("python resource size: %v", python["size"])
	}
	digest := python["digest"].(string)
	if digest != skillDigest(skillByName("languages/python.md")) || len(digest) != len("sha256:")+64 {
		t.Errorf("python resource digest: %s", digest)
	}

	get := resultAt(t, replies, 2)
	if got := get["skill"].(map[string]any)["uri"]; got != skillRoot+"SKILL.md" {
		t.Errorf("skills/get uri: %v", got)
	}
	if get["resultType"] != "complete" {
		t.Errorf("skills/get does not carry resultType: %+v", get)
	}

	resources := resultAt(t, replies, 3)["resources"].([]any)
	if len(resources) != len(skillCatalog()) {
		t.Fatalf("resources/list has %d entries, catalog has %d", len(resources), len(skillCatalog()))
	}
	for _, entry := range resources {
		resource := entry.(map[string]any)
		if !strings.HasPrefix(resource["name"].(string), "golang-anything/") ||
			resource["mimeType"] != "text/markdown" || resource["uri"] == "" {
			t.Errorf("malformed resource entry: %+v", resource)
		}
	}

	read := resultAt(t, replies, 4)
	contents := read["contents"].([]any)
	if len(contents) != 1 {
		t.Fatalf("resource read returned %d contents", len(contents))
	}
	content := contents[0].(map[string]any)
	if content["text"] != skillByName("languages/python.md") || content["mimeType"] != "text/markdown" {
		t.Errorf("resource read content mismatch: %+v", content)
	}
	if read["resultType"] != "complete" || read["ttlMs"] == nil {
		t.Errorf("resources/read lacks fresh cache fields: %+v", read)
	}

	if got := errorCodeAt(t, replies, 5); got != -32002 {
		t.Errorf("legacy missing resource code %v, want -32002", got)
	}
	if got := errorCodeAt(t, replies, 6); got != -32602 {
		t.Errorf("missing skill code %v, want -32602", got)
	}
}

func TestSkillDigestIsSHA256(t *testing.T) {
	if got := skillDigest(""); got != "sha256:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Errorf("empty digest: %s", got)
	}
	if got := skillDigest("abc"); got != "sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Errorf("abc digest: %s", got)
	}
}

func TestStatelessPromptAndResourceResultsCarryTheEnvelope(t *testing.T) {
	dir := t.TempDir()
	replies := run(t,
		frame(t, 1, "prompts/list", statelessParams(nil)),
		frame(t, 2, "prompts/get", statelessParams(map[string]any{
			"name":      "port_unit",
			"arguments": map[string]any{"path": dir},
		})),
		frame(t, 3, "resources/list", statelessParams(nil)),
		frame(t, 4, "resources/read", statelessParams(map[string]any{"uri": skillRoot + "whole-app.md"})),
		frame(t, 5, "skills/list", statelessParams(nil)),
		frame(t, 6, "skills/get", statelessParams(map[string]any{"uri": skillRoot + "SKILL.md"})),
		frame(t, 7, "resources/read", statelessParams(map[string]any{"uri": skillRoot + "nope.md"})),
	)
	if len(replies) != 7 {
		t.Fatalf("want 7 replies, got %d: %+v", len(replies), replies)
	}
	wantCache := []bool{true, false, true, true, true, true}
	for i, cached := range wantCache {
		result := resultAt(t, replies, i)
		if result["resultType"] != "complete" {
			t.Errorf("reply %d has no complete resultType: %+v", i+1, result)
		}
		meta, _ := result["_meta"].(map[string]any)
		info, _ := meta[serverInfoMetaKey].(map[string]any)
		if info["name"] != "golang-anything" {
			t.Errorf("reply %d does not name the server in _meta: %+v", i+1, result)
		}
		_, hasTTL := result["ttlMs"]
		_, hasScope := result["cacheScope"]
		if hasTTL != cached || hasScope != cached {
			t.Errorf("reply %d: cache fields present ttl=%v scope=%v, want %v: %+v", i+1, hasTTL, hasScope, cached, result)
		}
	}
	if got := errorCodeAt(t, replies, 6); got != -32602 {
		t.Errorf("stateless missing resource code %v, want -32602", got)
	}
}

func TestMarkdownBodyStripsOnlyClosedFrontmatter(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"lf", "---\nname: x\n---\n\n# Title\n", "# Title"},
		{"crlf", "---\r\nname: x\r\n---\r\n\r\n# Title\r\n", "# Title"},
		{"none", "# Title\n", "# Title"},
		{"unclosed", "---\nname: x\n", "---\nname: x"},
		{"closing-at-eof", "---\nname: x\n---", ""},
	}
	for _, tt := range tests {
		if got := markdownBody(tt.in); got != tt.want {
			t.Errorf("%s: markdownBody(%q) = %q, want %q", tt.name, tt.in, got, tt.want)
		}
	}
}
