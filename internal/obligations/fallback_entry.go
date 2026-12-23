// This file ports the strict reader of upstream src/obligations/standing/fallbacks/entry.rs:
// one line of the fallbacks journal and the file `obligations fallbacks --write` stores
// (rust/obligations-fallbacks.jsonl). A line it does not understand is a fault, never an
// ignored line: all faults are listed at once with file:line, and nothing is applied if there
// is one. The builder of a reading (who records, explains or waives an entry) is not part of
// this port; it depends on the registry evidence readers the Go tree does not carry yet.

package obligations

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// FallbackStoredFile is where upstream `obligations fallbacks --write` stores entries, from the
// repository root.
const FallbackStoredFile = "rust/obligations-fallbacks.jsonl"

// Bounds of the generated front door journal (upstream src/front_door_journal.rs.in).
const (
	FallbackMaxFile       uint64 = 1024 * 1024
	FallbackMaxLine              = 64 * 1024
	FallbackHTTPStatusMin uint16 = 100
	FallbackHTTPStatusMax uint16 = 999
)

// FallbackAppKind is the shape of the application whose journal is read.
type FallbackAppKind string

// The shapes a journal can belong to. A library has no front door to journal.
const (
	FallbackAppCLI     FallbackAppKind = "cli"
	FallbackAppHTTP    FallbackAppKind = "http"
	FallbackAppLibrary FallbackAppKind = "library"
)

// FallbackDigest is the length and fingerprint pair of a stdin or request body that the journal
// does not keep.
type FallbackDigest struct {
	Bytes uint64
	FNV   string
}

// FallbackIdentity is what the front door handed back to the original, without the status.
// Kind selects which fields are meaningful: cli (Args, Lossy, Stdin), http (Method, Path, Body),
// skipped and truncated (Bytes, FNV).
type FallbackIdentity struct {
	Kind   string
	Args   []string
	Lossy  bool
	Stdin  *FallbackDigest
	Method string
	Path   string
	Body   *FallbackDigest
	Bytes  uint64
	FNV    string
}

// FallbackEntry is a distinct entry of the journal, with what the original answered.
type FallbackEntry struct {
	Identity FallbackIdentity
	// Status is the exit code (cli) or the HTTP status (http, nil when the original did not
	// answer).
	Status *uint16
}

// Served reports whether the original served the entry: exit 0, or a 2xx response.
func (e FallbackEntry) Served() bool {
	if e.Status == nil {
		return false
	}
	code := *e.Status
	switch e.Identity.Kind {
	case "cli":
		return code == 0
	case "http":
		return code >= 200 && code <= 299
	}
	return false
}

// KindName is cli, http, skipped or truncated: the kind of the line.
func (e FallbackEntry) KindName() string { return e.Identity.Kind }

// IsUnreadable reports an entry nothing is known about (too long, or after the end of a full
// journal).
func (e FallbackEntry) IsUnreadable() bool {
	return e.Identity.Kind == "skipped" || e.Identity.Kind == "truncated"
}

// canonicalID is the JSON canonical form of the identity hashed into the id.
func (id FallbackIdentity) canonicalID() string {
	var list []any
	switch id.Kind {
	case "cli":
		args := id.Args
		if args == nil {
			args = []string{}
		}
		list = []any{args, id.Lossy, digestBytes(id.Stdin), digestFNV(id.Stdin)}
	case "http":
		list = []any{id.Method, id.Path, digestBytes(id.Body), digestFNV(id.Body)}
	default:
		list = []any{id.Bytes, id.FNV}
	}
	raw, _ := marshalJSONNoEscape(list)
	return string(raw)
}

func digestBytes(d *FallbackDigest) any {
	if d == nil {
		return nil
	}
	return d.Bytes
}

func digestFNV(d *FallbackDigest) any {
	if d == nil {
		return nil
	}
	return d.FNV
}

