// This file ports the run/report half of upstream standing/fallbacks/mod.rs: read journal files,
// classify each distinct fallback, report what a case would cover, and optionally store the
// lines outside the registry and write app-record inputs.
package obligations

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// FallbacksSchema is the version of the fallbacks report format.
const FallbacksSchema = "rust-anything/fallbacks@1"

const maxFallbackJournal = 16 * 1024 * 1024

// FallbackItem is one fallback entry as the report shows it.
type FallbackItem struct {
	ID     string   `json:"id"`
	Entry  string   `json:"entry"`
	Status *uint16  `json:"status,omitempty"`
	Lossy  bool     `json:"lossy,omitempty"`
	Note   string   `json:"note"`
	Covers []string `json:"covers,omitempty"`
	Waived *string  `json:"waived,omitempty"`
}

// FallbackByHand is a written line whose stdin or body is missing from the journal.
type FallbackByHand struct {
	ID   string `json:"id"`
	Todo string `json:"todo"`
}

// FallbackNotWritten is an entry that could not be written to the inputs file.
type FallbackNotWritten struct {
	ID  string `json:"id"`
	Why string `json:"why"`
}

// FallbackInputsOut says what --inputs wrote.
type FallbackInputsOut struct {
	Path       *string              `json:"path,omitempty"`
	Written    int                  `json:"written"`
	ByHand     []FallbackByHand     `json:"by_hand"`
	NotWritten []FallbackNotWritten `json:"not_written"`
}

// FallbackStoredOut says what --write stored.
type FallbackStoredOut struct {
	Path  string `json:"path"`
	Total int    `json:"total"`
	Added int    `json:"added"`
}

// FallbackReport is the machine-readable fallbacks report.
type FallbackReport struct {
	Schema     string             `json:"schema"`
	Kind       string             `json:"kind"`
	Journals   int                `json:"journals"`
	Lines      int                `json:"lines"`
	Distinct   int                `json:"distinct"`
	Skipped    int                `json:"skipped"`
	Warnings   []string           `json:"warnings"`
	Refused    int                `json:"refused"`
	Recorded   int                `json:"recorded"`
	Explained  int                `json:"explained"`
	Candidates []FallbackItem     `json:"candidates"`
	Outside    []FallbackItem     `json:"outside"`
	Inputs     *FallbackInputsOut `json:"inputs,omitempty"`
	Stored     *FallbackStoredOut `json:"stored,omitempty"`
}

func fallbackItem(j JudgedFallback, waived *string) FallbackItem {
	item := FallbackItem{
		ID:     j.ID,
		Entry:  j.Entry.Summary(),
		Status: j.Entry.Status,
		Lossy:  j.Entry.Identity.Kind == "cli" && j.Entry.Identity.Lossy,
	}
	switch j.Class.Class {
	case FallbackExplained:
		item.Note = j.Class.By
		item.Covers = append([]string(nil), j.Class.Gains...)
	case FallbackOutside:
		item.Note = j.Class.Why
	case FallbackRecorded:
		item.Note = "a recorded case has it"
	case FallbackRefused:
		item.Note = "the original refused it"
	}
	item.Waived = waived
	return item
}

