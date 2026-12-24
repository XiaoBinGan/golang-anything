// This file ports the registry half of upstream src/obligations/mod.rs: the families, the
// fail-closed completeness rules, the source-level identifiers and the assembly of a ledger.
// It deliberately does not port the per-language inventers (tree-sitter, oxc, Python scripts);
// plans come from this repository's analyze package instead (see LedgerFromPlan).
package obligations

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Schema is the version of the registry format, shared with the upstream tool.
const Schema = "rust-anything/obligations@1"

// LedgerFile is where upstream --write puts the registry, from the repository root.
const LedgerFile = "rust/OBLIGATIONS.json"

// SLUG is the maximum length, in characters, of the statement part of an error id.
const SLUG = 60

// ShownUnresolved is the number of unenumerated sites shown in the text; the JSON lists them all.
const ShownUnresolved = 50

// Family is one kind of surface the original offers.
type Family string

// The families in registry order.
const (
	FamilyExport    Family = "export"
	FamilyCommand   Family = "command"
	FamilyFlag      Family = "flag"
	FamilyRoute     Family = "route"
	FamilyEnv       Family = "env"
	FamilyErrorPath Family = "error-path"
)

// AllFamilies is upstream Family::ALL, in registry order.
var AllFamilies = []Family{
	FamilyExport, FamilyCommand, FamilyFlag, FamilyRoute, FamilyEnv, FamilyErrorPath,
}

func familyOrder(f Family) int {
	for i, known := range AllFamilies {
		if known == f {
			return i
		}
	}
	return len(AllFamilies)
}

// Label is the name written in JSON and in the text.
func (f Family) Label() string { return string(f) }

// Noun is the name used in a sentence.
func (f Family) Noun() string {
	switch f {
	case FamilyExport:
		return "export"
	case FamilyCommand:
		return "command"
	case FamilyFlag:
		return "flag"
	case FamilyRoute:
		return "route"
	case FamilyEnv:
		return "environment variable"
	case FamilyErrorPath:
		return "error path"
	}
	return string(f)
}

// ParseFamily reads a name written by Label; the error lists the valid names.
func ParseFamily(s string) (Family, error) {
	for _, f := range AllFamilies {
		if f.Label() == s {
			return f, nil
		}
	}
	names := make([]string, len(AllFamilies))
	for i, f := range AllFamilies {
		names[i] = f.Label()
	}
	return "", fmt.Errorf("unknown family `%s` (one of %s)", s, strings.Join(names, ", "))
}

// Completeness says how much of a family the registry can prove it listed.
type Completeness string

const (
	// Complete: everything the family contains is listed, with proof. Only export can be this.
	Complete Completeness = "complete"
	// Enumerated: the detectors saw nothing they could not name, but this is not proof.
	Enumerated Completeness = "enumerated"
	// Partial: part of the family is listed; some sites could not be.
	Partial Completeness = "partial"
	// Unknown: it is not known what the family contains.
	Unknown Completeness = "unknown"
	// NoneFound: nothing was found and nothing signals this surface. Not proof either.
	NoneFound Completeness = "none-found"
)

// Label is the name written in JSON and text.
func (c Completeness) Label() string { return string(c) }

// IsOpen reports that the registry knows the family holds items it does not list.
func (c Completeness) IsOpen() bool { return c == Partial || c == Unknown }

// NeedsAttestation reports that nothing unknown was seen, but nothing proves it.
func (c Completeness) NeedsAttestation() bool { return c == Enumerated || c == NoneFound }

// ParseCompleteness reads a name written by Label.
func ParseCompleteness(s string) (Completeness, error) {
	for _, c := range []Completeness{Complete, Enumerated, Partial, Unknown, NoneFound} {
		if c.Label() == s {
			return c, nil
		}
	}
	return "", fmt.Errorf("unknown state `%s` (one of complete, enumerated, partial, unknown, none-found)", s)
}

// The detail of a flag that is a positional argument.
const Positional = "positional"

// The detail of a positional that may swallow the options written after it.
const PositionalRemainder = "positional remainder"

// The detail segment of an option that takes the rest of the line.
const OptionRemainder = "takes the rest of the line"

// Obligation is a thing the original offers and that a port must carry over or set aside.
type Obligation struct {
	// ID is stable from one run to the next: it holds no line number.
	ID     string  `json:"id"`
	Family Family  `json:"family"`
	Name   string  `json:"name"`
	Site   string  `json:"site"`
	Unit   *string `json:"unit"`
	Detail *string `json:"detail"`
}

