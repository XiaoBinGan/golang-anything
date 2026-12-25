package obligations

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// These tests port the run/report half of upstream tests/obligations_fallbacks.rs. The fixture
// is the same small TypeScript application upstream uses: a commander CLI, or an express server
// with literal routes, plus the front door state that says which one the repository is.

const fbCLISource = `import { Command, Option } from "commander";

const program = new Command();
program
  .name("tool")
  .option("-v, --verbose", "print more")
  .option("--no-color", "disable colours");
program
  .command("serve <dir>")
  .alias("s")
  .description("serve a directory")
  .option("-p, --port <number>", "port to listen on", process.env.PORT ?? "8080")
  .addOption(new Option("-H, --host <name>").env("TOOL_HOST"))
  .action((dir: string) => {
    console.log(dir, process.env.NODE_ENV);
  });
const build = program.command("build");
build.option("-w, --watch");
build.option("--out <dir>");
program.parse(process.argv);
`

const fbHTTPSource = `import express from "express";

const app = express();

app.get("/health", (_req, res) => res.send("ok"));
app.get("/users/:id", getUser);
app.post("/users", createUser);

function getUser(_req: unknown, res: { send(s: string): void }) {
  res.send("user");
}
function createUser(_req: unknown, res: { send(s: string): void }) {
  res.send("created");
}

app.listen(3000);
`

