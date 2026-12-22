package app

import (
	"os"
	"reflect"
	"runtime"
	"testing"
)

func TestShellQuoteLeavesPlainWordsAndQuotesTheRest(t *testing.T) {
	for _, plain := range []string{
		"cargo",
		"./target/release/app",
		"a=b",
		"--flag",
		"user@host:1,2+3%",
		"--node-arg=--import=tsx",
		"Ⅷ",
	} {
		if got := ShellQuote(plain); got != plain {
			t.Errorf("ShellQuote(%q)=%q want unchanged", plain, got)
		}
	}
	for _, tc := range []struct{ in, want string }{
		{"", "''"},
		{"my app/bin", "'my app/bin'"},
		{"it's", `'it'\''s'`},
		{"$HOME", "'$HOME'"},
		{"*.rs", "'*.rs'"},
		{"a;b", "'a;b'"},
		{"$(x)", "'$(x)'"},
	} {
		if got := ShellQuote(tc.in); got != tc.want {
			t.Errorf("ShellQuote(%q)=%q want %q", tc.in, got, tc.want)
		}
	}
}

func TestNativeWindowsCLIWords(t *testing.T) {
	for _, tc := range []struct {
		word string
		kind hintWord
		want string
	}{
		{`C:\Users\me\AppData\Local\Temp\x-rs`, hintBarePath, `"C:\Users\me\AppData\Local\Temp\x-rs"`},
		{"rust/slug-rs", hintBarePath, "rust/slug-rs"},
		{`C:\Users\First Last\My Projects\rust\slug-rs`, hintBarePath, `"C:\Users\First Last\My Projects\rust\slug-rs"`},
		{`C:\pay$\x`, hintBarePath, `C:\pay$"\x"`},
		{`C:\100%\x`, hintBarePath, `"C:\100%\x"`},
		{`C:\it's $tax\x`, hintBarePath, `C:\it"'s "$"tax\x"`},
		{`C:\ notes$team`, hintBarePath, `C:"\ notes"$"team"`},
		{`\ notes$team`, hintBarePath, `\."\ notes"$"team"`},
		{"$math.ts", hintArgument, `$"math.ts"`},
		{" math$team.ts", hintArgument, `' math$team.ts'`},
		{`C:\my dir\`, hintBarePath, `"C:\my dir\."`},
		{`C:\it's here\x`, hintBarePath, `"C:\it's here\x"`},
	} {
		if got := cliWord(tc.word, true, tc.kind); got != tc.want {
			t.Errorf("cliWord(%q, true, %d)=%q want %q", tc.word, tc.kind, got, tc.want)
		}
	}

	for _, tc := range []struct{ word, want string }{
		{`C:\Projects\demo`, `'C:\Projects\demo'`},
		{`\\server\share`, `'\\server\share'`},
	} {
		if got := cliWord(tc.word, false, hintBarePath); got != tc.want {
			t.Errorf("POSIX cliWord(%q)=%q want %q", tc.word, got, tc.want)
		}
	}

	for _, plain := range []string{"C:\\repo\\version`2", "C:\\repo\\“Beta”"} {
		if got := cliWord(plain, true, hintBarePath); got != plain {
			t.Errorf("bare Windows path %q became %q", plain, got)
		}
		if want := "'" + plain + "'"; cliWord(plain, true, hintQuotedPath) != want {
			t.Errorf("quoted Windows path %q: got %q want %q", plain, cliWord(plain, true, hintQuotedPath), want)
		}
	}
	for _, quoted := range []string{
		"C:\\my docs\\version`2",
		"C:\\docs&notes\\“Beta”",
		"C:\\$repo\\“Beta”",
	} {
		want := "'" + quoted + "'"
		if got := cliWord(quoted, true, hintQuotedPath); got != want {
			t.Errorf("cliWord(%q, true, quoted)=%q want %q", quoted, got, want)
		}
	}

	// PowerShell's literal spelling doubles typographic quotes and a straight quote.
	if got, want := powershellLiteral("it's ‘quoted’"), "'it''s '‘quoted'’'"; got != want {
		t.Errorf("powershellLiteral=%q want %q", got, want)
	}
}

func TestCLIPathAndRootHints(t *testing.T) {
	nativeWindows := runtime.GOOS == "windows" && os.Getenv("MSYSTEM") == ""
	if got := CLIPath("-my-api"); got != "./-my-api" {
		t.Errorf("CLIPath dash=%q", got)
	}
	got := CLIPath("-my api")
	if nativeWindows {
		if want := `"./-my api"`; got != want {
			t.Errorf("CLIPath dash on native Windows=%q want %q", got, want)
		}
	} else if want := "'./-my api'"; got != want {
		t.Errorf("CLIPath dash on POSIX=%q want %q", got, want)
	}

	root := "/home/me/my project/rust/x"
	wantArg := " " + ShellQuote(root)
	if nativeWindows {
		wantArg = `"/home/me/my project/rust/x"`
	}
	if got := CLIRootArg(root); got != wantArg {
		t.Errorf("CLIRootArg=%q want %q", got, wantArg)
	}
	if got := CLIRootArg("."); got != "" {
		t.Errorf("CLIRootArg(.)=%q want empty", got)
	}

	if got, want := CLIArg("--flag"), "--flag"; got != want {
		t.Errorf("CLIArg plain=%q want %q", got, want)
	}
	if got, want := CLIArg("two words"), "'two words'"; !nativeWindows && got != want {
		t.Errorf("CLIArg spaced=%q want %q", got, want)
	}

	// A pasted hint splits back into the same argument under either spelling.
	for _, windows := range []bool{false, true} {
		hint := "golang-anything record " + cliWord(root, windows, hintBarePath)
		got, err := SplitShadowCommand(hint)
		if err != nil {
			t.Fatalf("SplitShadowCommand(%q): %v", hint, err)
		}
		if want := []string{"golang-anything", "record", root}; !reflect.DeepEqual(got, want) {
			t.Errorf("split(%q)=%#v want %#v", hint, got, want)
		}
	}
}