// RunFallbacks reads the journals, classifies each distinct entry, and stores what is asked.
// Nothing is written before every journal has been read without a fault.
func RunFallbacks(repo string, journals []string, write bool, inputs string) (*FallbackReport, error) {
	if len(journals) == 0 {
		return nil, fmt.Errorf("nothing to read: name at least one journal")
	}
	root, err := canonicalRepositoryRoot(repo)
	if err != nil {
		return nil, err
	}
	// Upstream holds the repository decision lock for the whole read-classify-store run: a
	// concurrent `--write` must not merge into a stored file this run already read, or one of
	// the two adds is lost. The lock comes before anything is read, as upstream's guard does.
	if write {
		locked, release, lockErr := lockDecisions(root)
		if lockErr != nil {
			return nil, lockErr
		}
		defer func() { _ = release() }()
		root = locked
	}
	kind, err := fallbackAppKind(root)
	if err != nil {
		return nil, err
	}
	if kind == FallbackAppLibrary {
		return nil, fmt.Errorf("a library has no front door to journal: there is nothing to read")
	}
	ledger, err := Build(root)
	if err != nil {
		return nil, err
	}
	evidence, err := EvidenceFor(root, ledger)
	if err != nil {
		return nil, err
	}
	lens, err := evidenceLoadLens(root, *ledger, evidenceProductionReaders())
	if err != nil {
		return nil, err
	}
	uncovered := map[string]bool{}
	for _, entry := range evidence.Entries {
		if entry.State == EvidenceUncovered {
			uncovered[entry.ID] = true
		}
	}
	faults := []string{}
	warnings := []string{}
	foundEntries := []FallbackEntry{}
	lines, skipped := 0, 0
	for _, journal := range journals {
		info, err := os.Stat(journal)
		if err != nil {
			faults = append(faults, fmt.Sprintf("%s: %v", journal, err))
			continue
		}
		if !info.Mode().IsRegular() {
			faults = append(faults, fmt.Sprintf("%s: not a regular file", journal))
			continue
		}
		if info.Size() > maxFallbackJournal {
			faults = append(faults, fmt.Sprintf("%s: %d bytes, more than the %d MiB that are read", journal, info.Size(), maxFallbackJournal>>20))
			continue
		}
		raw, err := os.ReadFile(journal)
		if err != nil {
			faults = append(faults, fmt.Sprintf("%s: %v", journal, err))
			continue
		}
		if len(raw) > maxFallbackJournal {
			faults = append(faults, fmt.Sprintf("%s: more than the %d MiB that are read", journal, maxFallbackJournal>>20))
			continue
		}
		if !utf8.Valid(raw) {
			faults = append(faults, fmt.Sprintf("%s: not UTF-8 text", journal))
			continue
		}
		// The front door stops appending at FallbackMaxFile. A journal that reached that size may
		// be missing later fallbacks, so the reader warns and records one unreadable entry for the
		// missing tail; it blocks until waived, like upstream's synthetic Truncated entry.
		reached := info.Size() >= int64(FallbackMaxFile)
		if reached {
			warnings = append(warnings, fmt.Sprintf(
				"%s reached %d MiB: later fallbacks were not written, so this is not all of them",
				journal, FallbackMaxFile>>20))
		}
		read := ReadFallbackJournal(string(raw), journal, kind)
		faults = append(faults, read.Faults...)
		skipped += read.Skipped
		for _, line := range read.Entries {
			if !line.Entry.IsUnreadable() {
				lines++
			}
			foundEntries = append(foundEntries, line.Entry)
		}
		if reached {
			foundEntries = append(foundEntries, FallbackEntry{Identity: FallbackIdentity{
				Kind: "truncated", Bytes: uint64(len(raw)), FNV: Fingerprint(raw),
			}})
		}
	}
	distinct := MergeFallbacks(foundEntries)
	if len(faults) > 0 {
		return nil, fmt.Errorf("invalid journal, nothing was applied:\n  - %s", strings.Join(faults, "\n  - "))
	}
	if skipped > 0 {
		warnings = append(warnings, fmt.Sprintf("%d fallback(s) were too long to be written: nothing is known about them but their size; each blocks until it is waived or the journal is made again", skipped))
	}
	judged := JudgeFallbacks(evidenceFallbackLens{lens: lens}, ledger, uncovered, distinct, true)
	decisions, err := ReadDecisions(root)
	if err != nil {
		return nil, err
	}
	waived := decisions.Waived()
	report := &FallbackReport{
		Schema:     FallbacksSchema,
		Kind:       string(kind),
		Journals:   len(journals),
		Lines:      lines,
		Distinct:   len(judged),
		Skipped:    skipped,
		Warnings:   warnings,
		Candidates: []FallbackItem{},
		Outside:    []FallbackItem{},
	}
	for _, j := range judged {
		switch j.Class.Class {
		case FallbackRefused:
			report.Refused++
		case FallbackRecorded:
			report.Recorded++
		case FallbackExplained:
			if len(j.Class.Gains) == 0 {
				report.Explained++
			} else {
				report.Candidates = append(report.Candidates, fallbackItem(j, nil))
			}
		case FallbackOutside:
			var adr *string
			if waiver, ok := waived[j.ID]; ok {
				value := waiver.ADR
				adr = &value
			}
			report.Outside = append(report.Outside, fallbackItem(j, adr))
		}
	}
	sort.Slice(report.Candidates, func(i, j int) bool { return report.Candidates[i].ID < report.Candidates[j].ID })
	sort.Slice(report.Outside, func(i, j int) bool { return report.Outside[i].ID < report.Outside[j].ID })

	wanted := []JudgedFallback{}
	for _, j := range judged {
		if j.Blocks() || (j.Class.Class == FallbackExplained && len(j.Class.Gains) > 0) {
			wanted = append(wanted, j)
		}
	}
	sort.Slice(wanted, func(i, j int) bool { return wanted[i].ID < wanted[j].ID })
	var inputsOut *FallbackInputsOut
	inputText := ""
	if inputs != "" {
		out := &FallbackInputsOut{ByHand: []FallbackByHand{}, NotWritten: []FallbackNotWritten{}}
		var text strings.Builder
		for _, j := range wanted {
			id := j.Entry.Identity
			switch id.Kind {
			case "cli":
				if id.Lossy {
					out.NotWritten = append(out.NotWritten, FallbackNotWritten{ID: j.ID, Why: "an argument is not UTF-8, and an inputs line holds text"})
					continue
				}
				args := id.Args
				if args == nil {
					args = []string{}
				}
				line, _ := marshalJSONNoEscape(struct {
					Name string   `json:"name"`
					Args []string `json:"args"`
				}{j.CaseName(), args})
				text.Write(line)
				text.WriteByte('\n')
				out.Written++
				if id.Stdin != nil && id.Stdin.Bytes > 0 {
					out.ByHand = append(out.ByHand, FallbackByHand{ID: j.ID, Todo: fmt.Sprintf("add its stdin (%d bytes) by hand", id.Stdin.Bytes)})
				}
			case "http":
				line, _ := marshalJSONNoEscape(struct {
					Name   string `json:"name"`
					Method string `json:"method"`
					Path   string `json:"path"`
				}{j.CaseName(), id.Method, id.Path})
				text.Write(line)
				text.WriteByte('\n')
				out.Written++
				if id.Body != nil && id.Body.Bytes > 0 {
					out.ByHand = append(out.ByHand, FallbackByHand{ID: j.ID, Todo: fmt.Sprintf("add its body (%d bytes) by hand", id.Body.Bytes)})
				}
			default:
				out.NotWritten = append(out.NotWritten, FallbackNotWritten{ID: j.ID, Why: "nothing is known of it but its size, so no line can be written: run again with a fresh journal, or waive it"})
			}
		}
		inputsOut = out
		inputText = text.String()
	}

	// Everything is read and classified before anything is written. Upstream computes the stored
	// file first (so a corrupt stored file refuses the run before the inputs file exists), checks
	// that the composed text reads back as written, and only then writes inputs and then the
	// stored file.
	var storedText string
	var storedOut *FallbackStoredOut
	if write {
		existing, err := readStoredFallbacks(root)
		if err != nil {
			return nil, err
		}
		known := map[string]bool{}
		for _, entry := range existing {
			known[entry.ID()] = true
		}
		added := 0
		merged := append([]FallbackEntry{}, existing...)
		for _, j := range judged {
			if j.Blocks() && !known[j.ID] {
				known[j.ID] = true
				added++
				merged = append(merged, j.Entry)
			}
		}
		merged = MergeFallbacks(merged)
		if clashes := FallbackCollisions(merged, func(e FallbackEntry) string { return e.ID() }); len(clashes) > 0 {
			return nil, fmt.Errorf("the composed %s holds ids that two entries share: %s; nothing was written", FallbackStoredFile, strings.Join(clashes, "; "))
		}
		var stored strings.Builder
		for _, entry := range merged {
			stored.WriteString(entry.StoredLine())
			stored.WriteByte('\n')
		}
		back := ReadFallbackStored(stored.String(), FallbackStoredFile, kind)
		if len(back.Faults) > 0 || len(back.Entries) != len(merged) {
			return nil, fmt.Errorf("the composed %s would not be read back as written: %s; nothing was written", FallbackStoredFile, strings.Join(back.Faults, "; "))
		}
		storedText = stored.String()
		storedOut = &FallbackStoredOut{Path: FallbackStoredFile, Total: len(merged), Added: added}
	}

	wrote := false
	if inputsOut != nil {
		if inputsOut.Written > 0 {
			if err := createFallbackInputs(inputs, inputText); err != nil {
				return nil, err
			}
			path := inputs
			inputsOut.Path = &path
			wrote = true
		}
	}
	report.Inputs = inputsOut

	if storedOut != nil {
		if storedOut.Added > 0 {
			if err := checkDecisionTarget(root, FallbackStoredFile); err != nil {
				return nil, err
			}
			if err := writeDecisionAtomic(root, FallbackStoredFile, storedText, defaultDecisionTempNames); err != nil {
				return nil, err
			}
			wrote = true
		}
		report.Stored = storedOut
	}
	if wrote {
		report.Warnings = append(report.Warnings, "these files hold command lines and query strings as typed: review them before committing")
	}
	return report, nil
}

