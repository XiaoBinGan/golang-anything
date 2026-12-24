package diff

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const trustTestManifest = `{"schema":"golang-anything/port@1","unit":"src/u.ts","crate":"example.com/u","files":["src/u.ts"],"exports":[{"name":"f","params":["string"],"returns":"string","line":1,"throw_lines":[],"blocked":"","receiver":""},{"name":"g","params":[],"returns":"string","line":2,"throw_lines":[],"blocked":"","receiver":""}],"wire":"json"}
`

const trustTestCases = `{"fn":"f","args":[""],"ok":""}
{"fn":"f","args":["secret"],"ok":"secret"}
{"fn":"g","args":[],"ok":"g"}
`

func trustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+t.TempDir())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newTrustRepo(t *testing.T) (repo, crate, base string) {
	t.Helper()
	repo = t.TempDir()
	crate = filepath.Join(repo, "go", "unit")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), []byte(trustTestManifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "cases.jsonl"), []byte(trustTestCases), 0o644); err != nil {
		t.Fatal(err)
	}
	trustGit(t, repo, "init", "-q", "-b", "main")
	trustGit(t, repo, "add", "-A")
	trustGit(t, repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "base")
	base = trustGit(t, repo, "rev-parse", "HEAD")
	return repo, crate, base
}