// ID is `fallback:cli#<16 hex>` or `fallback:http#<16 hex>`: the FNV-1a fingerprint of the
// canonical identity (the status is not part of it).
func (e FallbackEntry) ID() string {
	return fmt.Sprintf("fallback:%s#%s", e.Identity.Kind, Fingerprint([]byte(e.Identity.canonicalID())))
}

// Digest is the 16 digits of the id, to name a case.
func (e FallbackEntry) Digest() string {
	id := e.ID()
	if i := strings.LastIndexByte(id, '#'); i >= 0 {
		return id[i+1:]
	}
	return ""
}

// shownArg quotes an argument only when it would otherwise read ambiguously.
func shownArg(arg string) string {
	if arg != "" && strings.IndexFunc(arg, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
			strings.ContainsRune("-_./=:@%+,", r))
	}) < 0 {
		return arg
	}
	return strconv.Quote(arg)
}

// Summary is a readable line: the command line or the request.
func (e FallbackEntry) Summary() string {
	switch e.Identity.Kind {
	case "cli":
		words := make([]string, len(e.Identity.Args))
		for i, a := range e.Identity.Args {
			words[i] = shownArg(a)
		}
		return strings.Join(words, " ")
	case "http":
		return e.Identity.Method + " " + e.Identity.Path
	case "skipped":
		return fmt.Sprintf("<a fallback of %d bytes (fnv %s), too long to be journaled>", e.Identity.Bytes, e.Identity.FNV)
	case "truncated":
		return fmt.Sprintf("<the journal was cut after %d bytes (fnv %s)>", e.Identity.Bytes, e.Identity.FNV)
	}
	return ""
}

// StoredLine is the line `--write` stores: the identity and the status only.
func (e FallbackEntry) StoredLine() string {
	line := map[string]any{"v": 1}
	switch e.Identity.Kind {
	case "cli":
		line["kind"] = "cli"
		args := e.Identity.Args
		if args == nil {
			args = []string{}
		}
		line["args"] = args
		if e.Identity.Lossy {
			line["lossy"] = true
		}
		if d := e.Identity.Stdin; d != nil {
			line["stdin_bytes"] = d.Bytes
			line["stdin_fnv"] = d.FNV
		}
	case "http":
		line["kind"] = "http"
		line["method"] = e.Identity.Method
		line["path"] = e.Identity.Path
		if d := e.Identity.Body; d != nil {
			line["body_bytes"] = d.Bytes
			line["body_fnv"] = d.FNV
		}
	default:
		line["kind"] = e.Identity.Kind
		line["bytes"] = e.Identity.Bytes
		line["fnv"] = e.Identity.FNV
	}
	if e.Status != nil {
		line["status"] = *e.Status
	}
	raw, _ := marshalJSONNoEscape(line)
	return string(raw)
}

func marshalJSONNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// FallbackLine is one read entry with the line number it came from (from 1).
type FallbackLine struct {
	Line  int
	Entry FallbackEntry
}

// FallbackRead is what a reading of the journal gives.
type FallbackRead struct {
	Entries []FallbackLine
	// Skipped is the count of `skipped` lines (too long to be written).
	Skipped int
	Faults  []string
}

// ReadFallbackJournal reads text, the content of the journal named label, for an application of
// kind app. A line of another kind is a fault: it was not written by this app's front door.
func ReadFallbackJournal(text, label string, app FallbackAppKind) FallbackRead {
	return readFallbacks(text, label, app, false)
}

// ReadFallbackStored reads the file stored by `--write`: like a journal, and it also accepts the
// `truncated` line (a journal that reached its bound), which the front door never writes.
func ReadFallbackStored(text, label string, app FallbackAppKind) FallbackRead {
	return readFallbacks(text, label, app, true)
}

type jsonPair struct {
	key   string
	value any
}

