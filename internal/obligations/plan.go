package obligations

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

// Build analyzes repo and returns its obligation registry. It is the Go port's entry point for
// the richer ledger; List is kept below as the older, smaller report.
func Build(repo string) (*Ledger, error) { return BuildFor(repo, nil) }

// BuildFor is Build with an optional language. A nil lang uses rust/obligations-source.toml,
// then the language analyze detected. The source file's declared commands, flags and entries
// are always added.
func BuildFor(repo string, lang *Language) (*Ledger, error) {
	plan, err := analyze.Run(repo)
	if err != nil {
		return nil, err
	}
	inv, ctx := planInventory(plan)
	root := repo
	if plan != nil && plan.Root != "" {
		root = plan.Root
	}
	declared, err := ReadSource(root)
	if err != nil {
		return nil, err
	}
	effective := normalizeLanguage("")
	if plan != nil {
		effective = normalizeLanguage(plan.Language)
	}
	if declared.Lang != nil {
		effective = *declared.Lang
	}
	if lang != nil {
		effective = *lang
	}
	if effective != "" {
		ctx.Language = effective
	}
	if plan != nil && languageIncludes(effective, string(LangPython)) {
		scan, scanned := scanPythonRepository(plan.Root)
		if scanned {
			for _, s := range scan.files {
				addPythonScan(&inv, s.path, s.scan)
			}
			inv.Sites = append(inv.Sites, scan.gaps...)
			addPythonUnknownPackages(&inv, scan.files, pythonPackageResolver(plan.Root, scan.files))
			ctx.Reader = "py-surface"
			ctx.HasCLI = scanHasCLI(scan.files) || scan.cli
			ctx.HasServer = scanHasServer(scan.files)
			if scan.declared && ctx.Shape == "library" {
				ctx.Shape = "cli"
			}
		}
	}
	if plan != nil && effective == LangTS {
		scan, scanned := scanTSRepository(plan.Root)
		if scanned {
			for _, s := range scan {
				addTSScan(&inv, s.path, s.scan)
			}
			addTSUnknownPackages(&inv, scan, tsPackageResolver(plan.Root))
			ctx.Reader = "ts-surface"
			ctx.HasCLI = tsScanHasCLI(scan)
			ctx.HasServer = tsScanHasServer(scan)
		}
	}
	addDeclaredSource(&inv, &ctx, declared, root)
	ledger := Assemble(inv, ctx)
	if plan != nil {
		for _, u := range plan.Units {
			unit := Unit{ID: u.ID, Language: string(effective)}
			for _, e := range u.Exports {
				if e.Blocked != "" {
					unit.Blocked = append(unit.Blocked, e.Name)
				} else {
					unit.Exports = append(unit.Exports, e.Name)
				}
			}
			ledger.Units = append(ledger.Units, unit)
		}
	}
	return ledger, nil
}

