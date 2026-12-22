package obligations

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

// Build analyzes repo and returns its obligation registry. It is the Go port's entry point for
// the richer ledger; List is kept below as the older, smaller report.
func Build(repo string) (*Ledger, error) {
	plan, err := analyze.Run(repo)
	if err != nil {
		return nil, err
	}
	return LedgerFromPlan(plan), nil
}

// LedgerFromPlan adapts this repository's analyze plan to the registry. Exports come from the
// plan; parse errors become unresolved export sites (a syntax error can hide exports). There is
// no command/flag/route/env or error-path detector in this port yet, so those families are left
// unknown by the completeness rules rather than assumed absent.
//
// Blocked exports are still obligations: "blocked" describes whether a bridge can call the
// function, not whether the original exports it. (List keeps the older behaviour of separating
// them, for its callers.)
func LedgerFromPlan(plan *analyze.Report) *Ledger {
	if plan == nil {
		return Assemble(Inventory{}, Context{Shape: "library"})
	}
	inv := Inventory{}
	for _, unit := range plan.Units {
		unitID := unit.ID
		for _, e := range unit.Exports {
			file, line := exportSite(plan.Root, unit, e)
			inv.Exports = append(inv.Exports, NewDraft(
				FamilyExport,
				ExportID(file, e.Name),
				e.Name,
				file,
				line,
				&unitID,
				nil,
			))
		}
		if unit.ParseErrors {
			file := unit.ID
			if len(unit.Files) > 0 {
				file = unit.Files[0]
			}
			inv.Sites = append(inv.Sites, Site{
				Family: FamilyExport,
				File:   file,
				Line:   1,
				Reason: "a syntax error can hide exports",
			})
		}
	}
	return Assemble(inv, Context{
		Language: normalizeLanguage(plan.Language),
		Shape:    "library",
	})
}

// exportSite returns the file and line of an export. Most units are one file. A Go unit is a
// package of several files and the analyze.Export carries only the line within its declaring
// file, so locate the declaration by name; when that fails, fall back to the first file and the
// plan's line rather than inventing a site.
func exportSite(root string, unit analyze.Unit, e analyze.Export) (string, uint32) {
	if len(unit.Files) == 0 {
		return unit.ID, uint32(max(e.Line, 1))
	}
	if len(unit.Files) == 1 {
		return unit.Files[0], uint32(max(e.Line, 1))
	}
	// Go package: find `func Name(` or `func Name[T ...]` in each file.
	pattern := regexp.MustCompile(`^\s*func\s+` + regexp.QuoteMeta(e.Name) + `\s*[\[(]`)
	for _, file := range unit.Files {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
		if err != nil {
			continue
		}
		for i, line := range strings.Split(string(raw), "\n") {
			if pattern.MatchString(line) {
				return file, uint32(i + 1)
			}
		}
	}
	return unit.Files[0], uint32(max(e.Line, 1))
}
