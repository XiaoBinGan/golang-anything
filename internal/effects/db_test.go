package effects

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func requireShell(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("these database commands use sh")
	}
}

func startEffects(t *testing.T, config *EffectsConfig) *Sinks {
	t.Helper()
	sinks, err := Start(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sinks.Close)
	return sinks
}

func TestDumpTextAndEffectMarkers(t *testing.T) {
	if got := DumpText([]byte("1 dave\r\n2 erin\r\n")); got != "1 dave\n2 erin\n" {
		t.Fatalf("DumpText CRLF = %q", got)
	}
	if got := DumpText([]byte("a\rb\r\n")); got != "a\rb\n" {
		t.Fatalf("DumpText changed a lone carriage return: %q", got)
	}
	// Rust's from_utf8_lossy replaces each invalid sequence separately, but
	// consumes an incomplete valid sequence at EOF as one replacement.
	for _, tc := range []struct{ raw, want string }{
		{string([]byte{0xff, 0xfe}), "\uFFFD\uFFFD"},
		{string([]byte{0xe2, 0x82}), "\uFFFD"},
		{string([]byte{0xe2, 0x28, 0xa1}), "\uFFFD(\uFFFD"},
		{string([]byte{0xf0, 0x80}), "\uFFFD\uFFFD"},
		{string([]byte{0xf0, 0x80, 0x80, 0x80}), strings.Repeat("\uFFFD", 4)},
		{string([]byte{0xed, 0xa0, 0x80}), strings.Repeat("\uFFFD", 3)},
		{string([]byte{0xf1, 0x80, 0x41}), "\uFFFDA"},
		{string([]byte{0x41, 0xe2, 0x82, 0xac, 0x42}), "A€B"},
	} {
		if got := DumpText([]byte(tc.raw)); got != tc.want {
			t.Fatalf("DumpText(% x) = %q, want %q", []byte(tc.raw), got, tc.want)
		}
	}
	effects := []byte("http GET sink\n\nbody\ndb\n1 dave\n")
	if !HasDump(effects) {
		t.Fatal("HasDump missed the db marker")
	}
	if HasDump([]byte("database\n1 dave\n")) {
		t.Fatal("HasDump matched a partial line")
	}
	if line, ok := DumpFailure([]byte("db\n(db dump failed: exit status: 3)\n")); !ok ||
		line != "(db dump failed: exit status: 3)" {
		t.Fatalf("DumpFailure = %q, %v", line, ok)
	}
	if _, ok := DumpFailure([]byte("db\n1 dave\n")); ok {
		t.Fatal("DumpFailure found a failure in a successful dump")
	}
	if !HasDump([]byte("db\r\n1 dave\r\n")) {
		t.Fatal("HasDump did not recognize CRLF effects")
	}
}

func TestDumpRunsInCaseFolderWithRepoScriptAndSinkEnv(t *testing.T) {
	requireShell(t)
	repo, work := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := "read -r value < data.txt\nprintf '%s|%s' \"$value\" \"$HOOK\"\n"
	if err := os.WriteFile(filepath.Join(repo, "scripts", "dump.sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "data.txt"), []byte("repo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "data.txt"), []byte("case"), 0o644); err != nil {
		t.Fatal(err)
	}
	config, err := FromArgs([]string{"http"}, []string{"HOOK=http-url"}, nil, ptr("sh scripts/dump.sh"))
	if err != nil {
		t.Fatal(err)
	}
	sinks := startEffects(t, config)
	env := map[string]string{}
	for _, pair := range sinks.Env() {
		env[pair.Name] = pair.Value
	}
	wantURL := fmt.Sprintf("http://127.0.0.1:%d", sinks.Port())
	dump := sinks.Dump(work, repo)
	if dump == nil || *dump != "case|"+wantURL {
		t.Fatalf("Dump = %#v, want %q", dump, "case|"+wantURL)
	}
	if env["HOOK"] != wantURL {
		t.Fatalf("dump did not receive the sink environment: %#v", env)
	}
	// Running the dump again sees the same case folder and does not depend on draining events.
	if again := sinks.Dump(work, repo); again == nil || *again != *dump {
		t.Fatalf("second Dump = %#v, want %q", again, *dump)
	}
}

func TestResetRunsInCaseFolderWithRepoScriptAndSinkEnv(t *testing.T) {
	requireShell(t)
	repo, work := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := "read -r value < data.txt\nprintf '%s|%s' \"$value\" \"$HOOK\" > reset.txt\n"
	if err := os.WriteFile(filepath.Join(repo, "scripts", "reset.sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "data.txt"), []byte("repo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "data.txt"), []byte("case"), 0o644); err != nil {
		t.Fatal(err)
	}
	config, err := FromArgs([]string{"http"}, []string{"HOOK=http-url"}, ptr("sh scripts/reset.sh"), nil)
	if err != nil {
		t.Fatal(err)
	}
	sinks := startEffects(t, config)
	url := fmt.Sprintf("http://127.0.0.1:%d", sinks.Port())
	if err := sinks.Reset(work, repo); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(work, "reset.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "case|"+url {
		t.Fatalf("reset output = %q, want %q", got, "case|"+url)
	}
	if _, err := os.Stat(filepath.Join(repo, "reset.txt")); !os.IsNotExist(err) {
		t.Fatalf("reset wrote in the repository instead of the case folder: %v", err)
	}
}

