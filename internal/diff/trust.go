package diff

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// trustSchema versions the digest a reviewer approves. It covers the crate path and the exact
// findings, so approving one list never approves a later list that happens to read the same.
const trustSchema = "golang-anything/trust-changes@1"

// TrustChange is one way a crate's recorded evidence became weaker than at a git base. Text is
// safe to print: control and bidi characters are escaped. Content hashes the evidence that
// changed, so a swapped answer with an unchanged description still changes the list digest.
type TrustChange struct {
	Text    string `json:"text"`
	Content string `json:"content"`
}

// Line renders the finding as it appears in a gate message, with a short content id.
func (c TrustChange) Line() string {
	short := c.Content
	if len(short) > 12 {
		short = short[:12]
	}
	return fmt.Sprintf("%s [%s]", c.Text, short)
}

// TrustOutcome is the result of comparing a crate with a base revision.
type TrustOutcome struct {
	Base     string        `json:"base"`
	Commit   string        `json:"commit"`
	Crate    string        `json:"crate"`
	Missing  bool          `json:"missing,omitempty"`
	Changes  []TrustChange `json:"changes,omitempty"`
	Digest   string        `json:"digest"`
	Accepted bool          `json:"accepted,omitempty"`
}

// OK reports whether the comparison found no weaker evidence, the base has no crate here, or
// the reviewer accepted exactly this list. A missing crate is not compared, matching upstream's
// "new crate" result; callers that need proof should look at Missing.
func (o TrustOutcome) OK() bool { return o.Missing || len(o.Changes) == 0 || o.Accepted }

// ParseTrustDigest accepts the 64 hex digits printed for a trust-change list.
func ParseTrustDigest(text string) (string, error) {
	digest := strings.ToLower(strings.TrimSpace(text))
	if len(digest) == 64 {
		if _, err := hex.DecodeString(digest); err == nil {
			return digest, nil
		}
	}
	return "", errors.New("expected the 64 hex digits a trust-change list prints")
}

// TrustChanges compares recorded cases and manifest exports in crateDir's working tree with the
// same crate at base. It reports only weakenings: a changed recorded answer, a removed recorded
// call, a removed export, or a changed export signature (including blocking it). Added cases,
// added exports and moved source lines are honest changes and are not reported.
//
// This is a bounded port of upstream src/guard.rs: it covers golang-anything.json and
// cases.jsonl only. Gate settings, known differences/failures, test and assertion counts, stale
// marks and the original's own diff are outside this slice.
func TrustChanges(crateDir, base string, accepted []string) (TrustOutcome, error) {
	if strings.TrimSpace(base) == "" || strings.HasPrefix(base, "-") {
		return TrustOutcome{}, fmt.Errorf("trust base needs a commit, branch or tag, not %q", base)
	}
	dir, err := canonicalDir(crateDir)
	if err != nil {
		return TrustOutcome{}, err
	}
	root, err := gitLine(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return TrustOutcome{}, fmt.Errorf("trust: %s is not in a git repository: %w", crateDir, err)
	}
	repo, err := canonicalDir(root)
	if err != nil {
		return TrustOutcome{}, err
	}
	rel, err := filepath.Rel(repo, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return TrustOutcome{}, fmt.Errorf("trust: the crate %s is outside its repository %s", dir, repo)
	}
	cratePath := filepath.ToSlash(rel)
	if cratePath == "." {
		cratePath = ""
	}
	commit, err := gitLine(repo, "rev-parse", "--verify", "--quiet", base+"^{commit}")
	if err != nil {
		return TrustOutcome{}, fmt.Errorf("this clone has no commit %q. Fetch it: %s", base, fetchHint(base))
	}
	out := TrustOutcome{Base: base, Commit: commit, Crate: cratePath}

	before, err := readTrustSnapshot(repo, commit, cratePath)
	if err != nil {
		return TrustOutcome{}, err
	}
	if before.missing {
		out.Missing = true
		out.Digest = trustDigest(cratePath, nil)
		return out, nil
	}
	now, err := readTrustWorking(dir)
	if err != nil {
		return TrustOutcome{}, err
	}
	changes := trustChanges(before, now)
	out.Changes = changes
	out.Digest = trustDigest(cratePath, changes)
	for _, a := range accepted {
		if a == out.Digest {
			out.Accepted = true
			break
		}
	}
	return out, nil
}

