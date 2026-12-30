package app

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/effects"
)

// TestEffectsProcessHelper is the program recorded by the tests below. The
// parent sets APP_EFFECTS_HELPER (and any mode-specific variables) in the
// environment, so the same test binary can drive HTTP, SMTP and database
// effects without depending on curl, nc or another external client.
func TestEffectsProcessHelper(t *testing.T) {
	mode := os.Getenv("APP_EFFECTS_HELPER")
	if mode == "" {
		return
	}
	fail := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", args...)
		os.Exit(1)
	}
	switch mode {
	case "http-smtp":
		body := os.Getenv("APP_EFFECTS_BODY")
		if body == "" {
			body = `{"ok":1}`
		}
		request, err := http.NewRequest(http.MethodPost, os.Getenv("CALLBACK_URL")+"/callback", strings.NewReader(body))
		if err != nil {
			fail("request: %v", err)
		}
		request.Header.Set("Content-Type", "application/json")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			fail("HTTP request: %v", err)
		}
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()

		host, port := os.Getenv("SMTP_HOST"), os.Getenv("SMTP_PORT")
		connection, err := net.Dial("tcp", net.JoinHostPort(host, port))
		if err != nil {
			fail("SMTP dial: %v", err)
		}
		defer connection.Close()
		reader := bufio.NewReader(connection)
		reply := func() {
			if _, err := reader.ReadString('\n'); err != nil {
				fail("SMTP reply: %v", err)
			}
		}
		reply()
		for _, line := range []string{
			"HELO localhost\r\n", "MAIL FROM:<a@x.test>\r\n", "RCPT TO:<b@y.test>\r\n",
			"DATA\r\n", "Subject: hi\r\n\r\nhello\r\n.\r\n", "QUIT\r\n",
		} {
			if _, err := io.WriteString(connection, line); err != nil {
				fail("SMTP write: %v", err)
			}
			reply()
		}
	case "db-append":
		path := os.Getenv("APP_EFFECTS_DB")
		file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			fail("open db: %v", err)
		}
		if _, err := io.WriteString(file, os.Getenv("APP_EFFECTS_TEXT")); err != nil {
			fail("write db: %v", err)
		}
		if err := file.Close(); err != nil {
			fail("close db: %v", err)
		}
	case "db":
		path := os.Getenv("APP_EFFECTS_DB")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			fail("mkdir: %v", err)
		}
		content := os.Getenv("APP_EFFECTS_TEXT")
		if os.Getenv("APP_EFFECTS_SQLITE") == "1" {
			content = "SQLite format 3\x00" + content
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			fail("write db: %v", err)
		}
	case "smtp-mail":
		name := effectsHelperArg("nobody")
		for i := 0; i < effectsHelperMailCount(); i++ {
			if err := sendEffectsMail(name); err != nil {
				fail("SMTP mail %d: %v", i+1, err)
			}
		}
		fmt.Printf("signed up %s\n", name)
	case "https-proxy":
		// The HTTP sink is the proxy. A client that honours HTTPS_PROXY sends CONNECT and
		// never reaches hooks.example.test; the fixed output keeps the case stable while the
		// recorded effects show the CONNECT.
		client := &http.Client{Timeout: 5 * time.Second}
		response, err := client.Post("https://hooks.example.test/a", "text/plain", strings.NewReader("x"))
		if err != nil {
			fmt.Println("failed")
			break
		}
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
		fmt.Println("ok")
	case "http-server":
		serveEffectsHTTP()
	case "noop":
	default:
		fail("unknown APP_EFFECTS_HELPER mode %q", mode)
	}
	os.Exit(0)
}

// effectsHelperArg returns the first case argument after the `--` separator.
func effectsHelperArg(fallback string) string {
	for i, arg := range os.Args {
		if arg == "--" && i+1 < len(os.Args) {
			return os.Args[i+1]
		}
	}
	return fallback
}

// effectsHelperMailCount is APP_EFFECTS_MAILS, defaulting to one message.
func effectsHelperMailCount() int {
	if raw := os.Getenv("APP_EFFECTS_MAILS"); raw != "" {
		if count, err := strconv.Atoi(raw); err == nil && count > 0 {
			return count
		}
	}
	return 1
}

