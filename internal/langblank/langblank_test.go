package langblank

import (
	"strings"
	"testing"
)

func TestFromNameAndPath(t *testing.T) {
	for name, want := range map[string]Lang{
		"ts": TS, "TypeScript": TS, "javascript": TS, "python": Python, "py": Python,
		"c": C, "cpp": C, "go": Go, "ruby": Ruby, "java": Java, "kotlin": Kotlin,
		"php": Php, "csharp": Csharp, "c#": Csharp, "powershell": Powershell, "swift": Swift,
	} {
		if got, ok := FromName(name); !ok || got != want {
			t.Errorf("FromName(%q) = %v, %v; want %v, true", name, got, ok, want)
		}
	}
	for path, want := range map[string]Lang{
		"src/a.ts": TS, "src/a.vue": TS, "a.py": Python, "a.cpp": C, "a.go": Go,
		"a.rb": Ruby, "A.java": Java, "A.kt": Kotlin, "a.php": Php, "a.cs": Csharp,
		"a.ps1": Powershell, "a.swift": Swift,
	} {
		if got, ok := FromPath(path); !ok || got != want {
			t.Errorf("FromPath(%q) = %v, %v; want %v, true", path, got, ok, want)
		}
	}
	if _, ok := FromName("cobol"); ok {
		t.Error("FromName accepted an unknown language")
	}
}

func TestBlankKeepsOffsetsAndLineBreaks(t *testing.T) {
	for name, tc := range map[string]struct {
		lang Lang
		code string
		kept []string
	}{
		"typescript string and comment":     {TS, "const a = \"path.extname(x)\"; // path.extname(y)\n", []string{"const a =", ";"}},
		"typescript template interpolation": {TS, "const e = `${path.extname(x)} text`;", []string{"path.extname(x)"}},
		"typescript regex":                  {TS, `const r = /path\.extname\(/; const ok = 1;`, []string{"const ok = 1;"}},
		"python triple string":              {Python, "\"\"\"path.extname(x)\npath.extname(y)\"\"\"\nreal()", []string{"real()"}},
		"python f-string":                   {Python, `s = f"{os.path.splitext(p)} text"`, []string{"os.path.splitext(p)"}},
		"python raw string":                 {Python, `s = r"os.path.splitext(p)"` + "\nreal()", []string{"real()"}},
		"go raw string":                     {Go, "s := `filepath.Ext(x)`\nreal()", []string{"real()"}},
		"go rune":                           {Go, "r := 'x'\nreal()", []string{"real()"}},
		"ruby percent interpolation":        {Ruby, "s = %Q{ext #{File.extname(path)} text}", []string{"File.extname(path)"}},
		"ruby regex hash":                   {Ruby, "rx = /#/; ext = File.extname(path)", []string{"ext = File.extname(path)"}},
		"ruby block comment":                {Ruby, "=begin\nFile.extname(path)\n=end\nreal()", []string{"real()"}},
		"java crlf string":                  {Java, "String s = \"path.extname(x)\";\r\nreal()", []string{"real()"}},
		"csharp verbatim":                   {Csharp, "var s = @\"path.extname(x)\";\nreal()", []string{"real()"}},
		"csharp formatted":                  {Csharp, "var s = $\"{path.extname(x)}\";", []string{"path.extname(x)"}},
		"powershell here string":            {Powershell, "s = @'\nFile.extname(path)\n'@\nreal()", []string{"real()"}},
		"powershell interpolation":          {Powershell, "s = \"$(File.extname(path))\"", []string{"File.extname(path)"}},
		"swift raw string":                  {Swift, `s = #"path.extname(x)"#` + "\nreal()", []string{"real()"}},
		"swift interpolation":               {Swift, `s = "\(File.extname(path))"`, []string{"File.extname(path)"}},
		"php attribute is not a comment":    {Php, "#[Attr]\nreal()", []string{"#[Attr]", "real()"}},
	} {
		t.Run(name, func(t *testing.T) {
			out := Blank(tc.lang, tc.code)
			if len(out) != len(tc.code) {
				t.Fatalf("length = %d, want %d\n%q", len(out), len(tc.code), out)
			}
			if strings.Count(out, "\n") != strings.Count(tc.code, "\n") {
				t.Fatalf("line breaks changed:\n%q", out)
			}
			for _, keep := range tc.kept {
				if !strings.Contains(out, keep) {
					t.Errorf("blanked code does not keep %q:\n%s", keep, out)
				}
			}
		})
	}
	// A multi-byte character inside a string must not shift the bytes after it.
	in := `const s = "é"; const ok = 1;`
	out := Blank(TS, in)
	if !strings.HasPrefix(out, "const s = ") || !strings.HasSuffix(out, "; const ok = 1;") {
		t.Fatalf("offsets moved:\n%q", out)
	}
}
