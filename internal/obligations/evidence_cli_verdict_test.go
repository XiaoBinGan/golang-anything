package obligations

import (
	"reflect"
	"strings"
	"testing"
)

func evidenceCLIVerdictFlag(id, name string, detail *string) Obligation {
	return Obligation{ID: id, Family: FamilyFlag, Name: name, Site: "a:1", Detail: detail}
}

func evidenceCLIVerdictCommand(id, name, site string, detail *string) Obligation {
	o := evidenceCLITestObligation(id, name, site, detail)
	o.Family = FamilyCommand
	return o
}

func TestEvidenceCLICandidateLinesAndValueMarker(t *testing.T) {
	marker := func(detail string) (string, bool) {
		return evidenceCLIValueMarker(evidenceCLIVerdictFlag("flag:a#--port", "--port", evidenceCLITestText(detail)))
	}
	for detail, want := range map[string]string{
		"-p <number>": "number",
		"(number)":    "number",
		"--port <n>":  "n",
	} {
		if got, ok := marker(detail); !ok || got != want {
			t.Fatalf("marker of %q = %q, %v; want %q", detail, got, ok, want)
		}
	}
	for _, detail := range []string{"-p", "(boolean)", "(count)", "<>", ""} {
		if got, ok := marker(detail); ok {
			t.Fatalf("marker of %q = %q, want none", detail, got)
		}
	}

	command := evidenceCLIVerdictCommand("command:a#serve", "serve", "a:1", evidenceCLITestText("<dir>; alias s; [rest...]"))
	if got, want := evidenceCLICommandCandidate(command), `{"args":["serve","<dir>","[rest...]"]}`; got != want {
		t.Fatalf("command candidate = %s, want %s", got, want)
	}
	scoped := evidenceCLIVerdictFlag("flag:a#db migrate/--steps", "--steps", evidenceCLITestText("(number)"))
	if got, want := evidenceCLIFlagCandidate(scoped), `{"args":["db","migrate","--steps","<number>"]}`; got != want {
		t.Fatalf("scoped flag candidate = %s, want %s", got, want)
	}
	global := evidenceCLIVerdictFlag("flag:a#--verbose", "--verbose", evidenceCLITestText("-v"))
	if got, want := evidenceCLIFlagCandidate(global), `{"args":["--verbose"]}`; got != want {
		t.Fatalf("global flag candidate = %s, want %s", got, want)
	}
}

func TestEvidenceCLIFlagHit(t *testing.T) {
	tokens := []string{"--port", "-p"}
	for _, args := range [][]string{
		{"serve", "--port", "1"},
		{"serve", "--port=1"},
		{"-p", "1"},
	} {
		if got := evidenceCLIFlagHitOf(args, tokens); got != evidenceCLIFlagNamed {
			t.Fatalf("%v: hit = %v, want named", args, got)
		}
	}
	for _, args := range [][]string{
		{"serve", "--portal"},
		{"serve", "--", "--port"},
		{"serve", "-p1"},
	} {
		if got := evidenceCLIFlagHitOf(args, tokens); got != evidenceCLIFlagAbsent {
			t.Fatalf("%v: hit = %v, want absent", args, got)
		}
	}
	port := []string{"--port"}
	if got := evidenceCLIFlagHitOf([]string{"d", "--host", "--port"}, port); got != evidenceCLIFlagAfterOption {
		t.Fatalf("flag after option = %v, want after-option", got)
	}
	for _, args := range [][]string{
		{"--host", "h", "--port"},
		{"--host=h", "--port"},
		{"--host", "--port", "x", "--port"},
	} {
		if got := evidenceCLIFlagHitOf(args, port); got != evidenceCLIFlagNamed {
			t.Fatalf("%v: hit = %v, want named", args, got)
		}
	}
}

func evidenceCLIVerdictTestLedger(obligations []Obligation, cases []evidenceRecordedCase) evidenceCLIIndex {
	ledger := evidenceCLITestLedger(obligations)
	return newEvidenceCLIIndex(ledger, cases)
}