// parseJSONPairs decodes one JSON object keeping duplicate keys, which encoding/json maps would
// silently collapse. Duplicates are reported by the caller.
func parseJSONPairs(line string) ([]jsonPair, error) {
	dec := json.NewDecoder(strings.NewReader(line))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, fmt.Errorf("not a JSON object")
	}
	var pairs []jsonPair
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, fmt.Errorf("not a JSON object")
		}
		var value any
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		pairs = append(pairs, jsonPair{key: key, value: value})
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, fmt.Errorf("not a JSON object")
	}
	if _, err := dec.Token(); err == nil {
		return nil, fmt.Errorf("not a JSON object")
	}
	return pairs, nil
}

func readFallbacks(text, label string, app FallbackAppKind, stored bool) FallbackRead {
	var out FallbackRead
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for i, line := range lines {
		n := i + 1
		if strings.TrimSpace(line) == "" {
			continue
		}
		var faults []string
		var entry FallbackEntry
		ok := false
		if len(line) > FallbackMaxLine {
			faults = append(faults, fmt.Sprintf("the line is %d bytes, longer than a front door writes", len(line)))
		} else {
			pairs, err := parseJSONPairs(line)
			if err != nil {
				faults = append(faults, "not a JSON object: "+err.Error())
			} else {
				entry, ok = fallbackLineOf(pairs, app, stored, &faults)
				if !ok || len(faults) > 0 {
					ok = false
				}
			}
		}
		if ok {
			if entry.Identity.Kind == "skipped" {
				out.Skipped++
			}
			out.Entries = append(out.Entries, FallbackLine{Line: n, Entry: entry})
		}
		for _, f := range faults {
			out.Faults = append(out.Faults, fmt.Sprintf("%s:%d: %s", label, n, f))
		}
	}
	return out
}

var (
	fallbackCommonKeys = map[string]bool{"v": true, "kind": true}
	fallbackCLIKeys    = map[string]bool{"args": true, "lossy": true, "stdin_bytes": true, "stdin_fnv": true, "status": true}
	fallbackHTTPKeys   = map[string]bool{"method": true, "path": true, "body_bytes": true, "body_fnv": true, "status": true}
	fallbackBytesKeys  = map[string]bool{"bytes": true, "fnv": true}
)

func fallbackLineOf(pairs []jsonPair, app FallbackAppKind, stored bool, faults *[]string) (FallbackEntry, bool) {
	seen := map[string]any{}
	var order []string
	for _, p := range pairs {
		if _, dup := seen[p.key]; dup {
			*faults = append(*faults, fmt.Sprintf("the key `%s` is written twice", p.key))
		} else {
			order = append(order, p.key)
		}
		seen[p.key] = p.value
	}
	if v, ok := seen["v"]; !ok {
		*faults = append(*faults, "`v` must be the number 1")
	} else if n, ok := asUint(v); !ok || n != 1 {
		if ok {
			*faults = append(*faults, fmt.Sprintf("`v` is %d: this reader knows version 1", n))
		} else {
			*faults = append(*faults, "`v` must be the number 1")
		}
	}
	kind := ""
	if raw, ok := seen["kind"]; !ok {
		*faults = append(*faults, "`kind` must be a string: cli, http or skipped")
		return FallbackEntry{}, false
	} else if k, ok := raw.(string); !ok {
		*faults = append(*faults, "`kind` must be a string: cli, http or skipped")
		return FallbackEntry{}, false
	} else if k == "cli" || k == "http" || k == "skipped" || (k == "truncated" && stored) {
		kind = k
	} else {
		*faults = append(*faults, fmt.Sprintf("`kind` is %q: expected cli, http or skipped", k))
		return FallbackEntry{}, false
	}
	var allowed map[string]bool
	switch kind {
	case "cli":
		allowed = fallbackCLIKeys
	case "http":
		allowed = fallbackHTTPKeys
	default:
		allowed = fallbackBytesKeys
	}
	for _, key := range order {
		if !fallbackCommonKeys[key] && !allowed[key] {
			*faults = append(*faults, fmt.Sprintf("unknown key `%s` in a `%s` line", key, kind))
		}
	}
	if kind == "skipped" || kind == "truncated" {
		d, ok := fallbackDigest(seen, "bytes", "fnv", faults)
		if !ok {
			if _, hasB := seen["bytes"]; !hasB {
				if _, hasF := seen["fnv"]; !hasF {
					*faults = append(*faults, fmt.Sprintf("a `%s` line needs `bytes` and `fnv` (16 lowercase hexadecimal digits)", kind))
				}
			}
			return FallbackEntry{}, false
		}
		id := FallbackIdentity{Kind: kind}
		if kind == "skipped" {
			id.Kind = "skipped"
		}
		id.Bytes, id.FNV = d.Bytes, d.FNV
		return FallbackEntry{Identity: id}, len(*faults) == 0
	}
	if app == FallbackAppLibrary {
		*faults = append(*faults, fmt.Sprintf("a `%s` line in a library: a library has no front door to journal", kind))
		return FallbackEntry{}, false
	}
	if (kind == "cli" && app != FallbackAppCLI) || (kind == "http" && app != FallbackAppHTTP) {
		other := "an HTTP"
		if kind == "http" {
			other = "a CLI"
		}
		*faults = append(*faults, fmt.Sprintf("a `%s` line, but this is %s application", kind, other))
		return FallbackEntry{}, false
	}
	var identity FallbackIdentity
	identity.Kind = kind
	if kind == "cli" {
		identity = fallbackCLIIdentity(seen, faults)
	} else {
		identity = fallbackHTTPIdentity(seen, faults)
	}
	status := fallbackStatusOf(seen, kind == "cli", faults)
	return FallbackEntry{Identity: identity, Status: status}, len(*faults) == 0
}

