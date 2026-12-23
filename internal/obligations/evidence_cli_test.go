package obligations

import (
	"reflect"
	"strings"
	"testing"
)

func evidenceCLITestWords(words ...string) []string {
	return append([]string(nil), words...)
}

func evidenceCLITestObligation(id, name, site string, detail *string) Obligation {
	return Obligation{ID: id, Name: name, Site: site, Detail: detail}
}

func evidenceCLITestText(s string) *string { return &s }

func evidenceCLITestFlag(id, name string, detail *string) Obligation {
	o := evidenceCLITestObligation(id, name, "cli.ts:1", detail)
	o.Family = FamilyFlag
	return o
}

func evidenceCLITestCommand(id, name string, detail *string) evidenceCLICommand {
	o := evidenceCLITestObligation(id, name, "a:1", detail)
	o.Family = FamilyCommand
	return evidenceCLICommand{ID: o.ID, File: evidenceCLIFileOf(o), Name: o.Name, Variants: evidenceCLIVariants(o)}
}

func evidenceCLITestDeclared(scope *string, file string, tokens ...string) evidenceCLIDeclared {
	return evidenceCLIDeclared{Scope: scope, File: file, Tokens: tokens}
}

func evidenceCLITestRead(commands []evidenceCLICommand, flags []evidenceCLIDeclared, args ...string) string {
	return evidenceCLIReadCase(commands, flags, evidenceRecordedStatus{kind: evidenceStatusCode, code: 0}, args, evidenceCLIWinOf(commands, args))
}

func evidenceCLITestRegistry() ([]evidenceCLICommand, []evidenceCLIDeclared) {
	serve := "serve"
	dbmigrate := "db migrate"
	return []evidenceCLICommand{
			evidenceCLITestCommand("command:a#serve", "serve", nil),
			evidenceCLITestCommand("command:a#db", "db", nil),
			evidenceCLITestCommand("command:a#db migrate", "db migrate", nil),
		}, []evidenceCLIDeclared{
			evidenceCLITestDeclared(nil, "a", "--verbose", "-v"),
			evidenceCLITestDeclared(&serve, "a", "--port", "-p"),
			evidenceCLITestDeclared(&serve, "a", "--host"),
			evidenceCLITestDeclared(&dbmigrate, "a", "--steps"),
		}
}

func TestEvidenceCLIScopeAndName(t *testing.T) {
	o := evidenceCLITestFlag("flag:cli.ts#serve/--port", "--port", evidenceCLITestText("-p <number>"))
	if scope, has, name := evidenceCLIScopeAndName(o); !has || scope != "serve" || name != "--port" {
		t.Fatalf("got (%q, %v, %q)", scope, has, name)
	}
	o = evidenceCLITestFlag("flag:cli.ts#db migrate/--steps~2", "--steps", nil)
	if scope, has, name := evidenceCLIScopeAndName(o); !has || scope != "db migrate" || name != "--steps" {
		t.Fatalf("got (%q, %v, %q)", scope, has, name)
	}
	o = evidenceCLITestFlag("flag:cli.ts#--verbose", "--verbose", evidenceCLITestText("-v"))
	if scope, has, name := evidenceCLIScopeAndName(o); has || name != "--verbose" {
		t.Fatalf("got (%q, %v, %q)", scope, has, name)
	}
}

func TestEvidenceCLITokensAndAliases(t *testing.T) {
	o := evidenceCLITestFlag("flag:a#--port", "--port", evidenceCLITestText("-p <number>"))
	if got := evidenceCLITokens(o); !reflect.DeepEqual(got, []string{"--port", "-p"}) {
		t.Fatalf("tokens: %#v", got)
	}
	o = evidenceCLITestFlag("flag:a#--debug", "--debug", evidenceCLITestText("--no-debug, -d"))
	if got := evidenceCLITokens(o); !reflect.DeepEqual(got, []string{"--debug", "--no-debug", "-d"}) {
		t.Fatalf("tokens: %#v", got)
	}
	o = evidenceCLITestObligation("command:a#serve", "serve", "a:1", evidenceCLITestText("<dir>; alias s, t; default command"))
	if got := evidenceCLIAliases(o); !reflect.DeepEqual(got, []string{"s", "t"}) {
		t.Fatalf("aliases: %#v", got)
	}
	o.Detail = evidenceCLITestText("aliases: a, b")
	if got := evidenceCLIAliases(o); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("aliases: %#v", got)
	}
	if got := evidenceCLIVariants(o); !reflect.DeepEqual(got, [][]string{{"serve"}, {"a"}, {"b"}}) {
		t.Fatalf("variants: %#v", got)
	}
	o = evidenceCLITestObligation("command:a#db migrate", "db migrate", "a:1", evidenceCLITestText("alias m"))
	if got := evidenceCLIVariants(o); !reflect.DeepEqual(got, [][]string{{"db", "migrate"}, {"db", "m"}}) {
		t.Fatalf("variants: %#v", got)
	}
}

