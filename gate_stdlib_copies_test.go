package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/record"
)

func writeStdlibCopyFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeStdlibCopyFixture puts the original at <root>/src/orig.ts and the crate at <root>/crate,
// the same layout record leaves behind for a unit inside a repository.
func writeStdlibCopyFixture(t *testing.T, original string) string {
	t.Helper()
	root := t.TempDir()
	crate := filepath.Join(root, "crate")
	writeStdlibCopyFile(t, filepath.Join(root, "src", "orig.ts"), original)
	writeStdlibCopyFile(t, filepath.Join(crate, "golang-anything.json"),
		`{"unit":"src/orig.ts","files":["src/orig.ts"],"exports":[{"name":"f"}]}`)
	return crate
}

func stdlibCopyPortSource(line string) string {
	return "package port\n\nfunc f() {\n\t" + line + "\n}\n"
}

func TestStdlibCopiesFindEveryRoutineInHandWrittenGo(t *testing.T) {
	for _, tc := range []struct {
		name         string
		original     string
		port         string
		what         string
		originalCall string
		edge         string
	}{
		{
			"file extension", `const ext = path.extname(name)`,
			`strings.LastIndex(name, ".")`,
			"file extension split", "path.extname", `"..png"`,
		},
		{
			"file basename", `const base = os.path.basename(name)`,
			`strings.LastIndexByte(name, '/')`,
			"file basename split", "basename", `"dir/", "/"`,
		},
		{
			"path join", `return filepath.Join(dir, name)`,
			`fmt.Sprintf("%s/%s", dir, name)`,
			"path join", "filepath.Join", `("a/", "b")`,
		},
		{
			"whitespace trim", `return s.trim()`,
			`strings.Trim(s, " \t\n")`,
			"whitespace trim", "trim()", `"\u{a0}x" (no-break space)`,
		},
		{
			"case-insensitive compare", `if strings.EqualFold(a, b) {`,
			`if strings.ToLower(a) == strings.ToLower(b) {`,
			"case-insensitive compare", "strings.EqualFold", `"ß" and "SS"`,
		},
		{
			"URL encoding", `return encodeURIComponent(s)`,
			`fmt.Sprintf("%%%02X", b)`,
			"URL encoding", "encodeURIComponent", `" " (%20 or +)`,
		},
		{
			"integer radix", `n = int(text, 16)`,
			`strings.IndexByte("0123456789abcdef", c)`,
			"integer parsing with a radix", "int(text, 16)", `"0x1f" (radix 16)`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			crate := writeStdlibCopyFixture(t, tc.original+"\n")
			writeStdlibCopyFile(t, filepath.Join(crate, "port.go"), stdlibCopyPortSource(tc.port))

			got := findStdlibCopies(crate)
			if len(got) != 1 {
				t.Fatalf("findings = %+v, want one for %s", got, tc.what)
			}
			f := got[0]
			if f.What != tc.what || f.PortAt != "port.go:4" || f.OriginalAt != "src/orig.ts:1" ||
				f.OriginalCall != tc.originalCall || !strings.Contains(f.Edges, tc.edge) {
				t.Fatalf("finding = %+v, want what %q, port.go:4, src/orig.ts:1, call %q, edges %q",
					f, tc.what, tc.originalCall, tc.edge)
			}
			line := f.line()
			for _, want := range []string{
				"port.go:4: hand-written " + tc.what,
				"where the original calls `" + tc.originalCall + "` (src/orig.ts:1)",
				"record cases such as", tc.edge,
			} {
				if !strings.Contains(line, want) {
					t.Fatalf("note = %q, want %q", line, want)
				}
			}
		})
	}
}

func TestStdlibCopiesBlockOnlyWithTheGateSetting(t *testing.T) {
	crate := writeStdlibCopyFixture(t, "const ext = path.extname(name)\n")
	writeStdlibCopyFile(t, filepath.Join(crate, "port.go"),
		stdlibCopyPortSource(`strings.LastIndex(name, ".")`))

	// No gate-settings.json: a note, not a failed check.
	review := checkStdlibCopies(crate)
	if review == nil || review.Blocked || len(review.Findings) != 1 {
		t.Fatalf("review without settings = %+v, want one unblocked finding", review)
	}
	if review.Detail != "" || review.Fix != "" {
		t.Fatalf("unblocked review carries failure text: %+v", review)
	}

	writeGateSettings(t, crate, `{"block_stdlib_copies":false}`)
	if review := checkStdlibCopies(crate); review == nil || review.Blocked {
		t.Fatalf("block_stdlib_copies false = %+v, want a note", review)
	}

	writeGateSettings(t, crate, `{"block_stdlib_copies":true}`)
	blocked := checkStdlibCopies(crate)
	if blocked == nil || !blocked.Blocked {
		t.Fatalf("block_stdlib_copies true = %+v, want a failed check", blocked)
	}
	for _, want := range []string{
		"port.go:4: hand-written file extension split",
		"`strings.LastIndex(name, \".\")`",
		"where the original calls `path.extname` (src/orig.ts:1)",
		"make each copy follow the routine's rules",
		"`block_stdlib_copies: false` in gate-settings.json",
	} {
		if !strings.Contains(blocked.failureLine(), want) {
			t.Fatalf("failure = %q, want %q", blocked.failureLine(), want)
		}
	}
}