// IsPositional reports a positional argument, with or without a remainder.
func (o Obligation) IsPositional() bool {
	return o.Detail != nil && (*o.Detail == Positional || *o.Detail == PositionalRemainder)
}

// IsRemainder reports a positional that may swallow the options after it.
func (o Obligation) IsRemainder() bool {
	return o.Detail != nil && *o.Detail == PositionalRemainder
}

// IsRemainderOption reports an option that may swallow the options after it.
func (o Obligation) IsRemainderOption() bool {
	if o.Detail == nil {
		return false
	}
	for _, s := range strings.Split(*o.Detail, "; ") {
		if strings.TrimSpace(s) == OptionRemainder {
			return true
		}
	}
	return false
}

// Unresolved is a place where surface exists without having been enumerated.
type Unresolved struct {
	Family Family `json:"family"`
	Site   string `json:"site"`
	Reason string `json:"reason"`
}

// FamilyReport is what the registry knows about one family.
type FamilyReport struct {
	Family       Family       `json:"family"`
	Completeness Completeness `json:"completeness"`
	Count        int          `json:"count"`
	Reason       *string      `json:"reason"`
	Detectors    []string     `json:"detectors"`
}

// Ledger is the obligation registry.
type Ledger struct {
	Schema      string         `json:"schema"`
	Language    Language       `json:"language"`
	Shape       string         `json:"shape"`
	Families    []FamilyReport `json:"families"`
	Obligations []Obligation   `json:"obligations"`
	Unresolved  []Unresolved   `json:"unresolved"`
	// Units preserves the older list report's per-unit exports alongside the ledger. It is a
	// compatibility view for consumers that still page /units; the ledger itself does not
	// depend on it.
	Units []Unit `json:"units,omitempty"`
}

// Draft is an obligation together with the numeric position used to sort and deduplicate it.
type Draft struct {
	File       string
	Line       uint32
	Obligation Obligation
}

// NewDraft builds a draft at file:line. unit and detail may be nil.
func NewDraft(family Family, id, name, file string, line uint32, unit, detail *string) Draft {
	return Draft{
		File: file,
		Line: line,
		Obligation: Obligation{
			ID:     id,
			Family: family,
			Name:   name,
			Site:   file + ":" + strconv.FormatUint(uint64(line), 10),
			Unit:   cloneString(unit),
			Detail: cloneString(detail),
		},
	}
}

func cloneString(s *string) *string {
	if s == nil {
		return nil
	}
	v := *s
	return &v
}

// Site is an unenumerated place, with its position as a number to sort it in line order.
type Site struct {
	Family Family
	File   string
	Line   uint32
	Reason string
}

// Unresolved converts a site to its registry form.
func (s Site) Unresolved() Unresolved {
	return Unresolved{
		Family: s.Family,
		Site:   s.File + ":" + strconv.FormatUint(uint64(s.Line), 10),
		Reason: s.Reason,
	}
}

// Recognition names a library or parser seen in use for a family.
type Recognition struct {
	Family Family
	Name   string
}

// Inventory is what reading the sources gathered, before assembly.
type Inventory struct {
	Exports    []Draft
	Errors     []Draft
	Surface    []Draft
	Sites      []Site
	Recognised []Recognition
}

// Context describes the application when deciding whether its families are complete.
type Context struct {
	Language Language
	// Shape is cli, server or library, as in analyze --whole-app.
	Shape string
	// Reader is the surface detector that walked the files; empty without one.
	Reader string
	// HasCLI and HasServer say a command entry point or server entry point exists.
	HasCLI    bool
	HasServer bool
	// HasErrorPathDetector says the port can scan for explicit failure statements. The current
	// Go port has no such scanner, so it stays false.
	HasErrorPathDetector bool
}

// Evidence is what is known about a family when deciding completeness.
type Evidence struct {
	Language Language
	Shape    string
	// HasDetector says a surface detector read the files.
	HasDetector bool
	HasCLI      bool
	HasServer   bool
	// Recognised names what read the family (for commands and flags: argument parsers seen).
	Recognised []string
	// Found is the number of obligations of the family.
	Found int
	// Unresolved is the number of unenumerated sites for the family, and the first in line order.
	Unresolved      int
	FirstUnresolved string
	// HasErrorPathDetector is only consulted for the error-path family.
	HasErrorPathDetector bool
}

