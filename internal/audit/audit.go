// Package audit records and reads the small JSONL trail of enable/disable/gate/build actions.
package audit

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// File is this Go port's repository-relative audit log. The upstream Rust tool writes
// rust/audit.jsonl; the Go tool keeps the same change log under the crate work folder.
const File = "work/audit.jsonl"

// Entry is one audited action.
//
// The upstream ("change") fields and the earlier Go ("at/result/detail") fields share this
// type so existing callers of Read can keep using the same entry values. Crate is the legacy
// crate path and CrateName is the upstream crate name; both serialize as "crate", as the two
// formats do.
type Entry struct {
	// UTC, to the second: 2026-11-28T10:15:03Z.
	Time string `json:"time"`
	// The command that made the change: enable, disable, gate, app wire, app lift or go.
	Command string `json:"command"`
	// on, off, gate, wire or lift.
	Change string `json:"change"`
	Unit   string `json:"unit,omitempty"`
	// CrateName is upstream's crate: the crate name recorded with the change.
	CrateName string `json:"-"`
	// CrateDir is the crate folder, relative to the repository.
	CrateDir string `json:"crate_dir,omitempty"`
	// on: the functions that run in Go now. off: the ones back in the original.
	Functions []string `json:"functions,omitempty"`
	// Source files the switch edited, relative to the repository.
	Files []string `json:"files,omitempty"`
	// Switched on with --force: the recorded cases were not checked first.
	Forced bool `json:"forced,omitempty"`
	// only or partial when enable switched on a subset.
	Selection string `json:"selection,omitempty"`
	// Wired with --skip-gate.
	SkippedGate bool `json:"skipped_gate,omitempty"`
	// Recorded cases matched: the last diff (on), gate's behavior check (gate), or the
	// replay (wire, lift).
	Cases *Count      `json:"cases,omitempty"`
	Gate  *GateResult `json:"gate,omitempty"`
	// wire: the commands, routes or API the unit answers now.
	Routes []string `json:"routes,omitempty"`
	// lift: the unit crates that became plain libraries.
	Units   []string       `json:"units,omitempty"`
	Version string         `json:"version"`
	Commit  string         `json:"commit,omitempty"`
	Dirty   *bool          `json:"dirty,omitempty"`
	Port    string         `json:"port,omitempty"`
	Inputs  string         `json:"inputs,omitempty"`
	Replay  string         `json:"replay,omitempty"`
	HeldOut *HeldOutCounts `json:"held_out,omitempty"`
	// What the verdict leaned on besides its checks: a loosened comparison, an --accept-*
	// flag, the recorded-literal and INFALLIBLE marks, a legacy recording, a forced switch
	// with the checks it skipped.
	Notes []string `json:"notes,omitempty"`

	// Earlier Go audit fields, kept for existing log readers.
	At     string `json:"at,omitempty"`
	Crate  string `json:"crate,omitempty"`
	Result string `json:"result,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// Count is a matched/total pair recorded with a change.
type Count struct {
	Matched int `json:"matched"`
	Total   int `json:"total"`
}

// GateResult is the outcome of the checks in a gate run.
type GateResult struct {
	Passed       bool     `json:"passed"`
	ChecksPassed int      `json:"checks_passed"`
	Checks       int      `json:"checks"`
	Failed       []string `json:"failed,omitempty"`
	NotRun       []string `json:"not_run,omitempty"`
}

// HeldOutCounts is the held-out evidence recorded on a gate entry.
type HeldOutCounts struct {
	Requested        int    `json:"requested"`
	Seed             uint64 `json:"seed"`
	Fresh            int    `json:"fresh"`
	Explored         int    `json:"explored"`
	Perturbed        int    `json:"perturbed"`
	Accepted         int    `json:"accepted"`
	Failed           int    `json:"failed"`
	IllTyped         int    `json:"ill_typed"`
	Boundary         int    `json:"boundary"`
	Nondeterministic int    `json:"nondeterministic"`
	Unanswered       int    `json:"unanswered"`
	AskedAgain       int    `json:"asked_again"`
	Changed          int    `json:"changed"`
}

// Log is the repository's audit log, oldest entry first.
type Log struct {
	File string
	// Oldest first, as appended.
	Entries []Entry
	// Lines that are not an entry (a torn write, a hand edit, bytes that are not UTF-8).
	Unreadable int
}

type entryFields Entry

func (e Entry) legacy() bool {
	return e.At != "" || e.Result != "" || e.Detail != ""
}

// MarshalJSON keeps both the upstream change format and the earlier Go entry format. Crate
// is the one key whose meaning differs between the two, so it is chosen from the fields set.
func (e Entry) MarshalJSON() ([]byte, error) {
	raw, err := json.Marshal(entryFields(e))
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	if e.legacy() {
		// The earlier format had no time, change or version keys.
		for _, key := range []string{"time", "change", "version"} {
			if v, ok := fields[key]; ok && string(v) == `""` {
				delete(fields, key)
			}
		}
	}
	crate := e.CrateName
	if e.legacy() && e.Crate != "" {
		crate = e.Crate
	} else if crate == "" {
		crate = e.Crate
	}
	if crate != "" {
		value, err := json.Marshal(crate)
		if err != nil {
			return nil, err
		}
		fields["crate"] = value
	}
	return json.Marshal(fields)
}

// UnmarshalJSON accepts both entry formats and exposes "crate" through both crate fields.
func (e *Entry) UnmarshalJSON(raw []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	if fields == nil {
		return fmt.Errorf("audit entry is not an object")
	}
	crateRaw, hasCrate := fields["crate"]
	delete(fields, "crate")
	rest, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	var decoded entryFields
	if err := json.Unmarshal(rest, &decoded); err != nil {
		return err
	}
	*e = Entry(decoded)
	if hasCrate && strings.TrimSpace(string(crateRaw)) != "null" {
		var crate string
		if err := json.Unmarshal(crateRaw, &crate); err != nil {
			return err
		}
		e.Crate = crate
		e.CrateName = crate
	}
	return nil
}

func requireKeys(fields map[string]json.RawMessage, keys ...string) error {
	for _, key := range keys {
		value, ok := fields[key]
		if !ok || strings.TrimSpace(string(value)) == "null" {
			return fmt.Errorf("missing %s", key)
		}
	}
	return nil
}

// UnmarshalJSON requires the two upstream Count fields and rejects negative counts.
func (c *Count) UnmarshalJSON(raw []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	if err := requireKeys(fields, "matched", "total"); err != nil {
		return err
	}
	type plain Count
	var decoded plain
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return err
	}
	if decoded.Matched < 0 || decoded.Total < 0 {
		return fmt.Errorf("audit count is negative")
	}
	*c = Count(decoded)
	return nil
}

// UnmarshalJSON requires the upstream GateResult fields; failed and not_run default to empty.
func (g *GateResult) UnmarshalJSON(raw []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	if err := requireKeys(fields, "passed", "checks_passed", "checks"); err != nil {
		return err
	}
	type plain GateResult
	var decoded plain
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return err
	}
	if decoded.ChecksPassed < 0 || decoded.Checks < 0 {
		return fmt.Errorf("audit gate count is negative")
	}
	*g = GateResult(decoded)
	return nil
}

func isString(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	return strings.HasPrefix(trimmed, `"`)
}

