package main

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

// writeStdlibCopyUnit puts an original at <root>/<unit> and the crate beside it. Unlike the
// TypeScript-only helper, this one keeps the unit's language and optionally writes the manifest's
// language field, so Python, Go, Ruby and component tests read the right blanker.
func writeStdlibCopyUnit(t *testing.T, unit, original, language string) string {
	t.Helper()
	root := t.TempDir()
	crate := filepath.Join(root, "crate")
	writeStdlibCopyFile(t, filepath.Join(root, filepath.FromSlash(unit)), original)
	manifest := map[string]any{
		"unit":    unit,
		"files":   []string{unit},
		"exports": []map[string]any{{"name": "f"}},
	}
	if language != "" {
		manifest["language"] = language
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	writeStdlibCopyFile(t, filepath.Join(crate, "golang-anything.json"), string(raw))
	return crate
}

const stdlibLastIndex = `strings.LastIndex(name, ".")`

// Routine names inside strings, comments and regular expressions are not calls. Each case would
// be a false stdlib-copy finding before upstream's language blanker was used in gate.
func TestStdlibCopiesOfRoutineNamesInTextAreNotCalls(t *testing.T) {
	for name, tc := range map[string]struct{ unit, original string }{
		"typescript string":           {"src/orig.ts", `const description = "Use path.extname(name)";`},
		"typescript template string":  {"src/orig.ts", "const description = `Use path.extname(name)`;"},
		"typescript trailing comment": {"src/orig.ts", "const x = 1; // path.extname(x)"},
		"typescript block comment":    {"src/orig.ts", "/* Use path.extname(x) to get an extension.\nDo not call it here. */"},
		"typescript regex":            {"src/orig.ts", `const matcher = /path\.extname\(/;`},
		"typescript crlf comment":     {"src/orig.ts", "const x = 1; // path.extname(x)\r\nconst y = 2;"},
		"python string":               {"src/orig.py", `description = "Use os.path.splitext(name) to extract a file extension"`},
		"python trailing comment":     {"src/orig.py", "x = 1  # os.path.splitext(name)"},
		"python docstring":            {"src/orig.py", "\"\"\"Use os.path.splitext(name) to get an extension.\nDo not call it here.\"\"\""},
		"python raw string":           {"src/orig.py", `help = r"Use os.path.splitext(name)"`},
		"python escaped quote":        {"src/orig.py", `help = "quoted \"os.path.splitext(name)\" text"`},
		"go raw string":               {"src/orig.go", "help := `Use filepath.Ext(name)`"},
		"php hash comment after code": {"src/orig.php", "$x = 1; # pathinfo($name)\r\n$y = 2;"},
		"ruby regex containing hash":  {"src/orig.rb", "rx = /#/; ext = 1"},
		"ruby single-quoted text":     {"src/orig.rb", "help = 'File.extname(path)'"},
		"ruby percent q literal":      {"src/orig.rb", "help = %q{File.extname(path)}"},
		"c preprocessor definition":   {"src/orig.c", "#define strcasecmp(a, b) _stricmp(a, b)\nint main(void) { return 0; }"},
		"csharp verbatim string":      {"src/orig.cs", "var help = @\"path.extname(name)\";"},
		"swift raw string":            {"src/orig.swift", `let help = #"path.extname(name)"#`},
		"powershell here string":      {"src/orig.ps1", "help = @'\nFile.extname(path)\n'@"},
		"java text block":             {"src/orig.java", "String help = \"\"\"\npath.extname(name)\n\"\"\";"},
	} {
		t.Run(name, func(t *testing.T) {
			crate := writeStdlibCopyUnit(t, tc.unit, tc.original+"\n", "")
			writeStdlibCopyFile(t, filepath.Join(crate, "port.go"), stdlibCopyPortSource(stdlibLastIndex))
			if got := findStdlibCopies(crate); len(got) != 0 {
				t.Fatalf("findings = %+v, want none", got)
			}
		})
	}
}

// A genuine call beside a string or a comment on the same line is still found, with its original
// line number and spelling. Interpolated code runs, so a call inside it counts for Python and Ruby.
func TestStdlibCopiesFindCallsAroundTextAndInterpolation(t *testing.T) {
	for name, tc := range map[string]struct {
		unit, original, call string
		line                 int
	}{
		"python call after string":      {"src/orig.py", `description = "Use os.path.splitext(name)"; ext = os.path.splitext(name)`, "os.path.splitext", 1},
		"typescript call after comment": {"src/orig.ts", "// path.extname(fake)\nconst ext = path.extname(name)", "path.extname", 2},
		"python f-string":               {"src/orig.py", `suffix = f"{os.path.splitext(p)[1]}"`, "os.path.splitext", 1},
		"ruby percent interpolation":    {"src/orig.rb", "s = %Q{ext #{File.extname(path)}}", "File.extname", 1},
		"c call after define":           {"src/orig.c", "#define strcasecmp(a, b) _stricmp(a, b)\nint result = strcasecmp(a, b);", "strcasecmp", 2},
		"csharp formatted string":       {"src/orig.cs", "var e = $\"{path.extname(name)}\";", "path.extname", 1},
	} {
		t.Run(name, func(t *testing.T) {
			crate := writeStdlibCopyUnit(t, tc.unit, tc.original+"\n", "")
			portLine := stdlibLastIndex
			if name == "c call after define" {
				portLine = `if strings.ToLower(a) == strings.ToLower(b) {`
			}
			writeStdlibCopyFile(t, filepath.Join(crate, "port.go"), stdlibCopyPortSource(portLine))
			got := findStdlibCopies(crate)
			if len(got) != 1 || got[0].OriginalCall != tc.call || got[0].OriginalAt != tc.unit+":"+itoa(tc.line) {
				t.Fatalf("findings = %+v, want %q at %s:%d", got, tc.call, tc.unit, tc.line)
			}
		})
	}
}

// A finding's original spelling is sliced from the raw line, not from the blanked one: a string
// argument that decides the meaning of the call must stay in the message.
func TestStdlibCopyOriginalCallKeepsStringArguments(t *testing.T) {
	for _, literal := range []string{"ff", "é1"} {
		crate := writeStdlibCopyUnit(t, "src/orig.py", "n = int(\""+literal+"\", 16)\n", "")
		writeStdlibCopyFile(t, filepath.Join(crate, "port.go"),
			stdlibCopyPortSource(`strings.IndexByte("0123456789abcdef", c)`))
		got := findStdlibCopies(crate)
		want := `int("` + literal + `", 16)`
		if len(got) != 1 || got[0].OriginalCall != want {
			t.Fatalf("findings = %+v, want call %q", got, want)
		}
	}
}

// Imported aliases are real calls; the same local name inside a string is not. Only aliases of
// functions whose owning module the original imports are considered.
func TestStdlibCopiesFollowImportedAliases(t *testing.T) {
	for name, tc := range map[string]struct {
		unit, original, call string
		line                 int
		found                bool
	}{
		"python alias":               {"src/orig.py", "from os.path import splitext as sx\nstem, ext = sx(p)", "splitext", 2, true},
		"python alias in string":     {"src/orig.py", "from os.path import splitext as sx\ndescription = 'Call sx(p)'", "", 0, false},
		"typescript alias":           {"src/orig.ts", "import { extname as ext } from \"path\";\nconst suffix = ext(p)", "extname", 2, true},
		"typescript alias in string": {"src/orig.ts", "import { extname as ext } from \"path\";\nconst description = 'Call ext(p)';", "", 0, false},
		"unrelated local function":   {"src/orig.py", "def ext(p):\n    return p\nsuffix = ext(p)", "", 0, false},
		"python urllib quote alias":  {"src/orig.py", "from urllib.parse import quote_plus as q\nout = q(x)", "quote_plus", 2, true},
	} {
		t.Run(name, func(t *testing.T) {
			crate := writeStdlibCopyUnit(t, tc.unit, tc.original+"\n", "")
			portLine := stdlibLastIndex
			if name == "python urllib quote alias" {
				portLine = `fmt.Sprintf("%%%02X", b)`
			}
			writeStdlibCopyFile(t, filepath.Join(crate, "port.go"), stdlibCopyPortSource(portLine))
			got := findStdlibCopies(crate)
			if !tc.found {
				if len(got) != 0 {
					t.Fatalf("findings = %+v, want none", got)
				}
				return
			}
			if len(got) != 1 || got[0].OriginalCall != tc.call || got[0].OriginalAt != tc.unit+":"+itoa(tc.line) {
				t.Fatalf("findings = %+v, want %q at %s:%d", got, tc.call, tc.unit, tc.line)
			}
		})
	}
}

// A component's template is not code. Its script blocks and an Astro frontmatter are, and their
// original file line numbers survive the extraction.
func TestStdlibCopiesReadComponentScriptsOnly(t *testing.T) {
	for name, tc := range map[string]struct {
		unit, original string
		found          bool
		line           int
	}{
		"vue template only":         {"src/App.vue", "<template>path.extname(x)</template>\n<script lang=\"ts\">export const a = 1;</script>", false, 0},
		"vue template import":       {"src/App.vue", "<template>import { extname as ext } from \"path\"</template>\n<script lang=\"ts\">function ext(x: string) { return x; } ext(x);</script>", false, 0},
		"vue script call":           {"src/App.vue", "Don't<script lang=\"ts\">import * as path from \"node:path\"; export function ext(name: string) { return path.extname(name); }</script>", true, 1},
		"vue leading block comment": {"src/App.vue", "<script lang=\"ts\">/* c */ const e = path.extname(x)</script>", true, 1},
		"astro frontmatter":         {"src/page.astro", "---\nconst ext = path.extname(x);\n---\n<p>Hello</p>", true, 2},
	} {
		t.Run(name, func(t *testing.T) {
			crate := writeStdlibCopyUnit(t, tc.unit, tc.original+"\n", "ts")
			writeStdlibCopyFile(t, filepath.Join(crate, "port.go"), stdlibCopyPortSource(stdlibLastIndex))
			got := findStdlibCopies(crate)
			if !tc.found {
				if len(got) != 0 {
					t.Fatalf("findings = %+v, want none", got)
				}
				return
			}
			if len(got) != 1 || got[0].OriginalAt != tc.unit+":"+itoa(tc.line) {
				t.Fatalf("findings = %+v, want one at %s:%d", got, tc.unit, tc.line)
			}
		})
	}
}

// itoa keeps the table above free of strconv noise.
func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	digits := ""
	for n > 0 {
		digits = string(rune('0'+n%10)) + digits
		n /= 10
	}
	return digits
}
