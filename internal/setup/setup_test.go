package setup

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/cache"
	"github.com/XiaoBinGan/golang-anything/internal/mcp"
)

func writeTestFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func findAgentChange(t *testing.T, report Report, agent Agent, file string) Change {
	t.Helper()
	for _, change := range report.Changes {
		if change.Agent == agent && change.File == file {
			return change
		}
	}
	t.Fatalf("no change for %s at %s in %+v", agent, file, report.Changes)
	return Change{}
}

func TestSetupAddsKeepsRemovesAndInstallsSkills(t *testing.T) {
	home := t.TempDir()
	claudePath := Claude.ConfigPath(home)
	codexPath := Codex.ConfigPath(home)
	cursorPath := Cursor.ConfigPath(home)
	geminiPath := Gemini.ConfigPath(home)
	opencodePath := OpenCode.ConfigPath(home)

	claudeOriginal := `{"zeta":1,"mcpServers":{"other":{"command":"x"}},"alpha":true}`
	codexOriginal := "model = \"o4\"\n\n[mcp_servers.other]\ncommand = \"x\"\n"
	writeTestFile(t, claudePath, claudeOriginal)
	writeTestFile(t, codexPath, codexOriginal)
	writeTestFile(t, cursorPath, `{"mcpServers":{"other":{"command":"x"}}}`)
	writeTestFile(t, geminiPath, `{"theme":"light"}`)
	writeTestFile(t, opencodePath, `{"$schema":"https://opencode.ai/config.json","mcp":{"servers":{"other":{"type":"local","command":["x"]}}},"model":"a/b"}`)

	command := "/opt/bin/golang-anything"
	opts := Options{Home: home, Agents: append([]Agent(nil), AllAgents...), Command: command, Backup: true}
	report, err := Run(opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Failed) != 0 {
		t.Fatalf("unexpected failures: %+v", report.Failed)
	}
	if len(report.Changes) != 9 {
		t.Fatalf("changes = %+v, want 9 (five configs, four skills)", report.Changes)
	}
	for _, change := range report.Changes {
		if change.Action != "added" {
			t.Errorf("%s %s action = %q, want added", change.Agent, change.File, change.Action)
		}
	}

	claudeText := readTestFile(t, claudePath)
	claudeValue, comments, err := parseJSONC(claudeText)
	if err != nil || comments {
		t.Fatalf("claude file parse: value=%v comments=%v err=%v", claudeValue, comments, err)
	}
	claude := claudeValue.(*jsonObject)
	if !(strings.Index(claudeText, `"zeta"`) < strings.Index(claudeText, `"mcpServers"`) && strings.Index(claudeText, `"mcpServers"`) < strings.Index(claudeText, `"alpha"`)) {
		t.Errorf("claude root key order changed:\n%s", claudeText)
	}
	serversValue, _ := claude.Get("mcpServers")
	servers := serversValue.(*jsonObject)
	entryValue, _ := servers.Get(Name)
	entry := entryValue.(*jsonObject)
	if got, _ := entry.Get("command"); got != command {
		t.Errorf("claude command = %v, want %s", got, command)
	}
	if got, _ := entry.Get("args"); !reflect.DeepEqual(got, []any{"mcp"}) {
		t.Errorf("claude args = %#v", got)
	}
	if got, _ := entry.Get("type"); got != "stdio" {
		t.Errorf("claude type = %v, want stdio", got)
	}
	if env, ok := entry.Get("env"); !ok || env.(*jsonObject).Len() != 0 {
		t.Errorf("claude env = %#v, want empty object", env)
	}
	if got, _ := servers.Get("other"); got.(*jsonObject).vals["command"] != "x" {
		t.Errorf("claude other server changed: %#v", got)
	}
	if got := readTestFile(t, claudePath+".golang-anything.bak"); got != claudeOriginal {
		t.Errorf("claude backup = %q, want original", got)
	}

	cursorValue, _, err := parseJSONC(readTestFile(t, cursorPath))
	if err != nil {
		t.Fatal(err)
	}
	cursorEntryValue, _ := cursorValue.(*jsonObject).vals["mcpServers"].(*jsonObject).Get(Name)
	cursorEntry := cursorEntryValue.(*jsonObject)
	if cursorEntry.Has("type") || cursorEntry.Has("env") {
		t.Errorf("cursor entry should not add Claude-only stdio fields: %#v", cursorEntry)
	}
	if got, _ := cursorEntry.Get("command"); got != command {
		t.Errorf("cursor command = %v", got)
	}

	geminiValue, _, err := parseJSONC(readTestFile(t, geminiPath))
	if err != nil {
		t.Fatal(err)
	}
	geminiEntryValue, _ := geminiValue.(*jsonObject).vals["mcpServers"].(*jsonObject).Get(Name)
	if got, _ := geminiEntryValue.(*jsonObject).Get("command"); got != command {
		t.Errorf("gemini command = %v", got)
	}
	if _, ok := geminiValue.(*jsonObject).vals["mcpServers"].(*jsonObject).Get("other"); ok {
		t.Errorf("gemini gained an unrelated server")
	}

	codexText := readTestFile(t, codexPath)
	if !strings.HasPrefix(codexText, "model = \"o4\"") || !strings.Contains(codexText, "[mcp_servers.other]") {
		t.Errorf("codex file did not keep existing settings:\n%s", codexText)
	}
	codexDoc, err := cache.ParseTOMLDocument([]byte(codexText))
	if err != nil {
		t.Fatalf("codex output is not TOML: %v\n%s", err, codexText)
	}
	codexServers := codexDoc.Values["mcp_servers"].(map[string]any)
	codexEntry := codexServers[Name].(map[string]any)
	if codexEntry["command"] != command || !reflect.DeepEqual(codexEntry["args"], []any{"mcp"}) {
		t.Errorf("codex entry = %#v", codexEntry)
	}
	if _, ok := codexServers["other"]; !ok {
		t.Errorf("codex other server was removed")
	}

	opencodeText := readTestFile(t, opencodePath)
	opencodeValue, _, err := parseJSONC(opencodeText)
	if err != nil {
		t.Fatal(err)
	}
	opencode := opencodeValue.(*jsonObject)
	if !(strings.Index(opencodeText, `"$schema"`) < strings.Index(opencodeText, `"mcp"`) && strings.Index(opencodeText, `"mcp"`) < strings.Index(opencodeText, `"model"`)) {
		t.Errorf("opencode root key order changed:\n%s", opencodeText)
	}
	ocmcp := opencode.vals["mcp"].(*jsonObject)
	ocservers := ocmcp.vals["servers"].(*jsonObject)
	ocEntry := ocservers.vals[Name].(*jsonObject)
	if got, _ := ocEntry.Get("type"); got != "local" {
		t.Errorf("opencode type = %v", got)
	}
	if got, _ := ocEntry.Get("command"); !reflect.DeepEqual(got, []any{command, "mcp"}) {
		t.Errorf("opencode command = %#v", got)
	}
	if got, _ := opencode.Get("model"); got != "a/b" {
		t.Errorf("opencode model = %v", got)
	}
	if _, ok := ocEntry.Get("disabled"); ok {
		t.Errorf("opencode entry is disabled")
	}

	for _, agent := range []Agent{Claude, Codex, Cursor, OpenCode} {
		dir, ok := agent.SkillDir(home)
		if !ok {
			t.Fatalf("%s has no skill dir", agent)
		}
		for _, file := range mcp.SkillFiles() {
			path := filepath.Join(dir, filepath.FromSlash(file.Name))
			if got := readTestFile(t, path); got != file.Text {
				t.Errorf("%s skill %s does not match embedded bytes", agent, file.Name)
			}
		}
	}
	if _, ok := Gemini.SkillDir(home); ok {
		t.Errorf("Gemini should not have a skill directory")
	}

	beforeAgain := map[string]string{}
	for _, path := range []string{claudePath, codexPath, cursorPath, geminiPath, opencodePath} {
		beforeAgain[path] = readTestFile(t, path)
	}
	again, err := Run(opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Failed) != 0 {
		t.Fatalf("second run failed: %+v", again.Failed)
	}
	for _, change := range again.Changes {
		if change.Action != "unchanged" {
			t.Errorf("second run %s %s action = %q, want unchanged", change.Agent, change.File, change.Action)
		}
	}
	for path, before := range beforeAgain {
		if got := readTestFile(t, path); got != before {
			t.Errorf("second run rewrote %s", path)
		}
	}

	moved := opts
	moved.Agents = []Agent{Codex}
	moved.Command = "/usr/local/bin/golang-anything"
	update, err := Run(moved)
	if err != nil {
		t.Fatal(err)
	}
	if got := findAgentChange(t, update, Codex, codexPath).Action; got != "updated" {
		t.Errorf("moved command action = %q, want updated", got)
	}
	updatedDoc, err := cache.ParseTOMLDocument([]byte(readTestFile(t, codexPath)))
	if err != nil {
		t.Fatal(err)
	}
	if got := updatedDoc.Values["mcp_servers"].(map[string]any)[Name].(map[string]any)["command"]; got != moved.Command {
		t.Errorf("updated command = %v", got)
	}

	remove := opts
	remove.Remove = true
	removed, err := Run(remove)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed.Failed) != 0 {
		t.Fatalf("remove failed: %+v", removed.Failed)
	}
	for _, change := range removed.Changes {
		if change.Action != "removed" {
			t.Errorf("remove %s %s action = %q, want removed", change.Agent, change.File, change.Action)
		}
	}
	for _, path := range []string{claudePath, cursorPath, geminiPath, opencodePath} {
		text := readTestFile(t, path)
		value, _, err := parseJSONC(text)
		if err != nil {
			t.Fatalf("after remove %s is not JSON: %v", path, err)
		}
		if strings.Contains(text, `"golang-anything"`) {
			t.Errorf("after remove %s still has our entry:\n%s", path, text)
		}
		if path == claudePath && !strings.Contains(text, `"other"`) {
			t.Errorf("remove deleted another server:\n%s", text)
		}
		if path == opencodePath && !strings.Contains(text, `"model"`) {
			t.Errorf("remove deleted unrelated OpenCode keys:\n%s", text)
		}
		_ = value
	}
	codexAfter := readTestFile(t, codexPath)
	if strings.Contains(codexAfter, Name) || !strings.Contains(codexAfter, "[mcp_servers.other]") || !strings.HasPrefix(codexAfter, "model = \"o4\"") {
		t.Errorf("remove damaged Codex config:\n%s", codexAfter)
	}
	for _, agent := range []Agent{Claude, Codex, Cursor, OpenCode} {
		dir, _ := agent.SkillDir(home)
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("remove left %s skill directory (err=%v)", agent, err)
		}
	}
}

