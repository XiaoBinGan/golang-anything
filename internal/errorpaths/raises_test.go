package errorpaths

import (
	"strings"
	"testing"
)

func raisesFile(name, src string) SourceFile {
	return SourceFile{Name: name, Src: []byte(src)}
}

func raiseLinesOf(t *testing.T, lang Language, src, file string, exports ...ExportSite) []RaiseSite {
	t.Helper()
	return Raises(lang, []SourceFile{raisesFile(file, src)}, exports)
}

func TestRaisesFindsWhereTheOriginalFailsInEachLanguage(t *testing.T) {
	tests := []struct {
		name    string
		lang    Language
		file    string
		src     string
		exports []ExportSite
		want    []RaiseSite
	}{
		{
			name: "ts throw",
			lang: TS, file: "a.ts",
			src: "export function ok(x: number) {\n  return x\n}\nexport function parse(s: string) {\n  // throw in a comment\n  if (!s) { throw new Error('empty') }\n  return s\n}\n",
			exports: []ExportSite{
				{Name: "ok", File: "a.ts", Line: 1},
				{Name: "parse", File: "a.ts", Line: 4},
			},
			want: []RaiseSite{{Export: "parse", File: "a.ts", Line: 6, Text: "if (!s) { throw new Error('empty') }"}},
		},
		{
			name: "python raise",
			lang: Python, file: "a.py",
			src: "def ok(x):\n    return x\n\ndef parse(s):\n    if not s:\n        raise ValueError('empty')\n    return s\n",
			exports: []ExportSite{
				{Name: "ok", File: "a.py", Line: 1},
				{Name: "parse", File: "a.py", Line: 4},
			},
			want: []RaiseSite{{Export: "parse", File: "a.py", Line: 6, Text: "raise ValueError('empty')"}},
		},
		{
			name: "ruby raise",
			lang: Ruby, file: "a.rb",
			src: "module M\n  def self.ok(x)\n    x\n  end\n\n  def self.parse(s)\n    raise ArgumentError, 'empty' if s.empty?\n    s\n  end\nend\n",
			exports: []ExportSite{
				{Name: "ok", File: "a.rb", Line: 2},
				{Name: "parse", File: "a.rb", Line: 6},
			},
			want: []RaiseSite{{Export: "parse", File: "a.rb", Line: 7, Text: "raise ArgumentError, 'empty' if s.empty?"}},
		},
		{
			name: "go error return",
			lang: Go, file: "a.go",
			src: "package a\n\nfunc Ok(x int) int {\n\treturn x\n}\n\nfunc Parse(s string) (int, error) {\n\tif s == \"\" {\n\t\treturn 0, errors.New(\"empty\")\n\t}\n\treturn 1, nil\n}\n",
			exports: []ExportSite{
				{Name: "Ok", File: "a.go", Line: 3},
				{Name: "Parse", File: "a.go", Line: 7},
			},
			want: []RaiseSite{{Export: "Parse", File: "a.go", Line: 9, Text: "return 0, errors.New(\"empty\")"}},
		},
		{
			name: "java throw",
			lang: Java, file: "A.java",
			src: "class A {\n  public static int ok(int x) { return x; }\n  public static int parse(String s) {\n    if (s.isEmpty()) throw new IllegalArgumentException(\"{\");\n    return 1;\n  }\n}\n",
			exports: []ExportSite{
				{Name: "ok", File: "A.java", Line: 2},
				{Name: "parse", File: "A.java", Line: 3},
			},
			want: []RaiseSite{{Export: "parse", File: "A.java", Line: 4, Text: "if (s.isEmpty()) throw new IllegalArgumentException(\"{\");"}},
		},
		{
			name: "c has no raise",
			lang: C, file: "a.c",
			src:     "int parse(const char *s) { return s ? 1 : -1; }\n",
			exports: []ExportSite{{Name: "parse", File: "a.c", Line: 1}},
			want:    nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := raiseLinesOf(t, tt.lang, tt.src, tt.file, tt.exports...)
			if len(got) != len(tt.want) {
				t.Fatalf("Raises = %+v, want %+v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("site %d = %+v, want %+v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestRaisesIgnoresCommentsAndStringsWhenFindingABody(t *testing.T) {
	tests := []struct {
		name string
		lang Language
		file string
		src  string
		want []int
	}{
		{
			name: "brace in quoted char does not end body",
			lang: TS, file: "quote.ts",
			src:  "export function f(s: string): number {\n  if (s === '}') return 0\n  if (!s) throw new Error('empty')\n  return 1\n}\n",
			want: []int{3},
		},
		{
			name: "quote in inline comment does not hide brace",
			lang: TS, file: "comment.ts",
			src:  "export function f(s: string): number {\n  if (s) { /* don't retry */ return 1 }\n  if (s === '') { return 2 } // isn't it\n  throw new Error('empty')\n}\n",
			want: []int{4},
		},
		{
			name: "block comment hides throw and its brace",
			lang: TS, file: "doc.ts",
			src:  "export function f(s: string) {\n  /*\n  }\n  throw new Error(\"documentation only\")\n  */\n  return s\n}\n",
			want: nil,
		},
		{
			name: "block opener in line comment hides nothing",
			lang: TS, file: "line.ts",
			src:  "// /* example\nexport function f(s: string) {\n  throw new Error(\"real\")\n}\n",
			want: []int{3},
		},
		{
			name: "throw inside a multiline template string is not code",
			lang: TS, file: "template.ts",
			src:  "const example = `\n/*\n`;\nexport function f() {\n  throw new Error(\"real\")\n}\n",
			want: []int{5},
		},
		{
			name: "brace inside a multiline template string ends nothing",
			lang: TS, file: "brace.ts",
			src:  "export function f(s: string) {\n  const t = `\n  }\n  `\n  return s\n}\nexport function g() {\n  throw new Error(\"g\")\n}\n",
			want: nil,
		},
		{
			name: "powershell block comment hides throw",
			lang: PowerShell, file: "commented.ps1",
			src:  "function Get-Thing {\n<#\n  throw \"not implemented\"\n#>\n  1\n}\n",
			want: nil,
		},
		{
			name: "ruby block comment hides raise",
			lang: Ruby, file: "commented.rb",
			src:  "def get_thing\n=begin\n  raise 'not implemented'\n=end\n  1\nend\n",
			want: nil,
		},
		{
			name: "php hash comment does not open block comment",
			lang: PHP, file: "hash.php",
			src:  "<?php\nfunction get_thing(array $xs): int\n{\n    # once /* is not a block start\n    if (count($xs) === 0) {\n        throw new InvalidArgumentException('empty');\n    }\n\n    return count($xs);\n}\n",
			want: []int{6},
		},
		{
			name: "powershell hash comment does not open block comment",
			lang: PowerShell, file: "hash.ps1",
			src:  "function Get-Thing {\n  # once <# is not a block start\n  if ($xs.Count -eq 0) {\n    throw \"empty\"\n  }\n}\n",
			want: []int{4},
		},
		{
			name: "ruby percent array hash is not a comment",
			lang: Ruby, file: "percent.rb",
			src:  "def get_thing(xs)\n  names = %w[a#b]; raise ArgumentError, 'empty' if xs.empty?\n  xs.size\nend\n",
			want: []int{2},
		},
		{
			name: "python triple quoted default brackets stay in the string",
			lang: Python, file: "triple.py",
			src:  "def f(s=\"\"\"\n(\n\"\"\"):\n    return 1\ndef g():\n    raise ValueError(\"bad\")\n",
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := raiseLinesOf(t, tt.lang, tt.src, tt.file, ExportSite{Name: "f", File: tt.file, Line: 1})
			var lines []int
			for _, site := range got {
				lines = append(lines, site.Line)
			}
			if len(lines) != len(tt.want) {
				t.Fatalf("lines = %v, want %v (sites %+v)", lines, tt.want, got)
			}
			for i := range lines {
				if lines[i] != tt.want[i] {
					t.Fatalf("lines = %v, want %v", lines, tt.want)
				}
			}
		})
	}
}

func TestRaisesBoundsTheBodyByBracesAndIndentation(t *testing.T) {
	ts := "function f() {\n  return 1\n}\nfunction g() {\n  throw new Error('g')\n}\n"
	got := raiseLinesOf(t, TS, ts, "a.ts", ExportSite{Name: "f", File: "a.ts", Line: 1})
	if len(got) != 0 {
		t.Fatalf("f reached g's throw: %+v", got)
	}
	got = raiseLinesOf(t, TS, ts, "a.ts", ExportSite{Name: "g", File: "a.ts", Line: 4})
	if len(got) != 1 || got[0].Line != 5 || got[0].Text != "throw new Error('g')" {
		t.Fatalf("g = %+v, want its throw at line 5", got)
	}

	py := "def f(s):\n    if not s:\n        raise ValueError('empty')\n    return 1\n\n\ndef g(s):\n    raise ValueError('g')\n"
	got = raiseLinesOf(t, Python, py, "a.py", ExportSite{Name: "f", File: "a.py", Line: 1})
	if len(got) != 1 || got[0].Line != 3 {
		t.Fatalf("f = %+v, want only its own raise at line 3", got)
	}

	multiline := "def f(\n    s: str,\n    sep: str = \")\",\n) -> int:\n    if not s:\n        raise ValueError(\"empty\")\n    return 1\n\n\ndef g(s):\n    raise ValueError(s)\n"
	got = raiseLinesOf(t, Python, multiline, "sig.py", ExportSite{Name: "f", File: "sig.py", Line: 1})
	if len(got) != 1 || got[0].Line != 6 {
		t.Fatalf("multiline signature = %+v, want raise at line 6", got)
	}
}

func TestRaisesListsEverySiteAndFeedsVerdict(t *testing.T) {
	src := "def parse(s):\n    if not s:\n        raise ValueError('empty')\n    # raise in a comment\n    if s == 'x':\n        raise KeyError(s)\n    return s\n"
	got := raiseLinesOf(t, Python, src, "a.py", ExportSite{Name: "parse", File: "a.py", Line: 1})
	if len(got) != 2 || got[0].Line != 3 || got[1].Line != 6 ||
		got[0].Text != "raise ValueError('empty')" || got[1].Text != "raise KeyError(s)" {
		t.Fatalf("sites = %+v", got)
	}
	first := FirstSites(got)
	if len(first) != 1 || first[0].Line != 3 {
		t.Fatalf("FirstSites = %+v", first)
	}
	if passed, detail := Verdict(first, map[string]bool{"parse": true}); !passed ||
		detail != "the 1 function that raises an error on purpose (`parse`) has a recorded failing case" {
		t.Fatalf("reached verdict = (%v, %q)", passed, detail)
	}
	passed, detail := Verdict(first, nil)
	if passed || !strings.Contains(detail, "parse fails at a.py:3") {
		t.Fatalf("unreached verdict = (%v, %q)", passed, detail)
	}
}

func TestRaisesGoFallsBackToTheDeclarationLineAndSkipsNonErrorFunctions(t *testing.T) {
	src := "package a\n\nfunc Parse(s string) error {\n\treturn helper(s)\n}\n\nfunc Ok(s string) int {\n\treturn len(s)\n}\n"
	got := raiseLinesOf(t, Go, src, "a.go",
		ExportSite{Name: "Parse", File: "a.go", Line: 3},
		ExportSite{Name: "Ok", File: "a.go", Line: 7},
	)
	if len(got) != 1 || got[0].Export != "Parse" || got[0].Line != 3 || got[0].Text != "func Parse(s string) error {" {
		t.Fatalf("sites = %+v", got)
	}
}

func TestRaisesSkipsMissingAndOutOfRangeExportsAndUnknownLanguages(t *testing.T) {
	files := []SourceFile{raisesFile("a.ts", "export function f() {\n  throw new Error('x')\n}\n")}
	if got := Raises(TS, files, []ExportSite{
		{Name: "missing", File: "gone.ts", Line: 1},
		{Name: "past", File: "a.ts", Line: 12},
		{Name: "zero", File: "a.ts", Line: 0},
	}); len(got) != 0 {
		t.Fatalf("out-of-range exports found sites: %+v", got)
	}
	if got := Raises(Language("unknown"), files, []ExportSite{{Name: "f", File: "a.ts", Line: 1}}); got != nil {
		t.Fatalf("unknown language = %+v", got)
	}
	if ReadsRaises(C) || ReadsRaises(Language("unknown")) || !ReadsRaises(Go) || !ReadsRaises(TS) {
		t.Fatalf("ReadsRaises disagrees with the scanner's languages")
	}
}