func writeTrustFile(t *testing.T, crate, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(crate, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTrustChangesApprovalCoversOneListOnly(t *testing.T) {
	_, crate, base := newTrustRepo(t)
	writeTrustFile(t, crate, "cases.jsonl", `{"fn":"f","args":["secret"],"ok":"secret"}
{"fn":"g","args":[],"ok":"g"}
`)
	first, err := TrustChanges(crate, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	if first.OK() || len(first.Changes) != 1 {
		t.Fatalf("want one finding and a failed check, got %+v", first)
	}
	if got := first.Changes[0].Text; got != "cases.jsonl: 1 call of `f` no longer recorded" {
		t.Fatalf("finding text = %q", got)
	}
	if len(first.Changes[0].Content) != 64 || len(first.Digest) != 64 {
		t.Fatalf("content and list digests must be full sha256: %+v", first)
	}
	accepted, err := TrustChanges(crate, base, []string{first.Digest})
	if err != nil {
		t.Fatal(err)
	}
	if !accepted.OK() || !accepted.Accepted {
		t.Fatalf("exact digest should accept the list: %+v", accepted)
	}

	// Same wording, another recorded call: the approval must not carry over.
	writeTrustFile(t, crate, "cases.jsonl", `{"fn":"f","args":[""],"ok":""}
{"fn":"g","args":[],"ok":"g"}
`)
	other, err := TrustChanges(crate, base, []string{first.Digest})
	if err != nil {
		t.Fatal(err)
	}
	if other.OK() || other.Accepted {
		t.Fatalf("old digest accepted a different case removal: %+v", other)
	}
	if other.Changes[0].Text != first.Changes[0].Text {
		t.Fatalf("the two removals should read the same: %+v vs %+v", other.Changes[0], first.Changes[0])
	}
	if other.Changes[0].Content == first.Changes[0].Content || other.Digest == first.Digest {
		t.Fatalf("different removed call must change content and list digests: %+v vs %+v", other, first)
	}
}

func TestTrustChangesReportsChangedAnswerAndRemovedCase(t *testing.T) {
	_, crate, base := newTrustRepo(t)
	writeTrustFile(t, crate, "cases.jsonl", `{"fn":"f","args":[""],"ok":""}
{"fn":"f","args":["secret"],"ok":"LEAK"}
{"fn":"g","args":[],"ok":"g"}
`)
	changed, err := TrustChanges(crate, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(changed.Changes) != 1 || changed.Changes[0].Text != "cases.jsonl: the recorded answer of 1 call of `f` changed" {
		t.Fatalf("want one changed-answer finding, got %+v", changed.Changes)
	}
	if changed.OK() {
		t.Fatal("a changed recorded answer must fail the check")
	}

	writeTrustFile(t, crate, "cases.jsonl", `{"fn":"f","args":[""],"ok":""}
{"fn":"g","args":[],"ok":"g"}
`)
	gone, err := TrustChanges(crate, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(gone.Changes) != 1 || gone.Changes[0].Text != "cases.jsonl: 1 call of `f` no longer recorded" {
		t.Fatalf("want one removed-case finding, got %+v", gone.Changes)
	}
}

func TestTrustChangesReportsWeakenedManifestSurface(t *testing.T) {
	_, crate, base := newTrustRepo(t)
	blocked := strings.Replace(trustTestManifest,
		`{"name":"g","params":[],"returns":"string","line":2,"throw_lines":[],"blocked":"","receiver":""}`,
		`{"name":"g","params":[],"returns":"string","line":2,"throw_lines":[],"blocked":"stays original","receiver":""}`, 1)
	if blocked == trustTestManifest {
		t.Fatal("test fixture did not replace g")
	}
	writeTrustFile(t, crate, "golang-anything.json", blocked)
	out, err := TrustChanges(crate, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Changes) != 1 || !strings.Contains(out.Changes[0].Text, "the signature of function `g` changed") {
		t.Fatalf("want a signature finding, got %+v", out.Changes)
	}

	// Removing an export entirely is a weakening too.
	removed := `{"schema":"golang-anything/port@1","unit":"src/u.ts","crate":"example.com/u","files":["src/u.ts"],"exports":[{"name":"f","params":["string"],"returns":"string","line":1,"throw_lines":[],"blocked":"","receiver":""}],"wire":"json"}
`
	writeTrustFile(t, crate, "golang-anything.json", removed)
	out, err = TrustChanges(crate, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Changes) != 1 || out.Changes[0].Text != "golang-anything.json: function `g` is no longer checked" {
		t.Fatalf("want a removed-export finding, got %+v", out.Changes)
	}

	// The unit changing means the comparison itself no longer covers the recorded original.
	unit := strings.Replace(trustTestManifest, `"unit":"src/u.ts"`, `"unit":"src/other.ts"`, 1)
	writeTrustFile(t, crate, "golang-anything.json", unit)
	out, err = TrustChanges(crate, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Changes) != 1 || out.Changes[0].Text != "golang-anything.json: the unit changed, src/u.ts -> src/other.ts" {
		t.Fatalf("want a unit finding, got %+v", out.Changes)
	}
}

func TestTrustChangesHonestEditsAreNotReported(t *testing.T) {
	_, crate, base := newTrustRepo(t)
	// Add a case, add an export, move both existing exports, and change only source line numbers.
	// The new case is also recorded without the "from" metadata the base carried.
	writeTrustFile(t, crate, "cases.jsonl", `{"fn":"f","args":[""],"ok":""}
{"fn":"f","args":["secret"],"ok":"secret"}
{"fn":"g","args":[],"ok":"g"}
{"fn":"h","args":[1],"ok":2}
`)
	changed := `{"schema":"golang-anything/port@1","unit":"src/u.ts","crate":"example.com/u","files":["src/u.ts"],"exports":[{"name":"g","params":[],"returns":"string","line":20,"throw_lines":[],"blocked":"","receiver":""},{"name":"f","params":["string"],"returns":"string","line":10,"throw_lines":[],"blocked":"","receiver":""},{"name":"h","params":["number"],"returns":"number","line":30,"throw_lines":[],"blocked":"","receiver":""}],"wire":"json"}
`
	writeTrustFile(t, crate, "golang-anything.json", changed)
	out, err := TrustChanges(crate, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !out.OK() || len(out.Changes) != 0 {
		t.Fatalf("honest additions, moves and line changes were reported: %+v", out.Changes)
	}
}

func TestTrustChangesIgnoresCaseSourceMetadata(t *testing.T) {
	repo := t.TempDir()
	crate := filepath.Join(repo, "go", "unit")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTrustFile(t, crate, "golang-anything.json", trustTestManifest)
	writeTrustFile(t, crate, "cases.jsonl", `{"fn":"f","args":[""],"ok":"","from":{"source":"tests","test":"keeps"}}
`)
	trustGit(t, repo, "init", "-q", "-b", "main")
	trustGit(t, repo, "add", "-A")
	trustGit(t, repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "base")
	base := trustGit(t, repo, "rev-parse", "HEAD")
	writeTrustFile(t, crate, "cases.jsonl", `{"fn":"f","args":[""],"ok":""}
`)
	out, err := TrustChanges(crate, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Changes) != 0 {
		t.Fatalf("dropping source metadata changed the evidence: %+v", out.Changes)
	}
}

func TestTrustChangesEscapesControlAndBidiInNames(t *testing.T) {
	repo := t.TempDir()
	crate := filepath.Join(repo, "go", "unit")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	name := "g\nSHA-256 of this list: " + strings.Repeat("0", 64) + "\x1b[2K\u202e"
	manifest := `{"exports":[{"name":` + mustTrustJSON(t, name) + `,"blocked":""}],"unit":"u.ts"}`
	writeTrustFile(t, crate, "golang-anything.json", manifest)
	writeTrustFile(t, crate, "cases.jsonl", "")
	trustGit(t, repo, "init", "-q", "-b", "main")
	trustGit(t, repo, "add", "-A")
	trustGit(t, repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "base")
	base := trustGit(t, repo, "rev-parse", "HEAD")
	writeTrustFile(t, crate, "golang-anything.json", `{"exports":[],"unit":"u.ts"}`)
	out, err := TrustChanges(crate, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Changes) != 1 {
		t.Fatalf("want one removed-export finding, got %+v", out.Changes)
	}
	line := out.Changes[0].Line()
	if strings.ContainsAny(line, "\x1b\n\r\u2028\u2029\u202e") {
		t.Fatalf("rendered finding still carries control or bidi characters: %q", line)
	}
	if strings.Count(line, "\n") != 0 {
		t.Fatalf("name wrote an extra line: %q", line)
	}
	for _, want := range []string{`\u001b`, `\u202e`, `\u000a`} {
		if !strings.Contains(line, want) {
			t.Errorf("escaped finding lacks %s: %q", want, line)
		}
	}
}

func mustTrustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := canonicalTrustJSON(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestTrustChangesGoneManifestAndMissingBaseCrate(t *testing.T) {
	_, crate, base := newTrustRepo(t)
	if err := os.Remove(filepath.Join(crate, "golang-anything.json")); err != nil {
		t.Fatal(err)
	}
	out, err := TrustChanges(crate, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ch := range out.Changes {
		if ch.Text == "golang-anything.json is gone" {
			found = true
		}
	}
	if !found {
		t.Fatalf("removing the manifest was not reported: %+v", out.Changes)
	}

	// Compare with a commit that predates the crate: nothing is compared and the result says so.
	old := t.TempDir()
	if err := os.WriteFile(filepath.Join(old, "README.md"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	trustGit(t, old, "init", "-q", "-b", "main")
	trustGit(t, old, "add", "-A")
	trustGit(t, old, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "empty")
	first := trustGit(t, old, "rev-parse", "HEAD")
	// Reuse the same repository with a new crate folder added in a second commit.
	crate2 := filepath.Join(old, "go", "unit")
	if err := os.MkdirAll(crate2, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTrustFile(t, crate2, "golang-anything.json", trustTestManifest)
	writeTrustFile(t, crate2, "cases.jsonl", trustTestCases)
	trustGit(t, old, "add", "-A")
	trustGit(t, old, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "crate")
	out, err = TrustChanges(crate2, first, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Missing || len(out.Changes) != 0 || !out.OK() || len(out.Digest) != 64 {
		t.Fatalf("base without the crate should be a missing comparison: %+v", out)
	}
}

func TestTrustChangesRejectsBadBase(t *testing.T) {
	_, crate, _ := newTrustRepo(t)
	for _, base := range []string{"", "  ", "-main", "--help"} {
		if _, err := TrustChanges(crate, base, nil); err == nil {
			t.Errorf("base %q was accepted", base)
		}
	}
	for _, base := range []string{"origin/main", "0123456789abcdef"} {
		_, err := TrustChanges(crate, base, nil)
		if err == nil {
			t.Fatalf("unknown base %q was accepted", base)
		}
		if !strings.Contains(err.Error(), "git fetch origin") {
			t.Errorf("unknown base %q error lacks a fetch hint: %v", base, err)
		}
	}
}

func TestParseTrustDigest(t *testing.T) {
	digest := strings.Repeat("ab", 32)
	for _, in := range []string{digest, "  " + strings.ToUpper(digest) + "\n"} {
		got, err := ParseTrustDigest(in)
		if err != nil || got != digest {
			t.Errorf("ParseTrustDigest(%q) = %q, %v; want %q", in, got, err, digest)
		}
	}
	for _, in := range []string{"", "1", "true", digest[:12], digest[:63] + "z"} {
		if _, err := ParseTrustDigest(in); err == nil {
			t.Errorf("ParseTrustDigest(%q) unexpectedly succeeded", in)
		}
	}
}

// Trust digests must be computed from one unambiguous reading of the evidence. A duplicate member
// in a case or manifest cannot be allowed to hash one value while another reader sees another.
func TestTrustChangesRejectsDuplicateJSONKeys(t *testing.T) {
	_, crate, base := newTrustRepo(t)

	writeTrustFile(t, crate, "cases.jsonl", `{"fn":"f","args":[""],"ok":"","fn":"g"}
`)
	_, err := TrustChanges(crate, base, nil)
	if err == nil || !strings.Contains(err.Error(), "duplicate JSON key") {
		t.Fatalf("TrustChanges with duplicate case member error = %v, want duplicate JSON key", err)
	}

	writeTrustFile(t, crate, "cases.jsonl", trustTestCases)
	writeTrustFile(t, crate, "golang-anything.json", `{"unit":"src/u.ts","unit":"src/u.ts"}
`)
	_, err = TrustChanges(crate, base, nil)
	if err == nil || !strings.Contains(err.Error(), "duplicate JSON key") {
		t.Fatalf("TrustChanges with duplicate manifest member error = %v, want duplicate JSON key", err)
	}
}
