package frontdoor

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/obligations"
)

// This test is the Go side of upstream tests/obligations_fallbacks_door.rs:
// a real built front door writes its journal, the journal never changes what
// the door answers or makes it wait, and `obligations fallbacks` reads that
// journal back as the report. The CLI door journal has no Go port; this covers
// the HTTP producer, which is the one this port generates.

const fdHTTPSource = `import express from "express";

const app = express();

app.get("/health", (_req, res) => res.send("ok"));
app.post("/users", createUser);

function createUser(_req: unknown, res: { send(s: string): void }) {
  res.send("created");
}

app.listen(3000);
`

const fdOriginalSource = `package main

import (
	"fmt"
	"net/http"
	"os"
)

func main() {
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/decline" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintf(w, "%s %s", r.Method, r.URL.RequestURI())
	})
	if err := http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), nil); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
`

func fdWrite(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fdBuildOriginal builds the server the generated door falls back to. It lives
// outside the fixture repository so it is not read as part of that repository.
func fdBuildOriginal(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	source := filepath.Join(dir, "main.go")
	fdWrite(t, source, fdOriginalSource)
	goBin := filepath.Join(runtime.GOROOT(), "bin", "go")
	if _, err := os.Stat(goBin); err != nil {
		goBin = "go"
	}
	binary := filepath.Join(dir, "original-server")
	cmd := exec.Command(goBin, "build", "-o", binary, source)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fallback original server: %v\n%s", err, out)
	}
	return binary
}

// fdRepo is the recorded shape of an HTTP TypeScript app, plus its generated
// front door. obligations.Build reads the TypeScript routes; the door serves
// them by falling back to fdBuildOriginal.
func fdRepo(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	fdWrite(t, filepath.Join(root, "package.json"),
		`{"name":"fallbacks-door","version":"1.0.0","main":"src/server.ts"}`)
	fdWrite(t, filepath.Join(root, "src", "server.ts"), fdHTTPSource)
	original := fdBuildOriginal(t)
	out, err := ScaffoldHTTP(HTTPOptions{
		Repo:         root,
		Run:          []string{original},
		Name:         "fallbacks-door",
		ReadyRequest: "GET /health",
		ReadyTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("ScaffoldHTTP: %v", err)
	}
	return root, buildGeneratedFrontDoor(t, out.Dir)
}

// fdStart starts the built door and waits on its port, not on an HTTP request:
// a request would itself be a fallback and enter the journal.
func fdStart(t *testing.T, binary string, env ...string) string {
	t.Helper()
	port := freeHTTPTestPort(t)
	cmd := exec.Command(binary)
	cmd.Env = frontDoorTestEnv(append([]string{"PORT=" + strconv.Itoa(port)}, env...)...)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatalf("start generated front door: %v", err)
	}
	t.Cleanup(func() { stopHTTPFrontDoor(t, cmd) })
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	deadline := time.Now().Add(10 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return base
		}
		if time.Now().After(deadline) {
			t.Fatalf("generated front door did not listen: %v\n%s", err, output.String())
		}
		time.Sleep(30 * time.Millisecond)
	}
}

type fdAnswer struct {
	status int
	body   string
}

func fdRequest(t *testing.T, method, url, body string) fdAnswer {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	request, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return fdAnswer{status: response.StatusCode, body: string(answer)}
}

func fdGet(t *testing.T, base, path string) fdAnswer {
	t.Helper()
	return fdRequest(t, http.MethodGet, base+path, "")
}

func fdPost(t *testing.T, base, path, body string) fdAnswer {
	t.Helper()
	return fdRequest(t, http.MethodPost, base+path, body)
}

type fdCase struct {
	method string
	path   string
	body   string
}

var fdCases = []fdCase{
	{http.MethodGet, "/health", ""},            // a declared route, answered by the original
	{http.MethodPost, "/users", "hello world"}, // a declared route with a body
	{http.MethodGet, "/decline", ""},           // the original refuses it
	{http.MethodGet, "/unknown?q=secret", ""},  // outside the registry
}

func fdDrive(t *testing.T, base string) []fdAnswer {
	t.Helper()
	answers := make([]fdAnswer, 0, len(fdCases))
	for _, c := range fdCases {
		if c.method == http.MethodPost {
			answers = append(answers, fdPost(t, base, c.path, c.body))
			continue
		}
		answers = append(answers, fdGet(t, base, c.path))
	}
	return answers
}

