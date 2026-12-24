package setup

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseJSONCAcceptsSingleQuotedStringsAndKeepsCommentsOutOfThem(t *testing.T) {
	text := "{\n  // don't lose this comment\n  'theme': 'Dracula',\n  'url': 'https://example.com/a//b',\n  'q': 'say \\'//\\' here',\n  'mcpServers': {'golang-anything': {'command': '/old'}},\n}\n"
	value, comments, err := parseJSONC(text)
	if err != nil {
		t.Fatal(err)
	}
	if !comments {
		t.Error("a file with a // comment was not reported as commented")
	}
	root := value.(*jsonObject)
	if got := root.vals["theme"]; got != "Dracula" {
		t.Errorf("theme = %v, want Dracula", got)
	}
	if got := root.vals["url"]; got != "https://example.com/a//b" {
		t.Errorf("url = %v", got)
	}
	if got := root.vals["q"]; got != "say '//' here" {
		t.Errorf("q = %v, want quoted // text", got)
	}
	entry := root.vals["mcpServers"].(*jsonObject).vals["golang-anything"].(*jsonObject)
	if got := entry.vals["command"]; got != "/old" {
		t.Errorf("command = %v, want /old", got)
	}

	value, comments, err = parseJSONC("{'url': 'https://example.com/a/*b*/c', 'note': 'not // a comment'}")
	if err != nil {
		t.Fatal(err)
	}
	if comments {
		t.Error("comment markers inside single-quoted strings were treated as comments")
	}
	if got := value.(*jsonObject).vals["note"]; got != "not // a comment" {
		t.Errorf("note = %v", got)
	}
	if _, _, err := parseJSONC("{'unterminated': 'value}"); err == nil {
		t.Error("an unterminated single-quoted string parsed without error")
	}
}

func TestSetupWritesSingleQuotedJSONAsJSONAndKeepsUnrelatedValues(t *testing.T) {
	home := t.TempDir()
	path := Gemini.ConfigPath(home)
	writeTestFile(t, path, "{'theme': 'Dracula', 'mcpServers': {'other': {'command': 'x'}}}")
	report, err := Run(Options{Home: home, Agents: []Agent{Gemini}, Command: "/opt/bin/golang-anything", Backup: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Failed) != 0 {
		t.Fatalf("single-quoted setup failed: %+v", report.Failed)
	}
	raw := readTestFile(t, path)
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("rewritten config is not JSON: %v\n%s", err, raw)
	}
	if doc["theme"] != "Dracula" {
		t.Errorf("theme = %v, want Dracula", doc["theme"])
	}
	servers := doc["mcpServers"].(map[string]any)
	if servers["other"].(map[string]any)["command"] != "x" {
		t.Error("unrelated server changed")
	}
	if servers[Name].(map[string]any)["command"] != "/opt/bin/golang-anything" {
		t.Error("new server command missing")
	}
}

func TestSetupLeavesCommentedSingleQuotedFileForByHand(t *testing.T) {
	home := t.TempDir()
	path := Cursor.ConfigPath(home)
	original := "{\n  // don't rewrite me\n  'mcpServers': {'other': {'command': 'x'}},\n}\n"
	writeTestFile(t, path, original)
	report, err := Run(Options{Home: home, Agents: []Agent{Cursor}, Command: "/opt/bin/golang-anything"})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Failed) != 1 || !strings.Contains(report.Failed[0].Error, "has comments, which rewriting it would drop") {
		t.Fatalf("failures = %+v, want the commented-file by-hand error", report.Failed)
	}
	if got := readTestFile(t, path); got != original {
		t.Errorf("commented single-quoted file changed:\n%s", got)
	}
}
