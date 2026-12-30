package effects

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWithRepoScriptsIsConservativeAboutInputsAndOutputs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the quotes and here-documents below follow sh")
	}
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "my scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"reset.py", "schema.sql", "RESET.PY", "snapshot.sql", "my scripts/reset.py"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	reset := "'" + filepath.Join(repo, "reset.py") + "'"
	schema := "'" + filepath.Join(repo, "schema.sql") + "'"
	spaced := "'" + filepath.Join(repo, "my scripts", "reset.py") + "'"
	upper := "'" + filepath.Join(repo, "RESET.PY") + "'"

	cases := []struct{ command, want string }{
		{"python reset.py", "python " + reset},
		{"python reset.py > snapshot.sql", "python " + reset + " > snapshot.sql"},
		{"python reset.py >> snapshot.sql", "python " + reset + " >> snapshot.sql"},
		{"python reset.py 2> snapshot.sql", "python " + reset + " 2> snapshot.sql"},
		{"python 'my scripts/reset.py'", "python " + spaced},
		{"python ./reset.py", "python '" + filepath.Join(repo, "reset.py") + "'"},
		{"python RESET.PY", "python " + upper},
		{"python missing.py", "python missing.py"},
		{"cat < schema.sql", "cat < " + schema},
		{"cat <<< schema.sql", "cat <<< schema.sql"},
		{"cat >schema.sql", "cat >schema.sql"},
		{"python reset.py # reset.py", "python " + reset + " # reset.py"},
		{"python reset.py; python reset.py", "python " + reset + "; python " + reset},
		{"python reset.py\npython reset.py", "python " + reset + "\npython " + reset},
		{"python \"reset.py\"", "python " + reset},
	}
	for _, tc := range cases {
		if got := withRepoScripts(tc.command, repo); got != tc.want {
			t.Errorf("withRepoScripts(%q) = %q, want %q", tc.command, got, tc.want)
		}
	}
}

func TestWithRepoScriptsLeavesHereDocumentsAndHereStringsAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("here-documents below follow sh")
	}
	repo := t.TempDir()
	for _, name := range []string{"reset.py", "schema.sql"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	reset := "'" + filepath.Join(repo, "reset.py") + "'"
	command := "python reset.py <<'EOF'\nreset.py\nschema.sql\nEOF\npython reset.py\n"
	want := "python " + reset + " <<'EOF'\nreset.py\nschema.sql\nEOF\npython " + reset + "\n"
	if got := withRepoScripts(command, repo); got != want {
		t.Fatalf("here-document command = %q, want %q", got, want)
	}
	tabs := "python reset.py <<-EOF\n\treset.py\n\tEOF\n"
	wantTabs := "python " + reset + " <<-EOF\n\treset.py\n\tEOF\n"
	if got := withRepoScripts(tabs, repo); got != wantTabs {
		t.Fatalf("tab-stripped here-document = %q, want %q", got, wantTabs)
	}
}

