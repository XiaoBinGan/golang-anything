// This file ports the aggregate half of upstream src/obligations/evidence/mod.rs: for each
// obligation of the ledger, the recorded cases that exercise it, built from the guarded source
// reader, bindings, unit manifests, CLI admission, route rules and the PORT server rule.
package obligations

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/app"
)

// EvidenceSchema is the version of the evidence format.
const EvidenceSchema = "rust-anything/evidence@1"

// EvidenceFile is where --write puts the evidence, from the repository root.
const EvidenceFile = "rust/OBLIGATIONS.evidence.json"

// evidenceShownCases is the maximum number of cases cited per obligation.
const evidenceShownCases = 5

// EvidenceLink is how an obligation is covered.
type EvidenceLink string

const (
	EvidenceMatched   EvidenceLink = "matched"
	EvidenceDeclared  EvidenceLink = "declared"
	EvidenceUncovered EvidenceLink = "uncovered"
)

// EvidenceEntry is one obligation's evidence.
type EvidenceEntry struct {
	ID        string       `json:"id"`
	Family    Family       `json:"family"`
	State     EvidenceLink `json:"state"`
	Rule      *string      `json:"rule,omitempty"`
	Cases     []string     `json:"cases"`
	CaseCount int          `json:"case_count"`
	Note      *string      `json:"note,omitempty"`
	Candidate *string      `json:"candidate,omitempty"`
}

// EvidenceFamilyTotals counts the states of one family.
type EvidenceFamilyTotals struct {
	Family    Family `json:"family"`
	Total     int    `json:"total"`
	Matched   int    `json:"matched"`
	Declared  int    `json:"declared"`
	Uncovered int    `json:"uncovered"`
}

// EvidenceUnitSource is one unit crate read for the evidence.
type EvidenceUnitSource struct {
	Folder string `json:"folder"`
	Unit   string `json:"unit"`
	Cases  int    `json:"cases"`
}

// EvidenceSources says what was read to build the evidence.
type EvidenceSources struct {
	CLICases  int                  `json:"cli_cases"`
	HTTPCases int                  `json:"http_cases"`
	Units     []EvidenceUnitSource `json:"units"`
	Refused   []string             `json:"refused,omitempty"`
}

// EvidenceReport is the evidence report. (The older exported Evidence name is the registry's
// family-completeness context and stays as it was.)
type EvidenceReport struct {
	Schema   string                 `json:"schema"`
	Sources  EvidenceSources        `json:"sources"`
	Families []EvidenceFamilyTotals `json:"families"`
	Entries  []EvidenceEntry        `json:"entries"`
}

// EvidenceFor is upstream evidence::evidence: the evidence for the obligations of ledger in the
// repository root. A missing cases folder gives zero cases, not an error; a faulty bindings
// file is an error. Only recorded files are read and nothing runs.
func EvidenceFor(root string, ledger *Ledger) (EvidenceReport, error) {
	if ledger == nil {
		ledger = &Ledger{}
	}
	canonical, err := canonicalRepositoryRoot(root)
	if err != nil {
		return EvidenceReport{}, fmt.Errorf("finding the cases of %s: %w", root, err)
	}
	sources, err := evidenceReadSources(canonical, evidenceProductionReaders())
	if err != nil {
		return EvidenceReport{}, err
	}
	idSet := make(map[string]bool, len(ledger.Obligations))
	ids := make([]string, 0, len(ledger.Obligations))
	for _, o := range ledger.Obligations {
		if !idSet[o.ID] {
			idSet[o.ID] = true
			ids = append(ids, o.ID)
		}
	}
	bound, err := ReadBindings(canonical, ids, sources.references(), sources.skipped())
	if err != nil {
		return EvidenceReport{}, err
	}
	declared := make(map[string][]string, len(bound))
	for id, cases := range bound {
		declared[id] = append(declared[id], cases...)
	}

	unitCrates := make([]evidenceUnitIndexCrate, 0, len(sources.Units))
	unitSources := make([]EvidenceUnitSource, 0, len(sources.Units))
	for _, crate := range sources.Units {
		unitCrates = append(unitCrates, evidenceUnitIndexCrate{
			Folder: crate.Folder, Manifest: crate.Manifest, Cases: crate.Cases,
		})
		unitSources = append(unitSources, EvidenceUnitSource{
			Folder: crate.Folder, Unit: crate.Manifest.Unit, Cases: len(crate.Cases),
		})
	}
	units := newEvidenceUnitIndex(unitCrates, *ledger, evidenceOriginalFile(canonical))
	cli := newEvidenceCLIIndex(*ledger, sources.CLI)
	requests := make([]evidenceHTTPCase, 0, len(sources.HTTP))
	for _, request := range sources.HTTP {
		requests = append(requests, evidenceHTTPCase{
			Name: request.Name, Method: request.Method, Path: request.Path, Status: request.Status,
		})
	}
	http := newEvidenceRouteIndexWithConfig(*ledger, requests, sources.Config)

	entries := make([]EvidenceEntry, 0, len(ledger.Obligations))
	for _, o := range ledger.Obligations {
		var verdict evidenceCLIVerdict
		switch o.Family {
		case FamilyExport:
			verdict = evidenceCLIVerdict(units.export(o))
		case FamilyErrorPath:
			verdict = evidenceCLIVerdict(units.error(o))
		case FamilyCommand:
			verdict = cli.command(o)
		case FamilyFlag:
			verdict = cli.flag(o)
		case FamilyRoute:
			verdict = http.route(o)
		case FamilyEnv:
			verdict = evidenceEnvVerdict(cli, http, o)
		}
		entries = append(entries, evidenceEntry(o, verdict, declared[o.ID]))
	}
	families := make([]EvidenceFamilyTotals, 0, len(AllFamilies))
	for _, family := range AllFamilies {
		families = append(families, evidenceTotals(family, entries))
	}
	return EvidenceReport{
		Schema: EvidenceSchema,
		Sources: EvidenceSources{
			CLICases:  len(sources.CLI),
			HTTPCases: len(sources.HTTP),
			Units:     unitSources,
			Refused:   append([]string(nil), sources.Refused...),
		},
		Families: families,
		Entries:  entries,
	}, nil
}