// createFallbackInputs creates the inputs file only when it does not exist, never follows a
// link, never creates a missing folder, and removes a half-written file. It is upstream's
// create_new_file after check_new_target.
func createFallbackInputs(path, text string) error {
	base := filepath.Base(path)
	if path == "" || base == "." || base == string(os.PathSeparator) || strings.HasSuffix(path, string(os.PathSeparator)) {
		return fmt.Errorf("%s names no file", path)
	}
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			return fmt.Errorf("the folder %s does not exist: create it first, nothing is created for you", dir)
		}
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%s already exists: remove it or name another file", path)
		}
		return fmt.Errorf("could not create %s: %w", path, err)
	}
	if _, err := file.WriteString(text); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// fallbackEntriesNoun is upstream's entries(n): a count of one says "entry" and every
// other count says "entries".
func fallbackEntriesNoun(n int) string {
	if n == 1 {
		return "entry"
	}
	return "entries"
}

// Text is the human report of the fallbacks, rendered as upstream's
// src/obligations/standing/fallbacks/mod.rs::render does. It names the flag that writes, the
// command that records what --inputs wrote, and what a stored file still blocks.
func (r FallbackReport) Text() string {
	const shown = 50
	var out strings.Builder
	fmt.Fprintf(&out, "Fallbacks of the %s front door, from %d journal(s): %d line(s), %d distinct.\n", strings.ToUpper(r.Kind), r.Journals, r.Lines, r.Distinct)
	fmt.Fprintf(&out, "  refused by the original (counted, they do not block): %d\n", r.Refused)
	fmt.Fprintf(&out, "  already recorded: %d\n", r.Recorded)
	fmt.Fprintf(&out, "  explained by the registry, covering no new obligation: %d\n", r.Explained)
	fmt.Fprintf(&out, "  explained and covering an obligation: %d\n", len(r.Candidates))
	fmt.Fprintf(&out, "  outside the registry: %d\n", len(r.Outside))
	for _, w := range r.Warnings {
		fmt.Fprintf(&out, "  warning: %s\n", w)
	}
	if len(r.Candidates) > 0 {
		fmt.Fprintf(&out, "\nExplained, and a recorded case would cover an obligation: %d\n", len(r.Candidates))
		for i, c := range r.Candidates {
			if i >= shown {
				break
			}
			fmt.Fprintf(&out, "  %s  %s\n", c.ID, c.Entry)
			fmt.Fprintf(&out, "      covers: %s\n", strings.Join(c.Covers, ", "))
		}
		moreLine(&out, len(r.Candidates), shown)
	}
	if len(r.Outside) > 0 {
		fmt.Fprintf(&out, "\nOutside the registry (served by the original or unreadable, recorded nowhere, explained by nothing): %d\n", len(r.Outside))
		for i, o := range r.Outside {
			if i >= shown {
				break
			}
			status := ""
			if o.Status != nil {
				status = fmt.Sprintf(" -> %d", *o.Status)
			}
			waived := ""
			if o.Waived != nil {
				waived = fmt.Sprintf(" (waived, %s)", *o.Waived)
			}
			fmt.Fprintf(&out, "  %s  %s%s%s\n", o.ID, o.Entry, status, waived)
			fmt.Fprintf(&out, "      %s\n", o.Note)
		}
		moreLine(&out, len(r.Outside), shown)
	}
	if r.Inputs != nil {
		if r.Inputs.Path != nil && r.Inputs.Written > 0 {
			fmt.Fprintf(&out, "\nWrote %d line(s) to %s: record them with `rust-anything app record --inputs %s`.\n", r.Inputs.Written, *r.Inputs.Path, *r.Inputs.Path)
		} else {
			fmt.Fprintf(&out, "\nNo inputs to write: no file was created.\n")
		}
		for _, byHand := range r.Inputs.ByHand {
			fmt.Fprintf(&out, "  %s  %s\n", byHand.ID, byHand.Todo)
		}
		for _, missing := range r.Inputs.NotWritten {
			fmt.Fprintf(&out, "  %s  not written: %s\n", missing.ID, missing.Why)
		}
	}
	if r.Stored != nil {
		if r.Stored.Added == 0 {
			fmt.Fprintf(&out, "\nNothing new to store: %s holds %d %s already.\n", r.Stored.Path, r.Stored.Total, fallbackEntriesNoun(r.Stored.Total))
		} else {
			fmt.Fprintf(&out, "\nStored %d new %s in %s (%d in all): `app lift` stops on each until it is recorded or waived.\n", r.Stored.Added, fallbackEntriesNoun(r.Stored.Added), r.Stored.Path, r.Stored.Total)
		}
	} else if len(r.Outside) > 0 {
		fmt.Fprintf(&out, "\n`--write` stores the entries outside the registry in %s, where `app lift` stops on them.\n", FallbackStoredFile)
	}
	return out.String()
}
