// This file ports the run/report half of upstream standing/fallbacks/mod.rs: read journal files,
// classify each distinct fallback, report what a case would cover, and optionally store the
// lines outside the registry and write app-record inputs.
package obligations

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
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
		read := ReadFallbackJournal(string(raw), journal, kind)
		faults = append(faults, read.Faults...)
		skipped += read.Skipped
		for _, line := range read.Entries {
			if !line.Entry.IsUnreadable() {
				lines++
			}
			foundEntries = append(foundEntries, line.Entry)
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
				line, _ := json.Marshal(struct {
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
				line, _ := json.Marshal(struct {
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
		if out.Written > 0 {
			file, err := os.OpenFile(inputs, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
			if err != nil {
				return nil, fmt.Errorf("could not create %s: %w", inputs, err)
			}
			if _, err := file.WriteString(text.String()); err != nil {
				file.Close()
				return nil, err
			}
			if err := file.Close(); err != nil {
				return nil, err
			}
			path := inputs
			out.Path = &path
		}
		inputsOut = out
	}
	report.Inputs = inputsOut

	wrote := inputsOut != nil && inputsOut.Written > 0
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
		if added > 0 {
			if err := checkDecisionTarget(root, FallbackStoredFile); err != nil {
				return nil, err
			}
			if err := writeDecisionAtomic(root, FallbackStoredFile, stored.String(), defaultDecisionTempNames); err != nil {
				return nil, err
			}
			wrote = true
		}
		report.Stored = &FallbackStoredOut{Path: FallbackStoredFile, Total: len(merged), Added: added}
	}
	if wrote {
		report.Warnings = append(report.Warnings, "these files hold command lines and query strings as typed: review them before committing")
	}
	return report, nil
}

// Text is the human report of the fallbacks.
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
			fmt.Fprintf(&out, "  %s  %s\n      covers: %s\n", c.ID, c.Entry, strings.Join(c.Covers, ", "))
		}
		moreLine(&out, len(r.Candidates), shown)
	}
	if len(r.Outside) > 0 {
		fmt.Fprintf(&out, "\nOutside the registry: %d\n", len(r.Outside))
		for i, o := range r.Outside {
			if i >= shown {
				break
			}
			fmt.Fprintf(&out, "  %s  %s\n      %s\n", o.ID, o.Entry, o.Note)
			if o.Waived != nil {
				fmt.Fprintf(&out, "      waived under %s\n", *o.Waived)
			}
		}
		moreLine(&out, len(r.Outside), shown)
	}
	if r.Inputs != nil {
		if r.Inputs.Path != nil {
			fmt.Fprintf(&out, "\nWrote %d input line(s) to %s.\n", r.Inputs.Written, *r.Inputs.Path)
		}
		for _, byHand := range r.Inputs.ByHand {
			fmt.Fprintf(&out, "  %s: %s\n", byHand.ID, byHand.Todo)
		}
		for _, missing := range r.Inputs.NotWritten {
			fmt.Fprintf(&out, "  %s: not written: %s\n", missing.ID, missing.Why)
		}
	}
	if r.Stored != nil {
		fmt.Fprintf(&out, "%s holds %d entries (%d added).\n", r.Stored.Path, r.Stored.Total, r.Stored.Added)
	}
	return out.String()
}

var _ = filepath.Join