// evidenceEnvVerdict is upstream evidence::env: the CLI cases read a variable; PORT is also
// proven by the server's recording when it takes a free port.
func evidenceEnvVerdict(cli evidenceCLIIndex, http evidenceRouteIndex, o Obligation) evidenceCLIVerdict {
	fromCLI := cli.env(o)
	if o.Name != "PORT" {
		return fromCLI
	}
	fromHTTP := http.port(o)
	switch {
	case fromCLI.matched() && fromHTTP.matched():
		seen := map[string]bool{}
		cases := []string{}
		for _, reference := range append(append([]string{}, fromCLI.Cases...), fromHTTP.Cases...) {
			if !seen[reference] {
				seen[reference] = true
				cases = append(cases, reference)
			}
		}
		sort.Strings(cases)
		return evidenceCLIVerdict{Rule: fromCLI.Rule, Cases: cases}
	case fromCLI.matched():
		return fromCLI
	case fromHTTP.matched():
		return fromHTTP
	default:
		return evidenceCLIVerdict{
			Note:      fromCLI.Note + "; " + fromHTTP.Note,
			Candidate: fromCLI.Candidate,
		}
	}
}

func evidenceEntry(o Obligation, verdict evidenceCLIVerdict, declared []string) EvidenceEntry {
	entry := EvidenceEntry{ID: o.ID, Family: o.Family, Cases: []string{}}
	if verdict.matched() {
		cases := append([]string(nil), verdict.Cases...)
		cases = append(cases, declared...)
		entry.State = EvidenceMatched
		rule := verdict.Rule
		entry.Rule = &rule
		entry.Cases, entry.CaseCount = evidenceShown(cases)
		return entry
	}
	if declared != nil {
		entry.State = EvidenceDeclared
		rule := "binding"
		entry.Rule = &rule
		entry.Cases, entry.CaseCount = evidenceShown(declared)
		return entry
	}
	entry.State = EvidenceUncovered
	if verdict.Note != "" {
		note := verdict.Note
		entry.Note = &note
	}
	if verdict.Candidate != "" {
		candidate := verdict.Candidate
		entry.Candidate = &candidate
	}
	return entry
}

func evidenceShown(cases []string) ([]string, int) {
	seen := map[string]bool{}
	unique := make([]string, 0, len(cases))
	for _, reference := range cases {
		if !seen[reference] {
			seen[reference] = true
			unique = append(unique, reference)
		}
	}
	sort.Strings(unique)
	total := len(unique)
	if len(unique) > evidenceShownCases {
		unique = unique[:evidenceShownCases]
	}
	return unique, total
}

func evidenceTotals(family Family, entries []EvidenceEntry) EvidenceFamilyTotals {
	out := EvidenceFamilyTotals{Family: family}
	for _, entry := range entries {
		if entry.Family != family {
			continue
		}
		out.Total++
		switch entry.State {
		case EvidenceMatched:
			out.Matched++
		case EvidenceDeclared:
			out.Declared++
		default:
			out.Uncovered++
		}
	}
	return out
}

// uncovered returns the obligations without a case, in the registry's order.
func (e EvidenceReport) uncovered() []EvidenceEntry {
	out := make([]EvidenceEntry, 0)
	for _, entry := range e.Entries {
		if entry.State == EvidenceUncovered {
			out = append(out, entry)
		}
	}
	return out
}