func TestResetReportsFailureStatusAndStderr(t *testing.T) {
	requireShell(t)
	command := "printf 'bad\\n' >&2; exit 3"
	config, err := FromArgs(nil, nil, ptr(command), nil)
	if err != nil {
		t.Fatal(err)
	}
	sinks := startEffects(t, config)
	err = sinks.Reset(t.TempDir(), t.TempDir())
	if err == nil {
		t.Fatal("Reset accepted a failing command")
	}
	for _, want := range []string{"--db-reset `" + command + "` failed", "exit status: 3", "bad"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("Reset error = %q, want %q", err, want)
		}
	}
	// No reset command is a no-op, not an error.
	none := startEffects(t, &EffectsConfig{})
	if err := none.Reset(t.TempDir(), t.TempDir()); err != nil {
		t.Fatalf("Reset with no command: %v", err)
	}
}

func TestDumpKeepsFailureTextAndTakePartsDrainsWithoutSuffix(t *testing.T) {
	requireShell(t)
	config, err := FromArgs([]string{"http"}, nil, nil,
		ptr("printf 'partial\\r\\n'; printf 'nope\\n' >&2; exit 4"))
	if err != nil {
		t.Fatal(err)
	}
	sinks, port := startHTTP(t, config)
	reply := sendRaw(t, port, "GET /events HTTP/1.1\r\nHost: localhost\r\n\r\n")
	if !strings.HasPrefix(reply, "HTTP/1.1 200 OK\r\n") {
		t.Fatalf("HTTP reply: %q", reply)
	}
	work, repo := t.TempDir(), t.TempDir()
	wantDump := "partial\n(db dump failed: exit status: 4)\n"
	dump := sinks.Dump(work, repo)
	if dump == nil || *dump != wantDump {
		t.Fatalf("Dump = %#v, want %q", dump, wantDump)
	}
	text, dumpAfterDrain := sinks.TakeParts(work, repo)
	if !strings.Contains(text, "http GET http://localhost/events") {
		t.Fatalf("Dump drained the recorded event: %q", text)
	}
	if dumpAfterDrain == nil || *dumpAfterDrain != wantDump {
		t.Fatalf("TakeParts dump = %#v, want %q", dumpAfterDrain, wantDump)
	}
	if failure, ok := DumpFailure([]byte("db\n" + *dumpAfterDrain)); !ok || failure != "(db dump failed: exit status: 4)" {
		t.Fatalf("recorded dump failure = %q, %v", failure, ok)
	}
	if text, _ := sinks.TakeParts(work, repo); text != "" {
		t.Fatalf("TakeParts drained events twice: %q", text)
	}
}

func TestTakeAppendsDatabaseSuffixOnlyForConfiguredDump(t *testing.T) {
	requireShell(t)
	config, err := FromArgs(nil, nil, nil, ptr("printf 'one\\r\\ntwo'"))
	if err != nil {
		t.Fatal(err)
	}
	sinks := startEffects(t, config)
	got := string(sinks.Take(t.TempDir(), t.TempDir()))
	if got != "db\none\ntwo" {
		t.Fatalf("Take = %q, want %q", got, "db\none\ntwo")
	}
	if got := string(sinks.Take(t.TempDir(), t.TempDir())); got != "db\none\ntwo" {
		t.Fatalf("a second Take lost the dump: %q", got)
	}

	emptyConfig, err := FromArgs(nil, nil, nil, ptr(""))
	if err != nil {
		t.Fatal(err)
	}
	empty := startEffects(t, emptyConfig)
	if got := string(empty.Take(t.TempDir(), t.TempDir())); got != "db\n" {
		t.Fatalf("Take with an empty dump = %q, want %q", got, "db\n")
	}

	resetOnly, err := FromArgs(nil, nil, ptr("true"), nil)
	if err != nil {
		t.Fatal(err)
	}
	withoutDump := startEffects(t, resetOnly)
	if got := string(withoutDump.Take(t.TempDir(), t.TempDir())); got != "" {
		t.Fatalf("reset-only Take added a database section: %q", got)
	}
	if dump := withoutDump.Dump(t.TempDir(), t.TempDir()); dump != nil {
		t.Fatalf("Dump without a command = %#v, want nil", dump)
	}
}