func TestEvidenceCLIWinAndStartsOption(t *testing.T) {
	commands, _ := evidenceCLITestRegistry()
	if got := evidenceCLIWinOf(commands, evidenceCLITestWords("db", "migrate", "x")); got.Kind != evidenceCLIWinOne || got.Command != 2 || got.After != 2 {
		t.Fatalf("window: %+v", got)
	}
	if got := evidenceCLIWinOf(commands, evidenceCLITestWords("db", "other")); got.Kind != evidenceCLIWinOne || got.Command != 1 || got.After != 1 {
		t.Fatalf("window: %+v", got)
	}
	dup := append(append([]evidenceCLICommand(nil), commands...), evidenceCLITestCommand("command:b#db", "db", nil))
	if got := evidenceCLIWinOf(dup, evidenceCLITestWords("db", "migrate")); got.Kind != evidenceCLIWinOne {
		t.Fatalf("longest command should win: %+v", got)
	}
	if got := evidenceCLIWinOf(dup, evidenceCLITestWords("db")); got.Kind != evidenceCLIWinMany || !reflect.DeepEqual(got.All, []int{1, 3}) || got.After != 1 {
		t.Fatalf("ambiguous window: %+v", got)
	}
	for _, args := range [][]string{{"--config", "serve"}, {"-vc", "serve"}} {
		if !evidenceCLIStartsWithOption(args) {
			t.Fatalf("%v should start with an option", args)
		}
	}
	for _, args := range [][]string{{"-", "serve"}, {"serve", "--config"}, {}} {
		if evidenceCLIStartsWithOption(args) {
			t.Fatalf("%v should not start with an option", args)
		}
	}
}

func TestEvidenceCLICaseReadOnlyWithDeclaredOptions(t *testing.T) {
	commands, flags := evidenceCLITestRegistry()
	for _, args := range [][]string{
		{"serve", "-p", "1", "--verbose"},
		{"serve", "--port=1", "--host", "h"},
		{"serve", "-v"},
		{"serve", "--", "--anything", "-fh"},
	} {
		if why := evidenceCLITestRead(commands, flags, args...); why != "" {
			t.Fatalf("%v was not read: %s", args, why)
		}
	}
	for _, args := range [][]string{{"-v", "serve"}, {"--config", "serve"}} {
		if why := evidenceCLITestRead(commands, flags, args...); why != "it puts an option before the command" {
			t.Fatalf("%v: %q", args, why)
		}
	}
	for _, args := range [][]string{
		{"serve", "-pv"}, {"serve", "--por"}, {"serve", "--vers"}, {"serve", "--nope"},
		{"serve", "--host", "-h"}, {"serve", "--port", "-5"}, {"serve", "-p=1"},
	} {
		why := evidenceCLITestRead(commands, flags, args...)
		if !strings.Contains(why, "is not a declared option") && !strings.Contains(why, "help or version") {
			t.Fatalf("%v: %q", args, why)
		}
	}
	for _, args := range [][]string{{"db", "--port", "1"}, {"serve", "--steps", "1"}} {
		if why := evidenceCLITestRead(commands, flags, args...); why == "" {
			t.Fatalf("%v should not be read", args)
		}
	}
}

func TestEvidenceCLIInformationalNeverReads(t *testing.T) {
	commands, flags := evidenceCLITestRegistry()
	flags = append(flags,
		evidenceCLITestDeclared(nil, "a", "--version", "-V"),
		evidenceCLITestDeclared(nil, "a", "--help", "-h"),
	)
	for _, args := range [][]string{
		{"serve", "--help"}, {"serve", "-h"}, {"serve", "--version"}, {"serve", "-V"},
		{"serve", "--version=1"}, {"serve", "--help=x"},
	} {
		if why := evidenceCLITestRead(commands, flags, args...); !strings.Contains(why, "help or version") {
			t.Fatalf("%v: %q", args, why)
		}
	}
	if why := evidenceCLITestRead(commands, flags, "serve", "--", "--help"); why != "" {
		t.Fatalf("after the separator: %s", why)
	}
	flags = append(flags, evidenceCLITestDeclared(nil, "a", "--helpful"))
	if why := evidenceCLITestRead(commands, flags, "serve", "--helpful"); why != "" {
		t.Fatalf("declared ordinary flag: %s", why)
	}
}