// ReadLog reads <root>/work/audit.jsonl. A missing file is an empty log; a missing root is
// an error. Entries are returned oldest first. Torn, non-UTF-8 and non-entry lines are
// counted in Unreadable and do not stop the rest of the log from being read.
func ReadLog(root string) (Log, error) {
	if _, err := os.Stat(root); err != nil {
		if os.IsNotExist(err) {
			return Log{}, fmt.Errorf("no folder %s", root)
		}
		return Log{}, err
	}
	repo := root
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		repo = resolved
	}
	if abs, err := filepath.Abs(repo); err == nil {
		repo = abs
	}
	file := filepath.Join(repo, File)
	data, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) {
		return Log{}, fmt.Errorf("reading %s: %w", file, err)
	}
	if os.IsNotExist(err) {
		data = nil
	}
	log := Log{File: file, Entries: []Entry{}}
	if len(data) >= 3 && data[0] == 0xef && data[1] == 0xbb && data[2] == 0xbf {
		data = data[3:]
	}
	for _, line := range strings.Split(string(data), "\n") {
		// Check UTF-8 before trimming: a write cut inside a character is a torn line.
		if !utf8.ValidString(line) {
			log.Unreadable++
			continue
		}
		line = strings.TrimSuffix(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &fields); err != nil || fields == nil {
			log.Unreadable++
			continue
		}
		if !isString(fields["time"]) || !isString(fields["command"]) ||
			!isString(fields["change"]) || !isString(fields["version"]) {
			log.Unreadable++
			continue
		}
		var entry Entry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			log.Unreadable++
			continue
		}
		log.Entries = append(log.Entries, entry)
	}
	return log, nil
}