func TestEvidenceCLICommandVerdict(t *testing.T) {
	opts := evidenceCLITestText("-p <number>")
	serve := evidenceCLIVerdictCommand("command:a#serve", "serve", "a:1", evidenceCLITestText("alias s"))
	db := evidenceCLIVerdictCommand("command:a#db migrate", "db migrate", "a:1", nil)
	flags := []Obligation{
		evidenceCLIVerdictFlag("flag:a#--verbose", "--verbose", evidenceCLITestText("-v")),
		evidenceCLIVerdictFlag("flag:a#serve/--port", "--port", opts),
		evidenceCLIVerdictFlag("flag:a#db migrate/--steps", "--steps", nil),
	}
	ledger := append([]Obligation{serve, db}, flags...)
	index := evidenceCLIVerdictTestLedger(ledger, []evidenceRecordedCase{
		{Name: "ok1", Args: []string{"s", "--verbose"}},
		{Name: "ok2", Args: []string{"db", "migrate", "--steps", "1"}},
		{Name: "bad", Args: []string{"serve", "--nope"}},
		{Name: "optfirst", Args: []string{"-v", "serve"}},
	})
	if got := index.command(serve); !got.matched() || got.Rule != "cli-command" || !reflect.DeepEqual(got.Cases, []string{"cli:ok1"}) {
		t.Fatalf("serve verdict: %+v", got)
	}
	if got := index.command(db); !got.matched() || !reflect.DeepEqual(got.Cases, []string{"cli:ok2"}) {
		t.Fatalf("db migrate verdict: %+v", got)
	}
	missing := evidenceCLIVerdictCommand("command:a#missing", "missing", "a:1", nil)
	if got := index.command(missing); got.matched() || got.Note != "not a command the ledger lists" {
		t.Fatalf("missing verdict: %+v", got)
	}
	// A command with no read case naming it carries the unread cases instead.
	plain := evidenceCLIVerdictCommand("command:a#serve", "serve", "a:1", nil)
	flagsOnly := []Obligation{evidenceCLIVerdictFlag("flag:a#--verbose", "--verbose", evidenceCLITestText("-v"))}
	index = evidenceCLIVerdictTestLedger(append([]Obligation{plain}, flagsOnly...), []evidenceRecordedCase{
		{Name: "bad", Args: []string{"serve", "--nope"}},
		{Name: "optfirst", Args: []string{"-v", "serve"}},
	})
	got := index.command(plain)
	want := "cli:bad is not read: `--nope` is not a declared option; cli:optfirst is not read: it puts an option before the command: bind a case"
	if got.matched() || got.Note != want {
		t.Fatalf("unread note:\n got %q\nwant %q", got.Note, want)
	}
	// Without a case at all the note says so.
	index = evidenceCLIVerdictTestLedger(append([]Obligation{plain}, flagsOnly...), nil)
	if got := index.command(plain); got.Note != "no recorded case runs `serve`" {
		t.Fatalf("no case note: %q", got.Note)
	}
	// The same command name in two files is not told apart.
	dup := []Obligation{
		evidenceCLIVerdictCommand("command:a#serve", "serve", "a:1", nil),
		evidenceCLIVerdictCommand("command:b#serve", "serve", "b:1", nil),
		evidenceCLIVerdictFlag("flag:a#--verbose", "--verbose", nil),
	}
	index = evidenceCLIVerdictTestLedger(dup, []evidenceRecordedCase{{Name: "amb", Args: []string{"serve", "--verbose"}}})
	got = index.command(dup[0])
	if want := "cli:amb could run it or another command of the same name: bind a case"; got.matched() || got.Note != want {
		t.Fatalf("ambiguous note = %q, want %q", got.Note, want)
	}
}

