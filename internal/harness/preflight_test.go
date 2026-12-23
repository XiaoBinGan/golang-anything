package harness

import (
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/recording"
)

func TestCheckCount(t *testing.T) {
	for _, test := range []struct {
		name    string
		opts    RecordOptions
		wantErr string
	}{
		{name: "zero with no inputs", opts: RecordOptions{}, wantErr: "`--count 0` records nothing"},
		{name: "zero with inputs", opts: RecordOptions{Inputs: "calls.jsonl"}},
		{name: "one without inputs", opts: RecordOptions{Count: 1}},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := CheckCount(test.opts)
			if test.wantErr == "" {
				if err != nil {
					t.Fatalf("CheckCount(%+v) = %v, want nil", test.opts, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("CheckCount(%+v) = %v, want error containing %q", test.opts, err, test.wantErr)
			}
		})
	}
}

func TestCheckNodeFlagsAcceptsTypeScriptAndNoFlags(t *testing.T) {
	withFlags := RecordOptions{Module: "m.ts", ResolveFrom: "node_modules", NodeArgs: []string{"--experimental"}}
	for _, manifest := range []Manifest{
		{Root: "/repo"},
		{Root: "/repo", Language: recording.LangTS},
	} {
		if err := CheckNodeFlags(withFlags, manifest); err != nil {
			t.Fatalf("CheckNodeFlags(%+v, %+v) = %v, want nil", withFlags, manifest, err)
		}
	}
	if err := CheckNodeFlags(RecordOptions{}, Manifest{Root: "/repo", Language: recording.LangGo}); err != nil {
		t.Fatalf("CheckNodeFlags with no Node flags = %v, want nil", err)
	}
}

func TestCheckNodeFlagsRejectsNodeFlagsOnOtherLanguages(t *testing.T) {
	flags := []struct {
		name string
		flag string
		opts RecordOptions
	}{
		{name: "module", flag: "--module", opts: RecordOptions{Module: "m.ts"}},
		{name: "node arg", flag: "--node-arg", opts: RecordOptions{NodeArgs: []string{"--experimental"}}},
		{name: "resolve from", flag: "--resolve-from", opts: RecordOptions{ResolveFrom: "node_modules"}},
	}
	languages := []struct {
		language recording.Language
		name     string
	}{
		{recording.LangPython, "Python"},
		{recording.LangC, "C"},
		{recording.LangGo, "Go"},
		{recording.LangRuby, "Ruby"},
		{recording.LangJava, "Java"},
		{recording.LangKotlin, "Kotlin"},
		{recording.LangPhp, "PHP"},
		{recording.LangCSharp, "C#"},
		{recording.LangPowerShell, "PowerShell"},
		{recording.LangSwift, "Swift"},
	}
	for _, lang := range languages {
		for _, flag := range flags {
			t.Run(lang.name+"/"+flag.name, func(t *testing.T) {
				err := CheckNodeFlags(flag.opts, Manifest{Root: "/repo", Language: lang.language})
				want := flag.flag + " is for TS/JS crates, and this crate is " + lang.name
				if err == nil || err.Error() != want {
					t.Fatalf("CheckNodeFlags = %v, want %q", err, want)
				}
			})
		}
	}
}

func TestCheckNodeFlagsReportsTheFirstFlag(t *testing.T) {
	opts := RecordOptions{Module: "m.ts", NodeArgs: []string{"--experimental"}, ResolveFrom: "node_modules"}
	err := CheckNodeFlags(opts, Manifest{Root: "/repo", Language: recording.LangC})
	want := "--module is for TS/JS crates, and this crate is C"
	if err == nil || err.Error() != want {
		t.Fatalf("CheckNodeFlags = %v, want %q", err, want)
	}
}