func fbPut(t *testing.T, root, rel, text string) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func fbGet(t *testing.T, root, rel string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// fbRepo builds the application and its front door state of kind.
func fbRepo(t *testing.T, kind string) string {
	t.Helper()
	root := t.TempDir()
	fbPut(t, root, "go-app/golang-anything.json",
		`{"schema":"t","name":"t","commands":[],"kind":"`+kind+`"}`)
	switch kind {
	case "http":
		fbPut(t, root, "package.json", `{"name":"obligations-ts-server","version":"1.0.0","main":"src/server.ts"}`)
		fbPut(t, root, "src/server.ts", fbHTTPSource)
	default:
		fbPut(t, root, "package.json", `{"name":"obligations-ts-cli","version":"1.0.0","bin":{"tool":"src/cli.ts"}}`)
		fbPut(t, root, "src/cli.ts", fbCLISource)
	}
	return root
}

func fbCLILine(t *testing.T, args []string, status uint16, stdin []byte) string {
	t.Helper()
	line := map[string]any{"v": 1, "kind": "cli", "args": args, "status": status}
	if stdin != nil {
		line["stdin_bytes"] = len(stdin)
		line["stdin_fnv"] = Fingerprint(stdin)
	}
	raw, err := json.Marshal(line)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func fbHTTPLine(t *testing.T, method, path string, status *uint16, body []byte) string {
	t.Helper()
	line := map[string]any{"v": 1, "kind": "http", "method": method, "path": path}
	if status != nil {
		line["status"] = *status
	}
	if body != nil {
		line["body_bytes"] = len(body)
		line["body_fnv"] = Fingerprint(body)
	}
	raw, err := json.Marshal(line)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func fbJournal(t *testing.T, root, name string, lines ...string) string {
	t.Helper()
	return fbPut(t, root, name, strings.Join(lines, "\n")+"\n")
}

func fbCase(t *testing.T, root, name string, args []string) {
	t.Helper()
	quoted := make([]string, len(args))
	for i, arg := range args {
		raw, _ := json.Marshal(arg)
		quoted[i] = string(raw)
	}
	fbPut(t, root, "rust/app-cases/"+name+".toml", "args = ["+strings.Join(quoted, ", ")+"]\n")
}

func fbHTTPCase(t *testing.T, root, name, method, path string, status uint16) {
	t.Helper()
	fbPut(t, root, "rust/app-cases/http/"+name+".toml",
		"method = \""+method+"\"\npath = \""+path+"\"\nstatus = "+fbUint(status)+"\n")
}

func fbUint(v uint16) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func TestFallbacksRunSortsAndCountsEachEntry(t *testing.T) {
	root := fbRepo(t, "cli")
	fbCase(t, root, "c-serve", []string{"serve", "dir"})
	j := fbJournal(t, root, "j.jsonl",
		fbCLILine(t, []string{"serve", "dir"}, 0, nil),        // already recorded
		fbCLILine(t, []string{"build", "--out", "d"}, 0, nil), // explained, covers an obligation
		fbCLILine(t, []string{"nope"}, 0, nil),                // outside
		fbCLILine(t, []string{"build", "--bogus"}, 2, nil),    // refused by the original
		fbCLILine(t, []string{"nope"}, 0, nil),                // the same one twice
	)
	r, err := RunFallbacks(root, []string{j}, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Schema != FallbacksSchema || r.Kind != "cli" {
		t.Errorf("schema=%q kind=%q", r.Schema, r.Kind)
	}
	if r.Lines != 5 || r.Distinct != 4 {
		t.Errorf("lines=%d distinct=%d, want 5 and 4: %+v", r.Lines, r.Distinct, r)
	}
	if r.Refused != 1 {
		t.Errorf("refused=%d, want 1", r.Refused)
	}
	if r.Recorded != 1 {
		t.Errorf("recorded=%d, want 1: %+v", r.Recorded, r)
	}
	if len(r.Outside) != 1 || r.Outside[0].Entry != "nope" {
		t.Fatalf("outside=%+v", r.Outside)
	}
	if !strings.HasPrefix(r.Outside[0].ID, "fallback:cli#") || len(r.Outside[0].ID) != len("fallback:cli#")+16 {
		t.Errorf("outside id=%q", r.Outside[0].ID)
	}
	if len(r.Candidates) != 1 || r.Explained != 0 {
		t.Fatalf("candidates=%+v explained=%d", r.Candidates, r.Explained)
	}
	found := false
	for _, c := range r.Candidates[0].Covers {
		if strings.Contains(c, "build") {
			found = true
		}
	}
	if !found {
		t.Errorf("candidate does not cover build: %+v", r.Candidates[0])
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(FallbackStoredFile))); !os.IsNotExist(err) {
		t.Errorf("nothing was asked to be written, yet the stored file exists: %v", err)
	}
}

func TestFallbacksRunRefusedEntryNeverBlocksOrIsStored(t *testing.T) {
	root := fbRepo(t, "cli")
	j := fbJournal(t, root, "j.jsonl",
		fbCLILine(t, []string{"nope"}, 1, nil),
		fbCLILine(t, []string{"nope2"}, 127, nil),
	)
	r, err := RunFallbacks(root, []string{j}, true, "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Refused != 2 || len(r.Outside) != 0 || r.Recorded != 0 {
		t.Fatalf("refused=%d outside=%d recorded=%d", r.Refused, len(r.Outside), r.Recorded)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(FallbackStoredFile))); !os.IsNotExist(err) {
		t.Errorf("refused entries must not be stored: %v", err)
	}
	if r.Stored == nil || r.Stored.Total != 0 || r.Stored.Added != 0 {
		t.Errorf("stored=%+v, want (0,0)", r.Stored)
	}
	standing, err := StandingFor(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(standing.Blocking.Fallbacks) != 0 {
		t.Errorf("a refused entry blocks standing: %+v", standing.Blocking.Fallbacks)
	}
}

func TestFallbacksRunWriteMergesSortsAndDedupes(t *testing.T) {
	root := fbRepo(t, "cli")
	a := fbJournal(t, root, "a.jsonl",
		fbCLILine(t, []string{"zeta"}, 0, nil),
		fbCLILine(t, []string{"alpha"}, 0, nil),
		fbCLILine(t, []string{"build", "--out", "d"}, 0, nil),
		fbCLILine(t, []string{"refused"}, 3, nil),
	)
	// Without --write, nothing.
	if r, err := RunFallbacks(root, []string{a}, false, ""); err != nil || r.Stored != nil {
		t.Fatalf("without write: stored=%+v err=%v", r, err)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(FallbackStoredFile))); !os.IsNotExist(err) {
		t.Fatalf("stored file exists without --write: %v", err)
	}

	r, err := RunFallbacks(root, []string{a}, true, "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Stored == nil || r.Stored.Added != 2 || r.Stored.Total != 2 || r.Stored.Path != FallbackStoredFile {
		t.Fatalf("stored=%+v", r.Stored)
	}
	text := fbGet(t, root, FallbackStoredFile)
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("stored %d lines, want 2:\n%s", len(lines), text)
	}
	if !sortStringsEqual(lines) {
		t.Errorf("the stored file is not sorted:\n%s", text)
	}
	for _, line := range lines {
		value, err := replayJSONObject(line)
		if err != nil {
			t.Fatalf("stored line %q: %v", line, err)
		}
		for key := range value {
			switch key {
			case "v", "kind", "args", "status":
			default:
				t.Errorf("stored line keeps %q, which is not an identity field: %s", key, line)
			}
		}
	}

	// A second run repeats one entry and brings another: merge, do not duplicate.
	b := fbJournal(t, root, "b.jsonl",
		fbCLILine(t, []string{"alpha"}, 0, nil),
		fbCLILine(t, []string{"middle"}, 0, nil),
	)
	r, err = RunFallbacks(root, []string{b}, true, "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Stored == nil || r.Stored.Added != 1 || r.Stored.Total != 3 {
		t.Fatalf("second stored=%+v", r.Stored)
	}
	// A third run with nothing new leaves the file byte for byte as it was.
	before := fbGet(t, root, FallbackStoredFile)
	r, err = RunFallbacks(root, []string{a, b}, true, "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Stored == nil || r.Stored.Added != 0 || r.Stored.Total != 3 {
		t.Fatalf("third stored=%+v", r.Stored)
	}
	if after := fbGet(t, root, FallbackStoredFile); after != before {
		t.Errorf("a run with nothing new rewrote the stored file:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func sortStringsEqual(lines []string) bool {
	for i := 1; i < len(lines); i++ {
		if lines[i-1] > lines[i] {
			return false
		}
	}
	return true
}

func replayJSONObject(line string) (map[string]any, error) {
	var value map[string]any
	if err := json.Unmarshal([]byte(line), &value); err != nil {
		return nil, err
	}
	return value, nil
}

func TestFallbacksRunInputsHoldCommandsAndStdinIsByHand(t *testing.T) {
	root := fbRepo(t, "cli")
	j := fbJournal(t, root, "j.jsonl",
		fbCLILine(t, []string{"nope", `say "hi"`}, 0, nil),
		fbCLILine(t, []string{"build", "--out", "d"}, 0, nil),
		fbCLILine(t, []string{"words"}, 0, []byte("twelve bytes")),
		fbCLILine(t, []string{"empty"}, 0, []byte{}),
		fbCLILine(t, []string{"refused"}, 1, nil),
	)
	inputs := filepath.Join(root, "out", "inputs.jsonl")
	if err := os.MkdirAll(filepath.Dir(inputs), 0o755); err != nil {
		t.Fatal(err)
	}
	r, err := RunFallbacks(root, []string{j}, false, inputs)
	if err != nil {
		t.Fatal(err)
	}
	if r.Inputs == nil {
		t.Fatal("no inputs report")
	}
	if r.Inputs.Written != 4 || len(r.Inputs.ByHand) != 1 || len(r.Inputs.NotWritten) != 0 {
		t.Fatalf("inputs=%+v", r.Inputs)
	}
	if !strings.Contains(r.Inputs.ByHand[0].Todo, "add its stdin (12 bytes) by hand") {
		t.Errorf("by hand=%q", r.Inputs.ByHand[0].Todo)
	}
	text, err := os.ReadFile(inputs)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(text), "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("wrote %d lines, want 4:\n%s", len(lines), text)
	}
	sawNope := false
	for _, line := range lines {
		value, err := replayJSONObject(line)
		if err != nil {
			t.Fatalf("input line %q: %v", line, err)
		}
		name, _ := value["name"].(string)
		digest := strings.TrimPrefix(name, "fallback-")
		if !strings.HasPrefix(name, "fallback-") || len(digest) != 16 || strings.ToLower(digest) != digest {
			t.Errorf("input name=%q is not fallback- plus 16 lowercase hex digits", name)
		}
		if _, ok := value["args"].([]any); !ok {
			t.Errorf("input line has no args array: %s", line)
		}
		if _, ok := value["stdin"]; ok {
			t.Errorf("an input invents a stdin: %s", line)
		}
		args, _ := value["args"].([]any)
		if len(args) == 2 && args[0] == "nope" && args[1] == `say "hi"` {
			sawNope = true
		}
	}
	if !sawNope {
		t.Errorf("the quoted argument did not survive:\n%s", text)
	}
	if strings.Contains(string(text), "refused") {
		t.Errorf("a refused line reached the inputs file:\n%s", text)
	}
	// The name is the digest of the outside entry's id.
	for _, o := range r.Outside {
		if strings.HasPrefix(o.Entry, "nope") {
			digest := o.ID
			if i := strings.LastIndexByte(digest, '#'); i >= 0 {
				digest = digest[i+1:]
			}
			if !strings.Contains(string(text), `"name":"fallback-`+digest+`"`) {
				t.Errorf("no input line is named after %s:\n%s", o.ID, text)
			}
		}
	}
	message := r.Text()
	if !strings.Contains(message, "record them with `rust-anything app record --inputs "+inputs+"`") {
		t.Errorf("text does not name the record command:\n%s", message)
	}
	if !strings.Contains(message, "add its stdin (12 bytes) by hand") {
		t.Errorf("text does not list the stdin by hand:\n%s", message)
	}
}

func TestFallbacksRunHTTPInputsHoldMethodAndPathAndBodyByHand(t *testing.T) {
	root := fbRepo(t, "http")
	ok := uint16(200)
	created := uint16(201)
	j := fbJournal(t, root, "j.jsonl",
		fbHTTPLine(t, "GET", "/nothing/here?x=1", &ok, nil),
		fbHTTPLine(t, "POST", "/users", &created, []byte(`{"n":1}`)),
	)
	inputs := filepath.Join(root, "inputs.jsonl")
	r, err := RunFallbacks(root, []string{j}, false, inputs)
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != "http" {
		t.Errorf("kind=%q", r.Kind)
	}
	if r.Inputs == nil || r.Inputs.Written != 2 || len(r.Inputs.ByHand) != 1 {
		t.Fatalf("inputs=%+v", r.Inputs)
	}
	if !strings.Contains(r.Inputs.ByHand[0].Todo, "add its body (7 bytes) by hand") {
		t.Errorf("by hand=%q", r.Inputs.ByHand[0].Todo)
	}
	text, err := os.ReadFile(inputs)
	if err != nil {
		t.Fatal(err)
	}
	sawGET, sawPOST := false, false
	for _, line := range strings.Split(strings.TrimSuffix(string(text), "\n"), "\n") {
		value, err := replayJSONObject(line)
		if err != nil {
			t.Fatal(err)
		}
		if value["method"] == "GET" && value["path"] == "/nothing/here?x=1" {
			sawGET = true
		}
		if value["method"] == "POST" && value["path"] == "/users" {
			sawPOST = true
		}
		if _, ok := value["body"]; ok {
			t.Errorf("an input invents a body: %s", line)
		}
	}
	if !sawGET || !sawPOST {
		t.Errorf("method and path missing:\n%s", text)
	}
}

func TestFallbacksRunFullJournalWarnsAndAddsTruncatedEntry(t *testing.T) {
	root := fbRepo(t, "cli")
	// One line longer than 1 KiB, repeated until the journal reaches the front door's 1 MiB
	// bound; the tail the front door could not write is represented by a synthetic entry.
	padding := strings.Repeat("x", 1000)
	line := fbCLILine(t, []string{"nope", padding}, 0, nil)
	var text strings.Builder
	for text.Len() < int(FallbackMaxFile) {
		text.WriteString(line)
		text.WriteByte('\n')
	}
	validLines := strings.Count(text.String(), "\n")
	text.WriteString(`{"v":1,"kind":"skipped","bytes":70000,"fnv":"af63dc4c8601ec8c"}` + "\n")
	j := fbPut(t, root, "big.jsonl", text.String())
	r, err := RunFallbacks(root, []string{j}, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Distinct != 3 {
		t.Errorf("distinct=%d, want 3 (the entry, the skipped line and the truncated tail): %+v", r.Distinct, r)
	}
	if r.Skipped != 1 {
		t.Errorf("skipped=%d, want 1", r.Skipped)
	}
	if r.Lines != validLines {
		t.Errorf("lines=%d, want %d: an unreadable entry is not a line", r.Lines, validLines)
	}
	foundReached, foundLong := false, false
	for _, w := range r.Warnings {
		if strings.Contains(w, "reached 1 MiB") {
			foundReached = true
		}
		if strings.Contains(w, "too long to be written") {
			foundLong = true
		}
	}
	if !foundReached || !foundLong {
		t.Errorf("warnings=%v, want both the reached bound and the too-long warning", r.Warnings)
	}
	foundTruncated := false
	for _, o := range r.Outside {
		if strings.HasPrefix(o.ID, "fallback:truncated#") {
			foundTruncated = true
			if o.Note == "" {
				t.Errorf("the truncated entry has no note: %+v", o)
			}
		}
	}
	if !foundTruncated {
		t.Errorf("no truncated entry in the outside list: %+v", r.Outside)
	}
}

func TestFallbacksRunShortJournalIsNotTruncated(t *testing.T) {
	// Negative control for the reached-bound rule: a journal well under the front door's 1 MiB
	// cap must not warn about a missing tail, and must not invent a truncated entry that would
	// block standing.
	root := fbRepo(t, "cli")
	j := fbJournal(t, root, "short.jsonl",
		fbCLILine(t, []string{"nope"}, 0, nil),
		fbCLILine(t, []string{"build", "--out", "d"}, 0, nil),
	)
	r, err := RunFallbacks(root, []string{j}, false, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range r.Warnings {
		if strings.Contains(w, "reached 1 MiB") {
			t.Errorf("a short journal warned about the bound: %q", w)
		}
	}
	for _, o := range r.Outside {
		if strings.HasPrefix(o.ID, "fallback:truncated#") {
			t.Errorf("a short journal produced a truncated entry: %+v", o)
		}
	}
	if r.Distinct != 2 {
		t.Errorf("distinct=%d, want 2 entries and no synthetic one: %+v", r.Distinct, r)
	}
}

func TestFallbacksRunAcceptsValidUTF8Text(t *testing.T) {
	// Negative control for the UTF-8 refusal: a journal with a non-ASCII argument is text and
	// must be read, not refused with the binary-file message.
	root := fbRepo(t, "cli")
	j := fbJournal(t, root, "utf8.jsonl", fbCLILine(t, []string{"nope", "café 東京"}, 0, nil))
	r, err := RunFallbacks(root, []string{j}, false, "")
	if err != nil {
		t.Fatalf("valid UTF-8 journal was refused: %v", err)
	}
	if len(r.Outside) != 1 || !strings.Contains(r.Outside[0].Entry, "café 東京") {
		t.Errorf("outside=%+v", r.Outside)
	}
}

func TestFallbacksRunEveryFaultIsListedAtOnceAndNothingApplied(t *testing.T) {
	root := fbRepo(t, "cli")
	bad := fbPut(t, root, "bad.jsonl", strings.Join([]string{
		fbCLILine(t, []string{"build"}, 0, nil),
		`{"v":2,"kind":"cli","args":[],"status":0}`,
		`not json`,
		`{"v":1,"kind":"cli","args":["a"],"status":0,"extra":1}`,
		`{"v":1,"kind":"cli","args":["a"],"stdin_bytes":3,"stdin_fnv":"ABCDEF0123456789","status":0}`,
		`{"v":1,"kind":"cli","args":["a"],"stdin_bytes":3,"stdin_fnv":"abc","status":0}`,
		`{"v":1,"kind":"http","method":"GET","path":"/a","status":200}`,
		`{"v":1,"kind":"mystery"}`,
	}, "\n")+"\n")
	worse := fbPut(t, root, "worse.jsonl", strings.Join([]string{
		fbCLILine(t, []string{"serve", "x"}, 0, nil),
		`{"v":1,"kind":"cli","status":0}`,
	}, "\n")+"\n")
	inputs := filepath.Join(root, "inputs.jsonl")
	_, err := RunFallbacks(root, []string{bad, worse}, true, inputs)
	if err == nil {
		t.Fatal("faulty journals were accepted")
	}
	message := err.Error()
	if !strings.Contains(message, "invalid journal, nothing was applied") {
		t.Errorf("error lacks the refusal: %s", message)
	}
	for line := 2; line <= 8; line++ {
		if !strings.Contains(message, bad+":"+itoa(line)) {
			t.Errorf("fault at %s:%d is not listed: %s", bad, line, message)
		}
	}
	if strings.Contains(message, bad+":1:") {
		t.Errorf("line 1 is good and was reported: %s", message)
	}
	if !strings.Contains(message, worse+":2") {
		t.Errorf("the second journal's fault is not listed: %s", message)
	}
	if _, statErr := os.Stat(filepath.Join(root, filepath.FromSlash(FallbackStoredFile))); !os.IsNotExist(statErr) {
		t.Errorf("a stored file was written despite the faults: %v", statErr)
	}
	if _, statErr := os.Stat(inputs); !os.IsNotExist(statErr) {
		t.Errorf("an inputs file was written despite the faults: %v", statErr)
	}
}

func itoa(n int) string {
	raw, _ := json.Marshal(n)
	return string(raw)
}

func TestFallbacksRunRefusesUnreadableJournals(t *testing.T) {
	root := fbRepo(t, "cli")
	good := fbJournal(t, root, "good.jsonl", fbCLILine(t, []string{"build"}, 0, nil))
	folder := filepath.Join(root, "a-folder")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		journals []string
		want     string
	}{
		{"directory", []string{good, folder}, "not a regular file"},
		{"missing", []string{filepath.Join(root, "absent.jsonl")}, "absent.jsonl"},
		{"none", nil, "nothing to read"},
	} {
		_, err := RunFallbacks(root, tc.journals, false, "")
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err=%v, want %q", tc.name, err, tc.want)
		}
	}
	// A journal over the 16 MiB read bound is refused without reading it.
	big := filepath.Join(root, "big.jsonl")
	file, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(17 * 1024 * 1024); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	if _, err := RunFallbacks(root, []string{big}, false, ""); err == nil || !strings.Contains(err.Error(), "16 MiB") {
		t.Errorf("oversized journal: %v", err)
	}
	binary := fbPut(t, root, "binary.jsonl", string([]byte{0xff, 0xfe, '\n'}))
	if _, err := RunFallbacks(root, []string{binary}, false, ""); err == nil || !strings.Contains(err.Error(), "not UTF-8") {
		t.Errorf("binary journal: %v", err)
	}
}

func TestFallbacksRunKindAndLibraryAreRefused(t *testing.T) {
	root := fbRepo(t, "cli")
	line := fbHTTPLine(t, "GET", "/a", nil, nil)
	j := fbJournal(t, root, "j.jsonl", line)
	if _, err := RunFallbacks(root, []string{j}, false, ""); err == nil ||
		!strings.Contains(err.Error(), "a `http` line, but this is a CLI application") {
		t.Errorf("other-kind line: %v", err)
	}
	lib := fbRepo(t, "library")
	j = fbJournal(t, lib, "j.jsonl", fbCLILine(t, []string{"a"}, 0, nil))
	if _, err := RunFallbacks(lib, []string{j}, false, ""); err == nil || !strings.Contains(err.Error(), "library") {
		t.Errorf("library: %v", err)
	}
	// No front door: the error names the command that makes one.
	none := t.TempDir()
	fbPut(t, none, "package.json", `{"name":"x"}`)
	j = fbJournal(t, none, "j.jsonl", fbCLILine(t, []string{"a"}, 0, nil))
	if _, err := RunFallbacks(none, []string{j}, false, ""); err == nil || !strings.Contains(err.Error(), "front-door") {
		t.Errorf("no front door: %v", err)
	}
}

func TestFallbacksRunWriteRefusesStoredLinkOutside(t *testing.T) {
	root := fbRepo(t, "cli")
	outside := t.TempDir()
	target := filepath.Join(outside, "elsewhere.jsonl")
	if err := os.WriteFile(target, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "rust"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, filepath.FromSlash(FallbackStoredFile))); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	j := fbJournal(t, root, "j.jsonl", fbCLILine(t, []string{"nope"}, 0, nil))
	if _, err := RunFallbacks(root, []string{j}, true, ""); err == nil ||
		!strings.Contains(err.Error(), FallbackStoredFile) {
		t.Errorf("stored link outside: %v", err)
	}
	if got := fbGet(t, outside, "elsewhere.jsonl"); got != "" {
		t.Errorf("a line went through the link: %q", got)
	}
}

func TestFallbacksRunWriteWaitsForDecisionLockAndReaderDoesNot(t *testing.T) {
	root := fbRepo(t, "cli")
	_, release, err := lockDecisions(root)
	if err != nil {
		t.Fatal(err)
	}
	j := fbJournal(t, root, "j.jsonl", fbCLILine(t, []string{"nope"}, 0, nil))

	// A reader takes no lock and finishes while the writer lock is held.
	done := make(chan error, 1)
	go func() {
		_, err := RunFallbacks(root, []string{j}, false, "")
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("reader: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a read waited for the decision lock")
	}

	// A writer waits for the lock: it must not merge into a stored file the lock holder may be
	// changing. Upstream takes act::lock for --write.
	var wg sync.WaitGroup
	finished := make(chan error, 1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, err := RunFallbacks(root, []string{j}, true, "")
		finished <- err
	}()
	select {
	case err := <-finished:
		t.Fatalf("write did not wait for the lock (err=%v)", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-finished:
		if err != nil {
			t.Errorf("write after release: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("write did not finish after the lock was released")
	}
	wg.Wait()
	text := fbGet(t, root, FallbackStoredFile)
	if !strings.Contains(text, `"nope"`) {
		t.Errorf("the write stored nothing after acquiring the lock: %s", text)
	}
}

func TestFallbacksRunStoredFaultLeavesInputsUnwritten(t *testing.T) {
	root := fbRepo(t, "cli")
	fbPut(t, root, FallbackStoredFile, "not json\n")
	j := fbJournal(t, root, "j.jsonl", fbCLILine(t, []string{"nope"}, 0, nil))
	inputs := filepath.Join(root, "inputs.jsonl")
	_, err := RunFallbacks(root, []string{j}, true, inputs)
	if err == nil || !strings.Contains(err.Error(), FallbackStoredFile) {
		t.Fatalf("corrupt stored file: %v", err)
	}
	if _, statErr := os.Stat(inputs); !os.IsNotExist(statErr) {
		t.Errorf("inputs was created before the stored file was read: %v", statErr)
	}
}

func TestFallbacksRunInputsExistingFileIsRefusedUnchanged(t *testing.T) {
	root := fbRepo(t, "cli")
	inputs := fbPut(t, root, "inputs.jsonl", "keep me\n")
	j := fbJournal(t, root, "j.jsonl", fbCLILine(t, []string{"nope"}, 0, nil))
	_, err := RunFallbacks(root, []string{j}, false, inputs)
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("existing inputs file: %v", err)
	}
	if got := fbGet(t, root, "inputs.jsonl"); got != "keep me\n" {
		t.Errorf("the existing inputs file was changed: %q", got)
	}
	// Missing folder: nothing is created for the person.
	missing := filepath.Join(root, "missing-folder", "inputs.jsonl")
	_, err = RunFallbacks(root, []string{j}, false, missing)
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("missing folder: %v", err)
	}
	if _, statErr := os.Stat(filepath.Dir(missing)); !os.IsNotExist(statErr) {
		t.Errorf("the missing folder was created: %v", statErr)
	}
}

func TestFallbacksRunLossyEntryIsOutsideAndNeverRecorded(t *testing.T) {
	root := fbRepo(t, "cli")
	fbCase(t, root, "c-nope", []string{"nope"})
	line := `{"v":1,"kind":"cli","args":["nope"],"lossy":true,"status":0}`
	j := fbJournal(t, root, "j.jsonl", line)
	r, err := RunFallbacks(root, []string{j}, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Recorded != 0 || len(r.Outside) != 1 || !r.Outside[0].Lossy {
		t.Fatalf("recorded=%d outside=%+v", r.Recorded, r.Outside)
	}
	if !strings.Contains(r.Outside[0].Note, "not UTF-8") {
		t.Errorf("lossy note=%q does not say why", r.Outside[0].Note)
	}
	inputs := filepath.Join(root, "inputs.jsonl")
	r, err = RunFallbacks(root, []string{j}, true, inputs)
	if err != nil {
		t.Fatal(err)
	}
	if r.Inputs == nil || r.Inputs.Written != 0 || len(r.Inputs.NotWritten) != 1 {
		t.Fatalf("inputs=%+v", r.Inputs)
	}
	if !strings.Contains(r.Inputs.NotWritten[0].Why, "not UTF-8") {
		t.Errorf("not-written why=%q", r.Inputs.NotWritten[0].Why)
	}
	if _, statErr := os.Stat(inputs); !os.IsNotExist(statErr) {
		t.Errorf("a lossy entry produced an inputs file: %v", statErr)
	}
	// Stored, it blocks standing despite the recorded case, and only a waiver lets it through.
	stored := fbJournal(t, root, "stored.jsonl", line)
	if _, err := RunFallbacks(root, []string{stored}, true, ""); err != nil {
		t.Fatal(err)
	}
	standing, err := StandingFor(root)
	if err != nil {
		t.Fatal(err)
	}
	var blocked *string
	for i := range standing.Blocking.Fallbacks {
		if strings.Contains(standing.Blocking.Fallbacks[i].Why, "not UTF-8") {
			id := standing.Blocking.Fallbacks[i].ID
			blocked = &id
		}
	}
	if blocked == nil {
		t.Fatalf("the lossy stored entry does not block: %+v", standing.Blocking.Fallbacks)
	}
	if _, err := WaiveObligations(root, []string{*blocked}, "the byte is a fixture's"); err != nil {
		t.Fatal(err)
	}
	after, err := StandingFor(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range after.Blocking.Fallbacks {
		if f.ID == *blocked {
			t.Errorf("the waived fallback still blocks: %+v", f)
		}
	}
}

func TestFallbackReportTextMatchesUpstreamRendering(t *testing.T) {
	status := uint16(2)
	adr := "docs/adr/0001.md"
	path := "/tmp/inputs.jsonl"
	r := FallbackReport{
		Schema: FallbacksSchema, Kind: "cli", Journals: 2, Lines: 3, Distinct: 3,
		Warnings:   []string{"w"},
		Candidates: []FallbackItem{{ID: "fallback:cli#c", Entry: "build --out d", Covers: []string{"command:build"}}},
		Outside:    []FallbackItem{{ID: "fallback:cli#o", Entry: "nope", Status: &status, Note: "`nope` is not a declared command", Waived: &adr}},
		Inputs:     &FallbackInputsOut{Path: &path, Written: 2, ByHand: []FallbackByHand{{ID: "fallback:cli#o", Todo: "add its stdin (3 bytes) by hand"}}, NotWritten: []FallbackNotWritten{{ID: "fallback:skipped#s", Why: "nothing is known of it"}}},
		Stored:     &FallbackStoredOut{Path: FallbackStoredFile, Total: 4, Added: 2},
	}
	text := r.Text()
	for _, want := range []string{
		"Fallbacks of the CLI front door, from 2 journal(s): 3 line(s), 3 distinct.\n",
		"  warning: w\n",
		"\nExplained, and a recorded case would cover an obligation: 1\n",
		"  fallback:cli#c  build --out d\n      covers: command:build\n",
		"\nOutside the registry (served by the original or unreadable, recorded nowhere, explained by nothing): 1\n",
		"  fallback:cli#o  nope -> 2 (waived, docs/adr/0001.md)\n      `nope` is not a declared command\n",
		"\nWrote 2 line(s) to /tmp/inputs.jsonl: record them with `rust-anything app record --inputs /tmp/inputs.jsonl`.\n",
		"  fallback:cli#o  add its stdin (3 bytes) by hand\n",
		"  fallback:skipped#s  not written: nothing is known of it\n",
		"\nStored 2 new entries in rust/obligations-fallbacks.jsonl (4 in all): `app lift` stops on each until it is recorded or waived.\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
	// A stored file with nothing new says so, and one entry is singular.
	r2 := r
	r2.Stored = &FallbackStoredOut{Path: FallbackStoredFile, Total: 1, Added: 0}
	r2.Inputs = nil
	if text := r2.Text(); !strings.Contains(text, "\nNothing new to store: rust/obligations-fallbacks.jsonl holds 1 entry already.\n") {
		t.Errorf("nothing-new text:\n%s", text)
	}
	// With no inputs, the report says no file was created; without --write it points at the flag.
	r3 := r2
	r3.Stored = nil
	r3.Inputs = &FallbackInputsOut{}
	text3 := r3.Text()
	if !strings.Contains(text3, "\nNo inputs to write: no file was created.\n") {
		t.Errorf("no-inputs text:\n%s", text3)
	}
	if !strings.Contains(text3, "`--write` stores the entries outside the registry in rust/obligations-fallbacks.jsonl, where `app lift` stops on them.\n") {
		t.Errorf("write hint missing:\n%s", text3)
	}
	// Over 50 entries the report truncates and says where the rest are.
	r4 := FallbackReport{Kind: "http", Outside: make([]FallbackItem, 51)}
	for i := range r4.Outside {
		r4.Outside[i] = FallbackItem{ID: "fallback:http#" + strings.Repeat("a", i+1), Entry: "GET /x", Note: "outside"}
	}
	if text := r4.Text(); !strings.Contains(text, "  ... and 1 more (see --json)\n") {
		t.Errorf("truncation line missing:\n%s", text)
	}
}

func TestFallbackReportTextKeepsUpstreamStoredFailureWording(t *testing.T) {
	// Guard the two template sentences the port used to paraphrase: they are what a person reads
	// after --write, so they must say "entry/entries" and name `app lift`.
	r := FallbackReport{Kind: "cli", Stored: &FallbackStoredOut{Path: FallbackStoredFile, Total: 2, Added: 1}}
	text := r.Text()
	if !strings.Contains(text, "Stored 1 new entry in "+FallbackStoredFile+" (2 in all): `app lift` stops on each until it is recorded or waived.") {
		t.Errorf("one entry is not singular:\n%s", text)
	}
	if strings.Contains(text, "1 new entries") {
		t.Errorf("plural after one:\n%s", text)
	}
}

func TestCreateFallbackInputsNeverFollowsALinkOrLeavesAHalfFile(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.WriteFile(target, []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "inputs.jsonl")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := createFallbackInputs(link, "new\n"); err == nil {
		t.Error("a link target was accepted")
	}
	if got, _ := os.ReadFile(target); string(got) != "keep\n" {
		t.Errorf("the link target was written through: %q", got)
	}
	if err := createFallbackInputs(filepath.Join(root, "missing", "in.jsonl"), "x\n"); err == nil {
		t.Error("a missing folder was accepted")
	}
	if err := createFallbackInputs("", "x\n"); err == nil {
		t.Error("an empty path was accepted")
	}
	// An existing regular file is never replaced.
	existing := filepath.Join(root, "exists.jsonl")
	if err := os.WriteFile(existing, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := createFallbackInputs(existing, "new\n"); err == nil {
		t.Error("an existing file was accepted")
	}
	if got, _ := os.ReadFile(existing); string(got) != "old\n" {
		t.Errorf("the existing file was overwritten: %q", got)
	}
	// The happy path creates the file with the exact text.
	fresh := filepath.Join(root, "fresh.jsonl")
	if err := createFallbackInputs(fresh, "one\ntwo\n"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(fresh); string(got) != "one\ntwo\n" {
		t.Errorf("written text=%q", got)
	}
}
