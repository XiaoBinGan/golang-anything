// This file ports the public acts of upstream standing/mod.rs and standing/act.rs: check, the
// standing itself, the human report, and writing waive and attest decisions as an ADR first and
// then the decisions entry that cites it.
package obligations

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ListedRefusal reports the refusal of a verb in a folder with nothing to decide: no source of a
// supported language, nothing listed, and nothing recorded (no case, no stored fallback and no
// bindings file). It returns an empty string when there is something to decide.
func ListedRefusal(root string, ledger *Ledger, verb string, repo string) string {
	if ledger == nil || len(ledger.Obligations) > 0 || len(ledger.Unresolved) > 0 {
		return ""
	}
	if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(BindingsFile))); err == nil {
		return ""
	}
	if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(FallbackStoredFile))); err == nil {
		return ""
	}
	// Recorded cases, even unreadable ones, mean the folder is not empty: the world read that
	// follows reports them.
	for _, dir := range []string{evidenceRecordedCasesDir, evidenceRecordedCasesDir + "/http"} {
		names, why := evidenceList(root, dir)
		if why != "" || len(names) > 0 {
			return ""
		}
	}
	return fmt.Sprintf("nothing to %s under `%s`: the folder has no source of a supported language, no obligations were listed, and nothing is recorded", verb, repo)
}

// CheckFor is obligations --check: the standing, refused in a folder with nothing to decide.
func CheckFor(repo string) (Standing, error) {
	root, err := canonicalRepositoryRoot(repo)
	if err != nil {
		return Standing{}, err
	}
	ledger, err := Build(root)
	if err != nil {
		return Standing{}, err
	}
	if refusal := ListedRefusal(root, ledger, "check", repo); refusal != "" {
		return Standing{}, fmt.Errorf("%s", refusal)
	}
	world, err := loadStandingWorldWithLedger(root, ledger)
	if err != nil {
		return Standing{}, err
	}
	return world.Standing(), nil
}

// StandingFor is the standing of repo without the nothing-to-decide refusal: it reads decisions,
// registry, evidence, wildcards and stored fallbacks and counts the waivers and attestations.
func StandingFor(repo string) (Standing, error) {
	world, err := loadStandingWorld(repo)
	if err != nil {
		return Standing{}, err
	}
	return world.Standing(), nil
}