// The command parser follows upstream's small shell reader. These are its portable cases: no
// command is run, so the same expectations hold on every host for the sh and cmd spellings.
func TestShellWordsFollowUpstreamShAndCmdParsing(t *testing.T) {
	words := func(command string, unix bool) []string {
		out := []string{}
		for _, word := range shellWords(command, unix) {
			out = append(out, word.text)
		}
		return out
	}
	for _, tc := range []struct {
		command string
		unix    bool
		want    []string
	}{
		{"python3 \\\nreset.py", true, []string{"python3", "reset.py"}},
		{"python3 \\\n  reset.py", true, []string{"python3", "reset.py"}},
		{"echo '' x", true, []string{"echo", "", "x"}},
		{"python3 re\\\nset.py", true, []string{"python3", "reset.py"}},
		{"python3 \"re\\\nset.py\"", true, []string{"python3", "reset.py"}},
		{"(python3 reset.py)", true, []string{"python3", "reset.py"}},
		{"python3 '(x).py'", true, []string{"python3", "(x).py"}},
		{`echo "a\"b" "c\d"`, true, []string{"echo", `a"b`, `c\d`}},
		{`echo 'a\b'`, true, []string{"echo", `a\b`}},
		// cmd reads `(` at the start of a word as a block; elsewhere it is part of a name.
		{"if exist app.db (python reset.py)", false, []string{"if", "exist", "app.db", "python", "reset.py"}},
		{"(python reset.py)", false, []string{"python", "reset.py"}},
		{"python my(1).py", false, []string{"python", "my(1).py"}},
		{`python "a (1).py"`, false, []string{"python", "a (1).py"}},
		{"(echo ^(x^))", false, []string{"echo", "(x)"}},
		// A sh comment gives no words; cmd has no comments.
		{"# <<EOF\npython3 reset.py", true, []string{"python3", "reset.py"}},
		{"python3 reset.py # then <<EOF\necho ok", true, []string{"python3", "reset.py", "echo", "ok"}},
		{"echo a#b '#c' \"#d\"", true, []string{"echo", "a#b", "#c", "#d"}},
		{"echo # x", false, []string{"echo", "#", "x"}},
	} {
		if got := words(tc.command, tc.unix); strings.Join(got, "\x00") != strings.Join(tc.want, "\x00") {
			t.Errorf("shellWords(%q, unix=%v) = %q, want %q", tc.command, tc.unix, got, tc.want)
		}
	}
}

func TestWithRepoScriptsReadsRedirectsAndHereDocuments(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("these commands follow sh")
	}
	repo := t.TempDir()
	for _, name := range []string{"reset.py", "schema.sql", "snapshot.sql"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	at := func(name string) string { return "'" + filepath.Join(repo, name) + "'" }
	// A redirect needs no space; an input script after `<` is the repository's.
	if got, want := withRepoScripts("sqlite3 app.db<schema.sql", repo), "sqlite3 app.db<"+at("schema.sql"); got != want {
		t.Fatalf("no-space input redirect = %q, want %q", got, want)
	}
	// Outputs, descriptor redirects and here-strings name the case's own data.
	for _, command := range []string{
		"echo result> snapshot.sql", "echo result>snapshot.sql", "echo result>>snapshot.sql",
		"python3 check.py 2>&1 >snapshot.sql", "sqlite3 app.db <<< schema.sql",
	} {
		if got := withRepoScripts(command, repo); got != command {
			t.Fatalf("output or here-string rewritten: %q -> %q", command, got)
		}
	}
	heredoc := "cat <<EOF > notes.txt\nschema.sql\nEOF\npython3 reset.py"
	want := "cat <<EOF > notes.txt\nschema.sql\nEOF\npython3 " + at("reset.py")
	if got := withRepoScripts(heredoc, repo); got != want {
		t.Fatalf("here-document command = %q, want %q", got, want)
	}
	quoted := "cat <<'EOF'\nschema.sql\nEOF\npython3 reset.py"
	if got, want := withRepoScripts(quoted, repo), "cat <<'EOF'\nschema.sql\nEOF\npython3 "+at("reset.py"); got != want {
		t.Fatalf("quoted delimiter command = %q, want %q", got, want)
	}
}

func TestWithRepoScriptsQuotesARepositoryPathWithAnApostrophe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh single-quote escaping")
	}
	base := t.TempDir()
	repo := filepath.Join(base, "it's a repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "reset.py"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := withRepoScripts("python reset.py", repo)
	want := "python '" + strings.ReplaceAll(filepath.Join(repo, "reset.py"), "'", "'\\''") + "'"
	if got != want {
		t.Fatalf("quoted script path = %q, want %q", got, want)
	}
	// The rewritten command is one the shell can actually run.
	sinks := &Sinks{}
	if out, err := sinks.runShell("test -f "+got[len("python "):], t.TempDir(), repo, outputTail, false); err != nil || !out.ok {
		t.Fatalf("rewritten quoted command did not run: %+v, %v", out, err)
	}
}