func fallbackCLIIdentity(seen map[string]any, faults *[]string) FallbackIdentity {
	id := FallbackIdentity{Kind: "cli", Args: []string{}}
	raw, ok := seen["args"]
	if !ok {
		*faults = append(*faults, "`args` must be an array of strings")
	} else if list, ok := raw.([]any); !ok {
		*faults = append(*faults, "`args` must be an array of strings")
	} else {
		for _, item := range list {
			s, ok := item.(string)
			if !ok {
				*faults = append(*faults, "`args` holds something that is not a string")
				break
			}
			id.Args = append(id.Args, s)
		}
	}
	if v, ok := seen["lossy"]; ok {
		if b, ok := v.(bool); ok && b {
			id.Lossy = true
		} else {
			*faults = append(*faults, "`lossy` is written only as `true`")
		}
	}
	id.Stdin = fallbackDigestPtr(seen, "stdin_bytes", "stdin_fnv", faults)
	return id
}

func fallbackHTTPIdentity(seen map[string]any, faults *[]string) FallbackIdentity {
	id := FallbackIdentity{Kind: "http"}
	if m, ok := seen["method"].(string); ok && m != "" && isASCIIGraphic(m) {
		id.Method = m
	} else {
		*faults = append(*faults, "`method` must be a word without spaces")
	}
	if p, ok := seen["path"].(string); ok && strings.HasPrefix(p, "/") {
		id.Path = p
	} else {
		*faults = append(*faults, "`path` must be a string that starts with /")
	}
	id.Body = fallbackDigestPtr(seen, "body_bytes", "body_fnv", faults)
	if id.Body != nil && id.Body.Bytes == 0 {
		*faults = append(*faults, "`body_bytes` is 0: a request without a body writes neither key")
	}
	return id
}