func TestSetupPreservesCustomOptionsAndCodexInlineEntry(t *testing.T) {
	home := t.TempDir()
	cursorPath := Cursor.ConfigPath(home)
	codexPath := Codex.ConfigPath(home)
	writeTestFile(t, cursorPath, `{"mcpServers":{"golang-anything":{"command":"old","args":["mcp"],"env":{"MODE":"custom"}}}}`)
	writeTestFile(t, codexPath, "[mcp_servers]\ngolang-anything = { command = \"old\", args = [\"mcp\"], env = { MODE = \"custom\" }, tool_timeout_sec = 120 }\n")

	opts := Options{Home: home, Agents: []Agent{Cursor, Codex}, Command: "/opt/bin/golang-anything", Backup: true}
	report, err := Run(opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Failed) != 0 {
		t.Fatalf("unexpected failures: %+v", report.Failed)
	}
	cursorValue, _, err := parseJSONC(readTestFile(t, cursorPath))
	if err != nil {
		t.Fatal(err)
	}
	cursorEntry := cursorValue.(*jsonObject).vals["mcpServers"].(*jsonObject).vals[Name].(*jsonObject)
	if got := cursorEntry.vals["env"].(*jsonObject).vals["MODE"]; got != "custom" {
		t.Errorf("cursor custom env = %v, want custom", got)
	}
	if got := cursorEntry.vals["command"]; got != "/opt/bin/golang-anything" {
		t.Errorf("cursor command = %v", got)
	}

	codexText := readTestFile(t, codexPath)
	codexDoc, err := cache.ParseTOMLDocument([]byte(codexText))
	if err != nil {
		t.Fatalf("codex output invalid: %v\n%s", err, codexText)
	}
	codexEntry := codexDoc.Values["mcp_servers"].(map[string]any)[Name].(map[string]any)
	if got := codexEntry["env"].(map[string]any)["MODE"]; got != "custom" {
		t.Errorf("codex custom env = %v, want custom\n%s", got, codexText)
	}
	if got := codexEntry["tool_timeout_sec"]; got != int64(120) {
		t.Errorf("codex custom timeout = %v, want 120\n%s", got, codexText)
	}
	if got := codexEntry["command"]; got != "/opt/bin/golang-anything" {
		t.Errorf("codex command = %v", got)
	}
	again, err := Run(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range again.Changes {
		if change.Action != "unchanged" {
			t.Errorf("second run %s %s action = %q, want unchanged", change.Agent, change.File, change.Action)
		}
	}
	if got := readTestFile(t, codexPath); got != codexText {
		t.Errorf("second run changed codex file:\n%s\n---\n%s", got, codexText)
	}
}

func TestSetupReadsJSONCAndLeavesCommentedChangesForByHand(t *testing.T) {
	home := t.TempDir()
	geminiPath := Gemini.ConfigPath(home)
	opencodePath := OpenCode.ConfigPath(home)
	commented := "{\n  // my theme\n  \"theme\": \"Dracula\",\n}\n"
	writeTestFile(t, geminiPath, commented)
	writeTestFile(t, opencodePath, `{"theme": "x",}`)
	opts := Options{Home: home, Agents: []Agent{Gemini, OpenCode, Cursor}, Command: "/opt/bin/golang-anything", Backup: true}
	report, err := Run(opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Failed) != 1 || report.Failed[0].Agent != Gemini {
		t.Fatalf("failures = %+v, want one Gemini failure", report.Failed)
	}
	if got := readTestFile(t, geminiPath); got != commented {
		t.Errorf("commented Gemini file changed: %q", got)
	}
	failure := report.Failed[0].Error
	for _, want := range []string{"has comments, which rewriting it would drop", "Add this to its `mcpServers` object", `"golang-anything": {`, "/opt/bin/golang-anything"} {
		if !strings.Contains(failure, want) {
			t.Errorf("failure missing %q: %s", want, failure)
		}
	}
	openValue, comments, err := parseJSONC(readTestFile(t, opencodePath))
	if err != nil || comments {
		t.Fatalf("opencode after trailing comma: value=%v comments=%v err=%v", openValue, comments, err)
	}
	if got := openValue.(*jsonObject).vals["theme"]; got != "x" {
		t.Errorf("opencode theme = %v", got)
	}
	ocEntry := openValue.(*jsonObject).vals["mcp"].(*jsonObject).vals["servers"].(*jsonObject).vals[Name].(*jsonObject)
	if got, _ := ocEntry.Get("command"); !reflect.DeepEqual(got, []any{"/opt/bin/golang-anything", "mcp"}) {
		t.Errorf("opencode command = %#v", got)
	}
	if _, err := os.Stat(Cursor.ConfigPath(home)); err != nil {
		t.Errorf("Cursor was not set up after an earlier agent failed: %v", err)
	}

	// Comments are harmless when the entry is already exactly what setup would write.
	writeTestFile(t, geminiPath, "{\n  // mine\n  \"mcpServers\": {\"golang-anything\": {\"command\": \"/opt/bin/golang-anything\", \"args\": [\"mcp\"]}}\n}\n")
	unchanged, err := Run(Options{Home: home, Agents: []Agent{Gemini}, Command: "/opt/bin/golang-anything"})
	if err != nil {
		t.Fatal(err)
	}
	if len(unchanged.Failed) != 0 || len(unchanged.Changes) != 1 || unchanged.Changes[0].Action != "unchanged" {
		t.Fatalf("already-configured commented file = %+v", unchanged)
	}
}

func TestSetupFailuresArePerAgentAndDryRunWritesNothing(t *testing.T) {
	home := t.TempDir()
	cursorPath := Cursor.ConfigPath(home)
	codexPath := Codex.ConfigPath(home)
	writeTestFile(t, cursorPath, "{ not json")
	writeTestFile(t, codexPath, "model = \"o4\"\n[mcp_servers\n")
	opts := Options{Home: home, Agents: []Agent{Cursor, Codex}, Command: "/opt/bin/golang-anything", Backup: true}
	report, err := Run(opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Failed) != 2 {
		t.Fatalf("failures = %+v, want two", report.Failed)
	}
	for _, failure := range report.Failed {
		if failure.Agent == Cursor && !strings.HasPrefix(failure.Error, "can't read "+cursorPath+":") {
			t.Errorf("cursor failure = %q", failure.Error)
		}
		if failure.Agent == Codex && !strings.Contains(failure.Error, "is not valid TOML") {
			t.Errorf("codex failure = %q", failure.Error)
		}
	}
	if got := readTestFile(t, cursorPath); got != "{ not json" {
		t.Errorf("invalid cursor file changed: %q", got)
	}
	if got := readTestFile(t, codexPath); got != "model = \"o4\"\n[mcp_servers\n" {
		t.Errorf("invalid codex file changed: %q", got)
	}
	for _, agent := range []Agent{Cursor, Codex} {
		dir, _ := agent.SkillDir(home)
		if _, err := os.Stat(filepath.Join(dir, "SKILL.md")); err != nil {
			t.Errorf("%s skill was not installed despite config failure: %v", agent, err)
		}
	}

	dryHome := t.TempDir()
	dry := Options{Home: dryHome, Agents: []Agent{Gemini, OpenCode}, Command: "/opt/bin/golang-anything", DryRun: true, Backup: true}
	dryReport, err := Run(dry)
	if err != nil {
		t.Fatal(err)
	}
	if len(dryReport.Failed) != 0 {
		t.Fatalf("dry run failures: %+v", dryReport.Failed)
	}
	for _, change := range dryReport.Changes {
		if change.Action != "added" {
			t.Errorf("dry run %s %s action = %q, want added", change.Agent, change.File, change.Action)
		}
	}
	if _, err := os.Stat(filepath.Join(dryHome, ".gemini")); !os.IsNotExist(err) {
		t.Errorf("dry run created .gemini (err=%v)", err)
	}
	if _, err := os.Stat(filepath.Join(dryHome, ".config", "opencode")); !os.IsNotExist(err) {
		t.Errorf("dry run created opencode config (err=%v)", err)
	}
}

func TestSetupOpenCodeFlatShape(t *testing.T) {
	home := t.TempDir()
	path := OpenCode.ConfigPath(home)
	writeTestFile(t, path, `{"mcp":{"other":{"type":"local","command":["x"]},"golang-anything":{"type":"local","command":["/old/golang-anything","mcp"],"enabled":true}}}`)
	opts := Options{Home: home, Agents: []Agent{OpenCode}, Command: "/opt/bin/golang-anything", Backup: true}
	report, err := Run(opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Failed) != 0 || findAgentChange(t, report, OpenCode, path).Action != "updated" {
		t.Fatalf("flat update report = %+v", report)
	}
	value, _, err := parseJSONC(readTestFile(t, path))
	if err != nil {
		t.Fatal(err)
	}
	mcpObject := value.(*jsonObject).vals["mcp"].(*jsonObject)
	if mcpObject.Has("servers") {
		t.Errorf("updating the flat shape mixed in mcp.servers:\n%s", readTestFile(t, path))
	}
	entry := mcpObject.vals[Name].(*jsonObject)
	if entry.Has("enabled") || entry.Has("disabled") {
		t.Errorf("opencode toggle keys survived: %#v", entry)
	}
	if got := entry.vals["command"]; !reflect.DeepEqual(got, []any{"/opt/bin/golang-anything", "mcp"}) {
		t.Errorf("flat command = %#v", got)
	}
	if got := mcpObject.vals["other"].(*jsonObject).vals["command"]; !reflect.DeepEqual(got, []any{"x"}) {
		t.Errorf("flat other = %#v", got)
	}
	remove := opts
	remove.Remove = true
	removed, err := Run(remove)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed.Failed) != 0 {
		t.Fatalf("flat remove failed: %+v", removed.Failed)
	}
	value, _, err = parseJSONC(readTestFile(t, path))
	if err != nil {
		t.Fatal(err)
	}
	mcpObject = value.(*jsonObject).vals["mcp"].(*jsonObject)
	if mcpObject.Has(Name) || !mcpObject.Has("other") {
		t.Errorf("flat remove changed the wrong entry:\n%s", readTestFile(t, path))
	}
	dir, _ := OpenCode.SkillDir(home)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("flat remove left skill dir: %v", err)
	}
}