func TestGeneratedHTTPFrontDoorJournalIsClassifiedByFallbacksReport(t *testing.T) {
	root, binary := fdRepo(t)
	journal := filepath.Join(t.TempDir(), "journal.jsonl")

	plain := fdDrive(t, fdStart(t, binary))
	journaled := fdDrive(t, fdStart(t, binary, FallbackJournalEnv+"="+journal))
	if len(plain) != len(journaled) {
		t.Fatalf("answer count = %d, want %d", len(journaled), len(plain))
	}
	for i := range plain {
		if plain[i] != journaled[i] {
			t.Fatalf("%s %s answered %+v without the journal and %+v with it",
				fdCases[i].method, fdCases[i].path, plain[i], journaled[i])
		}
	}
	if plain[2].status < 400 {
		t.Fatalf("the script needs a refusal: %+v", plain)
	}

	raw, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) != len(fdCases) {
		t.Fatalf("journal has %d lines, want %d:\n%s", len(lines), len(fdCases), raw)
	}
	for i, c := range fdCases {
		line := HTTPJournalLine(c.method, c.path, []byte(c.body), plain[i].status)
		if lines[i] != line {
			t.Fatalf("journal line %d = %s, want %s", i, lines[i], line)
		}
	}
	if strings.Contains(string(raw), "hello world") {
		t.Fatalf("the journal wrote a body: %s", raw)
	}
	if info, err := os.Stat(journal); err != nil {
		t.Fatal(err)
	} else if info.Mode().Perm() != 0o600 {
		t.Fatalf("journal mode = %o, want 600", info.Mode().Perm())
	}

	report, err := obligations.RunFallbacks(root, []string{journal}, false, "")
	if err != nil {
		t.Fatalf("RunFallbacks on the built door's journal: %v\n%s", err, raw)
	}
	if report.Kind != "http" || report.Journals != 1 {
		t.Fatalf("report kind=%q journals=%d", report.Kind, report.Journals)
	}
	if report.Lines != len(fdCases) || report.Distinct != len(fdCases) {
		t.Fatalf("report lines=%d distinct=%d, want %d: %+v", report.Lines, report.Distinct, len(fdCases), report)
	}
	if report.Refused != 1 {
		t.Fatalf("report refused=%d, want 1: %+v", report.Refused, report)
	}
	outside := map[string]bool{}
	for _, item := range report.Outside {
		outside[item.Entry] = true
	}
	if !outside["GET /unknown?q=secret"] {
		t.Fatalf("the undeclared route is not outside the registry: %+v", report.Outside)
	}
	if outside["GET /health"] || outside["POST /users"] {
		t.Fatalf("a declared route is outside the registry: %+v", report.Outside)
	}
}

func TestGeneratedHTTPFrontDoorJournalBadDestinationsDoNotChangeAnswers(t *testing.T) {
	_, binary := fdRepo(t)
	plainBase := fdStart(t, binary)
	plain := fdGet(t, plainBase, "/health")

	dir := t.TempDir()
	bad := []string{
		dir,                                      // a folder
		filepath.Join(dir, "missing", "j.jsonl"), // a folder that is not there
	}
	for _, path := range bad {
		base := fdStart(t, binary, FallbackJournalEnv+"="+path)
		if got := fdGet(t, base, "/health"); got != plain {
			t.Fatalf("journal %s changed the answer: %+v, want %+v", path, got, plain)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "missing", "j.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("a missing journal folder was created: %v", err)
	}
}

func TestGeneratedHTTPFrontDoorJournalAtItsBoundDoesNotGrowOrChangeAnswers(t *testing.T) {
	_, binary := fdRepo(t)
	plainBase := fdStart(t, binary)
	plain := fdGet(t, plainBase, "/health")

	journal := filepath.Join(t.TempDir(), "full.jsonl")
	line := HTTPJournalLine("GET", "/padding", nil, 200) + "\n"
	var content strings.Builder
	for content.Len() < int(FallbackJournalMaxFile) {
		content.WriteString(line)
	}
	if err := os.WriteFile(journal, []byte(content.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	fullBase := fdStart(t, binary, FallbackJournalEnv+"="+journal)
	if got := fdGet(t, fullBase, "/health"); got != plain {
		t.Fatalf("a full journal changed the answer: %+v, want %+v", got, plain)
	}
	raw, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != content.String() {
		t.Fatalf("a journal at its bound grew from %d to %d bytes", content.Len(), len(raw))
	}

	// Just below the bound, the line is appended.
	almost := filepath.Join(t.TempDir(), "almost.jsonl")
	cut := content.String()
	for len(cut)+len(line) >= int(FallbackJournalMaxFile) {
		cut = cut[:len(cut)-len(line)]
	}
	if err := os.WriteFile(almost, []byte(cut), 0o600); err != nil {
		t.Fatal(err)
	}
	almostBase := fdStart(t, binary, FallbackJournalEnv+"="+almost)
	if got := fdGet(t, almostBase, "/health"); got != plain {
		t.Fatalf("an almost-full journal changed the answer: %+v, want %+v", got, plain)
	}
	raw, err = os.ReadFile(almost)
	if err != nil {
		t.Fatal(err)
	}
	if want := cut + HTTPJournalLine("GET", "/health", nil, plain.status) + "\n"; string(raw) != want {
		t.Fatalf("almost-full journal = %q, want appended line %q", raw, want)
	}
}

// A FIFO with no reader blocks on open(2). The door must inspect the journal
// before opening it, at startup as well as on a fallback, or it never starts.
func TestGeneratedHTTPFrontDoorJournalPipeDoesNotBlockTheDoor(t *testing.T) {
	if _, err := exec.LookPath("mkfifo"); err != nil {
		t.Skip("mkfifo is not available")
	}
	_, binary := fdRepo(t)
	plainBase := fdStart(t, binary)
	plain := fdGet(t, plainBase, "/health")

	fifo := filepath.Join(t.TempDir(), "journal.fifo")
	if out, err := exec.Command("mkfifo", fifo).CombinedOutput(); err != nil {
		t.Fatalf("mkfifo: %v\n%s", err, out)
	}
	base := fdStart(t, binary, FallbackJournalEnv+"="+fifo)
	if got := fdGet(t, base, "/health"); got != plain {
		t.Fatalf("a pipe journal changed the answer: %+v, want %+v", got, plain)
	}
	info, err := os.Stat(fifo)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeNamedPipe == 0 {
		t.Fatalf("the journal destination is no longer a pipe: %v", info.Mode())
	}
}