func TestTakeIncludesHTTPEventsBeforeDatabaseSuffix(t *testing.T) {
	requireShell(t)
	config, err := FromArgs([]string{"http"}, nil, nil, ptr("printf 'row\\n'"))
	if err != nil {
		t.Fatal(err)
	}
	sinks, port := startHTTP(t, config)
	reply := sendRaw(t, port, "POST /charge HTTP/1.1\r\nHost: localhost\r\nContent-Length: 2\r\n\r\n{}")
	if !strings.HasPrefix(reply, "HTTP/1.1 200 OK\r\n") {
		t.Fatalf("HTTP reply: %q", reply)
	}
	got := string(sinks.Take(t.TempDir(), t.TempDir()))
	want := "http POST http://localhost/charge\n\n{}\ndb\nrow\n"
	if !strings.HasPrefix(got, "http POST http://localhost/charge\n\n{}\n") || !strings.HasSuffix(got, "db\nrow\n") {
		t.Fatalf("Take = %q, want prefix + suffix %q", got, want)
	}
	if !HasDump([]byte(got)) {
		t.Fatalf("drained effects have no db marker: %q", got)
	}
}

func TestDatabaseCommandsAreBounded(t *testing.T) {
	requireShell(t)
	t.Setenv("RUST_ANYTHING_COMMAND_TIMEOUT", "0.15")
	work, repo := t.TempDir(), t.TempDir()

	reset, err := FromArgs(nil, nil, ptr("sleep 10"), nil)
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	err = startEffects(t, reset).Reset(work, repo)
	if err == nil || !strings.Contains(err.Error(), "still running after 0.15s") ||
		!strings.Contains(err.Error(), "was stopped") {
		t.Fatalf("Reset timeout = %v", err)
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("Reset timeout took %v", elapsed)
	}

	dumpConfig, err := FromArgs(nil, nil, nil, ptr("sleep 10"))
	if err != nil {
		t.Fatal(err)
	}
	started = time.Now()
	dump := startEffects(t, dumpConfig).Dump(work, repo)
	if dump == nil || !strings.HasPrefix(*dump, "(db dump failed: `") ||
		!strings.Contains(*dump, "still running after 0.15s") ||
		!strings.Contains(*dump, "was stopped") {
		t.Fatalf("Dump timeout = %#v", dump)
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("Dump timeout took %v", elapsed)
	}

	if MaxDump != 64<<20 {
		t.Fatalf("MaxDump = %d, want 64 MiB", MaxDump)
	}
	// Exercise the same whole-output bound at a small size so the boundary stays cheap to test.
	sinks := &Sinks{}
	if _, err := sinks.runShell("printf 123456789", work, repo, 8, true); err == nil ||
		!strings.Contains(err.Error(), "it printed more than") {
		t.Fatalf("bounded stdout = %v, want an oversized-output error", err)
	}
	if out, err := sinks.runShell("printf 12345678", work, repo, 8, true); err != nil ||
		string(out.stdout) != "12345678" {
		t.Fatalf("stdout at the bound = %q, %v", out.stdout, err)
	}
	// Reset and the normal dump tail keep the last MiB without rejecting a verbose command.
	if out, err := sinks.runShell("printf 12345678", work, repo, 0, false); err != nil ||
		string(out.stdout) != "12345678" {
		t.Fatalf("tail stdout = %q, %v", out.stdout, err)
	}
}

func TestProbeDumpCanReadBeforeAndAfterWithoutDraining(t *testing.T) {
	requireShell(t)
	config, err := FromArgs(nil, nil, nil, ptr("cat state.txt"))
	if err != nil {
		t.Fatal(err)
	}
	config.ProbeDump = true
	sinks := startEffects(t, config)
	work, repo := t.TempDir(), t.TempDir()
	state := filepath.Join(work, "state.txt")
	if err := os.WriteFile(state, []byte("before\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	earlier := sinks.Dump(work, repo)
	if earlier == nil || *earlier != "before\n" {
		t.Fatalf("probe before dump = %#v", earlier)
	}
	if err := os.WriteFile(state, []byte("after\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	later := sinks.Dump(work, repo)
	if later == nil || *later != "after\n" {
		t.Fatalf("probe after dump = %#v", later)
	}
	if text, final := sinks.TakeParts(work, repo); text != "" || final == nil || *final != "after\n" {
		t.Fatalf("probe TakeParts = %q, %#v", text, final)
	}
}

func TestProbeDumpFlagIsInvocationOnly(t *testing.T) {
	base, err := FromArgs(nil, nil, ptr("reset"), ptr("dump"))
	if err != nil {
		t.Fatal(err)
	}
	probe := base.clone()
	probe.ProbeDump = true
	raw, err := json.Marshal(&probe)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "probe_dump") || strings.Contains(string(raw), "probe") {
		t.Fatalf("probe_dump was serialized: %s", raw)
	}
	if !probe.Equal(*base) {
		t.Fatal("ProbeDump participated in saved-config equality")
	}
	// A probe pass never changes a saved non-probe config, including when its flag is set.
	merged := Merge(base, &probe)
	if merged == nil || merged.ProbeDump {
		t.Fatalf("given ProbeDump leaked into a saved config: %#v", merged)
	}
	// Running a saved probe config again keeps the invocation marker on the clone.
	kept := Merge(&probe, nil)
	if kept == nil || !kept.ProbeDump {
		t.Fatalf("saved ProbeDump was lost by Merge: %#v", kept)
	}
}
