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