// StandingText is the human report of the standing, with the repository as the caller supplied
// it in the commands it suggests.
func StandingText(s Standing, repo string) string {
	const shown = 10
	var out strings.Builder
	b := s.Blocking
	fmt.Fprintf(&out, "Standing of the original's obligations (%s): ", s.Language.Name())
	if s.Blocks() {
		fmt.Fprintf(&out, "%d block `app lift`.\n\n", s.BlockingCount())
	} else {
		fmt.Fprintf(&out, "nothing blocks `app lift`.\n\n")
	}
	if len(b.Uncovered) > 0 {
		families := map[Family]int{}
		for _, u := range b.Uncovered {
			families[u.Family]++
		}
		keys := make([]Family, 0, len(families))
		for family := range families {
			keys = append(keys, family)
		}
		sort.Slice(keys, func(i, j int) bool { return familyOrder(keys[i]) < familyOrder(keys[j]) })
		parts := make([]string, 0, len(keys))
		for _, family := range keys {
			parts = append(parts, fmt.Sprintf("%d %s", families[family], family.Label()))
		}
		fmt.Fprintf(&out, "Obligations with no recorded case: %d (%s)\n", len(b.Uncovered), strings.Join(parts, ", "))
		for i, u := range b.Uncovered {
			if i >= shown {
				break
			}
			if u.Note != nil {
				fmt.Fprintf(&out, "  %s  %s\n", u.ID, *u.Note)
			} else {
				fmt.Fprintf(&out, "  %s\n", u.ID)
			}
			if u.Candidate != nil {
				fmt.Fprintf(&out, "      to record it: %s\n", *u.Candidate)
			}
		}
		moreLine(&out, len(b.Uncovered), shown)
		fmt.Fprintf(&out, "  Record a case for each, name the case that exercises it in rust/obligations-bindings.toml\n  (`[[bind]]` with `obligation`, `cases` and `reason`), or decide it is not worth one\n  (an id or a pattern such as 'flag:*'):\n    golang-anything obligations waive <id>... --reason \"<why>\" --repo %s\n\n", repo)
	}
	if len(b.Families) > 0 {
		fmt.Fprintf(&out, "Families the ledger cannot prove complete: %d\n", len(b.Families))
		names := make([]string, 0, len(b.Families))
		for _, f := range b.Families {
			names = append(names, f.Family.Label())
			line := fmt.Sprintf("  %-10s  %-10s  %d listed, %d not listed", f.Family.Label(), f.State.Label(), f.Obligations, f.Unlisted)
			if f.Stale != nil {
				line += fmt.Sprintf("; attested under %s when it had %d listed and %d not listed (%s), so the attestation no longer holds",
					f.Stale.ADR, f.Stale.Obligations, f.Stale.Unlisted, f.Stale.State.Label())
			}
			fmt.Fprintln(&out, line)
			if f.Reason != nil {
				fmt.Fprintf(&out, "  %-10s  %s\n", "", *f.Reason)
			}
		}
		fmt.Fprintf(&out, "  A person signs what the ledger cannot see:\n    golang-anything obligations attest %s --reason \"<why>\" --repo %s\n\n", strings.Join(names, " "), repo)
	}
	if len(b.Wildcards) > 0 {
		fmt.Fprintf(&out, "Expected files with a `...` line (any number of lines) or that could not be opened: %d\n", len(b.Wildcards))
		for i, w := range b.Wildcards {
			if i >= shown {
				break
			}
			if w.Unread != nil {
				fmt.Fprintf(&out, "  %s  not read: %s\n", w.ID, *w.Unread)
			} else {
				fmt.Fprintf(&out, "  %s  (%s, %s)\n", w.ID, w.Case, w.Field)
			}
		}
		moreLine(&out, len(b.Wildcards), shown)
		fmt.Fprintf(&out, "  A `...` line makes the file accept any output between its neighbours:\n    golang-anything obligations waive <id>... --reason \"<why>\" --repo %s\n  A file that could not be opened is fixed, not waived.\n\n", repo)
	}
	if len(b.Fallbacks) > 0 {
		fmt.Fprintf(&out, "Fallbacks to the original that nothing explains: %d\n", len(b.Fallbacks))
		for i, f := range b.Fallbacks {
			if i >= shown {
				break
			}
			status := ""
			if f.Status != nil {
				status = fmt.Sprintf(" -> %d", *f.Status)
			}
			fmt.Fprintf(&out, "  %s  %s%s\n", f.ID, f.Entry, status)
			fmt.Fprintf(&out, "      %s\n", f.Why)
		}
		moreLine(&out, len(b.Fallbacks), shown)
		fmt.Fprintf(&out, "  Record each as a case, then record it:\n    golang-anything obligations fallbacks <journal>... --repo %s --inputs <file>\n    golang-anything app record %s --inputs <file>\n  or decide it is not worth one:\n    golang-anything obligations waive <id>... --reason \"<why>\" --repo %s\n\n", repo, repo, repo)
	}
	if len(s.Waived) > 0 {
		fmt.Fprintf(&out, "Waived: %d\n", len(s.Waived))
		for i, w := range s.Waived {
			if i >= shown {
				break
			}
			fmt.Fprintf(&out, "  %s  %s  %s\n", w.ID, w.ADR, w.Reason)
		}
		moreLine(&out, len(s.Waived), shown)
	}
	if len(s.Attested) > 0 {
		fmt.Fprintf(&out, "Attested: %d\n", len(s.Attested))
		for _, a := range s.Attested {
			fmt.Fprintf(&out, "  %-10s  %s  %d listed, %d not listed (%s)\n", a.Family.Label(), a.ADR, a.Obligations, a.Unlisted, a.State.Label())
		}
	}
	if len(s.Notes) > 0 {
		fmt.Fprintf(&out, "\nNotes:\n")
		for i, note := range s.Notes {
			if i >= shown {
				break
			}
			fmt.Fprintf(&out, "  %s\n", note)
		}
		moreLine(&out, len(s.Notes), shown)
	}
	return out.String()
}

func moreLine(out *strings.Builder, total, shown int) {
	if total > shown {
		fmt.Fprintf(out, "  ... and %d more (see --json)\n", total-shown)
	}
}

// Waived is what a waive wrote.
type WaivedResult struct {
	ADR     string   `json:"adr"`
	Items   []string `json:"items"`
	Pattern *string  `json:"pattern,omitempty"`
}