func lockFile(f *os.File) error {
	return lockFileHandle(f)
}

func unlockFile(f *os.File) {
	unlockFileHandle(f)
}

// AppendEntry appends one entry to <repo>/work/audit.jsonl. A file whose last line was torn
// gets a newline first, so the new entry stays readable; nothing already in the file changes.
// The file is locked from that check to the write, so another process's line cannot come
// between them.
func AppendEntry(repo string, entry Entry) error {
	path := filepath.Join(repo, File)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", filepath.Dir(path), err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("opening %s: %w", path, err)
	}
	defer f.Close()
	if err := lockFile(f); err != nil {
		return fmt.Errorf("locking %s: %w", path, err)
	}
	defer unlockFile(f)
	line, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat %s: %w", path, err)
	}
	if info.Size() > 0 {
		var last [1]byte
		if _, err := f.ReadAt(last[:], info.Size()-1); err != nil {
			return fmt.Errorf("reading %s: %w", path, err)
		}
		if last[0] != '\n' {
			line = append([]byte{'\n'}, line...)
		}
	}
	if _, err := f.Write(line); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// Append writes an entry to <crate>/work/audit.jsonl.
func Append(crateDir, command, result, detail string) error {
	work := filepath.Join(crateDir, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		return err
	}
	entry := Entry{At: time.Now().UTC().Format(time.RFC3339Nano), Command: command, Crate: crateDir, Result: result, Detail: detail}
	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(work, "audit.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(raw, '\n'))
	return err
}

// Read collects audit entries from <repo>/work/audit.jsonl and nested crate work folders.
func Read(repo string) ([]Entry, error) {
	var out []Entry
	err := filepath.WalkDir(repo, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "node_modules" || name == "vendor" || name == "target" || name == "dist" || name == "__pycache__" {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Base(path) != "audit.jsonl" || filepath.Base(filepath.Dir(path)) != "work" {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			var e Entry
			if json.Unmarshal([]byte(line), &e) == nil {
				out = append(out, e)
			}
		}
		return sc.Err()
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At < out[j].At })
	return out, nil
}

// UTC formats seconds since the Unix epoch as YYYY-MM-DDTHH:MM:SSZ.
func UTC(secs uint64) string {
	days := int64(secs / 86_400)
	rem := secs % 86_400
	// Howard Hinnant's civil_from_days.
	z := days + 719_468
	era := z / 146_097
	doe := z % 146_097
	yoe := (doe - doe/1_460 + doe/36_524 - doe/146_096) / 365
	doy := doe - (365*yoe + yoe/4 - yoe/100)
	mp := (5*doy + 2) / 153
	day := doy - (153*mp+2)/5 + 1
	month := mp + 3
	if mp >= 10 {
		month = mp - 9
	}
	year := yoe + era*400
	if month <= 2 {
		year++
	}
	return fmt.Sprintf("%04d-%02d-%02dT%02d:%02d:%02dZ",
		year, month, day, rem/3_600, rem%3_600/60, rem%60)
}

// Commit returns the full HEAD commit of repo, or empty when unavailable.
func Commit(repo string) string {
	out, err := exec.Command("git", "-C", repo, "rev-parse", "--verify", "--quiet", "HEAD").Output()
	if err != nil {
		return ""
	}
	hash := strings.TrimSpace(string(out))
	if len(hash) < 40 {
		return ""
	}
	for _, c := range hash {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return ""
		}
	}
	return hash
}