func TestEvidenceCLICommandsAndSubcommands(t *testing.T) {
	commands, flags := evidenceCLITestRegistry()
	if why := evidenceCLITestRead(commands, flags, "help", "serve"); !strings.Contains(why, "`help` is not a declared command") {
		t.Fatalf("got %q", why)
	}
	if why := evidenceCLITestRead(commands, flags); !strings.Contains(why, "no arguments") {
		t.Fatalf("got %q", why)
	}
	if why := evidenceCLITestRead(commands, flags, "db", "help"); !strings.Contains(why, "not a declared subcommand of `db`") {
		t.Fatalf("got %q", why)
	}
	if why := evidenceCLITestRead(commands, flags, "db", "migrate", "--steps", "2"); why != "" {
		t.Fatalf("got %q", why)
	}
	for _, args := range [][]string{{"db"}, {"db", "--verbose"}, {"db", "--", "migrate"}} {
		if why := evidenceCLITestRead(commands, flags, args...); why != "`db` is given no subcommand" {
			t.Fatalf("%v: %q", args, why)
		}
	}
	for _, args := range [][]string{{"serve", "-"}, {"serve", "dir"}} {
		if why := evidenceCLITestRead(commands, flags, args...); why != "" {
			t.Fatalf("%v: %q", args, why)
		}
	}
}

func TestEvidenceCLIOnlyZeroExitReads(t *testing.T) {
	commands, flags := evidenceCLITestRegistry()
	args := evidenceCLITestWords("serve", "--port", "1")
	window := evidenceCLIWinOf(commands, args)
	for _, test := range []struct {
		status evidenceRecordedStatus
		want   string
	}{
		{evidenceRecordedStatus{kind: evidenceStatusCode, code: 0}, ""},
		{evidenceRecordedStatus{kind: evidenceStatusCode, code: 1}, "it records exit code 1"},
		{evidenceRecordedStatus{kind: evidenceStatusCode, code: 2}, "it records exit code 2"},
		{evidenceRecordedStatus{kind: evidenceStatusFailed}, "it records a failed run"},
		{evidenceRecordedStatus{kind: evidenceStatusInterrupted}, "it records an interrupted run"},
		{evidenceRecordedStatus{kind: evidenceStatusSkipped}, "it is skipped"},
	} {
		if got := evidenceCLIReadCase(commands, flags, test.status, args, window); got != test.want {
			t.Fatalf("%+v: got %q want %q", test.status, got, test.want)
		}
	}
}

func TestEvidenceCLIScopeAndNoCommands(t *testing.T) {
	serve := "serve"
	scoped := []evidenceCLIDeclared{evidenceCLITestDeclared(&serve, "a", "--port")}
	if why := evidenceCLITestRead(nil, scoped, "--port", "1"); why == "" {
		t.Fatal("a scoped flag without a command was read")
	}
	if why := evidenceCLITestRead(nil, nil, "--port", "1"); why == "" {
		t.Fatal("an undeclared option was read")
	}
	global := []evidenceCLIDeclared{evidenceCLITestDeclared(nil, "a", "--port")}
	if why := evidenceCLITestRead(nil, global, "--port", "1"); why != "" {
		t.Fatalf("global flag: %s", why)
	}
	if why := evidenceCLITestRead(nil, nil); why != "" {
		t.Fatalf("free words: %s", why)
	}
	if why := evidenceCLITestRead(nil, nil, "--nope"); why == "" {
		t.Fatal("undeclared option with no commands was read")
	}
}

func TestEvidenceCLIRemainderSwallowsLaterOptions(t *testing.T) {
	commands, flags := evidenceCLITestRegistry()
	serve := "serve"
	flags = append(flags,
		evidenceCLIDeclared{Scope: &serve, File: "a", Tokens: []string{"--rest", "-r"}, RestOption: true},
		evidenceCLIDeclared{Scope: &serve, File: "a", Remainder: evidenceCLITestText("rest")},
	)
	for _, args := range [][]string{
		{"serve", "--rest", "x", "--verbose"},
		{"serve", "--rest", "--verbose"},
		{"serve", "--rest=x", "--port", "1"},
		{"serve", "-r", "x", "-v"},
		{"serve", "--port", "1", "--rest", "x", "--host", "h"},
	} {
		if why := evidenceCLITestRead(commands, flags, args...); !strings.Contains(why, "takes the rest of the line") {
			t.Fatalf("%v: %q", args, why)
		}
	}
	for _, args := range [][]string{
		{"serve", "--rest", "x", "y"},
		{"serve", "--rest"},
		{"serve", "--verbose", "--rest", "x"},
		{"serve", "--rest", "x", "--", "--verbose"},
		{"serve", "--port", "1"},
	} {
		if why := evidenceCLITestRead(commands, flags, args...); why != "" {
			t.Fatalf("%v: %q", args, why)
		}
	}
	globalFlags := []evidenceCLIDeclared{
		{File: "a", Tokens: []string{"--fast"}, Remainder: evidenceCLITestText("rest")},
	}
	if why := evidenceCLITestRead(nil, globalFlags, "build", "--fast"); !strings.Contains(why, "takes the rest of the line") {
		t.Fatalf("global positional: %q", why)
	}
	if why := evidenceCLITestRead(nil, globalFlags, "--fast", "build"); why != "" {
		t.Fatalf("option before word: %q", why)
	}
	restFlags := []evidenceCLIDeclared{
		{File: "a", Tokens: []string{"--rest"}, RestOption: true},
		{File: "a", Tokens: []string{"--fast"}},
	}
	if why := evidenceCLITestRead(nil, restFlags, "--rest", "x", "--fast"); !strings.Contains(why, "takes the rest of the line") {
		t.Fatalf("global rest option: %q", why)
	}
	if why := evidenceCLITestRead(nil, restFlags, "--fast", "--rest", "x"); why != "" {
		t.Fatalf("option before rest: %q", why)
	}
}