// Attested is what an attest wrote.
type AttestedResult struct {
	ADR      string   `json:"adr"`
	Families []Family `json:"families"`
}

func decisionCountWord(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	if noun == "family" {
		return fmt.Sprintf("%d families", n)
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func tomlTable(key string, fields [][2]string) string {
	var out strings.Builder
	fmt.Fprintf(&out, "[[%s]]\n", key)
	for _, field := range fields {
		fmt.Fprintf(&out, "%s = %s\n", field[0], field[1])
	}
	return out.String()
}

func appendDecisionsText(existing, table string) string {
	if existing == "" {
		return table
	}
	if !strings.HasSuffix(existing, "\n") {
		existing += "\n"
	}
	return existing + "\n" + table
}

func readDecisionFileText(root string) (string, error) {
	file, err := openRepositoryFile(root, DecisionFile)
	if err != nil {
		return "", err
	}
	if file.absent {
		return "", nil
	}
	if file.refusal != "" {
		return "", fmt.Errorf("%s is not opened: %s", DecisionFile, file.refusal)
	}
	return file.text, nil
}

// Waive is upstream standing::waive: resolve the ids that block now, write the ADR first, then
// the decisions entry that cites it. A refusal writes nothing.
func WaiveObligations(repo string, items []string, reason string) (WaivedResult, error) {
	root, err := canonicalRepositoryRoot(repo)
	if err != nil {
		return WaivedResult{}, err
	}
	ledger, err := Build(root)
	if err != nil {
		return WaivedResult{}, err
	}
	if refusal := ListedRefusal(root, ledger, "waive", repo); refusal != "" {
		return WaivedResult{}, fmt.Errorf("%s", refusal)
	}
	world, err := loadStandingWorld(root)
	if err != nil {
		return WaivedResult{}, err
	}
	resolution, err := world.ResolveWaive(items, reason)
	if err != nil {
		return WaivedResult{}, err
	}
	_, unlock, err := lockDecisions(root)
	if err != nil {
		return WaivedResult{}, err
	}
	defer unlock()

	existingADR, err := readDecisionJournal(root)
	if err != nil {
		return WaivedResult{}, err
	}
	existingADRText := existingADR
	existing := &existingADRText
	id := nextADRID(existing)
	date := todayADR()
	cited := make([]string, 0, 10)
	for i, item := range resolution.Items {
		if i >= 10 {
			break
		}
		cited = append(cited, "`"+item+"`")
	}
	more := ""
	if len(resolution.Items) > 10 {
		more = fmt.Sprintf(" and %d more, listed in %s", len(resolution.Items)-10, DecisionFile)
	}
	allFallback := len(resolution.Items) > 0
	for _, item := range resolution.Items {
		if !strings.HasPrefix(item, "fallback:") {
			allFallback = false
		}
	}
	countText := decisionCountWord(len(resolution.Items), "obligation")
	context := fmt.Sprintf("no recorded case exercises %s: %s%s", countText, strings.Join(cited, ", "), more)
	if allFallback {
		context = fmt.Sprintf("the front door handed %s back to the original, and no recorded case or registry entry explains %s: %s%s",
			decisionCountWord(len(resolution.Items), "fallback"), map[bool]string{true: "it", false: "them"}[len(resolution.Items) == 1], strings.Join(cited, ", "), more)
	}
	consequences := "`app lift` no longer stops on them, and nothing proves the lifted program reproduces them; delete the entry from the decisions file to make them block again"
	if len(resolution.Items) == 1 {
		consequences = "`app lift` no longer stops on it, and nothing proves the lifted program reproduces it; delete the entry from the decisions file to make it block again"
	}
	record := adrRecord{
		Title:        "Waive " + countText,
		Context:      context,
		Decision:     "waived, because " + strings.TrimSpace(reason),
		Consequences: consequences,
	}
	section := withADRSection(existing, id, date, record)
	if err := verifyADRs(existing, section, id, []string{resolution.Items[0]}); err != nil {
		return WaivedResult{}, err
	}
	itemsValue, _ := json.Marshal(resolution.Items)
	fields := [][2]string{
		{"adr", strconv.Quote(id)},
		{"date", strconv.Quote(date)},
		{"reason", strconv.Quote(strings.TrimSpace(reason))},
	}
	if resolution.Pattern != nil {
		fields = append(fields, [2]string{"pattern", strconv.Quote(*resolution.Pattern)})
	}
	fields = append(fields, [2]string{"items", string(itemsValue)})
	existingDecisions, err := readDecisionFileText(root)
	if err != nil {
		return WaivedResult{}, err
	}
	decisions := appendDecisionsText(existingDecisions, tomlTable("waive", fields))
	if err := commitDecision(root, id, section, decisions); err != nil {
		return WaivedResult{}, err
	}
	return WaivedResult{ADR: id, Items: resolution.Items, Pattern: resolution.Pattern}, nil
}

// Attest is upstream standing::attest: resolve the snapshots to sign, write the ADR first, then
// one decisions entry per family. A refusal writes nothing.
func AttestObligations(repo string, families []Family, reason string) (AttestedResult, error) {
	root, err := canonicalRepositoryRoot(repo)
	if err != nil {
		return AttestedResult{}, err
	}
	ledger, err := Build(root)
	if err != nil {
		return AttestedResult{}, err
	}
	if refusal := ListedRefusal(root, ledger, "attest", repo); refusal != "" {
		return AttestedResult{}, fmt.Errorf("%s", refusal)
	}
	world, err := loadStandingWorld(root)
	if err != nil {
		return AttestedResult{}, err
	}
	snapshots, err := world.ResolveAttest(families, reason)
	if err != nil {
		return AttestedResult{}, err
	}
	_, unlock, err := lockDecisions(root)
	if err != nil {
		return AttestedResult{}, err
	}
	defer unlock()

	existingADR, err := readDecisionJournal(root)
	if err != nil {
		return AttestedResult{}, err
	}
	existingADRText := existingADR
	existing := &existingADRText
	id := nextADRID(existing)
	date := todayADR()
	names := make([]string, 0, len(snapshots))
	contexts := make([]string, 0, len(snapshots))
	for _, snapshot := range snapshots {
		names = append(names, snapshot.Family.Label())
		contexts = append(contexts, fmt.Sprintf("`%s`: %s, %d listed, %d not listed",
			snapshot.Family.Label(), snapshot.State.Label(), snapshot.Obligations, snapshot.Unlisted))
	}
	these := "these families"
	if len(snapshots) == 1 {
		these = "this family"
	}
	consequence := "`app lift` accepts the families as they are listed today; the attestation stops holding as soon as the ledger of any of them changes, and a new one is then needed"
	if len(snapshots) == 1 {
		consequence = "`app lift` accepts the family as it is listed today; the attestation stops holding as soon as the ledger of the family changes, and a new one is then needed"
	}
	record := adrRecord{
		Title:        fmt.Sprintf("Attest %s: %s", decisionCountWord(len(names), "family"), strings.Join(names, ", ")),
		Context:      fmt.Sprintf("the ledger cannot prove %s complete (%s)", these, strings.Join(contexts, "; ")),
		Decision:     "attested by a person, because " + strings.TrimSpace(reason),
		Consequences: consequence,
	}
	section := withADRSection(existing, id, date, record)
	if err := verifyADRs(existing, section, id, names); err != nil {
		return AttestedResult{}, err
	}
	existingDecisions, err := readDecisionFileText(root)
	if err != nil {
		return AttestedResult{}, err
	}
	decisions := existingDecisions
	for _, snapshot := range snapshots {
		fields := [][2]string{
			{"adr", strconv.Quote(id)},
			{"date", strconv.Quote(date)},
			{"family", strconv.Quote(snapshot.Family.Label())},
			{"reason", strconv.Quote(strings.TrimSpace(reason))},
			{"state", strconv.Quote(snapshot.State.Label())},
			{"obligations", strconv.Itoa(snapshot.Obligations)},
			{"unlisted", strconv.Itoa(snapshot.Unlisted)},
			{"fingerprint", strconv.Quote(snapshot.Fingerprint)},
		}
		decisions = appendDecisionsText(decisions, tomlTable("attest", fields))
	}
	if err := commitDecision(root, id, section, decisions); err != nil {
		return AttestedResult{}, err
	}
	attested := make([]Family, 0, len(snapshots))
	for _, snapshot := range snapshots {
		attested = append(attested, snapshot.Family)
	}
	return AttestedResult{ADR: id, Families: attested}, nil
}