// sendEffectsMail delivers one message through the SMTP effect sink.
func sendEffectsMail(name string) error {
	host, port := os.Getenv("SMTP_HOST"), os.Getenv("SMTP_PORT")
	connection, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 5*time.Second)
	if err != nil {
		return err
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(10 * time.Second))
	reader := bufio.NewReader(connection)
	reply := func() error {
		_, err := reader.ReadString('\n')
		return err
	}
	write := func(text string) error {
		_, err := io.WriteString(connection, text)
		return err
	}
	if err := reply(); err != nil {
		return err
	}
	for _, line := range []string{
		"HELO localhost\r\n",
		"MAIL FROM:<app@example.test>\r\n",
		"RCPT TO:<" + name + "@example.test>\r\n",
		"DATA\r\n",
	} {
		if err := write(line); err != nil {
			return err
		}
		if err := reply(); err != nil {
			return err
		}
	}
	message := "From: app@example.test\r\nTo: " + name + "@example.test\r\nSubject: welcome\r\n\r\nhi " + name + "\r\n.\r\n"
	if err := write(message); err != nil {
		return err
	}
	if err := reply(); err != nil {
		return err
	}
	return write("QUIT\r\n")
}

// serveEffectsHTTP is the HTTP-mode helper: /health sends no mail and /signup mails the user
// APP_EFFECTS_MAILS times, so a replay build that mails twice differs only on that request.
func serveEffectsHTTP() {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("/signup", func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			User string `json:"user"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if payload.User == "" {
			payload.User = "nobody"
		}
		for i := 0; i < effectsHelperMailCount(); i++ {
			if err := sendEffectsMail(payload.User); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		fmt.Fprintf(w, `{"user":%q}`, payload.User)
	})
	if err := http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), mux); err != nil {
		fmt.Fprintf(os.Stderr, "effect HTTP helper: %v\n", err)
		os.Exit(1)
	}
}

func effectsHelperCommand() (string, []string) {
	return os.Args[0], []string{"-test.run=^TestEffectsProcessHelper$", "--"}
}

func testEffectsFromArgs(t *testing.T, kinds, env []string, reset, dump *string) *effects.EffectsConfig {
	t.Helper()
	config, err := effects.FromArgs(kinds, env, reset, dump)
	if err != nil {
		t.Fatal(err)
	}
	return config
}

func readCaseEffects(t *testing.T, dir, name string) string {
	t.Helper()
	raw, err := os.ReadFile(effectFilePath(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestRecordEffectsHTTPAndSMTPReplayAndCompare(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	t.Setenv("APP_EFFECTS_HELPER", "http-smtp")
	command, args := effectsHelperCommand()
	config := testEffectsFromArgs(t, []string{"http", "smtp"}, []string{"CALLBACK_URL=http-url"}, nil, nil)

	res, err := Record(Options{Repo: work, Command: command, Args: args, Effects: config})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	if res.Cases != len(Default) {
		t.Fatalf("cases = %d, want %d", res.Cases, len(Default))
	}
	saved, err := LoadConfig(work)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := saved.EffectSettings()
	if err != nil {
		t.Fatal(err)
	}
	if settings == nil || !settings.HTTP || !settings.SMTP || !settings.SMTPParts || settings.Env["CALLBACK_URL"] != "http-url" {
		t.Fatalf("saved effects = %#v", settings)
	}
	text := readCaseEffects(t, res.Dir, "no arguments")
	for _, want := range []string{
		"http POST http://sink/callback\ncontent-type: application/json\n\n{\"ok\":1}\n",
		"smtp from <a@x.test> to <b@y.test>\n", "hello\n",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("effects = %q, want %q", text, want)
		}
	}

	again, err := Replay(Options{Repo: work, Command: command, Args: args})
	if err != nil {
		t.Fatal(err)
	}
	if again.Passed != again.Cases || len(again.Failed) != 0 {
		t.Fatalf("same program replay = %+v", again)
	}

	// The program still prints the same stdout and exits the same way; only
	// what it sends changes. Replay has to notice the effects difference.
	t.Setenv("APP_EFFECTS_BODY", `{"ok":2}`)
	changed, err := Replay(Options{Repo: work, Command: command, Args: args})
	if err != nil {
		t.Fatal(err)
	}
	if changed.Passed != 0 || len(changed.Failed) != len(Default) {
		t.Fatalf("changed effects replay = %+v", changed)
	}
	for _, failure := range changed.Failed {
		if !strings.Contains(failure, "effects differs") {
			t.Fatalf("failure = %q, want effects differs", failure)
		}
	}
}

func TestRecordDatabaseSinkResetsDumpsAndReplays(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("database effect commands use sh")
	}
	work := t.TempDir()
	t.Chdir(work)
	t.Setenv("APP_EFFECTS_HELPER", "db-append")
	t.Setenv("APP_EFFECTS_DB", "db.txt")
	t.Setenv("APP_EFFECTS_TEXT", "changed\n")
	command, args := effectsHelperCommand()
	reset, dump := "printf 'seed\\n' > db.txt", "cat db.txt"
	config := testEffectsFromArgs(t, nil, nil, &reset, &dump)

	res, err := Record(Options{Repo: work, Command: command, Args: args, Effects: config})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	if got := readCaseEffects(t, res.Dir, "no arguments"); got != "db\nseed\nchanged\n" {
		t.Fatalf("effects = %q, want %q", got, "db\nseed\nchanged\n")
	}
	// Each of the two runs reset the database first; without that the second
	// append would have remained in the file.
	state, err := os.ReadFile(filepath.Join(work, "db.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(state) != "seed\nchanged\n" {
		t.Fatalf("database after recording = %q, want one reset state plus one append", state)
	}
	again, err := Replay(Options{Repo: work, Command: command, Args: args})
	if err != nil {
		t.Fatal(err)
	}
	if again.Passed != again.Cases || len(again.Failed) != 0 {
		t.Fatalf("same database program replay = %+v", again)
	}

	t.Setenv("APP_EFFECTS_TEXT", "other\n")
	changed, err := Replay(Options{Repo: work, Command: command, Args: args})
	if err != nil {
		t.Fatal(err)
	}
	if changed.Passed != 0 || len(changed.Failed) != len(Default) {
		t.Fatalf("changed database replay = %+v", changed)
	}
	for _, failure := range changed.Failed {
		if !strings.Contains(failure, "effects differs") {
			t.Fatalf("failure = %q, want effects differs", failure)
		}
	}
}

func TestDumpedProbeChecksSQLiteDumpAndRestoresLaterState(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("database effect commands use sh")
	}
	work := t.TempDir()
	t.Chdir(work)
	t.Setenv("APP_EFFECTS_HELPER", "db")
	t.Setenv("APP_EFFECTS_DB", "data/app.db")
	t.Setenv("APP_EFFECTS_TEXT", "changed")
	t.Setenv("APP_EFFECTS_SQLITE", "1")
	command, args := effectsHelperCommand()
	reset := "mkdir -p data && printf 'SQLite format 3\\000seed' > data/app.db"
	dump := "cat data/app.db"
	config := testEffectsFromArgs(t, nil, nil, &reset, &dump)
	withDumped, err := effects.WithDumped(config, []string{"data/app.db"}, true)
	if err != nil {
		t.Fatal(err)
	}

	res, err := Record(Options{Repo: work, Command: command, Args: args, Effects: withDumped})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	notes := strings.Join(res.Notes, "\n")
	for _, want := range []string{"Compared by its content, not byte for byte: data/app.db", "written in 3 cases"} {
		if !strings.Contains(notes, want) {
			t.Fatalf("notes = %q, want %q", notes, want)
		}
	}
	if got := readCaseEffects(t, res.Dir, "no arguments"); got != "db\nSQLite format 3\x00changed" {
		t.Fatalf("effects = %q, want the post-run dump", got)
	}
	state, err := os.ReadFile(filepath.Join(work, "data", "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	if string(state) != "SQLite format 3\x00changed" {
		t.Fatalf("probe left the earlier database state behind: %q", state)
	}
	again, err := Replay(Options{Repo: work, Command: command, Args: args})
	if err != nil {
		t.Fatal(err)
	}
	if again.Passed != again.Cases || len(again.Failed) != 0 {
		t.Fatalf("dumped replay = %+v", again)
	}
}

func TestDumpedProbeRefusalsAndNotes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("database effect commands use sh")
	}
	work := t.TempDir()
	t.Chdir(work)
	command, args := effectsHelperCommand()

	t.Run("not sqlite", func(t *testing.T) {
		sub := t.TempDir()
		t.Chdir(sub)
		t.Setenv("APP_EFFECTS_HELPER", "db")
		t.Setenv("APP_EFFECTS_DB", "data/app.db")
		t.Setenv("APP_EFFECTS_TEXT", "not a database")
		os.Unsetenv("APP_EFFECTS_SQLITE")
		reset, dump := "mkdir -p data && printf 'SQLite format 3\\000seed' > data/app.db", "cat data/app.db"
		config, err := effects.WithDumped(testEffectsFromArgs(t, nil, nil, &reset, &dump), []string{"data/app.db"}, true)
		if err != nil {
			t.Fatal(err)
		}
		_, err = Record(Options{Repo: sub, Command: command, Args: args, Effects: config})
		if err == nil || !strings.Contains(err.Error(), "is not a SQLite file") || !strings.Contains(err.Error(), "Nothing was written") {
			t.Fatalf("Record error = %v", err)
		}
		if _, statErr := os.Stat(filepath.Join(sub, CasesDir(sub), "cases.json")); !os.IsNotExist(statErr) {
			t.Fatalf("refused recording wrote cases.json: %v", statErr)
		}
	})

	t.Run("dump does not show the change", func(t *testing.T) {
		sub := t.TempDir()
		t.Chdir(sub)
		t.Setenv("APP_EFFECTS_HELPER", "db")
		t.Setenv("APP_EFFECTS_DB", "data/app.db")
		t.Setenv("APP_EFFECTS_TEXT", "changed")
		t.Setenv("APP_EFFECTS_SQLITE", "1")
		reset, dump := "mkdir -p data && printf 'SQLite format 3\\000seed' > data/app.db", "printf constant"
		config, err := effects.WithDumped(testEffectsFromArgs(t, nil, nil, &reset, &dump), []string{"data/app.db"}, true)
		if err != nil {
			t.Fatal(err)
		}
		_, err = Record(Options{Repo: sub, Command: command, Args: args, Effects: config})
		if err == nil || !strings.Contains(err.Error(), "does not show what changed") || !strings.Contains(err.Error(), "Nothing was written") {
			t.Fatalf("Record error = %v", err)
		}
		if _, statErr := os.Stat(filepath.Join(sub, CasesDir(sub), "cases.json")); !os.IsNotExist(statErr) {
			t.Fatalf("refused recording wrote cases.json: %v", statErr)
		}
	})

	t.Run("no case wrote the file", func(t *testing.T) {
		sub := t.TempDir()
		t.Chdir(sub)
		t.Setenv("APP_EFFECTS_HELPER", "noop")
		reset, dump := "mkdir -p data && printf 'SQLite format 3\\000seed' > data/app.db", "cat data/app.db"
		config, err := effects.WithDumped(testEffectsFromArgs(t, nil, nil, &reset, &dump), []string{"data/app.db"}, true)
		if err != nil {
			t.Fatal(err)
		}
		res, err := Record(Options{Repo: sub, Command: command, Args: args, Effects: config})
		if err != nil {
			t.Fatalf("Record: %v", err)
		}
		if got := strings.Join(res.Notes, "\n"); !strings.Contains(got, "No case wrote data/app.db") {
			t.Fatalf("notes = %q", got)
		}
	})
}

func TestJudgeDumpedWarnsForSomeUnchangedWrites(t *testing.T) {
	dump := "cat data/app.db"
	config := &effects.EffectsConfig{Dumped: []string{"data/app.db"}, DBDump: &dump}
	probes := []dumpProbe{
		{Case: "shown", Path: "data/app.db", SQLite: true, Before: [32]byte{1}, After: [32]byte{2},
			Earlier: "before-a", EarlierOK: true, EarlierLogical: "before-a", Dump: "after-a", DumpLogical: "after-a"},
		{Case: "hidden", Path: "data/app.db", SQLite: true, Before: [32]byte{3}, After: [32]byte{4},
			Earlier: "same", EarlierOK: true, EarlierLogical: "same", Dump: "same", DumpLogical: "same"},
	}
	results, err := judgeDumped(config, probes)
	if err != nil {
		t.Fatalf("judgeDumped: %v", err)
	}
	if len(results) != 1 || results[0].Written != 2 || strings.Join(results[0].Unchanged, ",") != "hidden" {
		t.Fatalf("results = %#v", results)
	}
	lines := strings.Join(dumpedLines(results), "\n")
	if !strings.Contains(lines, "Warning: the --db-dump command does not show what changed") || !strings.Contains(lines, "hidden") {
		t.Fatalf("lines = %q", lines)
	}
}

func TestCheckDumpedNeedsDatabaseDump(t *testing.T) {
	config := &effects.EffectsConfig{Dumped: []string{"data/app.db"}}
	if err := checkDumped(config); err == nil || !strings.Contains(err.Error(), "--db-dump") ||
		!strings.Contains(err.Error(), "data/app.db") {
		t.Fatalf("checkDumped = %v", err)
	}
	if err := checkDumped(&effects.EffectsConfig{Dumped: []string{"data/app.db"}, DBDump: new(string)}); err != nil {
		t.Fatalf("checkDumped with --db-dump: %v", err)
	}
}

func TestEffectsCaptureEmptyIsStillRecorded(t *testing.T) {
	// An enabled sink whose program sends nothing records an empty .effects
	// file, not the absence of a file: replay can then compare it.
	work := t.TempDir()
	t.Chdir(work)
	bin := filepath.Join(work, "noop.sh")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	config := &effects.EffectsConfig{SMTP: true, SMTPParts: true}
	res, err := Record(Options{Repo: work, Command: bin, Effects: config})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(effectFilePath(res.Dir, "no arguments"))
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != 0 {
		t.Fatalf("empty sink effects = %q", raw)
	}
	again, err := Replay(Options{Repo: work, Command: bin})
	if err != nil || again.Passed != again.Cases {
		t.Fatalf("empty effects replay = %+v, %v", again, err)
	}
}

func TestRecordEffectsSecondMailFailsReplayEvenWhenOutputMatches(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	t.Setenv("APP_EFFECTS_HELPER", "smtp-mail")
	t.Setenv("APP_EFFECTS_MAILS", "1")
	command, args := effectsHelperCommand()
	inputs := filepath.Join(work, "inputs.jsonl")
	if err := os.WriteFile(inputs, []byte(
		"{\"name\": \"alice\", \"argv\": [\"alice\"]}\n"+
			"{\"name\": \"bob\", \"argv\": [\"bob\"]}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	config := testEffectsFromArgs(t, []string{"smtp"}, nil, nil, nil)
	res, err := Record(Options{Repo: work, Command: command, Args: args, Inputs: inputs, Effects: config})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	alice := readCaseEffects(t, res.Dir, "alice")
	if got := strings.Count(alice, "smtp from <app@example.test> to <alice@example.test>"); got != 1 {
		t.Fatalf("recorded alice mails = %d, effects = %q", got, alice)
	}
	same, err := Replay(Options{Repo: work, Command: command, Args: args})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if same.Passed != same.Cases || len(same.Failed) != 0 {
		t.Fatalf("one-mail replay = %+v", same)
	}
	// The build's output is identical; only the second message differs.
	t.Setenv("APP_EFFECTS_MAILS", "2")
	twice, err := Replay(Options{Repo: work, Command: command, Args: args})
	if err != nil {
		t.Fatalf("second-mail Replay: %v", err)
	}
	if twice.Passed != 0 || len(twice.Failed) != twice.Cases {
		t.Fatalf("two-mail replay = %+v", twice)
	}
	for _, failure := range twice.Failed {
		if !strings.Contains(failure, "effects differs") {
			t.Fatalf("failure = %q, want effects differs", failure)
		}
	}
}

func TestRecordEffectsHTTPSRequestRecordsProxyConnect(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	t.Setenv("APP_EFFECTS_HELPER", "https-proxy")
	command, args := effectsHelperCommand()
	config := testEffectsFromArgs(t, []string{"http"}, nil, nil, nil)
	res, err := Record(Options{Repo: work, Command: command, Args: args, Effects: config})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	text := readCaseEffects(t, res.Dir, "no arguments")
	if !strings.Contains(text, "https CONNECT hooks.example.test:443") {
		t.Fatalf("HTTPS request did not reach the sink as CONNECT: %q", text)
	}
	again, err := Replay(Options{Repo: work, Command: command, Args: args})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if again.Passed != again.Cases {
		t.Fatalf("HTTPS effects replay = %+v", again)
	}
}

func TestHTTPRecordSMTPEffectFailsOnlyTheMailingRequestOnReplay(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the HTTP record helper test is Unix-only")
	}
	repo := t.TempDir()
	t.Chdir(repo)
	t.Setenv("APP_EFFECTS_HELPER", "http-server")
	t.Setenv("APP_EFFECTS_MAILS", "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	inputs := writeHTTPRecordInputs(t,
		`{"method":"GET","path":"/health"}`,
		`{"method":"POST","path":"/signup","headers":{"Content-Type":"application/json"},"body":"{\"user\": \"carol\"}"}`,
	)
	ready := "GET /health"
	readySecs := uint64(10)
	config := testEffectsFromArgs(t, []string{"smtp"}, nil, nil, nil)
	out, err := Record(Options{
		Repo: repo, Command: exe, Args: []string{"-test.run=^TestEffectsProcessHelper$", "--"},
		Inputs: inputs, Timeout: 15 * time.Second, Effects: config,
		HTTP: &HTTPRecordFlags{HTTP: true, Ready: &ready, ReadySecs: &readySecs, NoTraps: true},
	})
	if err != nil {
		t.Fatalf("Record HTTP: %v", err)
	}
	if out.Cases != 2 {
		t.Fatalf("HTTP cases = %d, want 2; notes=%v", out.Cases, out.Notes)
	}
	health, err := os.ReadFile(filepath.Join(out.Dir, "capture-0000000001.effects"))
	if err != nil || len(health) != 0 {
		t.Fatalf("health effects = %q, %v; want empty", health, err)
	}
	mail, err := os.ReadFile(filepath.Join(out.Dir, "capture-0000000002.effects"))
	if err != nil || !strings.HasPrefix(string(mail), "smtp from <app@example.test> to <carol@example.test>\n") {
		t.Fatalf("signup effects = %q, %v", mail, err)
	}

	same, err := ReplayHTTP(repo, HTTPReplayOptions{Timeout: 10 * time.Second, ReadyTimeout: 10 * time.Second})
	if err != nil {
		t.Fatalf("ReplayHTTP: %v", err)
	}
	if same.Passed != same.Cases || len(same.Failed) != 0 {
		t.Fatalf("one-mail HTTP replay = %+v", same)
	}
	// The response body and status stay the same; only the request that mails differs.
	t.Setenv("APP_EFFECTS_MAILS", "2")
	twice, err := ReplayHTTP(repo, HTTPReplayOptions{Timeout: 10 * time.Second, ReadyTimeout: 10 * time.Second})
	if err != nil {
		t.Fatalf("second-mail ReplayHTTP: %v", err)
	}
	if twice.Passed != 1 || twice.Cases != 2 || len(twice.Failed) != 1 {
		t.Fatalf("two-mail HTTP replay = %+v", twice)
	}
	if !strings.Contains(twice.Failed[0], "capture-0000000002") || !strings.Contains(twice.Failed[0], "effects") {
		t.Fatalf("failure = %q, want the signup case's effects", twice.Failed[0])
	}
}

func TestRecordRefusesFailedDatabaseDumpWhileRecording(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("database effect commands use sh")
	}
	work := t.TempDir()
	t.Chdir(work)
	t.Setenv("APP_EFFECTS_HELPER", "noop")
	command, args := effectsHelperCommand()
	dump := "exit 3"
	config := testEffectsFromArgs(t, nil, nil, nil, &dump)
	_, err := Record(Options{Repo: work, Command: command, Args: args, Effects: config})
	if err == nil || !strings.Contains(err.Error(), "--db-dump failed while recording") {
		t.Fatalf("Record error = %v, want the failed dump refused", err)
	}
	if _, statErr := os.Stat(ConfigPath(work)); !os.IsNotExist(statErr) {
		t.Fatalf("refused recording wrote a config: %v", statErr)
	}
}

func TestReplayEffectsDatabaseDumpFailureIsReported(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("database effect commands use sh")
	}
	work := t.TempDir()
	t.Chdir(work)
	t.Setenv("APP_EFFECTS_HELPER", "noop")
	command, args := effectsHelperCommand()
	dump := "printf 'ok\n'"
	config := testEffectsFromArgs(t, nil, nil, nil, &dump)
	res, err := Record(Options{Repo: work, Command: command, Args: args, Effects: config})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	same, err := Replay(Options{Repo: work, Command: command, Args: args})
	if err != nil || same.Passed != same.Cases {
		t.Fatalf("healthy dump replay = %+v, %v", same, err)
	}

	// An older or hand-edited recording can hold a failed dump whose text matches the failing
	// command. Matching text is not a comparison of the database state.
	cfg, err := LoadConfig(work)
	if err != nil {
		t.Fatal(err)
	}
	bad := "exit 3"
	if err := cfg.SetEffectSettings(&effects.EffectsConfig{DBDump: &bad}); err != nil {
		t.Fatal(err)
	}
	raw, err := configBytes(*cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ConfigPath(work), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(effectFilePath(res.Dir, "no arguments"),
		[]byte("db\n(db dump failed: exit status: 3)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	failed, err := Replay(Options{Repo: work, Command: command, Args: args})
	if err != nil {
		t.Fatalf("failing dump Replay: %v", err)
	}
	if failed.Passed != 0 || len(failed.Failed) != failed.Cases {
		t.Fatalf("failed dump replay = %+v", failed)
	}
	for _, failure := range failed.Failed {
		if !strings.Contains(failure, "db dump failed: exit status: 3") ||
			!strings.Contains(failure, "the database state was not compared") {
			t.Fatalf("failure = %q, want the database state not compared", failure)
		}
	}
	report, err := os.ReadFile(filepath.Join(failed.Dir, ReportFile))
	if err != nil || !strings.Contains(string(report), "the database state was not compared") {
		t.Fatalf("report = %q, %v", report, err)
	}
	asJSON, err := json.Marshal(failed)
	if err != nil || !strings.Contains(string(asJSON), "the database state was not compared") {
		t.Fatalf("JSON outcome = %s, %v", asJSON, err)
	}
}

func TestRestoreHeldPreservesPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not map Unix permission bits")
	}
	cwd := t.TempDir()
	full := filepath.Join(cwd, "data", "app.db")
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("before"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(full, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full+"-wal", []byte("wal-before"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(full+"-wal", 0o640); err != nil {
		t.Fatal(err)
	}
	held := holdOne(cwd, "data/app.db")
	if !held.HasFile || !held.HasWAL {
		t.Fatalf("held dump = %#v", held)
	}

	// Simulate a case that rewrites both files and relaxes their permissions.
	if err := os.WriteFile(full, []byte("after"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(full, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full+"-wal", []byte("wal-after"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := restoreHeld(cwd, held); err != nil {
		t.Fatalf("restoreHeld: %v", err)
	}
	if got, err := os.ReadFile(full); err != nil || string(got) != "before" {
		t.Fatalf("restored database = %q, %v", got, err)
	}
	if got, err := os.ReadFile(full + "-wal"); err != nil || string(got) != "wal-before" {
		t.Fatalf("restored WAL = %q, %v", got, err)
	}
	for path, want := range map[string]os.FileMode{full: 0o600, full + "-wal": 0o640} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Fatalf("%s mode = %o, want %o", filepath.Base(path), got, want)
		}
	}
}

func TestWithProbeIsInvocationOnly(t *testing.T) {
	config := &effects.EffectsConfig{DBDump: new(string), Dumped: []string{"data/app.db"}}
	probing := withProbe(config)
	if !probing.ProbeDump || config.ProbeDump || probing == config {
		t.Fatalf("withProbe = %#v, original = %#v", probing, config)
	}
}
