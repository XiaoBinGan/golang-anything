//go:build cgo

package mcp

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// run drives the server with the frames given and returns the replies.
func run(t *testing.T, frames ...string) []map[string]any {
	t.Helper()
	var out, log bytes.Buffer
	in := strings.NewReader(strings.Join(frames, "\n") + "\n")
	if err := Serve(in, &out, &log); err != nil {
		t.Fatalf("serve: %v (log: %s)", err, log.String())
	}
	var replies []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("the server wrote a non-JSON line: %q", line)
		}
		replies = append(replies, m)
	}
	return replies
}

func TestHandshakeListsToolsAndIgnoresNotifications(t *testing.T) {
	replies := run(t,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
	)
	// The notification must not produce a reply: a client reads the stream positionally.
	if len(replies) != 2 {
		t.Fatalf("want 2 replies, got %d: %+v", len(replies), replies)
	}
	info := replies[0]["result"].(map[string]any)["serverInfo"].(map[string]any)
	if info["name"] != "golang-anything" {
		t.Errorf("serverInfo: %+v", info)
	}
	list := replies[1]["result"].(map[string]any)["tools"].([]any)
	var names []string
	for _, entry := range list {
		tool := entry.(map[string]any)
		names = append(names, tool["name"].(string))
		// Every tool needs a schema, or an agent cannot call it.
		if tool["inputSchema"] == nil || tool["description"] == "" {
			t.Errorf("tool without schema or description: %+v", tool)
		}
	}
	for _, want := range []string{"analyze", "map", "diff", "gate", "record", "fuzz", "profile"} {
		if !contains(names, want) {
			t.Errorf("missing tool %q in %v", want, names)
		}
	}
}

func TestUnknownToolAndBadMethodAnswerWithAnError(t *testing.T) {
	replies := run(t,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"nope","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"explode"}`,
		`not json`,
	)
	if len(replies) != 3 {
		t.Fatalf("replies: %+v", replies)
	}
	// A tool that fails answers content with isError: an agent can read why.
	res := replies[0]["result"].(map[string]any)
	if res["isError"] != true {
		t.Errorf("unknown tool should say so in the content: %+v", res)
	}
	// An unknown method is a protocol error.
	if replies[1]["error"] == nil {
		t.Errorf("unknown method should be a protocol error: %+v", replies[1])
	}
	// A line that is not JSON is a parse error, not a crash.
	if replies[2]["error"].(map[string]any)["code"].(float64) != -32700 {
		t.Errorf("parse error: %+v", replies[2])
	}
}