func canonicalDir(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(real)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", dir)
	}
	return real, nil
}

func fetchHint(base string) string {
	if branch, ok := strings.CutPrefix(base, "origin/"); ok {
		return "git fetch origin " + strconv.Quote(branch)
	}
	if len(base) >= 7 && isHex(base) {
		return "git fetch origin " + strconv.Quote(base)
	}
	return "git fetch origin " + strconv.Quote(base) + ", then give --base FETCH_HEAD"
}

func isHex(s string) bool {
	for _, r := range s {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return s != ""
}

func gitLine(dir string, args ...string) (string, error) {
	raw, err := gitBytes(dir, args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

func gitBytes(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
		}
		return nil, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return out, nil
}

// readBaseFile returns the bytes of rel at commit and whether it exists there. A missing blob is
// not an error; a repository object that exists but cannot be read is.
func readBaseFile(repo, commit, rel string) ([]byte, bool, error) {
	spec := commit + ":" + rel
	cmd := exec.Command("git", "-C", repo, "cat-file", "-e", spec)
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return nil, false, nil
		}
		return nil, false, err
	}
	out, err := gitBytes(repo, "cat-file", "blob", spec)
	if err != nil {
		return nil, false, fmt.Errorf("git could not read %s at %s: %w", rel, commit, err)
	}
	return out, true, nil
}

type trustRow struct {
	name string
	call string
	id   string
}

type trustSnapshot struct {
	missing  bool
	manifest map[string]any
	hasMan   bool
	cases    []trustRow
}

func readTrustSnapshot(repo, commit, cratePath string) (trustSnapshot, error) {
	var s trustSnapshot
	if cratePath != "" {
		kind, err := gitBytes(repo, "cat-file", "-t", commit+":"+cratePath)
		if err != nil {
			s.missing = true
			return s, nil
		}
		if strings.TrimSpace(string(kind)) != "tree" {
			return s, fmt.Errorf("trust: %s at %s is not a directory", cratePath, commit)
		}
	}
	join := func(name string) string {
		if cratePath == "" {
			return name
		}
		return cratePath + "/" + name
	}
	rawManifest, ok, err := readBaseFile(repo, commit, join("golang-anything.json"))
	if err != nil {
		return s, err
	}
	if ok {
		s.hasMan = true
		if s.manifest, err = decodeTrustObject(rawManifest, "golang-anything.json"); err != nil {
			return s, err
		}
	}
	rawCases, ok, err := readBaseFile(repo, commit, join("cases.jsonl"))
	if err != nil {
		return s, err
	}
	if ok {
		if s.cases, err = parseTrustCases(rawCases); err != nil {
			return s, err
		}
	}
	return s, nil
}

func readTrustWorking(dir string) (trustSnapshot, error) {
	var s trustSnapshot
	rawManifest, err := os.ReadFile(filepath.Join(dir, "golang-anything.json"))
	switch {
	case err == nil:
		s.hasMan = true
		if s.manifest, err = decodeTrustObject(rawManifest, "golang-anything.json"); err != nil {
			return s, err
		}
	case os.IsNotExist(err):
	default:
		return s, err
	}
	rawCases, err := os.ReadFile(filepath.Join(dir, "cases.jsonl"))
	switch {
	case err == nil:
		if s.cases, err = parseTrustCases(rawCases); err != nil {
			return s, err
		}
	case os.IsNotExist(err):
	default:
		return s, err
	}
	return s, nil
}

func decodeTrustObject(raw []byte, what string) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, fmt.Errorf("%s: unexpected trailing data", what)
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s is not a JSON object", what)
	}
	return obj, nil
}