func TestEvidenceCLIFlagVerdict(t *testing.T) {
	serve := evidenceCLIVerdictCommand("command:a#serve", "serve", "a:1", nil)
	migrate := evidenceCLIVerdictCommand("command:a#db migrate", "db migrate", "a:1", nil)
	host := evidenceCLIVerdictFlag("flag:a#serve/--host", "--host", nil)
	port := evidenceCLIVerdictFlag("flag:a#serve/--port", "--port", evidenceCLITestText("-p <number>"))
	steps := evidenceCLIVerdictFlag("flag:a#db migrate/--steps", "--steps", nil)
	verbose := evidenceCLIVerdictFlag("flag:a#--verbose", "--verbose", evidenceCLITestText("-v"))
	ledger := []Obligation{serve, migrate, host, port, steps, verbose}

	index := evidenceCLIVerdictTestLedger(ledger, []evidenceRecordedCase{
		{Name: "named", Args: []string{"serve", "-p", "1", "--host", "h"}},
		{Name: "after", Args: []string{"serve", "--host", "--port"}},
	})
	if got := index.flag(port); !got.matched() || got.Rule != "cli-flag" || !reflect.DeepEqual(got.Cases, []string{"cli:named"}) {
		t.Fatalf("port verdict: %+v", got)
	}
	if got := index.flag(steps); got.matched() || got.Note != "no recorded case passes `--steps` of `db migrate`" {
		t.Fatalf("steps verdict: %+v", got)
	}
	if got := index.flag(verbose); got.matched() || got.Note != "no recorded case passes `--verbose`" {
		t.Fatalf("verbose verdict: %+v", got)

	}
	// Only the after-option case when no read case passes it freely.
	index = evidenceCLIVerdictTestLedger([]Obligation{serve, host, port}, []evidenceRecordedCase{
		{Name: "after", Args: []string{"serve", "--host", "--port"}},
	})
	got := index.flag(port)
	want := "`--port` of `serve` appears only right after an option that may take it as a value (cli:after)"
	if got.matched() || got.Note != want {
		t.Fatalf("after-option note:\n got %q\nwant %q", got.Note, want)
	}
	if got := index.flag(host); !got.matched() {
		t.Fatalf("host should match the after case: %+v", got)
	}

	// An unread case that names the flag explains why it is not credited.
	index = evidenceCLIVerdictTestLedger([]Obligation{serve, port}, []evidenceRecordedCase{
		{Name: "bad", Args: []string{"serve", "--port", "--nope"}},
	})
	got = index.flag(port)
	want = "cli:bad is not read: `--nope` is not a declared option: bind a case"
	if got.matched() || got.Note != want {
		t.Fatalf("unread flag note:\n got %q\nwant %q", got.Note, want)
	}

	// An unread flag site removes every automatic binding.
	flagLedger := evidenceCLITestLedger([]Obligation{port})
	flagLedger.Unresolved = []Unresolved{
		{Family: FamilyFlag, Site: "a.ts:7", Reason: "dynamic option"},
		{Family: FamilyFlag, Site: "b.ts:9", Reason: "spread option"},
	}
	index = newEvidenceCLIIndex(flagLedger, nil)
	got = index.flag(port)
	want = "a flag declaration is not read (`a.ts:7`: dynamic option) (and 1 more): what an argument means on this command line is not known: bind a case"
	if got.Note != want {
		t.Fatalf("site note:\n got %q\nwant %q", got.Note, want)
	}

	// A positional, an informational spelling, an unspelled name, duplicates and a missing
	// command are each refused with their own reason.
	positional := evidenceCLIVerdictFlag("flag:a#<file>", "<file>", nil)
	if got := evidenceCLIVerdictTestLedger([]Obligation{positional}, nil).flag(positional); got.Note != "a positional argument is not linked automatically: bind a case" {
		t.Fatalf("positional note: %q", got.Note)
	}
	help := evidenceCLIVerdictFlag("flag:a#--help", "--help", nil)
	if got := evidenceCLIVerdictTestLedger([]Obligation{help}, nil).flag(help); got.Note != "help and version cases are not read: bind a case explicitly" {
		t.Fatalf("help note: %q", got.Note)
	}
	unspelled := evidenceCLIVerdictFlag("flag:a#verbose", "verbose", nil)
	if got := evidenceCLIVerdictTestLedger([]Obligation{unspelled}, nil).flag(unspelled); got.Note != "`verbose` has no spelling the rule can look for in the arguments" {
		t.Fatalf("unspelled note: %q", got.Note)
	}
	duplicate := []Obligation{
		evidenceCLIVerdictFlag("flag:a#--verbose", "--verbose", nil),
		evidenceCLIVerdictFlag("flag:b#--verbose", "--verbose", nil),
	}
	if got := evidenceCLIVerdictTestLedger(duplicate, nil).flag(duplicate[0]); got.Note != "2 obligations share this name; bind a case explicitly" {
		t.Fatalf("duplicate note: %q", got.Note)
	}
	orphan := evidenceCLIVerdictFlag("flag:a#other/--port", "--port", nil)
	if got := evidenceCLIVerdictTestLedger([]Obligation{orphan}, nil).flag(orphan); got.Note != "its command `other` is not one the ledger lists: bind a case" {
		t.Fatalf("orphan note: %q", got.Note)
	}
}

