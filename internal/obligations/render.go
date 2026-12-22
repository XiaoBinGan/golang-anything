package obligations

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// JSON renders the ledger as stable pretty JSON without a final newline.
func (l *Ledger) JSON() ([]byte, error) { return json.MarshalIndent(l, "", "  ") }

// WriteFile writes the ledger as pretty JSON with a final newline, as upstream --write does.
func (l *Ledger) WriteFile(path string) error {
	raw, err := l.JSON()
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return os.WriteFile(path, raw, 0o644)
}

// Text is the report for a human: one line per family, the unenumerated sites, a summary. It
// follows upstream obligations::text, including the family/detector layout and the 50-group cap.
func (l *Ledger) Text() string { return Text(l) }

// Text renders a ledger for a human.
func Text(ledger *Ledger) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Obligations of the original (%s, shape %s)\n\n", ledger.Language.Name(), ledger.Shape)
	for _, f := range ledger.Families {
		detectors := "none"
		if len(f.Detectors) > 0 {
			detectors = strings.Join(f.Detectors, ", ")
		}
		reason := ""
		if f.Reason != nil {
			reason = *f.Reason
		}
		line := fmt.Sprintf("%-10s  %-14s  %5d  %s", f.Family.Label(), f.Completeness.Label(), f.Count, reason)
		out.WriteString(strings.TrimRight(line, " \t"))
		out.WriteByte('\n')
		fmt.Fprintf(&out, "%-10s  detectors: %s\n", "", detectors)
	}
	if len(ledger.Unresolved) > 0 {
		out.WriteString("\nNot enumerated:\n")
		// A site that hides several families is written once, in first-seen order.
		type group struct {
			site     string
			reason   string
			families []Family
		}
		var groups []group
		index := map[[2]string]int{}
		for _, u := range ledger.Unresolved {
			key := [2]string{u.Site, u.Reason}
			if i, ok := index[key]; ok {
				groups[i].families = append(groups[i].families, u.Family)
			} else {
				index[key] = len(groups)
				groups = append(groups, group{u.Site, u.Reason, []Family{u.Family}})
			}
		}
		shown := len(groups)
		if shown > ShownUnresolved {
			shown = ShownUnresolved
		}
		for _, g := range groups[:shown] {
			who := "all"
			if len(g.families) != len(AllFamilies) {
				labels := make([]string, len(g.families))
				for i, f := range g.families {
					labels[i] = f.Label()
				}
				who = strings.Join(labels, ",")
			}
			fmt.Fprintf(&out, "  %s  %s  %s\n", who, g.site, g.reason)
		}
		if more := len(groups) - shown; more > 0 {
			fmt.Fprintf(&out, "  ... and %d more (see --json)\n", more)
		}
	}
	open := 0
	for _, f := range ledger.Families {
		if f.Completeness.IsOpen() {
			open++
		}
	}
	var state string
	switch open {
	case 0:
		state = "no family has a site that could not be enumerated"
	case 1:
		state = "1 family is not fully enumerated"
	default:
		state = fmt.Sprintf("%d families are not fully enumerated", open)
	}
	fmt.Fprintf(&out, "\n%s; %s\n", plural(len(ledger.Obligations), "obligation", "obligations"), state)
	var unproven []string
	for _, f := range ledger.Families {
		if f.Completeness.NeedsAttestation() {
			unproven = append(unproven, f.Family.Label())
		}
	}
	if len(unproven) > 0 {
		fmt.Fprintf(&out, "%s rest on what the detectors recognise, which proves nothing about the rest: a person attests them\n", strings.Join(unproven, ", "))
	}
	return out.String()
}