func parseTrustCases(raw []byte) ([]trustRow, error) {
	var rows []trustRow
	lines := strings.Split(strings.TrimPrefix(string(raw), "\ufeff"), "\n")
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(line))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return nil, fmt.Errorf("cases.jsonl line %d is not a recorded case: %w", i+1, err)
		}
		if err := dec.Decode(&struct{}{}); err != io.EOF {
			return nil, fmt.Errorf("cases.jsonl line %d is not a recorded case", i+1)
		}
		obj, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("cases.jsonl line %d is not a recorded case", i+1)
		}
		delete(obj, "from")
		name := "?"
		for _, key := range []string{"fn", "class"} {
			if s, ok := obj[key].(string); ok {
				name = s
				break
			}
		}
		callFields := make([]any, 6)
		for j, key := range []string{"fn", "args", "kwargs", "class", "ctor", "calls"} {
			callFields[j] = obj[key]
		}
		call, err := canonicalTrustJSON(callFields)
		if err != nil {
			return nil, err
		}
		id, err := canonicalTrustJSON(obj)
		if err != nil {
			return nil, err
		}
		rows = append(rows, trustRow{name: name, call: sha256Hex([]byte(call)), id: sha256Hex([]byte(id))})
	}
	return rows, nil
}

func sha256Hex(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// canonicalTrustJSON writes JSON the way serde_json does for these values: sorted object keys,
// no HTML escaping, and numbers kept as they were read.
func canonicalTrustJSON(v any) (string, error) {
	var b bytes.Buffer
	if err := writeCanonicalTrustJSON(&b, v); err != nil {
		return "", err
	}
	return b.String(), nil
}

func writeCanonicalTrustJSON(b *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case string:
		var q bytes.Buffer
		enc := json.NewEncoder(&q)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(x); err != nil {
			return err
		}
		b.Write(bytes.TrimRight(q.Bytes(), "\n"))
	case json.Number:
		b.WriteString(x.String())
	case []any:
		b.WriteByte('[')
		for i, item := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeCanonicalTrustJSON(b, item); err != nil {
				return err
			}
		}
		b.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeCanonicalTrustJSON(b, k); err != nil {
				return err
			}
			b.WriteByte(':')
			if err := writeCanonicalTrustJSON(b, x[k]); err != nil {
				return err
			}
		}
		b.WriteByte('}')
	default:
		return fmt.Errorf("trust: unsupported JSON value %T", v)
	}
	return nil
}