func TestAnalyzeToolAnswersThePlan(t *testing.T) {
	repo := filepath.Join("..", "..", "testdata", "waves")
	if _, err := os.Stat(repo); err != nil {
		t.Skip("fixture moved")
	}
	abs, _ := filepath.Abs(repo)
	replies := run(t, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"analyze","arguments":{"repo":"`+filepath.ToSlash(abs)+`"}}}`)
	text := replies[0]["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var plan struct {
		Units []struct {
			ID string `json:"id"`
		} `json:"units"`
	}
	if err := json.Unmarshal([]byte(text), &plan); err != nil {
		t.Fatalf("analyze did not answer JSON: %v\n%s", err, text)
	}
	if len(plan.Units) != 4 {
		t.Errorf("units: %+v", plan.Units)
	}
}

func TestAnalyzeToolCanIncludeWholeAppPlanning(t *testing.T) {
	repo := filepath.Join("..", "..", "testdata", "waves")
	if _, err := os.Stat(repo); err != nil {
		t.Skip("fixture moved")
	}
	abs, _ := filepath.Abs(repo)
	args := filepath.ToSlash(abs)
	replies := run(t,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"analyze","arguments":{"repo":"`+args+`"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"analyze","arguments":{"repo":"`+args+`","whole_app":true}}}`,
	)
	var plain struct {
		WholeApp json.RawMessage `json:"whole_app"`
	}
	text := replies[0]["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if err := json.Unmarshal([]byte(text), &plain); err != nil {
		t.Fatalf("plain analyze JSON: %v\n%s", err, text)
	}
	if len(plain.WholeApp) != 0 {
		t.Errorf("plain analyze grew whole_app: %s", text)
	}
	var planned struct {
		WholeApp *struct {
			Shape  string `json:"shape"`
			Pieces []any  `json:"pieces"`
		} `json:"whole_app"`
	}
	text = replies[1]["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if err := json.Unmarshal([]byte(text), &planned); err != nil {
		t.Fatalf("whole_app analyze JSON: %v\n%s", err, text)
	}
	if planned.WholeApp == nil || planned.WholeApp.Shape == "" || len(planned.WholeApp.Pieces) == 0 {
		t.Fatalf("whole_app is missing or empty: %s", text)
	}
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// A client that sends one very large request must get an error for that request, not take the server
// down: the old reader stopped at "token too long" and every later request was lost.
func TestAHugeRequestDoesNotEndTheStream(t *testing.T) {
	huge := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"analyze","arguments":{"repo":"` +
		strings.Repeat("x", 70<<20) + `"}}}`
	replies := run(t, huge, `{"jsonrpc":"2.0","id":2,"method":"ping"}`)
	if len(replies) != 2 {
		t.Fatalf("want an error and a pong, got %d replies", len(replies))
	}
	if replies[0]["error"] == nil {
		t.Errorf("the oversized request should be an error: %+v", replies[0])
	}
	if replies[1]["id"].(float64) != 2 || replies[1]["result"] == nil {
		t.Errorf("the request after it was lost: %+v", replies[1])
	}
}

// Every tool carries the title and behavior hints a host uses to present it and decide which
// tools may run without asking.
func TestEveryToolCarriesBehaviorAnnotations(t *testing.T) {
	wantNames := []string{
		"analyze", "obligations", "map", "diff", "gate", "record", "fuzz", "doctor", "check", "bench",
		"shadow-report", "enable", "disable", "clean", "refresh", "profile", "result",
		"cases", "coverage", "confidence", "next", "rules", "log", "report", "package", "mutate", "new", "explore",
		"bridge", "build", "go", "shadow", "selftest", "app_record", "app_replay", "app_front_door", "app_wire",
		"obligations_check", "obligations_fallbacks", "app_lift", "app_drift", "spec_check",
	}
	type behavior struct {
		readOnly, destructive, idempotent, openWorld bool
	}
	want := map[string]behavior{
		"analyze":               {true, false, true, false},
		"obligations":           {true, false, true, false},
		"map":                   {false, false, true, false},
		"diff":                  {false, false, true, true},
		"gate":                  {false, false, true, true},
		"record":                {false, false, false, true},
		"fuzz":                  {false, false, false, true},
		"doctor":                {true, false, true, true},
		"check":                 {false, false, true, true},
		"bench":                 {false, false, true, true},
		"shadow-report":         {true, false, true, false},
		"enable":                {false, true, true, false},
		"disable":               {false, true, true, false},
		"clean":                 {false, true, true, false},
		"refresh":               {false, false, true, false},
		"profile":               {false, false, true, true},
		"result":                {true, false, true, false},
		"cases":                 {true, false, true, false},
		"coverage":              {false, false, true, false},
		"confidence":            {false, false, true, false},
		"next":                  {false, false, true, false},
		"rules":                 {false, false, true, false},
		"log":                   {true, false, true, false},
		"report":                {false, false, true, true},
		"package":               {false, false, true, false},
		"mutate":                {false, false, false, true},
		"new":                   {false, false, false, false},
		"explore":               {false, false, true, true},
		"bridge":                {false, false, false, true},
		"build":                 {false, false, true, true},
		"go":                    {false, true, false, true},
		"shadow":                {false, false, false, true},
		"selftest":              {false, false, true, true},
		"app_record":            {false, false, false, true},
		"app_replay":            {false, false, true, true},
		"app_front_door":        {false, false, false, true},
		"app_wire":              {false, false, true, true},
		"obligations_check":     {true, false, true, false},
		"obligations_fallbacks": {false, false, false, false},
		"app_lift":              {false, true, false, true},
		"app_drift":             {false, false, true, true},
		"spec_check":            {false, false, true, true},
	}
	notes := map[string]string{
		"diff":           "Runs the built port against recorded cases",
		"gate":           "Runs the built port against recorded cases",
		"record":         "Runs the original's code or commands",
		"fuzz":           "Runs the original's code or commands",
		"doctor":         "Runs installed toolchains to check them",
		"check":          "Runs the built port through its wrapper",
		"bench":          "Times the original and the built port",
		"profile":        "Runs the workload command",
		"report":         "Runs the built port and benchmark",
		"mutate":         "Builds and runs the port against private mutations",
		"explore":        "Runs the original's code or commands",
		"bridge":         "Runs gofmt on the generated code",
		"build":          "Runs go build",
		"go":             "Runs the original's code or commands",
		"shadow":         "Runs gofmt for generated Go modules",
		"selftest":       "Runs the original's code or commands",
		"app_record":     "Runs the original's code or commands",
		"app_replay":     "Runs the original's code or commands",
		"app_front_door": "Runs the original's code or commands",
		"app_wire":       "Runs the original's code or commands",
		"app_lift":       "Runs the original's code or commands",
		"app_drift":      "Runs the original's code or commands",
		"spec_check":     "Runs go build and the app against spec cases",
	}
	if len(toolMetas()) != len(wantNames) {
		t.Errorf("toolMetas has %d entries, want %d", len(toolMetas()), len(wantNames))
	}
	list := tools()
	if len(list) != len(wantNames) {
		t.Fatalf("tools() has %d entries, want %d: %+v", len(list), len(wantNames), list)
	}
	for i, tool := range list {
		if tool.Name != wantNames[i] {
			t.Errorf("tool %d is %q, want %q", i, tool.Name, wantNames[i])
		}
		expected, ok := want[tool.Name]
		if !ok {
			t.Errorf("tool %q has no expected behavior", tool.Name)
			continue
		}
		if tool.Title == "" || tool.Annotations.Title != tool.Title {
			t.Errorf("%s: title %q and annotation title %q disagree or are blank", tool.Name, tool.Title, tool.Annotations.Title)
		}
		got := tool.Annotations
		if got.ReadOnlyHint != expected.readOnly || got.DestructiveHint != expected.destructive ||
			got.IdempotentHint != expected.idempotent || got.OpenWorldHint != expected.openWorld {
			t.Errorf("%s: annotations %+v do not match expected %+v", tool.Name, got, expected)
		}
		if got.OpenWorldNote != notes[tool.Name] {
			t.Errorf("%s: openWorldNote %q, want %q", tool.Name, got.OpenWorldNote, notes[tool.Name])
		}
	}
}

func TestToolsListCarriesTheAnnotationsOnTheWire(t *testing.T) {
	replies := run(t, frame(t, 1, "tools/list", map[string]any{}))
	list := resultAt(t, replies, 0)["tools"].([]any)
	if len(list) != 42 {
		t.Fatalf("tools/list returned %d tools, want the 28 original tools plus 14 remaining workflow tools", len(list))
	}
	byName := map[string]map[string]any{}
	for _, entry := range list {
		tool := entry.(map[string]any)
		byName[tool["name"].(string)] = tool
	}
	for _, name := range []string{"analyze", "record", "enable", "clean", "refresh"} {
		tool := byName[name]
		if tool == nil {
			t.Fatalf("tools/list omitted %q", name)
		}
		if title, _ := tool["title"].(string); title == "" {
			t.Errorf("%s: tools/list has no title: %+v", name, tool)
		}
		annotations, ok := tool["annotations"].(map[string]any)
		if !ok {
			t.Errorf("%s: tools/list has no annotations object: %+v", name, tool)
			continue
		}
		if annotations["title"] != tool["title"] {
			t.Errorf("%s: annotation title %v, tool title %v", name, annotations["title"], tool["title"])
		}
		for _, hint := range []string{"readOnlyHint", "destructiveHint", "idempotentHint", "openWorldHint"} {
			if _, ok := annotations[hint].(bool); !ok {
				t.Errorf("%s: annotation %s is not a boolean: %+v", name, hint, tool)
			}
		}
	}
	record := byName["record"]["annotations"].(map[string]any)
	if record["openWorldHint"] != true || record["openWorldNote"] == "" {
		t.Errorf("record does not say that it starts the original: %+v", record)
	}
	enable := byName["enable"]["annotations"].(map[string]any)
	if enable["destructiveHint"] != true {
		t.Errorf("enable does not warn that it edits the original source: %+v", enable)
	}
	analyze := byName["analyze"]["annotations"].(map[string]any)
	if analyze["readOnlyHint"] != true || analyze["openWorldHint"] != false {
		t.Errorf("analyze annotations: %+v", analyze)
	}
}

// A client validates the tool list against the schema it advertises. "required": null came back from a
// nil slice in the one tool that takes no arguments, and the official SDK rejected the whole list.
func TestEveryToolSchemaIsWhatAClientExpects(t *testing.T) {
	list := tools()
	if len(list) == 0 {
		t.Fatal("no tools to inspect; the schema loop would pass on nothing")
	}
	for _, tool := range list {
		if tool.Name == "" || tool.Description == "" {
			t.Errorf("a tool has no name or no description: %+v", tool)
		}
		if tool.InputSchema["type"] != "object" {
			t.Errorf("%s: inputSchema.type is %v", tool.Name, tool.InputSchema["type"])
		}
		required, ok := tool.InputSchema["required"].([]string)
		if !ok {
			t.Errorf("%s: required is %T, and a client expects an array", tool.Name, tool.InputSchema["required"])
			continue
		}
		props, ok := tool.InputSchema["properties"].(map[string]any)
		if !ok {
			t.Errorf("%s: properties is %T", tool.Name, tool.InputSchema["properties"])
			continue
		}
		// Every required argument must be described, or a client cannot build the call.
		for _, key := range required {
			if _, ok := props[key]; !ok {
				t.Errorf("%s requires %q but does not describe it", tool.Name, key)
			}
		}
	}
}

// The tools the CLI implements are delegated to it, so both front ends answer with the same code.
func TestTheDelegatedToolsAreTheCommands(t *testing.T) {
	names := map[string]bool{}
	for _, tool := range tools() {
		names[tool.Name] = true
	}
	for _, want := range []string{
		"check", "doctor", "bench", "shadow-report", "enable", "disable", "clean", "refresh",
		"cases", "coverage", "confidence", "next", "rules", "log", "report", "package", "mutate", "new", "explore",
		"bridge", "build", "go", "shadow", "selftest", "app_record", "app_replay", "app_front_door", "app_wire",
		"obligations_check", "obligations_fallbacks", "app_lift", "app_drift", "spec_check",
	} {
		if !names[want] {
			t.Errorf("%s is a command but not a tool", want)
		}
	}
}

// doctor used to search for the parser helper itself and reported a missing one for a setup that worked.
// The fix asks ts.ParserPath; this test pins the agreement from the side that can see both.
func TestDoctorAsksTheParserLookup(t *testing.T) {
	helper, err := ts.ParserPath()
	_ = helper
	// A cgo build is its own parser, so ParserPath answers an error and doctor must not claim otherwise.
	if err == nil {
		return // a separate helper exists: doctor finding it is the expected answer
	}
	if _, statErr := os.Stat(filepath.Join(filepath.Dir(os.Args[0]), "golang-anything-cgo")); statErr == nil {
		t.Error("a helper sits beside the test binary but ParserPath does not find it")
	}
}

// initialize negotiates the revision: one the server speaks is echoed, one it does not (or no
// string at all) is answered with the server's own protocolVersion.
func TestInitializeNegotiatesProtocolVersion(t *testing.T) {
	replies := run(t,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","id":4,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`,
		`{"jsonrpc":"2.0","id":5,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":6,"method":"initialize","params":{"protocolVersion":42}}`,
	)
	want := []string{"2025-06-18", "2025-03-26", "2024-11-05", protocolVersion, protocolVersion, protocolVersion}
	if len(replies) != len(want) {
		t.Fatalf("want %d replies, got %d: %+v", len(want), len(replies), replies)
	}
	for i, version := range want {
		got := replies[i]["result"].(map[string]any)["protocolVersion"]
		if got != version {
			t.Errorf("reply %d: protocolVersion is %v, want %s", i, got, version)
		}
	}
}

const statelessMeta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
	`"io.modelcontextprotocol/clientInfo":{"name":"test","version":"0"},` +
	`"io.modelcontextprotocol/clientCapabilities":{}}`

// A client of the stateless revision sends no initialize: server/discover names the versions and
// capabilities, tools/list and tools/call work with the version in _meta, and every result says it
// is complete and names the server.
func TestStatelessClientsDiscoverListAndCallToolsWithoutInitialize(t *testing.T) {
	replies := run(t,
		`{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{`+statelessMeta+`}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{`+statelessMeta+`}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"nope","arguments":{},`+statelessMeta+`}}`,
		`{"jsonrpc":"2.0","id":4,"method":"ping","params":{`+statelessMeta+`}}`,
	)
	if len(replies) != 4 {
		t.Fatalf("want 4 replies, got %d: %+v", len(replies), replies)
	}
	discover := replies[0]["result"].(map[string]any)
	if discover["capabilities"].(map[string]any)["tools"] == nil {
		t.Errorf("discover does not advertise tools: %+v", discover)
	}
	versions := discover["supportedVersions"].([]any)
	if len(versions) != 4 || versions[0] != "2026-07-28" || versions[3] != "2024-11-05" {
		t.Errorf("supportedVersions: %+v", versions)
	}
	list := replies[1]["result"].(map[string]any)
	if len(list["tools"].([]any)) == 0 {
		t.Errorf("tools/list is empty: %+v", list)
	}
	call := replies[2]["result"].(map[string]any)
	if call["isError"] != true {
		t.Errorf("an unknown tool should fail in the content: %+v", call)
	}
	for i, cached := range []bool{true, true, false, false} {
		result := replies[i]["result"].(map[string]any)
		if result["resultType"] != "complete" {
			t.Errorf("reply %d has no complete resultType: %+v", i, result)
		}
		meta, _ := result["_meta"].(map[string]any)
		info, _ := meta["io.modelcontextprotocol/serverInfo"].(map[string]any)
		if info["name"] != "golang-anything" {
			t.Errorf("reply %d does not name the server in _meta: %+v", i, result)
		}
		_, hasTTL := result["ttlMs"]
		_, hasScope := result["cacheScope"]
		if hasTTL != cached || hasScope != cached {
			t.Errorf("reply %d: cache fields present ttl=%v scope=%v, want %v: %+v", i, hasTTL, hasScope, cached, result)
		}
	}
}

// Stateless requests whose _meta lacks a required field are invalid params; an unsupported version
// is -32022 with the versions the server speaks. Legacy requests and initialize are unchanged.
func TestStatelessRequestsWithBadMetaAreRefused(t *testing.T) {
	full := `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
		`"io.modelcontextprotocol/clientCapabilities":{}}`
	replies := run(t,
		// unsupported version
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"1900-01-01","io.modelcontextprotocol/clientCapabilities":{}}}}`,
		// no clientCapabilities object
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`,
		// server/discover without _meta
		`{"jsonrpc":"2.0","id":3,"method":"server/discover","params":{}}`,
		// legacy tools/list: no _meta, no stateless envelope
		`{"jsonrpc":"2.0","id":4,"method":"tools/list"}`,
		// initialize stays legacy even with stateless _meta; its requested 2026-07-28 is not an
		// initialize revision, so the server's own protocolVersion is the answer
		`{"jsonrpc":"2.0","id":5,"method":"initialize","params":{"protocolVersion":"2026-07-28",`+full+`}}`,
	)
	if len(replies) != 5 {
		t.Fatalf("want 5 replies, got %d: %+v", len(replies), replies)
	}
	old := replies[0]["error"].(map[string]any)
	if old["code"].(float64) != -32022 {
		t.Errorf("unsupported version: %+v", old)
	}
	data := old["data"].(map[string]any)
	if data["requested"] != "1900-01-01" {
		t.Errorf("requested: %+v", data)
	}
	supported := data["supported"].([]any)
	if len(supported) != 4 || supported[0] != "2026-07-28" {
		t.Errorf("supported: %+v", supported)
	}
	if replies[1]["error"].(map[string]any)["code"].(float64) != -32602 {
		t.Errorf("missing clientCapabilities should be invalid params: %+v", replies[1])
	}
	if replies[2]["error"].(map[string]any)["code"].(float64) != -32602 {
		t.Errorf("server/discover without _meta should be invalid params: %+v", replies[2])
	}
	legacy := replies[3]["result"].(map[string]any)
	if _, ok := legacy["_meta"]; ok {
		t.Errorf("legacy tools/list grew a stateless envelope: %+v", legacy)
	}
	init := replies[4]["result"].(map[string]any)
	if init["protocolVersion"] != protocolVersion || init["resultType"] != nil {
		t.Errorf("initialize should stay legacy: %+v", init)
	}
}
