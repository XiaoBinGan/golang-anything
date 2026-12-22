package obligations

import (
	"strconv"
	"strings"
	"testing"
)

func TestFallbackGoodLineOfEachKindIsRead(t *testing.T) {
	r := ReadFallbackJournal(
		"{\"v\":1,\"kind\":\"cli\",\"args\":[\"a\",\"\"],\"status\":0}\n"+
			"{\"v\":1,\"kind\":\"cli\",\"args\":[],\"stdin_bytes\":3,\"stdin_fnv\":\"af63dc4c8601ec8c\",\"status\":2}\n"+
			"{\"v\":1,\"kind\":\"skipped\",\"bytes\":70000,\"fnv\":\"af63dc4c8601ec8c\"}\n",
		"j", FallbackAppCLI)
	if len(r.Faults) != 0 {
		t.Fatalf("unexpected faults: %v", r.Faults)
	}
	if len(r.Entries) != 3 || r.Skipped != 1 {
		t.Fatalf("entries=%d skipped=%d", len(r.Entries), r.Skipped)
	}
	h := ReadFallbackJournal(
		"{\"v\":1,\"kind\":\"http\",\"method\":\"GET\",\"path\":\"/a?b=1\",\"status\":200}\n"+
			"{\"v\":1,\"kind\":\"http\",\"method\":\"POST\",\"path\":\"/\",\"body_bytes\":2,\"body_fnv\":\"af63dc4c8601ec8c\"}\n",
		"j", FallbackAppHTTP)
	if len(h.Faults) != 0 {
		t.Fatalf("unexpected faults: %v", h.Faults)
	}
	if h.Entries[1].Entry.Status != nil {
		t.Fatal("no answer: no status")
	}
}

func TestFallbackEveryFaultIsListedWithFileAndLine(t *testing.T) {
	r := ReadFallbackJournal("{\"v\":2,\"kind\":\"cli\",\"args\":[],\"status\":0}\n"+
		"not json\n"+
		"{\"v\":1,\"kind\":\"other\"}\n"+
		"{\"v\":1,\"kind\":\"cli\",\"args\":[1],\"status\":0,\"extra\":1}\n"+
		"{\"v\":1,\"kind\":\"cli\",\"args\":[],\"status\":300}\n"+
		"{\"v\":1,\"kind\":\"cli\",\"args\":[],\"stdin_bytes\":1,\"status\":0}\n"+
		"{\"v\":1,\"kind\":\"cli\",\"args\":[],\"stdin_bytes\":1,\"stdin_fnv\":\"AF63DC4C8601EC8C\",\"status\":0}\n"+
		"{\"v\":1,\"kind\":\"cli\",\"args\":[],\"args\":[],\"status\":0}\n"+
		"{\"v\":1,\"kind\":\"cli\",\"args\":[],\"lossy\":false,\"status\":0}\n"+
		"{\"v\":1,\"kind\":\"cli\",\"args\":[]}\n"+
		"{\"v\":1,\"kind\":\"http\",\"method\":\"GET\",\"path\":\"/\"}\n"+
		"{\"v\":1,\"kind\":\"skipped\"}\n", "j", FallbackAppCLI)
	if len(r.Entries) != 0 {
		t.Fatal("nothing is read from a bad file")
	}
	text := strings.Join(r.Faults, "\n")
	for _, c := range []struct {
		line int
		what string
	}{
		{1, "this reader knows version 1"},
		{2, "not a JSON object"},
		{3, "expected cli, http or skipped"},
		{4, "`args` holds something that is not a string"},
		{4, "unknown key `extra`"},
		{5, "`status` must be an exit code"},
		{6, "written together or not at all"},
		{7, "16 lowercase hexadecimal digits"},
		{8, "written twice"},
		{9, "`lossy` is written only as `true`"},
		{10, "`status` is missing"},
		{11, "but this is a CLI application"},
		{12, "a `skipped` line needs `bytes` and `fnv`"},
	} {
		prefix := "j:" + strconv.Itoa(c.line) + ": "
		if !strings.Contains(text, prefix) || !strings.Contains(text, c.what) {
			t.Errorf("line %d: %q\n%s", c.line, c.what, text)
		}
	}
}

func TestFallbackWrongKindAndLibraryAreFaults(t *testing.T) {
	line := "{\"v\":1,\"kind\":\"http\",\"method\":\"GET\",\"path\":\"/\"}\n"
	if got := strings.Join(ReadFallbackJournal(line, "j", FallbackAppCLI).Faults, ""); !strings.Contains(got, "this is a CLI application") {
		t.Fatalf("cli: %s", got)
	}
	if got := strings.Join(ReadFallbackJournal(line, "j", FallbackAppLibrary).Faults, ""); !strings.Contains(got, "a library has no front door") {
		t.Fatalf("library: %s", got)
	}
	cliLine := "{\"v\":1,\"kind\":\"cli\",\"args\":[],\"status\":0}\n"
	if got := strings.Join(ReadFallbackJournal(cliLine, "j", FallbackAppHTTP).Faults, ""); !strings.Contains(got, "this is an HTTP application") {
		t.Fatalf("http: %s", got)
	}
}