func evidenceCLITestLedger(obligations []Obligation) Ledger {
	return Ledger{
		Language:    LangTS,
		Obligations: obligations,
		Families: []FamilyReport{
			{Family: FamilyCommand, Completeness: Complete},
			{Family: FamilyFlag, Completeness: Complete},
			{Family: FamilyRoute, Completeness: Complete},
			{Family: FamilyEnv, Completeness: Complete},
			{Family: FamilyExport, Completeness: Complete},
			{Family: FamilyErrorPath, Completeness: Complete},
		},
	}
}

func TestEvidenceCLIIndexLoaderAndExplains(t *testing.T) {
	serve := evidenceCLITestObligation("command:a#serve", "serve", "a:1", evidenceCLITestText("alias s"))
	flag := evidenceCLITestFlag("flag:a#serve/--port", "--port", evidenceCLITestText("-p <number>"))
	ledger := evidenceCLITestLedger([]Obligation{serve, flag})
	cases := []evidenceRecordedCase{
		{Name: "ok", Args: []string{"serve", "-p", "1"}, Status: evidenceRecordedStatus{kind: evidenceStatusCode}},
		{Name: "bad", Args: []string{"serve", "--nope"}, Status: evidenceRecordedStatus{kind: evidenceStatusCode}},
		{Name: "skipped", Args: []string{"serve"}, Status: evidenceRecordedStatus{kind: evidenceStatusSkipped}},
	}
	index := newEvidenceCLIIndex(ledger, cases)
	if len(index.cases) != 2 || index.cases[0].Reference != "cli:ok" || index.cases[0].Unread != "" {
		t.Fatalf("prepared cases: %+v", index.cases)
	}
	if !strings.Contains(index.cases[1].Unread, "not a declared option") {
		t.Fatalf("bad case unread: %+v", index.cases[1])
	}
	if got := index.evidenceCLIReadCaseReferences(); !reflect.DeepEqual(got, []string{"cli:ok"}) {
		t.Fatalf("read refs: %#v", got)
	}
	if why := index.explains([]string{"s", "--port", "2"}); why != "" {
		t.Fatalf("explained via alias: %s", why)
	}
	if why := index.explains([]string{"serve", "--help"}); why == "" {
		t.Fatal("help line explained")
	}
	if why := index.explains([]string{"other"}); why == "" {
		t.Fatal("undeclared command explained")
	}
}

func TestEvidenceCLIIndexClosedAndNoCommandRule(t *testing.T) {
	ledger := evidenceCLITestLedger(nil)
	ledger.Families = nil
	index := newEvidenceCLIIndex(ledger, nil)
	if why := index.explains(evidenceCLITestWords("whatever")); why != "the ledger has no command family" {
		t.Fatalf("closed: %q", why)
	}
	ledger = evidenceCLITestLedger(nil)
	ledger.Families[0].Completeness = Partial
	index = newEvidenceCLIIndex(ledger, nil)
	if why := index.explains(evidenceCLITestWords("whatever")); why != "the command family is partial" {
		t.Fatalf("open: %q", why)
	}
	ledger = evidenceCLITestLedger(nil)
	ledger.Unresolved = []Unresolved{{Family: FamilyFlag, Site: "a.ts:7", Reason: "dynamic option"}}
	index = newEvidenceCLIIndex(ledger, nil)
	if why := index.explains(evidenceCLITestWords("whatever")); why != "a flag site is not read (`a.ts:7`)" {
		t.Fatalf("unresolved: %q", why)
	}

	ledger = evidenceCLITestLedger([]Obligation{
		evidenceCLITestFlag("flag:a#--verbose", "--verbose", nil),
	})
	index = newEvidenceCLIIndex(ledger, nil)
	if why := index.explains(evidenceCLITestWords("whatever")); why != "the registry lists no command and the line names no declared option" {
		t.Fatalf("free words: %q", why)
	}
	if why := index.explains(evidenceCLITestWords("whatever", "--verbose")); why != "" {
		t.Fatalf("declared option: %q", why)
	}
}