func TestEvidenceCLIFlagVerdictPythonSubcommandShadowsGlobal(t *testing.T) {
	global := evidenceCLIVerdictFlag("flag:a#--verbose", "--verbose", evidenceCLITestText("-v"))
	scoped := evidenceCLIVerdictFlag("flag:a#serve/--verbose", "--verbose", nil)
	ledger := evidenceCLITestLedger([]Obligation{
		evidenceCLIVerdictCommand("command:a#serve", "serve", "a:1", nil),
		global, scoped,
	})
	ledger.Language = LangPython
	index := newEvidenceCLIIndex(ledger, []evidenceRecordedCase{
		{Name: "shadowed", Args: []string{"serve", "--verbose"}},
	})
	if got := index.flag(global); got.matched() || got.Note != "no recorded case passes `--verbose`" {
		t.Fatalf("shadowed global verdict: %+v", got)
	}
	if got := index.flag(scoped); !got.matched() || !reflect.DeepEqual(got.Cases, []string{"cli:shadowed"}) {
		t.Fatalf("scoped verdict: %+v", got)
	}
}

func TestEvidenceCLIEnvVerdict(t *testing.T) {
	token := Obligation{ID: "env:a#TOKEN", Family: FamilyEnv, Name: "TOKEN", Site: "a:1"}
	index := evidenceCLIVerdictTestLedger([]Obligation{token}, []evidenceRecordedCase{
		{Name: "set", Args: []string{"run"}, EnvAdd: map[string]string{"TOKEN": "x"}},
		{Name: "empty", Args: []string{"run"}, EnvAdd: map[string]string{"TOKEN": "  "}},
		{Name: "unread", Args: []string{"--nope"}, EnvAdd: map[string]string{"TOKEN": "y"}},
	})
	got := index.env(token)
	if !got.matched() || got.Rule != "cli-env" || !reflect.DeepEqual(got.Cases, []string{"cli:set"}) {
		t.Fatalf("env verdict: %+v", got)
	}
	if got.Candidate != "" {
		t.Fatalf("matched env verdict has candidate: %q", got.Candidate)
	}
	other := Obligation{ID: "env:a#OTHER", Family: FamilyEnv, Name: "OTHER", Site: "a:1"}
	if got := index.env(other); got.Candidate != `{"args":[],"env":{"OTHER":"<value>"}}` {
		t.Fatalf("env candidate: %q", got.Candidate)
	}

	index = evidenceCLIVerdictTestLedger([]Obligation{token}, []evidenceRecordedCase{
		{Name: "empty", Args: []string{"run"}, EnvAdd: map[string]string{"TOKEN": " "}},
	})
	if got := index.env(token); got.matched() || got.Note != "`TOKEN` set to an empty value in cli:empty" {
		t.Fatalf("empty env verdict: %+v", got)
	}
	index = evidenceCLIVerdictTestLedger([]Obligation{token}, nil)
	if got := index.env(token); got.matched() || got.Note != "no recorded CLI case sets `TOKEN`" {
		t.Fatalf("missing env verdict: %+v", got)
	}
	index = evidenceCLIVerdictTestLedger([]Obligation{token}, []evidenceRecordedCase{
		{Name: "bad", Args: []string{"--nope"}, EnvAdd: map[string]string{"TOKEN": "y"}},
	})
	got = index.env(token)
	want := "cli:bad is not read: `--nope` is not a declared option: bind a case"
	if got.matched() || got.Note != want {
		t.Fatalf("unread env verdict:\n got %q\nwant %q", got.Note, want)
	}
	if !strings.Contains(got.Note, "cli:bad") {
		t.Fatalf("unread env note lacks case reference: %q", got.Note)
	}
}

func TestEvidenceCLIGainsBindsCommandAndFlagProbes(t *testing.T) {
	serve := evidenceCLIVerdictCommand("command:a#serve", "serve", "a:1", nil)
	port := evidenceCLIVerdictFlag("flag:a#serve/--port", "--port", evidenceCLITestText("-p <number>"))
	verbose := evidenceCLIVerdictFlag("flag:a#--verbose", "--verbose", evidenceCLITestText("-v"))
	ledger := evidenceCLITestLedger([]Obligation{serve, port, verbose})
	uncovered := map[string]bool{serve.ID: true, port.ID: true, verbose.ID: true}
	recorded := []evidenceRecordedCase{
		{Name: "rec", Args: []string{"serve", "--port", "1"}},
	}
	probes := []FallbackCLIProbe{
		{Name: "p1", Args: []string{"serve", "--verbose"}},
		{Name: "p2", Args: []string{"serve", "--port", "2"}},
		{Name: "bad", Args: []string{"serve", "--nope"}},
	}
	got := evidenceCLIGains(ledger, recorded, uncovered, probes)
	want := map[string][]string{
		"p1": {serve.ID, verbose.ID},
		"p2": {serve.ID, port.ID},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("CLI gains = %#v, want %#v", got, want)
	}
}