func TestStdlibCopiesRequireBothTheOriginalCallAndThePortCopy(t *testing.T) {
	originalOnly := writeStdlibCopyFixture(t, "const ext = path.extname(name)\n")
	writeStdlibCopyFile(t, filepath.Join(originalOnly, "port.go"), stdlibCopyPortSource("return name"))

	portOnly := writeStdlibCopyFixture(t, "const ext = name.split('.')\n")
	writeStdlibCopyFile(t, filepath.Join(portOnly, "port.go"),
		stdlibCopyPortSource(`strings.LastIndex(name, ".")`))

	commentedOriginal := writeStdlibCopyFixture(t, "// path.extname(name)\nconst ext = name\n")
	writeStdlibCopyFile(t, filepath.Join(commentedOriginal, "port.go"),
		stdlibCopyPortSource(`strings.LastIndex(name, ".")`))

	commentedPort := writeStdlibCopyFixture(t, "const ext = path.extname(name)\n")
	writeStdlibCopyFile(t, filepath.Join(commentedPort, "port.go"),
		stdlibCopyPortSource(`// strings.LastIndex(name, ".")`))

	for name, crate := range map[string]string{
		"original without port copy": originalOnly,
		"port copy without call":     portOnly,
		"commented original call":    commentedOriginal,
		"commented port copy":        commentedPort,
	} {
		if got := findStdlibCopies(crate); len(got) != 0 {
			t.Fatalf("%s: findings = %+v, want none", name, got)
		}
	}
}

func TestStdlibCopiesSkipGeneratedTestsAndWorkFiles(t *testing.T) {
	crate := writeStdlibCopyFixture(t, "const ext = path.extname(name)\n")
	copyLine := `strings.LastIndex(name, ".")`
	for _, rel := range []string{
		"port_test.go",
		"answer.go",
		"wire.go",
		"wasm_support.go",
		"cmd/godriver/main.go",
		"cmd/portlib/main.go",
		"work/helper.go",
		"testdata/helper.go",
		".hidden/helper.go",
	} {
		writeStdlibCopyFile(t, filepath.Join(crate, filepath.FromSlash(rel)), stdlibCopyPortSource(copyLine))
	}
	if got := findStdlibCopies(crate); len(got) != 0 {
		t.Fatalf("findings in generated/test/work files = %+v, want none", got)
	}

	writeStdlibCopyFile(t, filepath.Join(crate, "helper.go"), stdlibCopyPortSource(copyLine))
	got := findStdlibCopies(crate)
	if len(got) != 1 || got[0].PortAt != "helper.go:4" {
		t.Fatalf("findings with a hand-written helper = %+v, want helper.go:4", got)
	}
}

func TestGateReportsStdlibCopiesAndFailsWhenBlocked(t *testing.T) {
	repo := t.TempDir()
	crate := filepath.Join(repo, "testdata", "sample", "port-rs")
	copyFixtureTree(t, filepath.Join("testdata", "sample", "port-rs"), crate)
	originalPath := filepath.Join(repo, "testdata", "sample", "src", "text.ts")
	copyFixtureTree(t, filepath.Join("testdata", "sample", "src", "text.ts"), originalPath)
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module github.com/XiaoBinGan/golang-anything\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Make the original call filepath-style extension splitting and give the port a hand-written
	// copy, then refresh only the unit fingerprint the fresh-recording check compares.
	raw, err := os.ReadFile(originalPath)
	if err != nil {
		t.Fatal(err)
	}
	changed := append(raw, []byte("\nconst extnameForCopyGate = path.extname(name)\n")...)
	if err := os.WriteFile(originalPath, changed, 0o644); err != nil {
		t.Fatal(err)
	}
	sha, err := record.FingerprintOf(originalPath)
	if err != nil {
		t.Fatal(err)
	}
	metaPath := filepath.Join(crate, "recorded-from.json")
	metaRaw, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		t.Fatal(err)
	}
	meta["sha256"] = sha
	updated, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(metaPath, updated, 0o644); err != nil {
		t.Fatal(err)
	}
	covPath := filepath.Join(crate, "coverage.json")
	covRaw, err := os.ReadFile(covPath)
	if err != nil {
		t.Fatal(err)
	}
	var cov map[string]any
	if err := json.Unmarshal(covRaw, &cov); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(changed)
	cov["sha256"] = hex.EncodeToString(sum[:])
	updated, err = json.MarshalIndent(cov, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(covPath, updated, 0o644); err != nil {
		t.Fatal(err)
	}
	portPath := filepath.Join(crate, "port.go")
	port, err := os.ReadFile(portPath)
	if err != nil {
		t.Fatal(err)
	}
	port = append(port, []byte("\nfunc extnameForCopyGate(name string) int { return strings.LastIndex(name, \".\") }\n")...)
	if err := os.WriteFile(portPath, port, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := runDiff([]string{"--held-out-cases", "0", crate}, true); err != nil {
		t.Fatalf("gate without block_stdlib_copies: %v", err)
	}
	writeGateSettings(t, crate, `{"block_stdlib_copies":true}`)
	err = runDiff([]string{"--held-out-cases", "0", crate}, true)
	if err == nil {
		t.Fatal("gate passed with block_stdlib_copies and a hand-written copy")
	}
	for _, want := range []string{
		"gate: stdlib copies:",
		"port.go:",
		"hand-written file extension split",
		"strings.LastIndex(name, \".\")",
		"where the original calls `path.extname` (src/text.ts:",
		"`block_stdlib_copies: false` in gate-settings.json",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("gate error = %q, want %q", err, want)
		}
	}
}
