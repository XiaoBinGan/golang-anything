package langblank

import (
	"strings"
	"testing"
)

// upstreamBlank keeps every offset and line break while blanking only literal text. These
// controls come from rust-anything v6.3.0 src/lang/effects.rs: a string that closes too early
// makes an effect outside it visible, and a string that closes too late hides real effects.
func upstreamBlank(t *testing.T, lang Lang, code string) string {
	t.Helper()
	out := Blank(lang, code)
	if len(out) != len(code) {
		t.Fatalf("length = %d, want %d\ninput:  %q\noutput: %q", len(out), len(code), code, out)
	}
	if strings.Count(out, "\n") != strings.Count(code, "\n") {
		t.Fatalf("line breaks changed:\ninput:  %q\noutput: %q", code, out)
	}
	if again := Blank(lang, out); again != out {
		t.Fatalf("blanking is not idempotent:\nfirst:  %q\nsecond: %q", out, again)
	}
	return out
}

func TestBlankNestedJVMAndSwiftCommentsStayClosed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		lang   Lang
		code   string
		keep   string
		hidden []string
	}{
		{
			name:   "kotlin nested comment hides println",
			lang:   Kotlin,
			code:   "fun f(): Int { /* a /* b */ println(1) */ return 2 }\nreal()",
			keep:   "return 2",
			hidden: []string{"println(1)"},
		},
		{
			name: "kotlin after outer close keeps println",
			lang: Kotlin,
			code: "fun f(): Int { /* a /* b */ c */ println(1); return 2 }\nreal()",
			keep: "println(1)",
		},
		{
			name:   "swift nested comment hides print",
			lang:   Swift,
			code:   "func f() -> Int { /* a /* b */ print(1) */ return 2 }\nreal()",
			keep:   "return 2",
			hidden: []string{"print(1)"},
		},
		{
			name: "java first close ends the comment",
			lang: Java,
			code: "int f(){ /* a /* b */ System.out.println(1); */ return 2; }\nreal()",
			keep: "System.out.println(1)",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := upstreamBlank(t, tc.lang, tc.code)
			if !strings.Contains(out, tc.keep) {
				t.Fatalf("blanked code lost %q:\n%s", tc.keep, out)
			}
			for _, hidden := range tc.hidden {
				if strings.Contains(out, hidden) {
					t.Fatalf("code inside a nested comment stayed visible (%s):\n%s", hidden, out)
				}
			}
		})
	}
}

func TestBlankRawAndVerbatimStringsEndAtTheirOwnDelimiter(t *testing.T) {
	for _, tc := range []struct {
		name      string
		lang      Lang
		code      string
		visible   []string
		invisible []string
	}{
		{
			name:    "swift raw quote inside",
			lang:    Swift,
			code:    "func f() -> Int { let s = #\"He said \"hi\"#; print(s); return 2 }",
			visible: []string{"print(s)"},
		},
		{
			name:      "swift raw escaped delimiter closes",
			lang:      Swift,
			code:      "func f() -> Int { let s = #\"a\\\"#; print(s); return 2 }",
			visible:   []string{"print(s)"},
			invisible: []string{"a\\"},
		},
		{
			name:      "swift raw literal text is hidden",
			lang:      Swift,
			code:      "func f() -> Int { let s = #\"print(1) \"x\" \\(print(2))\"#; return s.count }",
			visible:   []string{"return s.count"},
			invisible: []string{"print(1)", "print(2)"},
		},
		{
			name:    "swift raw interpolation is code",
			lang:    Swift,
			code:    "func f() -> Int { let s = #\"a \\#(print(1)) b\"#; return s.count }",
			visible: []string{"print(1)"},
		},
		{
			name:    "go raw string ending in backslash does not escape its quote",
			lang:    Go,
			code:    "func f(s string) string {\n\tif strings.HasSuffix(s, `\\`) {\n\t\treturn os.Getenv(\"HOME\")\n\t}\n\treturn s\n}\nreal()",
			visible: []string{"os.Getenv", "real()"},
		},
		{
			name:    "csharp verbatim trailing backslash does not escape its close",
			lang:    Csharp,
			code:    "string F() { var p = @\"C:\\\"; return Environment.GetEnvironmentVariable(\"HOME\"); }\nreal()",
			visible: []string{"Environment.GetEnvironmentVariable", "real()"},
		},
		{
			name:      "csharp multiline verbatim hides effects and keeps doubled quotes",
			lang:      Csharp,
			code:      "string F() {\n    var s = @\"line1\nEnvironment.GetEnvironmentVariable(\"\"HOME\"\")\nline3\";\n    return s;\n}\nreal()",
			visible:   []string{"return s;", "real()"},
			invisible: []string{"GetEnvironmentVariable"},
		},
		{
			name:    "csharp formatted verbatim keeps interpolation visible",
			lang:    Csharp,
			code:    `string F() { var p = @$"C:\{Environment.GetEnvironmentVariable("HOME")}\"; return p; }`,
			visible: []string{"GetEnvironmentVariable"},
		},
		{
			name:    "csharp interpolation after verbatim open closes on its quote",
			lang:    Csharp,
			code:    "string F() { var p = $@\"C:\\\"; return Environment.GetEnvironmentVariable(\"HOME\"); }\nreal()",
			visible: []string{"GetEnvironmentVariable", "real()"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := upstreamBlank(t, tc.lang, tc.code)
			for _, want := range tc.visible {
				if !strings.Contains(out, want) {
					t.Errorf("blanked code lost executable text %q:\n%s", want, out)
				}
			}
			for _, hidden := range tc.invisible {
				if strings.Contains(out, hidden) {
					t.Errorf("literal text %q stayed visible:\n%s", hidden, out)
				}
			}
		})
	}
}

func TestBlankRubyBlockCommentsAndTSRegexKeepCode(t *testing.T) {
	ruby := "def self.pure(x)\n=begin\n  ENV['HOME']\n  File.extname(x)\n=end\n  ENV['REAL']\nend\nreal()"
	out := upstreamBlank(t, Ruby, ruby)
	for _, hidden := range []string{"ENV['HOME']", "File.extname(x)"} {
		if strings.Contains(out, hidden) {
			t.Errorf("ruby =begin block kept %q:\n%s", hidden, out)
		}
	}
	for _, visible := range []string{"real()"} {
		if !strings.Contains(out, visible) {
			t.Errorf("ruby blanking hid %q:\n%s", visible, out)
		}
	}

	ts := "const r = /https:\\/\\/example.test\\/x/; const ok = 1; // path.extname(y)\nreal()"
	out = upstreamBlank(t, TS, ts)
	for _, visible := range []string{"const r = /", "const ok = 1;", "real()"} {
		if !strings.Contains(out, visible) {
			t.Errorf("typescript regex was mistaken for a comment; lost %q:\n%s", visible, out)
		}
	}
	if strings.Contains(out, "path.extname(y)") {
		t.Errorf("typescript line comment stayed visible:\n%s", out)
	}
}