// addDeclaredSource is upstream Inventory::declared_source: the commands and flags a person
// listed in rust/obligations-source.toml become obligations at the declared file, and an entry
// whose command or flag family was not listed while nothing was detected there is an
// unenumerated site with the reason to list or attest it.
func addDeclaredSource(inv *Inventory, ctx *Context, declared Source, root string) {
	fromFile := func(family Family, file string) bool {
		for _, draft := range inv.Surface {
			if draft.Obligation.Family == family && draft.File == file {
				return true
			}
		}
		for _, site := range inv.Sites {
			if site.Family == family && site.File == file {
				return true
			}
		}
		return false
	}
	for _, entry := range declared.Entries {
		for _, pair := range []struct {
			family Family
			listed bool
			key    string
		}{
			{FamilyCommand, len(declared.Commands) > 0, "commands"},
			{FamilyFlag, len(declared.Flags) > 0, "flags"},
		} {
			if pair.listed || fromFile(pair.family, entry) {
				continue
			}
			reason := fmt.Sprintf("no %s was detected in this entry point: a dispatch the detectors cannot follow (a table of handlers, getattr, argv read by hand) hides them; list them under `%s` in %s, or attest the family if it has none",
				pair.family.Noun(), pair.key, SourceFile)
			inv.Sites = append(inv.Sites, Site{Family: pair.family, File: entry, Line: 1, Reason: reason})
		}
	}
	owner := SourceFile
	if len(declared.Entries) > 0 {
		owner = declared.Entries[0]
	}
	detail := "declared in " + SourceFile
	for _, command := range declared.Commands {
		found := Found{Family: FamilyCommand, Name: command, Line: 1, Detail: &detail}
		id := SurfaceID(found, owner)
		if id != "" {
			inv.Surface = append(inv.Surface, NewDraft(found.Family, id, found.Name, owner, found.Line, nil, found.Detail))
		}
	}
	for _, pair := range declared.Flags {
		name := ""
		if pair[1] != nil {
			name = *pair[1]
		}
		found := Found{Family: FamilyFlag, Name: name, Line: 1, Scope: pair[0], Detail: &detail}
		id := SurfaceID(found, owner)
		if id != "" {
			inv.Surface = append(inv.Surface, NewDraft(found.Family, id, found.Name, owner, found.Line, nil, found.Detail))
		}
	}
	if len(declared.Entries) > 0 {
		if ctx.Shape == "" || ctx.Shape == "library" {
			ctx.Shape = "cli"
		}
		ctx.HasCLI = true
	}
	_ = root
}

// LedgerFromPlan adapts this repository's analyze plan to the registry. Exports come from the
// plan; parse errors become unresolved export sites (a syntax error can hide exports). It keeps
// the API's original scope: only the plan is read, so no source-level surface detector runs.
// Build is the entry point that also reads Python command/flag/route/environment surfaces.
//
// Blocked exports are still obligations: "blocked" describes whether a bridge can call the
// function, not whether the original exports it. (List keeps the older behaviour of separating
// them, for its callers.)
func LedgerFromPlan(plan *analyze.Report) *Ledger {
	if plan == nil {
		return Assemble(Inventory{}, Context{Shape: "library"})
	}
	inv, ctx := planInventory(plan)
	return Assemble(inv, ctx)
}

func planInventory(plan *analyze.Report) (Inventory, Context) {
	if plan == nil {
		return Inventory{}, Context{Shape: "library"}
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
	return inv, Context{
		Language: normalizeLanguage(plan.Language),
		Shape:    "library",
	}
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

// WriteLedger writes the ledger to rust/OBLIGATIONS.json in the repository (indented JSON, final
// newline) and returns the path written. A repository with nothing listed is refused and writes
// nothing, keeping an existing file as it was.
func WriteLedger(root string, ledger *Ledger) (string, error) {
	canonical, err := canonicalRepositoryRoot(root)
	if err != nil {
		return "", err
	}
	if ledger == nil {
		ledger = &Ledger{}
	}
	if len(ledger.Obligations) == 0 && len(ledger.Unresolved) == 0 {
		kept := ""
		if _, err := os.Lstat(filepath.Join(canonical, filepath.FromSlash(LedgerFile))); err == nil {
			kept = "; left the existing " + LedgerFile + " as it was"
		}
		return "", fmt.Errorf("nothing to list under `%s`: the folder has no source of a supported language, no obligations were listed, and nothing is recorded; nothing was written%s", root, kept)
	}
	raw, err := json.MarshalIndent(ledger, "", "  ")
	if err != nil {
		return "", err
	}
	if err := checkDecisionTarget(canonical, LedgerFile); err != nil {
		return "", err
	}
	if err := writeDecisionAtomic(canonical, LedgerFile, string(raw)+"\n", defaultDecisionTempNames); err != nil {
		return "", err
	}
	return filepath.Join(canonical, filepath.FromSlash(LedgerFile)), nil
}