// Dedupe keeps one obligation per id: the first in source order.
func Dedupe(drafts []Draft) []Draft {
	drafts = append([]Draft(nil), drafts...)
	sort.SliceStable(drafts, func(i, j int) bool {
		a, b := drafts[i], drafts[j]
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Line < b.Line
	})
	seen := map[string]bool{}
	out := drafts[:0]
	for _, d := range drafts {
		if seen[d.Obligation.ID] {
			continue
		}
		seen[d.Obligation.ID] = true
		out = append(out, d)
	}
	return out
}

// DedupeSurface merges environment variables globally and other surface declarations only when
// the same declaration of the same file was seen twice. Identical names at different lines stay
// distinct, numbered by Disambiguate.
func DedupeSurface(drafts []Draft) []Draft {
	drafts = append([]Draft(nil), drafts...)
	sort.SliceStable(drafts, func(i, j int) bool {
		a, b := drafts[i], drafts[j]
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Line < b.Line
	})
	type declaration struct {
		id   string
		line uint32
	}
	env := map[string]bool{}
	declared := map[declaration]bool{}
	out := drafts[:0]
	for _, d := range drafts {
		keep := false
		if d.Obligation.Family == FamilyEnv {
			keep = !env[d.Obligation.ID]
			env[d.Obligation.ID] = true
		} else {
			k := declaration{d.Obligation.ID, d.Line}
			keep = !declared[k]
			declared[k] = true
		}
		if keep {
			out = append(out, d)
		}
	}
	return Disambiguate(out)
}

// Disambiguate makes ids unique by suffixing later duplicates `~2`, `~3`... in source order.
// Two identical statements of one function are two obligations.
func Disambiguate(drafts []Draft) []Draft {
	drafts = append([]Draft(nil), drafts...)
	sort.SliceStable(drafts, func(i, j int) bool {
		a, b := drafts[i], drafts[j]
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Line < b.Line
	})
	seen := map[string]int{}
	for i := range drafts {
		id := drafts[i].Obligation.ID
		seen[id]++
		if n := seen[id]; n > 1 {
			drafts[i].Obligation.ID = id + "~" + strconv.Itoa(n)
		}
	}
	return drafts
}

// Assemble turns an inventory into the registry. It sorts obligations by family and id and
// unresolved sites by source position, then applies the completeness rules family by family.
func Assemble(inv Inventory, ctx Context) *Ledger {
	if ctx.Shape == "" {
		ctx.Shape = "library"
	}
	recognised := append([]Recognition(nil), inv.Recognised...)
	sort.Slice(recognised, func(i, j int) bool {
		a, b := recognised[i], recognised[j]
		if familyOrder(a.Family) != familyOrder(b.Family) {
			return familyOrder(a.Family) < familyOrder(b.Family)
		}
		return a.Name < b.Name
	})
	unique := make([]Recognition, 0, len(recognised))
	for _, r := range recognised {
		if len(unique) > 0 && r == unique[len(unique)-1] {
			continue
		}
		unique = append(unique, r)
	}
	recognised = unique

	obligations := make([]Obligation, 0, len(inv.Exports)+len(inv.Errors)+len(inv.Surface))
	for _, d := range Dedupe(inv.Exports) {
		obligations = append(obligations, d.Obligation)
	}
	for _, d := range DedupeSurface(inv.Surface) {
		obligations = append(obligations, d.Obligation)
	}
	for _, d := range Disambiguate(inv.Errors) {
		obligations = append(obligations, d.Obligation)
	}
	sort.SliceStable(obligations, func(i, j int) bool {
		a, b := obligations[i], obligations[j]
		if a.Family != b.Family {
			return familyOrder(a.Family) < familyOrder(b.Family)
		}
		return a.ID < b.ID
	})

	sites := append([]Site(nil), inv.Sites...)
	sort.SliceStable(sites, func(i, j int) bool {
		a, b := sites[i], sites[j]
		if a.Family != b.Family {
			return familyOrder(a.Family) < familyOrder(b.Family)
		}
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Reason < b.Reason
	})
	unresolved := make([]Unresolved, 0, len(sites))
	for i, s := range sites {
		if i > 0 && s == sites[i-1] {
			continue
		}
		unresolved = append(unresolved, s.Unresolved())
	}

	ledger := &Ledger{
		Schema:      Schema,
		Language:    ctx.Language,
		Shape:       ctx.Shape,
		Families:    make([]FamilyReport, 0, len(AllFamilies)),
		Obligations: obligations,
		Unresolved:  unresolved,
	}
	for _, family := range AllFamilies {
		ledger.Families = append(ledger.Families, familyReport(family, ctx, recognised, obligations, unresolved))
	}
	return ledger
}