// safeTrustText escapes controls and bidi overrides so a case or export name cannot forge or
// visually rewrite the lines of a gate message.
func safeTrustText(text string) string {
	var b strings.Builder
	for _, r := range text {
		switch {
		case unicode.IsControl(r) || (r >= 0x2028 && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069):
			if r <= 0xffff {
				fmt.Fprintf(&b, "\\u%04x", r)
			} else {
				fmt.Fprintf(&b, "\\U%08x", r)
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func trustChange(text string, content any) TrustChange {
	shown := safeTrustText(text)
	encoded, err := canonicalTrustJSON(content)
	if err != nil {
		// All callers pass decoded JSON, so this cannot fail; keep a deterministic fallback.
		encoded = fmt.Sprint(content)
	}
	return TrustChange{Text: shown, Content: sha256Hex([]byte(encoded))}
}

func countTrust(n int, singular string) string {
	if n == 1 {
		return "1 " + singular
	}
	return fmt.Sprintf("%d %ss", n, singular)
}

func trustSurface(manifest map[string]any) map[string][]string {
	out := map[string][]string{}
	exports, _ := manifest["exports"].([]any)
	for _, entry := range exports {
		obj, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		name, _ := obj["name"].(string)
		encoded, err := canonicalTrustJSON(withoutTrustLines(obj))
		if err != nil {
			continue
		}
		key := fmt.Sprintf("function `%s`", name)
		out[key] = append(out[key], encoded)
	}
	return out
}

func withoutTrustLines(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, value := range x {
			if k == "line" {
				continue
			}
			out[k] = withoutTrustLines(value)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, value := range x {
			out[i] = withoutTrustLines(value)
		}
		return out
	default:
		return v
	}
}

func trustManifestChanges(before, now trustSnapshot, out *[]TrustChange) {
	if !now.hasMan {
		if before.hasMan {
			*out = append(*out, trustChange("golang-anything.json is gone", nil))
		}
		return
	}
	if !before.hasMan {
		return
	}
	if was, is := trustString(before.manifest["unit"]), trustString(now.manifest["unit"]); was != is {
		*out = append(*out, trustChange(
			fmt.Sprintf("golang-anything.json: the unit changed, %s -> %s", was, is),
			[]any{was, is},
		))
	}
	wasSurface := trustSurface(before.manifest)
	nowSurface := trustSurface(now.manifest)
	keys := make([]string, 0, len(wasSurface))
	for key := range wasSurface {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		was := wasSurface[key]
		is, ok := nowSurface[key]
		switch {
		case !ok:
			*out = append(*out, trustChange(
				fmt.Sprintf("golang-anything.json: %s is no longer checked", key), was))
		case !equalStrings(was, is):
			*out = append(*out, trustChange(
				fmt.Sprintf("golang-anything.json: the signature of %s changed", key), []any{was, is}))
		}
	}
}

func trustString(v any) string {
	s, _ := v.(string)
	return s
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func trustAdded(before, now []trustRow) []trustRow {
	left := make(map[[2]string]int, len(before))
	for _, row := range before {
		left[[2]string{row.name, row.id}]++
	}
	var out []trustRow
	for _, row := range now {
		key := [2]string{row.name, row.id}
		if left[key] > 0 {
			left[key]--
			continue
		}
		out = append(out, row)
	}
	return out
}

func trustCaseChanges(before, now trustSnapshot, out *[]TrustChange) {
	answers := map[string][]string{}
	for _, row := range trustAdded(before.cases, now.cases) {
		answers[row.call] = append(answers[row.call], row.id)
	}
	changed := map[string][][2]string{}
	gone := map[string][]string{}
	for _, row := range trustAdded(now.cases, before.cases) {
		ids := answers[row.call]
		if len(ids) > 0 {
			answer := ids[len(ids)-1]
			answers[row.call] = ids[:len(ids)-1]
			changed[row.name] = append(changed[row.name], [2]string{row.id, answer})
			continue
		}
		gone[row.name] = append(gone[row.name], row.id)
	}
	names := make([]string, 0, len(changed))
	for name := range changed {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		pairs := changed[name]
		sort.Slice(pairs, func(i, j int) bool {
			if pairs[i][0] != pairs[j][0] {
				return pairs[i][0] < pairs[j][0]
			}
			return pairs[i][1] < pairs[j][1]
		})
		content := make([]any, len(pairs))
		for i, pair := range pairs {
			content[i] = []any{pair[0], pair[1]}
		}
		*out = append(*out, trustChange(
			fmt.Sprintf("cases.jsonl: the recorded answer of %s of `%s` changed", countTrust(len(pairs), "call"), name),
			content,
		))
	}
	names = names[:0]
	for name := range gone {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		ids := gone[name]
		sort.Strings(ids)
		content := make([]any, len(ids))
		for i, id := range ids {
			content[i] = id
		}
		*out = append(*out, trustChange(
			fmt.Sprintf("cases.jsonl: %s of `%s` no longer recorded", countTrust(len(ids), "call"), name),
			content,
		))
	}
}

func trustChanges(before, now trustSnapshot) []TrustChange {
	var out []TrustChange
	trustManifestChanges(before, now, &out)
	trustCaseChanges(before, now, &out)
	return out
}

func trustDigest(cratePath string, changes []TrustChange) string {
	pairs := make([]any, len(changes))
	for i, ch := range changes {
		pairs[i] = []any{ch.Text, ch.Content}
	}
	encoded, err := canonicalTrustJSON([]any{trustSchema, cratePath, pairs})
	if err != nil {
		encoded = "[]"
	}
	return sha256Hex([]byte(encoded))
}
