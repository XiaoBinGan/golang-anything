package obligations

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const goodBindings = `
[[bind]]
obligation = "flag:src/cli.ts#serve/--port"
cases = ["cli:serve-port", "http:start", "cli:serve-port"]
reason = "the port is read from a config file"

[[bind]]
obligation = "export:src/a.go#Run"
cases = ["unit:run"]
reason = "the rule does not follow this dispatch"
`

func TestReadBindingsBindsSortedUniqueCases(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "rust"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, BindingsFile), []byte(goodBindings), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ReadBindings(repo,
		[]string{"flag:src/cli.ts#serve/--port", "export:src/a.go#Run"},
		[]string{"cli:serve-port", "http:start", "unit:run"},
		nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"flag:src/cli.ts#serve/--port": {"cli:serve-port", "http:start"},
		"export:src/a.go#Run":          {"unit:run"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("bindings=%v want=%v", got, want)
	}
}

func TestReadBindingsMissingFileDeclaresNothing(t *testing.T) {
	got, err := ReadBindings(t.TempDir(), []string{"a"}, []string{"cli:one"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("missing file gave %#v", got)
	}
}

func bindingsFault(t *testing.T, text string) string {
	t.Helper()
	ids := []string{"a", "b"}
	refs := []string{"cli:one", "cli:two", "cli:skipped"}
	skipped := []string{"cli:skipped"}
	got, err := parseBindings(text, ids, refs, skipped)
	if err == nil {
		t.Fatalf("bindings unexpectedly accepted: %#v", got)
	}
	if !strings.HasPrefix(err.Error(), "invalid "+BindingsFile+":") {
		t.Fatalf("unexpected error shape: %q", err)
	}
	return err.Error()
}

func TestBindingsReportEveryFaultAtOnce(t *testing.T) {
	err := bindingsFault(t, `[[bind]]
obligation = "zzz"
cases = ["cli:nope"]
reason = ""
extra = 1

[[bind]]
obligation = "a"
cases = []
`)
	for _, needle := range []string{
		"#1: obligation `zzz` is not in the ledger",
		"#1: case `cli:nope` does not exist",
		"#1: `reason` is missing or empty",
		"#1: unknown key `extra`",
		"#2: `cases` is empty",
		"#2: `reason` is missing or empty",
	} {
		if !strings.Contains(err, needle) {
			t.Errorf("%q not in %s", needle, err)
		}
	}
}

func TestBindingsRefuseMissingKeysBadTablesAndDuplicates(t *testing.T) {
	cases := []struct {
		name   string
		text   string
		needle string
	}{
		{
			name:   "missing obligation",
			text:   "[[bind]]\ncases = [\"cli:one\"]\nreason = \"r\"\n",
			needle: "`obligation` is missing or empty",
		},
		{
			name:   "obligation surrounds spaces",
			text:   "[[bind]]\nobligation = \" a \"\ncases = [\"cli:one\"]\nreason = \"r\"\n",
			needle: "obligation ` a ` is not in the ledger",
		},
		{
			name:   "missing cases",
			text:   "[[bind]]\nobligation = \"a\"\nreason = \"r\"\n",
			needle: "`cases` must be a non-empty array of case references",
		},
		{
			name:   "unknown table",
			text:   "[other]\nx = 1\n",
			needle: "unknown key `other`",
		},
		{
			name:   "bind is a scalar",
			text:   "bind = 3\n",
			needle: "`bind` must be written as `[[bind]]` tables",
		},
		{
			name: "duplicate obligation",
			text: "[[bind]]\nobligation = \"a\"\ncases = [\"cli:one\"]\nreason = \"r\"\n" +
				"[[bind]]\nobligation = \"a\"\ncases = [\"cli:two\"]\nreason = \"r\"\n",
			needle: "#2: obligation `a` is bound twice",
		},
		{
			name:   "case is not a string",
			text:   "[[bind]]\nobligation = \"a\"\ncases = [1]\nreason = \"r\"\n",
			needle: "`cases` holds something that is not a string",
		},
		{
			name:   "skipped case",
			text:   "[[bind]]\nobligation = \"a\"\ncases = [\"cli:skipped\"]\nreason = \"r\"\n",
			needle: "`cli:skipped` is skipped",
		},
		{
			name:   "malformed TOML",
			text:   "not toml [",
			needle: "invalid " + BindingsFile + ":",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := bindingsFault(t, tc.text); !strings.Contains(err, tc.needle) {
				t.Fatalf("%q not in %s", tc.needle, err)
			}
		})
	}
}

func TestBindingsAcceptEmptyFileAndDuplicateCaseSpelling(t *testing.T) {
	got, err := parseBindings("", []string{"a"}, []string{"cli:one"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("empty file bound %v", got)
	}
	got, err = parseBindings(`[[bind]]
obligation = "a"
cases = ["cli:one", "cli:one"]
reason = "r"
`, []string{"a"}, []string{"cli:one"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got["a"]) != 1 || !got["a"]["cli:one"] {
		t.Fatalf("bound=%v", got)
	}
}

func TestBindingsFollowTheRepositoryLinkGuard(t *testing.T) {
	repo := t.TempDir()
	outside := t.TempDir()
	victim := filepath.Join(outside, "bindings.toml")
	if err := os.WriteFile(victim, []byte(goodBindings), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "rust"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(repo, BindingsFile)
	if err := os.Symlink(victim, target); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	_, err := ReadBindings(repo, []string{"a"}, []string{"cli:one"}, nil)
	if err == nil || !strings.Contains(err.Error(), "is not opened: a link that leaves the repository") {
		t.Fatalf("err=%v", err)
	}
}