func counted(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func ratio(matched, total int, word string) string {
	parts := strings.SplitN(counted(total, word), " ", 2)
	if len(parts) == 2 {
		return fmt.Sprintf("%d/%d %s", matched, total, parts[1])
	}
	return fmt.Sprintf("%d/%d %s", matched, total, word)
}

func count(c *Count) string {
	if c == nil {
		return ""
	}
	return fmt.Sprintf("%d/%d", c.Matched, c.Total)
}

// Summary returns one line on what the entry changed, for log and the map.
func Summary(e Entry) string {
	var out string
	switch e.Change {
	// No file was written: the unit was on already, as off says for one that was not on.
	case "on":
		if len(e.Files) == 0 {
			out = "switched on (it was already on)"
		} else {
			out = "switched on"
			if e.Selection != "" {
				out += fmt.Sprintf(" (--%s)", e.Selection)
			}
			if e.Forced {
				out += ", FORCED"
				if e.Cases != nil {
					out += ", last diff " + count(e.Cases)
				} else {
					out += ", never diffed"
				}
			} else if e.Cases != nil {
				verb := "match"
				if e.Cases.Total == 1 {
					verb = "matches"
				}
				out += fmt.Sprintf(", %s %s", ratio(e.Cases.Matched, e.Cases.Total, "case"), verb)
			}
		}
	case "off":
		switch {
		case len(e.Files) == 0 && len(e.Notes) != 0:
			out = "disable incomplete (no files changed)"
		case len(e.Notes) != 0:
			out = "disable changed files (see warnings)"
		case len(e.Files) == 0:
			out = "switched off (it was not on)"
		default:
			out = "switched off"
		}
	case "gate":
		switch {
		case e.Gate != nil && e.Gate.Passed:
			out = fmt.Sprintf("gate passed, %s", ratio(e.Gate.ChecksPassed, e.Gate.Checks, "check"))
		case e.Gate != nil:
			out = fmt.Sprintf("gate FAILED (%s), %s", strings.Join(e.Gate.Failed, ", "),
				ratio(e.Gate.ChecksPassed, e.Gate.Checks, "check"))
		default:
			out = "gate"
		}
	case "wire":
		out = "wired to " + strings.Join(e.Routes, ", ")
		if e.SkippedGate {
			out += ", gate SKIPPED"
		}
	case "lift":
		out = fmt.Sprintf("lifted to pure Rust (%s)", counted(len(e.Units), "unit"))
	default:
		out = e.Change
	}
	switch e.Change {
	case "gate":
		if e.Cases != nil {
			out += fmt.Sprintf(", %s", ratio(e.Cases.Matched, e.Cases.Total, "case"))
		}
		if e.Gate != nil && len(e.Gate.NotRun) != 0 {
			out += ", not run: " + strings.Join(e.Gate.NotRun, ", ")
		}
	case "wire", "lift":
		if e.Cases != nil {
			out += ", replay " + count(e.Cases)
		}
	}
	return out
}

func takeChars(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}

// Text renders a log: a line per entry, then what it switched and where it ran.
func Text(log Log) string {
	var out strings.Builder
	if len(log.Entries) == 0 {
		if log.Unreadable == 0 {
			fmt.Fprintf(&out, "No changes logged yet in %s.\n", log.File)
		} else {
			line, was := "lines", "were"
			if log.Unreadable == 1 {
				line, was = "line", "was"
			}
			fmt.Fprintf(&out, "No entry in %s could be read: %d %s %s skipped.\n",
				log.File, log.Unreadable, line, was)
		}
		return out.String()
	}
	for _, e := range log.Entries {
		crateDir := e.CrateDir
		if crateDir == "" {
			crateDir = "rust/app"
		}
		fmt.Fprintf(&out, "%s  %s  %s  %s\n", e.Time, e.Command, crateDir, Summary(e))
		if len(e.Functions) != 0 {
			label := "in Rust"
			if e.Change == "off" {
				label = "back in the original"
			}
			fmt.Fprintf(&out, "    %s: %s\n", label, strings.Join(e.Functions, ", "))
		}
		if len(e.Units) != 0 {
			fmt.Fprintf(&out, "    units: %s\n", strings.Join(e.Units, ", "))
		}
		for _, note := range e.Notes {
			fmt.Fprintf(&out, "    note: %s\n", note)
		}
		fmt.Fprintf(&out, "    rust-anything %s", e.Version)
		if e.Commit != "" {
			fmt.Fprintf(&out, ", commit %s", takeChars(e.Commit, 12))
			if e.Dirty != nil && *e.Dirty {
				out.WriteString(" with changes it does not hold")
			}
		}
		if e.Port != "" {
			fmt.Fprintf(&out, ", port %s", e.Port)
		}
		out.WriteByte('\n')
	}
	if log.Unreadable > 0 {
		line, was := "lines", "were"
		if log.Unreadable == 1 {
			line, was = "line", "was"
		}
		fmt.Fprintf(&out, "%d %s in %s could not be read and %s skipped.\n",
			log.Unreadable, line, log.File, was)
	}
	return out.String()
}