func familyReport(family Family, ctx Context, recognised []Recognition, obligations []Obligation, unresolved []Unresolved) FamilyReport {
	found := 0
	for _, o := range obligations {
		if o.Family == family {
			found++
		}
	}
	var first string
	own := 0
	for _, u := range unresolved {
		if u.Family != family {
			continue
		}
		if own == 0 {
			first = u.Site
		}
		own++
	}
	e := Evidence{
		Language:             ctx.Language,
		Shape:                ctx.Shape,
		HasDetector:          ctx.Reader != "",
		HasCLI:               ctx.HasCLI,
		HasServer:            ctx.HasServer,
		Found:                found,
		Unresolved:           own,
		FirstUnresolved:      first,
		HasErrorPathDetector: ctx.HasErrorPathDetector,
	}
	for _, r := range recognised {
		if r.Family == family {
			e.Recognised = append(e.Recognised, r.Name)
		}
	}
	completeness, reason := e.Completeness(family)
	report := FamilyReport{
		Family:       family,
		Completeness: completeness,
		Count:        found,
		Detectors:    detectorsFor(family, ctx, recognised),
	}
	if reason != "" {
		report.Reason = &reason
	}
	return report
}

// detectorsFor names what enumerated a family.
func detectorsFor(family Family, ctx Context, recognised []Recognition) []string {
	switch family {
	case FamilyExport:
		return []string{"analyze-exports"}
	case FamilyErrorPath:
		if !ctx.HasErrorPathDetector {
			return []string{}
		}
		return []string{"analyze-raises"}
	}
	detectors := []string{}
	if ctx.Reader != "" {
		detectors = append(detectors, ctx.Reader)
	}
	for _, r := range recognised {
		if r.Family == family {
			detectors = append(detectors, r.Name)
		}
	}
	return detectors
}

// Completeness applies the upstream rule for family without reading a file.
func (e Evidence) Completeness(family Family) (Completeness, string) {
	switch family {
	case FamilyExport:
		return exportFamily(e)
	case FamilyErrorPath:
		return errorFamily(e)
	case FamilyCommand, FamilyFlag, FamilyRoute, FamilyEnv:
		return surfaceFamily(family, e)
	}
	return Unknown, fmt.Sprintf("unknown family %q", family)
}

// plural formats a count with the right noun. The same helper is used in reasons.
func plural(n int, one, many string) string {
	if n == 1 {
		return strconv.Itoa(n) + " " + one
	}
	return strconv.Itoa(n) + " " + many
}

// fromUnresolved returns partial (or unknown when nothing was found) when sites were not
// enumerated.
func fromUnresolved(e *Evidence, what string) (Completeness, string, bool) {
	if e.Unresolved == 0 {
		return "", "", false
	}
	completeness := Unknown
	if e.Found > 0 {
		completeness = Partial
	}
	first := e.FirstUnresolved
	if first == "" {
		first = "?"
	}
	return completeness, plural(e.Unresolved, "site", "sites") + " " + what + " (first at " + first + ")", true
}

// ExportLimit is what reading the exports of a language without tree reading leaves out.
// An empty string means the reading covers everything the language exports.
func ExportLimit(lang Language) string {
	var limits []string
	for _, key := range languageParts(lang) {
		if limit := exportLimitOne(key); limit != "" {
			limits = append(limits, limit)
		}
	}
	return strings.Join(limits, "; ")
}