// WriteEvidence writes the evidence to rust/OBLIGATIONS.evidence.json of the repository root
// (indented JSON, final newline) and returns the path written.
func WriteEvidence(root string, evidence *EvidenceReport) (string, error) {
	canonical, err := canonicalRepositoryRoot(root)
	if err != nil {
		return "", fmt.Errorf("finding %s: %w", root, err)
	}
	raw, err := json.MarshalIndent(evidence, "", "  ")
	if err != nil {
		return "", err
	}
	if err := checkDecisionTarget(canonical, EvidenceFile); err != nil {
		return "", err
	}
	if err := writeDecisionAtomic(canonical, EvidenceFile, string(raw)+"\n", defaultDecisionTempNames); err != nil {
		return "", err
	}
	return filepath.Join(canonical, filepath.FromSlash(EvidenceFile)), nil
}

// EvidenceText is the report for a human: one line per family, then the obligations without a
// case with their note and candidate case.
func EvidenceText(evidence EvidenceReport) string {
	return evidenceTextFor(evidence, "", nil)
}

// EvidenceTextFor is EvidenceText for the repository as the caller supplied it, and for the
// language when the caller chose one.
func EvidenceTextFor(evidence EvidenceReport, repo string, lang *Language) string {
	return evidenceTextFor(evidence, repo, lang)
}

func evidenceTextFor(evidence EvidenceReport, repo string, lang *Language) string {
	var out strings.Builder
	s := evidence.Sources
	plural := ""
	if len(s.Units) != 1 {
		plural = "s"
	}
	fmt.Fprintf(&out, "Recorded cases for the obligations (%d CLI, %d HTTP, %d unit crate%s)\n\n",
		s.CLICases, s.HTTPCases, len(s.Units), plural)
	for _, f := range evidence.Families {
		if f.Total == 0 {
			continue
		}
		fmt.Fprintf(&out, "%-10s  %d matched / %d declared / %d uncovered of %d\n",
			f.Family.Label(), f.Matched, f.Declared, f.Uncovered, f.Total)
	}
	if len(s.Refused) > 0 {
		fmt.Fprintf(&out, "\nNot read (left out of the cases above):\n")
		for _, refusal := range s.Refused {
			fmt.Fprintf(&out, "  %s\n", refusal)
		}
	}
	uncovered := evidence.uncovered()
	if len(uncovered) > 0 {
		fmt.Fprintf(&out, "\nWithout a recorded case:\n")
		for i, entry := range uncovered {
			if i >= ShownUnresolved {
				break
			}
			fmt.Fprintf(&out, "  %s\n", entry.ID)
			if entry.Note != nil {
				fmt.Fprintf(&out, "    %s\n", *entry.Note)
			}
			if entry.Candidate != nil {
				fmt.Fprintf(&out, "    candidate: %s\n", *entry.Candidate)
			}
		}
		if more := len(uncovered) - ShownUnresolved; more > 0 {
			fmt.Fprintf(&out, "  ... and %d more (see --json)\n", more)
		}
	}
	gap := ""
	if !strings.HasSuffix(out.String(), "\n\n") {
		gap = "\n"
	}
	fmt.Fprintf(&out, "%s%s\n", gap, evidenceSummary(len(uncovered), len(evidence.Entries), repo, lang))
	return out.String()
}

func evidenceSummary(uncovered, total int, repo string, lang *Language) string {
	if total == 0 {
		return evidenceNoneListed(repo, lang)
	}
	verb := "have"
	if uncovered == 1 {
		verb = "has"
	}
	return fmt.Sprintf("%d of %d obligations %s no recorded case", uncovered, total, verb)
}

func evidenceNoneListed(repo string, lang *Language) string {
	target := ""
	if repo != "" {
		target = " " + app.CLIPath(repo)
	}
	langText := ""
	if lang != nil {
		langText = " --lang " + string(*lang)
	}
	return fmt.Sprintf("No obligations were listed; run `golang-anything obligations%s%s` to see which families could not be enumerated", target, langText)
}

// AfterRecord is the block a recording prints after it finishes: how many obligations have no
// case, the first ones, and where to find the candidates. One note line when the registry or the
// bindings cannot be read: the recording is still a success.
func AfterRecord(repo string) string {
	const first = 10
	ledger, err := Build(repo)
	var evidence EvidenceReport
	if err == nil {
		evidence, err = EvidenceFor(repo, ledger)
	}
	if err != nil {
		why := err.Error()
		firstLine := strings.SplitN(why, "\n", 2)[0]
		return fmt.Sprintf("Obligations without a recorded case: not checked (%s)\n", firstLine)
	}
	if len(evidence.Entries) == 0 {
		return evidenceNoneListed(app.CLIPath(repo), nil) + "\n"
	}
	uncovered := evidence.uncovered()
	out := fmt.Sprintf("Obligations without a recorded case: %d of %d\n", len(uncovered), len(evidence.Entries))
	if len(uncovered) == 0 {
		return out
	}
	for i, entry := range uncovered {
		if i >= first {
			break
		}
		out += fmt.Sprintf("  %s\n", entry.ID)
	}
	if more := len(uncovered) - first; more > 0 {
		out += fmt.Sprintf("  ... and %d more\n", more)
	}
	out += fmt.Sprintf("run `golang-anything obligations %s --evidence` for candidates\n", app.CLIPath(repo))
	return out
}
