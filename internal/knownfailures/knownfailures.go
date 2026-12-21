// Package knownfailures ports known-failures.txt parsing and progress rendering from known_failures.rs.
package knownfailures

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	File        = "known-failures.txt"
	History     = ".golang-anything/progress.jsonl"
	HistoryRuns = 100
)

const header = "# Cases the port does not match yet, one `<function> <case>` per line; the case is the hash\n" +
	"# `golang-anything diff --redact` prints for its arguments. `diff` and `gate` count a listed case\n" +
	"# that fails as a known failure. A listed case that passes fails the gate until its line is\n" +
	"# deleted (`golang-anything diff --prune-known-failures` deletes every such line).\n"

// Entry is one line of known-failures.txt.
type Entry struct {
	Line    int    `json:"line"`
	Name    string `json:"name"`
	Case    string `json:"case"`
	Written string `json:"written"`
}

// ID returns "<function> <case>".
func (e Entry) ID() string { return e.Name + " " + e.Case }

// Fixed is a listed case that no longer fails.
type Fixed struct {
	Line  int    `json:"line"`
	Entry string `json:"entry"`
}

// Progress is the known-failure summary printed by diff and gate.
type Progress struct {
	Passing      int     `json:"passing"`
	KnownFailing int     `json:"known_failing"`
	Failing      int     `json:"failing"`
	Total        int     `json:"total"`
	Listed       int     `json:"listed"`
	Fixed        []Fixed `json:"fixed,omitempty"`
}

// Redact removes argument comments from fixed entries.
func (p *Progress) Redact() {
	for i := range p.Fixed {
		if k := strings.IndexByte(p.Fixed[i].Entry, '#'); k >= 0 {
			p.Fixed[i].Entry = strings.TrimRight(p.Fixed[i].Entry[:k], " ")
		}
	}
}

// Line renders the one-line progress summary.
func (p Progress) Line() string {
	unit := "cases"
	if p.Total == 1 {
		unit = "case"
	}
	return fmt.Sprintf("passing %d, known-failing %d, failing %d of %d %s", p.Passing, p.KnownFailing, p.Failing, p.Total, unit)
}

// FixedLines returns one deletion instruction per fixed entry.
func (p Progress) FixedLines() []string {
	out := make([]string, len(p.Fixed))
	for i, f := range p.Fixed {
		out[i] = fmt.Sprintf("%s:%d: `%s` no longer fails (it passes, or the recording no longer has it): delete this line", File, f.Line, f.Entry)
	}
	return out
}

// Read loads entries from <crate>/known-failures.txt.
func Read(crateDir string) ([]Entry, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, File))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return Parse(string(raw))
}

// Parse accepts `<function> <16 hex digits>` per line, skipping blanks and # comments.
func Parse(text string) ([]Entry, error) {
	text = strings.TrimPrefix(text, "\ufeff")
	var entries []Entry
	seen := map[string]int{}
	for i, raw := range strings.Split(text, "\n") {
		line := i + 1
		body := raw
		if k := strings.IndexByte(body, '#'); k >= 0 {
			body = body[:k]
		}
		body = strings.TrimSpace(body)
		if body == "" {
			continue
		}
		fields := strings.Fields(body)
		if len(fields) != 2 {
			return nil, fmt.Errorf("line %d: `%s` is not `<function> <case>` (the case is the 16-digit hash `diff --redact` prints)", line, body)
		}
		name, hash := fields[0], strings.ToLower(fields[1])
		if len(hash) != 16 {
			return nil, fmt.Errorf("line %d: `%s` is not a case hash (16 hex digits, as `diff --redact` prints)", line, fields[1])
		}
		for _, c := range hash {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return nil, fmt.Errorf("line %d: `%s` is not a case hash (16 hex digits, as `diff --redact` prints)", line, fields[1])
			}
		}
		key := name + " " + hash
		if first, ok := seen[key]; ok {
			return nil, fmt.Errorf("line %d: `%s %s` is listed on line %d already", line, name, hash, first)
		}
		seen[key] = line
		entries = append(entries, Entry{Line: line, Name: name, Case: hash, Written: strings.TrimSpace(raw)})
	}
	return entries, nil
}

// Header returns the file header for a new known-failures.txt.
func Header() string { return header }