func isASCIIGraphic(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

func fallbackDigestPtr(seen map[string]any, bytesKey, fnvKey string, faults *[]string) *FallbackDigest {
	d, ok := fallbackDigest(seen, bytesKey, fnvKey, faults)
	if !ok {
		return nil
	}
	return &d
}

// fallbackDigest reads the length and fingerprint pair: both or neither, the fingerprint as 16
// lowercase hexadecimal digits. A missing pair is (zero, nil) with no fault.
func fallbackDigest(seen map[string]any, bytesKey, fnvKey string, faults *[]string) (FallbackDigest, bool) {
	bv, hasB := seen[bytesKey]
	fv, hasF := seen[fnvKey]
	if !hasB && !hasF {
		return FallbackDigest{}, false
	}
	if hasB != hasF {
		*faults = append(*faults, fmt.Sprintf("`%s` and `%s` are written together or not at all", bytesKey, fnvKey))
		return FallbackDigest{}, false
	}
	n, okB := asUint(bv)
	if !okB {
		*faults = append(*faults, fmt.Sprintf("`%s` must be a whole number", bytesKey))
	}
	f, okF := fv.(string)
	if !okF || len(f) != 16 || !isLowerHex(f) {
		*faults = append(*faults, fmt.Sprintf("`%s` must be 16 lowercase hexadecimal digits", fnvKey))
		okF = false
	}
	if !okB || !okF {
		return FallbackDigest{}, false
	}
	return FallbackDigest{Bytes: n, FNV: f}, true
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func fallbackStatusOf(seen map[string]any, cli bool, faults *[]string) *uint16 {
	raw, ok := seen["status"]
	if !ok {
		if cli {
			*faults = append(*faults, "`status` is missing")
		}
		return nil
	}
	n, ok := asUint(raw)
	if ok {
		if cli && n <= 255 {
			code := uint16(n)
			return &code
		}
		if !cli && n >= uint64(FallbackHTTPStatusMin) && n <= uint64(FallbackHTTPStatusMax) {
			code := uint16(n)
			return &code
		}
	}
	*faults = append(*faults, fmt.Sprintf("`status` must be an exit code, 0 to 255"))
	if !cli {
		(*faults)[len(*faults)-1] = fmt.Sprintf("`status` must be an HTTP status, %d to %d", FallbackHTTPStatusMin, FallbackHTTPStatusMax)
	}
	return nil
}

// asUint accepts a JSON number that is a non-negative whole number.
func asUint(v any) (uint64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	s := n.String()
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	u, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return u, true
}

// MergeFallbacks keeps one entry per identity, the best answer kept: an entry the original
// served once is served, even if another time it refused it. Sorted by canonical identity.
func MergeFallbacks(entries []FallbackEntry) []FallbackEntry {
	by := map[string]FallbackEntry{}
	for _, entry := range entries {
		key := entry.Identity.canonicalID()
		kept, ok := by[key]
		if !ok {
			by[key] = entry
			continue
		}
		better := false
		switch {
		case !kept.Served() && entry.Served():
			better = true
		case kept.Served() && !entry.Served():
			better = false
		default:
			better = statusLess(entry.Status, kept.Status)
		}
		if better {
			by[key] = entry
		}
	}
	out := make([]FallbackEntry, 0, len(by))
	for _, e := range by {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Identity.canonicalID() < out[j].Identity.canonicalID()
	})
	return out
}

// statusLess is `entry.status < kept.status` with None ordered before Some (as Rust's Option).
func statusLess(a, b *uint16) bool {
	if a == nil {
		return b != nil
	}
	if b == nil {
		return false
	}
	return *a < *b
}

// FallbackCollisions returns the ids that two distinct identities share: the id is a 64-bit
// fingerprint, and two entries that share it could be neither waived nor counted separately.
// The same identity twice is not a collision.
func FallbackCollisions(entries []FallbackEntry, idOf func(FallbackEntry) string) []string {
	if idOf == nil {
		idOf = FallbackEntry.ID
	}
	seen := map[string]FallbackIdentity{}
	var out []string
	for _, entry := range entries {
		id := idOf(entry)
		other, ok := seen[id]
		if !ok {
			seen[id] = entry.Identity
			continue
		}
		if other.canonicalID() != entry.Identity.canonicalID() {
			out = append(out, fmt.Sprintf("two different entries have the id %s: %v and %v", id, other, entry.Identity))
		}
	}
	return out
}