func TestFallbackHTTPPathAndBodyValidation(t *testing.T) {
	r := ReadFallbackJournal("{\"v\":1,\"kind\":\"http\",\"method\":\"GET\",\"path\":\"a\"}\n"+
		"{\"v\":1,\"kind\":\"http\",\"method\":\"G T\",\"path\":\"/\"}\n"+
		"{\"v\":1,\"kind\":\"http\",\"method\":\"GET\",\"path\":\"/\",\"body_bytes\":0,\"body_fnv\":\"cbf29ce484222325\"}\n",
		"j", FallbackAppHTTP)
	text := strings.Join(r.Faults, "\n")
	for _, want := range []string{
		"j:1: `path` must be a string that starts with /",
		"j:2: `method` must be a word",
		"j:3: `body_bytes` is 0",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %s", want, text)
		}
	}
}

func TestFallbackIdentityIgnoresStatusAndServedWinsMerge(t *testing.T) {
	entry := func(status uint16) FallbackEntry {
		return FallbackEntry{
			Identity: FallbackIdentity{Kind: "cli", Args: []string{"a"}},
			Status:   &status,
		}
	}
	if entry(0).ID() != entry(1).ID() {
		t.Fatal("identity must not depend on the status")
	}
	merged := MergeFallbacks([]FallbackEntry{entry(2), entry(0), entry(1)})
	if len(merged) != 1 || merged[0].Status == nil || *merged[0].Status != 0 {
		t.Fatalf("served once is served: %+v", merged)
	}
	merged = MergeFallbacks([]FallbackEntry{entry(3), entry(1)})
	if len(merged) != 1 || merged[0].Status == nil || *merged[0].Status != 1 {
		t.Fatalf("refused every time: the least: %+v", merged)
	}
	if merged[0].Served() {
		t.Fatal("non-zero exit is not served")
	}
}

func TestFallbackStoredLineRoundTrips(t *testing.T) {
	entries := []FallbackEntry{
		{
			Identity: FallbackIdentity{
				Kind:  "cli",
				Args:  []string{"a \"q\"", "\\", "é\n"},
				Lossy: true,
				Stdin: &FallbackDigest{Bytes: 4, FNV: "af63dc4c8601ec8c"},
			},
			Status: u16ptr(0),
		},
		{
			Identity: FallbackIdentity{
				Kind:   "http",
				Method: "PUT",
				Path:   "/x?y=%20",
				Body:   &FallbackDigest{Bytes: 9, FNV: "cbf29ce484222325"},
			},
			Status: nil,
		},
	}
	for _, entry := range entries {
		app := FallbackAppCLI
		if entry.KindName() == "http" {
			app = FallbackAppHTTP
		}
		line := entry.StoredLine()
		r := ReadFallbackJournal(line, "j", app)
		if len(r.Faults) != 0 {
			t.Fatalf("%s: %v", line, r.Faults)
		}
		if len(r.Entries) != 1 || !fallbackEntriesEqual(r.Entries[0].Entry, entry) {
			t.Fatalf("round trip: got %+v want %+v", r.Entries, entry)
		}
	}
}

func u16ptr(v uint16) *uint16 { return &v }

func fallbackEntriesEqual(a, b FallbackEntry) bool {
	if a.ID() != b.ID() || a.KindName() != b.KindName() {
		return false
	}
	if (a.Status == nil) != (b.Status == nil) {
		return false
	}
	if a.Status != nil && *a.Status != *b.Status {
		return false
	}
	return a.Identity.canonicalID() == b.Identity.canonicalID()
}

func TestFallbackIDIsFNVOfCanonicalForm(t *testing.T) {
	entry := FallbackEntry{
		Identity: FallbackIdentity{Kind: "cli", Args: []string{"a"}},
		Status:   u16ptr(0),
	}
	want := "fallback:cli#" + Fingerprint([]byte("[[\"a\"],false,null,null]"))
	if entry.ID() != want {
		t.Fatalf("id=%s want=%s", entry.ID(), want)
	}
	if len(entry.Digest()) != 16 {
		t.Fatalf("digest=%q", entry.Digest())
	}
}

func TestFallbackCollisions(t *testing.T) {
	a := FallbackEntry{Identity: FallbackIdentity{Kind: "cli", Args: []string{"a"}}, Status: u16ptr(0)}
	b := FallbackEntry{Identity: FallbackIdentity{Kind: "cli", Args: []string{"b"}}, Status: u16ptr(0)}
	same := a
	if got := FallbackCollisions([]FallbackEntry{a, same}, nil); len(got) != 0 {
		t.Fatalf("same identity twice is not a collision: %v", got)
	}
	if got := FallbackCollisions([]FallbackEntry{a, b}, func(FallbackEntry) string { return "fallback:cli#0000000000000000" }); len(got) != 1 {
		t.Fatalf("collision: %v", got)
	}
}

func TestFallbackStoredAcceptsTruncated(t *testing.T) {
	line := "{\"v\":1,\"kind\":\"truncated\",\"bytes\":5,\"fnv\":\"af63dc4c8601ec8c\"}\n"
	if got := ReadFallbackJournal(line, "j", FallbackAppCLI).Faults; len(got) == 0 {
		t.Fatal("a journal never writes truncated")
	}
	r := ReadFallbackStored(line, "j", FallbackAppCLI)
	if len(r.Faults) != 0 || len(r.Entries) != 1 || r.Entries[0].Entry.KindName() != "truncated" {
		t.Fatalf("stored: %+v", r)
	}
}