func TestSetupDedupesAgentsAndPreservesSymlinksAndPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink permissions differ on Windows")
	}
	home := t.TempDir()
	dedup := Options{Home: home, Agents: []Agent{Cursor, Claude, Cursor, Claude}, Command: "/opt/bin/golang-anything", DryRun: true}
	report, err := Run(dedup)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(report.Agents, []Agent{Cursor, Claude}) {
		t.Errorf("agents = %v, want first-seen unique order", report.Agents)
	}
	seenFiles := map[string]bool{}
	for _, change := range report.Changes {
		if seenFiles[change.File] {
			t.Errorf("file changed twice: %s", change.File)
		}
		seenFiles[change.File] = true
	}
	if len(report.Changes) != 4 {
		t.Errorf("deduped changes = %+v, want 4", report.Changes)
	}

	dotfiles := filepath.Join(home, "dotfiles")
	if err := os.MkdirAll(dotfiles, 0o755); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(dotfiles, "claude.json")
	writeTestFile(t, real, `{"token":"secret"}`)
	if err := os.Chmod(real, 0o600); err != nil {
		t.Fatal(err)
	}
	link := Claude.ConfigPath(home)
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	run := Options{Home: home, Agents: []Agent{Claude}, Command: "/opt/bin/golang-anything", Backup: true}
	result, err := Run(run)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Failed) != 0 {
		t.Fatalf("symlink setup failed: %+v", result.Failed)
	}
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("settings symlink was replaced (info=%v err=%v)", info, err)
	}
	text := readTestFile(t, real)
	if !strings.Contains(text, `"token": "secret"`) || !strings.Contains(text, `"golang-anything"`) {
		t.Errorf("symlink target was not updated in place:\n%s", text)
	}
	realInfo, err := os.Stat(real)
	if err != nil {
		t.Fatal(err)
	}
	if realInfo.Mode().Perm() != 0o600 {
		t.Errorf("permissions changed to %o, want 600", realInfo.Mode().Perm())
	}

	// A dangling link keeps pointing at its dotfiles target, which setup creates.
	danglingTarget := filepath.Join(dotfiles, "mcp.json")
	cursorDir := filepath.Join(home, ".cursor")
	if err := os.MkdirAll(cursorDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cursorLink := Cursor.ConfigPath(home)
	if err := os.Symlink(danglingTarget, cursorLink); err != nil {
		t.Fatal(err)
	}
	cursorRun := Options{Home: home, Agents: []Agent{Cursor}, Command: "/opt/bin/golang-anything", Backup: true}
	cursorResult, err := Run(cursorRun)
	if err != nil {
		t.Fatal(err)
	}
	if len(cursorResult.Failed) != 0 {
		t.Fatalf("dangling symlink setup failed: %+v", cursorResult.Failed)
	}
	info, err = os.Lstat(cursorLink)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("dangling symlink was replaced (info=%v err=%v)", info, err)
	}
	if text := readTestFile(t, danglingTarget); !strings.Contains(text, "/opt/bin/golang-anything") {
		t.Errorf("dangling target was not created/updated:\n%s", text)
	}
}