func exportLimitOne(key string) string {
	switch key {
	case "ts", "python":
		return ""
	case "c":
		return "the C scan lists non-static function definitions in .c files; global variables, macros, types and header declarations are not listed"
	case "csharp":
		return "the C# scan lists public static methods of public classes; instance methods, properties, constants and types are not listed"
	case "go":
		return "the Go scan lists exported top-level functions; methods, types, constants and variables are not listed"
	case "java":
		return "the Java scan lists public static methods of public top-level classes; instance methods, constructors, fields and nested types are not listed"
	case "kotlin":
		return "the Kotlin scan lists JVM-visible functions; classes, properties and objects are not listed"
	case "php":
		return "the PHP scan lists functions and public static methods; instance methods, constants and classes are not listed"
	case "powershell":
		return "the PowerShell scan lists functions; variables, aliases and classes are not listed"
	case "ruby":
		return "the Ruby scan lists module functions (`def self.x`, `module_function`); instance methods, constants and classes are not listed"
	case "swift":
		return "the Swift scan lists top-level functions that are not `private` or `fileprivate`; methods, functions in an `extension`, properties and types are not listed"
	case "cpp":
		return "the C++ scan lists function definitions; global variables, macros, types and namespaces are not listed"
	case "rust":
		return "the Rust scan lists functions; types, traits, constants and macros are not listed"
	case "lua":
		return "the Lua scan lists functions; tables, constants and globals are not listed"
	case "scala":
		return "the Scala scan lists object methods and top-level definitions; classes, values, types and nested definitions are not listed"
	case "bash":
		return "the shell scan lists function definitions; variables, aliases and sourced commands are not listed"
	case "elixir":
		return "the Elixir scan lists public `def` functions; macros, guards, structs and protocols are not listed"
	}
	name := key
	if name == "" {
		name = "this language"
	}
	return "only the exports recognized by the " + name + " scan are listed; other declarations are not listed"
}

func exportFamily(e Evidence) (Completeness, string) {
	gap, gapReason, hasGap := fromUnresolved(&e, "could not be enumerated")
	limit := ExportLimit(e.Language)
	switch {
	case hasGap && limit != "":
		return gap, gapReason + "; " + limit
	case hasGap:
		return gap, gapReason
	case limit != "":
		if e.Found > 0 {
			return Partial, limit
		}
		return Unknown, limit
	default:
		return Complete, ""
	}
}

// ErrorPathLimit is what reading the error paths of a tree-read language leaves out.
const ErrorPathLimit = "explicit failure statements of every inventoried file (throw/raise, exit calls, rejected promises); errors raised by called code, error callbacks and HTTP error responses are not followed"

func errorFamily(e Evidence) (Completeness, string) {
	if !e.HasErrorPathDetector {
		return Unknown, "no error-path detector for " + e.Language.Name() + " yet"
	}
	if !languageReadsRaises(e.Language) {
		return Unknown, "no error-path detector for " + e.Language.Name() + " yet"
	}
	if gap, gapReason, ok := fromUnresolved(&e, "could not be scanned, so error paths may be missing"); ok {
		return gap, gapReason
	}
	if languageHasASTErrors(e.Language) {
		return Partial, ErrorPathLimit
	}
	return Partial, "a line scan of the exported functions: errors raised elsewhere or by called code are not followed"
}

// NOT_A_PROOF is why enumerated is not complete.
const NOT_A_PROOF = "what the detectors recognise is listed; another way of declaring one would not be seen"

// surfaceFamily applies the fail-closed rule for commands, flags, routes and variables. It never
// returns complete.
func surfaceFamily(family Family, e Evidence) (Completeness, string) {
	if !e.HasDetector {
		return Unknown, "no " + family.Noun() + " detector for " + e.Language.Name() + " yet"
	}
	if found, reason, ok := fromUnresolved(&e, "could not be enumerated"); ok {
		return found, reason
	}
	if e.Found > 0 {
		return Enumerated, NOT_A_PROOF
	}
	// Nothing found, but an argument parser was read in full with no unenumerated site. A CLI
	// with no subcommand or no flag is common. There is no equivalent rule for routes.
	if (family == FamilyCommand || family == FamilyFlag) && len(e.Recognised) > 0 {
		return NoneFound, strings.Join(e.Recognised, ", ") + " declares no " + family.Noun()
	}
	// Otherwise absence reads as none-found only if the entry point that would carry this surface
	// was not seen either.
	var app string
	var present bool
	var noneFound string
	switch family {
	case FamilyCommand, FamilyFlag:
		app, present, noneFound = "CLI", e.HasCLI, "no argument parser was recognised"
	case FamilyRoute:
		app, present, noneFound = "server", e.HasServer, "no route was recognised"
	default:
		return NoneFound, "no inventoried file reads the environment"
	}
	if present {
		return Unknown, "the app has a " + app + " entry point but " + noneFound
	}
	return NoneFound, "no " + app + " entry point in the manifests or the code (shape " + e.Shape + ")"
}
