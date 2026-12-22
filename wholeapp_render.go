package main

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

// writeWholeApp appends the human-readable whole-app section. The JSON path carries the same
// fields; this renderer follows rust-anything's report order: shape, entries, dependencies,
// pieces in port order, then the numbered decisions.
func writeWholeApp(buf *bytes.Buffer, plan *analyze.WholeApp) {
	if plan == nil {
		return
	}
	if plan.NothingToReport() {
		buf.WriteString(analyze.NothingToPort)
		return
	}
	cell := func(text string) string {
		text = strings.ReplaceAll(text, "\r\n", " ")
		text = strings.ReplaceAll(text, "\r", " ")
		text = strings.ReplaceAll(text, "\n", " ")
		return strings.ReplaceAll(text, "|", `\|`)
	}
	fmt.Fprintf(buf, "\n## Whole app\n\nShape: **%s**.\n\n", cell(plan.Shape))
	fmt.Fprintln(buf, "| Entry point | Kind | Found from |")
	fmt.Fprintln(buf, "| --- | --- | --- |")
	for _, entry := range plan.EntryPoints {
		label := "`" + cell(entry.Path) + "`"
		if entry.Name != "" {
			label = cell(entry.Name) + ": " + label
		}
		fmt.Fprintf(buf, "| %s | %s | %s |\n", label, cell(entry.Kind), cell(entry.Evidence))
	}

	fmt.Fprint(buf, "\n### Every dependency\n\n")
	if len(plan.Dependencies) == 0 {
		fmt.Fprintln(buf, "None.")
	} else {
		fmt.Fprintln(buf, "| Dependency | Declared | Used by | Fit | Note |")
		fmt.Fprintln(buf, "| --- | --- | --- | --- | --- |")
		for _, dep := range plan.Dependencies {
			others := []string{}
			for _, name := range dep.Names {
				if name != dep.Name {
					others = append(others, "`"+cell(name)+"`")
				}
			}
			suffix := ""
			if len(others) > 0 {
				suffix = " (also " + strings.Join(others, ", ") + ")"
			}
			declared := "no"
			if dep.Declared {
				declared = "yes"
			}
			fmt.Fprintf(buf, "| `%s`%s | %s | %d | %s | %s |\n",
				cell(dep.Name), suffix, declared, dep.UsedBy, cell(dep.Fit), cell(dep.Note))
		}
	}

	fmt.Fprint(buf, "\n### Pieces, in port order\n\n")
	if len(plan.Pieces) == 0 {
		fmt.Fprintln(buf, "None.")
	} else {
		for _, piece := range plan.Pieces {
			units := make([]string, len(piece.Units))
			for i, unit := range piece.Units {
				units[i] = "`" + cell(unit) + "`"
			}
			tangled := ""
			if piece.Tangled {
				tangled = ", tangled: one piece"
			}
			fmt.Fprintf(buf, "- wave %d: %s%s (%s)\n", piece.Wave,
				strings.Join(units, ", "), tangled, wholeAppLines(piece.Loc))
		}
	}

	fmt.Fprint(buf, "\n### Decisions for the user\n\n")
	if len(plan.Decisions) == 0 {
		fmt.Fprintln(buf, "None.")
	} else {
		for _, decision := range plan.Decisions {
			fmt.Fprintf(buf, "**%s** (%s): %s\n\n> %s\n\n",
				decision.ID, decision.Topic, decision.Question, decision.Recommendation)
		}
	}
}

func wholeAppLines(n int) string {
	if n == 1 {
		return "1 line"
	}
	return fmt.Sprintf("%d lines", n)
}
