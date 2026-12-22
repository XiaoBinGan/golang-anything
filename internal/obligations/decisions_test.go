package obligations

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type decisionJournalEntry struct {
	id    string
	names []string
}

func decisionsJournalOf(entries ...decisionJournalEntry) string {
	var text strings.Builder
	text.WriteString("# Decisions\n")
	for _, entry := range entries {
		fmt.Fprintf(&text, "\n## %s: a decision\nStatus: accepted\n", entry.id)
		for _, name := range entry.names {
			fmt.Fprintf(&text, "Decision: `%s`\n", name)
		}
	}
	return text.String()
}

func decisionsTitled(ids ...string) string {
	all := []string{"export:a#f", "command", "export:b#g", "flag", "src/scrape.py"}
	entries := make([]decisionJournalEntry, len(ids))
	for i, id := range ids {
		entries[i] = decisionJournalEntry{id: id, names: all}
	}
	return decisionsJournalOf(entries...)
}

const goodDecisions = `
[[waive]]
adr = "ADR-001"
date = "2026-11-26"
reason = "helpers reached through the commands"
pattern = "export:*"
items = ["export:a#f", "export:b#g"]

[[attest]]
adr = "ADR-002"
date = "2026-11-26"
family = "command"
reason = "the usage text lists them"
state = "enumerated"
obligations = 6
unlisted = 0
fingerprint = "9f3a0c1d2b4e5f60"
`

func decisionFaults(t *testing.T, text, journal string) []string {
	t.Helper()
	_, err := ParseDecisions(text, journal)
	if err == nil {
		t.Fatal("ParseDecisions unexpectedly accepted the file")
	}
	message := err.Error()
	if !strings.HasPrefix(message, "invalid "+DecisionFile+":\n") {
		t.Fatalf("unexpected error shape: %q", message)
	}
	var faults []string
	for _, line := range strings.Split(message, "\n")[1:] {
		faults = append(faults, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- ")))
	}
	return faults
}

func hasDecisionFault(faults []string, needle string) bool {
	for _, fault := range faults {
		if strings.Contains(fault, needle) {
			return true
		}
	}
	return false
}

func TestDecisionsGoodFileReadInFull(t *testing.T) {
	d, err := ParseDecisions(goodDecisions, decisionsTitled("ADR-001", "ADR-002"))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Waives) != 1 || len(d.Attests) != 1 || len(d.Sizes) != 0 {
		t.Fatalf("decisions=%+v", d)
	}
	w := d.Waives[0]
	if got, want := fmt.Sprint(w.Items), "[export:a#f export:b#g]"; got != want {
		t.Fatalf("items=%s want %s", got, want)
	}
	if w.Pattern == nil || *w.Pattern != "export:*" || w.ADR != "ADR-001" {
		t.Fatalf("waiver=%+v", w)
	}
	a := d.Attests[0]
	if a.Family != FamilyCommand || a.State != Enumerated || a.Obligations != 6 || a.Unlisted != 0 {
		t.Fatalf("attestation=%+v", a)
	}
	if got := d.Waived()["export:b#g"]; got == nil || got.ADR != "ADR-001" {
		t.Fatalf("waived lookup=%+v", got)
	}
	if d.Attestation(FamilyFlag) != nil {
		t.Fatal("flag unexpectedly has an attestation")
	}
}

func TestDecisionsEveryFaultIsListedAndNothingApplied(t *testing.T) {
	text := `
colour = "red"

[[waive]]
adr = "ADR-009"
date = "2026-02-30"
reason = ""
items = []
extra = 1

[[waive]]
adr = ""
date = "2026-11-26"
reason = "two\nlines"
items = ["a", "a", 3]
pattern = ""

[[attest]]
adr = "ADR-001"
date = "yesterday"
family = "colour"
reason = "ok"
state = "complete"
obligations = -1
fingerprint = "XYZ"
`
	faults := decisionFaults(t, text, decisionsTitled("ADR-001"))
	for _, want := range []string{
		"unknown key `colour`",
		"[[waive]] #1: ADR-009 is not in rust/DECISIONS.md: a waiver only holds with its decision record",
		"[[waive]] #1: `date` `2026-02-30` is not a date",
		"[[waive]] #1: `reason`: the reason is empty",
		"[[waive]] #1: `items` is empty",
		"[[waive]] #1: unknown key `extra`",
		"[[waive]] #2: `adr` is missing or empty",
		"[[waive]] #2: `reason`: the reason must be on one line",
		"[[waive]] #2: `a` is listed twice in `items`",
		"[[waive]] #2: `items` holds something that is not a non-empty string",
		"[[waive]] #2: `pattern` must be a non-empty string",
		"[[attest]] #1: `date` `yesterday`",
		"[[attest]] #1: unknown family `colour`",
		"[[attest]] #1: `state` is `complete`",
		"[[attest]] #1: `obligations` must be a whole number",
		"[[attest]] #1: `unlisted` must be a whole number",
		"[[attest]] #1: `fingerprint` `XYZ` is not 16 lowercase hexadecimal digits",
	} {
		if !hasDecisionFault(faults, want) {
			t.Errorf("missing fault %q in %#v", want, faults)
		}
	}
}

func TestDecisionsDuplicateWaiverAndAttestationAreFaults(t *testing.T) {
	text := goodDecisions + `
[[waive]]
adr = "ADR-003"
date = "2026-11-27"
reason = "again"
items = ["export:a#f"]

[[attest]]
adr = "ADR-004"
date = "2026-11-27"
family = "command"
reason = "again"
state = "enumerated"
obligations = 6
unlisted = 0
fingerprint = "9f3a0c1d2b4e5f60"
`
	faults := decisionFaults(t, text, decisionsTitled("ADR-001", "ADR-002", "ADR-003", "ADR-004"))
	if !hasDecisionFault(faults, "`export:a#f` is waived twice (ADR-001 and ADR-003)") {
		t.Errorf("missing different-ADR duplicate: %#v", faults)
	}
	if !hasDecisionFault(faults, "family `command` is attested twice with the same fingerprint") {
		t.Errorf("missing duplicate attestation: %#v", faults)
	}
	same := `
[[waive]]
adr = "ADR-001"
date = "2026-11-26"
reason = "one"
items = ["export:a#f"]
[[waive]]
adr = "ADR-001"
date = "2026-11-27"
reason = "two"
items = ["export:a#f"]
`
	faults = decisionFaults(t, same, decisionsTitled("ADR-001"))
	if !hasDecisionFault(faults, "`export:a#f` is waived twice (both under ADR-001)") {
		t.Errorf("missing same-ADR duplicate: %#v", faults)
	}
}

func TestDecisionsNewAttestationReplacesOldLookup(t *testing.T) {
	text := goodDecisions + `
[[attest]]
adr = "ADR-003"
date = "2026-11-27"
family = "command"
reason = "after the change"
state = "enumerated"
obligations = 7
unlisted = 0
fingerprint = "0000000000000001"
`
	d, err := ParseDecisions(text, decisionsTitled("ADR-001", "ADR-002", "ADR-003"))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Attests) != 2 {
		t.Fatalf("attestations=%+v", d.Attests)
	}
	if got := d.Attestation(FamilyCommand); got == nil || got.ADR != "ADR-003" {
		t.Fatalf("last attestation=%+v", got)
	}
}

func TestDecisionsTablesMustBeArraysOfTablesAndTOMLMustParse(t *testing.T) {
	faults := decisionFaults(t, "waive = 3\nattest = \"x\"\n", decisionsTitled())
	if !hasDecisionFault(faults, "`waive` must be written as `[[waive]]` tables") {
		t.Errorf("missing waive shape fault: %#v", faults)
	}
	if !hasDecisionFault(faults, "`attest` must be written as `[[attest]]` tables") {
		t.Errorf("missing attest shape fault: %#v", faults)
	}
	faults = decisionFaults(t, "waive = []\n", decisionsTitled())
	if !hasDecisionFault(faults, "`waive` must be written as `[[waive]]` tables") {
		t.Errorf("inline array accepted as array of tables: %#v", faults)
	}
	faults = decisionFaults(t, "[waive]\nadr = \"ADR-001\"\n", decisionsTitled("ADR-001"))
	if !hasDecisionFault(faults, "`waive` must be written as `[[waive]]` tables") {
		t.Errorf("plain table accepted as array of tables: %#v", faults)
	}
	_, err := ParseDecisions("this is = = not toml", decisionsTitled())
	if err == nil || !strings.HasPrefix(err.Error(), "invalid "+DecisionFile+": ") {
		t.Fatalf("malformed TOML error=%v", err)
	}
}

func TestDecisionsAmbiguousADRIsAFaultForEveryCitation(t *testing.T) {
	text := `
[[waive]]
adr = "ADR-007"
date = "2026-11-26"
reason = "r"
items = ["export:a#f"]

[[attest]]
adr = "ADR-007"
date = "2026-11-26"
family = "command"
reason = "r"
state = "enumerated"
obligations = 1
unlisted = 0
fingerprint = "9f3a0c1d2b4e5f60"
`
	journal := "## ADR-007: a\n`export:a#f` `command`\n\n## ADR-007: b\n`export:a#f` `command`\n"
	_, err := ParseDecisions(text, journal)
	if err == nil {
		t.Fatal("ambiguous ADR accepted")
	}
	for _, entry := range []string{"[[waive]] #1", "[[attest]] #1"} {
		want := entry + ": ADR-007 is titled 2 times in rust/DECISIONS.md (lines 1, 4)"
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
}

func TestDecisionsSectionMustNameWhatItDecides(t *testing.T) {
	waive := func(first string) string {
		return fmt.Sprintf(`
[[waive]]
adr = "ADR-012"
date = "2026-11-26"
reason = "r"
items = ["%s", "export:b#g"]
`, first)
	}
	secondOnly := decisionsJournalOf(
		decisionJournalEntry{id: "ADR-012", names: []string{"export:b#g"}})
	if faults := decisionFaults(t, waive("export:a#f"), secondOnly); !hasDecisionFault(
		faults, "[[waive]] #1: ADR-012 does not mention `export:a#f`: ",
	) {
		t.Errorf("missing unnamed item fault: %#v", faults)
	}
	longer := decisionsJournalOf(
		decisionJournalEntry{id: "ADR-012", names: []string{"export:a#fg"}})
	if faults := decisionFaults(t, waive("export:a#f"), longer); len(faults) == 0 {
		t.Fatal("a longer backticked name accepted")
	}
	first := decisionsJournalOf(
		decisionJournalEntry{id: "ADR-012", names: []string{"export:a#f"}})
	if _, err := ParseDecisions(waive("export:a#f"), first); err != nil {
		t.Fatal(err)
	}

	attest := `
[[attest]]
adr = "ADR-013"
date = "2026-11-26"
family = "flag"
reason = "r"
state = "enumerated"
obligations = 1
unlisted = 0
fingerprint = "9f3a0c1d2b4e5f60"
`
	wrong := decisionsJournalOf(
		decisionJournalEntry{id: "ADR-013", names: []string{"command"}})
	faults := decisionFaults(t, attest, wrong)
	if !hasDecisionFault(faults, "[[attest]] #1: ADR-013 does not mention `flag`: ") {
		t.Errorf("missing unnamed family fault: %#v", faults)
	}
	right := decisionsJournalOf(
		decisionJournalEntry{id: "ADR-013", names: []string{"flag"}})
	if _, err := ParseDecisions(attest, right); err != nil {
		t.Fatal(err)
	}
}

func TestDecisionsADRInsideCodeBlockDoesNotHoldDecision(t *testing.T) {
	text := `
[[waive]]
adr = "ADR-020"
date = "2026-11-26"
reason = "r"
items = ["export:a#f"]
`
	journal := "## ADR-001: a\n```\n## ADR-020: x\n`export:a#f`\n```\n"
	faults := decisionFaults(t, text, journal)
	if !hasDecisionFault(faults, "ADR-020 is not in rust/DECISIONS.md") {
		t.Fatalf("faults=%#v", faults)
	}
}

func TestDecisionsSizeAllowanceLastForUnitCounts(t *testing.T) {
	entry := func(adr, max string) string {
		return fmt.Sprintf(`
[[size]]
adr = "%s"
date = "2026-12-02"
reason = "r"
unit = "src/scrape.py"
max = %s
`, adr, max)
	}
	journal := decisionsJournalOf(
		decisionJournalEntry{id: "ADR-001", names: []string{"src/scrape.py"}},
		decisionJournalEntry{id: "ADR-002", names: []string{"src/scrape.py"}},
	)
	d, err := ParseDecisions(entry("ADR-001", "6")+"\n"+entry("ADR-002", "4.5"), journal)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Sizes) != 2 {
		t.Fatalf("sizes=%+v", d.Sizes)
	}
	size := d.Size("src/scrape.py")
	if size == nil || size.ADR != "ADR-002" || size.Max != 4.5 {
		t.Fatalf("last size=%+v", size)
	}
	if d.Size("src/other.py") != nil {
		t.Fatal("unexpected size for another unit")
	}
}

func TestDecisionsSizeNeedsUnitNamedADRAndMaxOverCap(t *testing.T) {
	text := `
[[size]]
adr = "ADR-001"
date = "2026-12-02"
reason = "r"
max = 3
lines = 9

[[size]]
adr = "ADR-001"
date = "2026-12-02"
reason = "r"
unit = "src/b.py"
max = "6"

[[size]]
adr = "ADR-001"
date = "2026-12-02"
reason = "r"
unit = "src/c.py"
max = 6
`
	journal := decisionsJournalOf(
		decisionJournalEntry{id: "ADR-001", names: []string{"src/b.py"}})
	faults := decisionFaults(t, text, journal)
	for _, want := range []string{
		"[[size]] #1: unknown key `lines`",
		"[[size]] #1: `unit` is missing or empty",
		"[[size]] #1: `max` must be a number greater than 3",
		"[[size]] #2: `max` must be a number greater than 3",
		"[[size]] #3: ADR-001 does not mention `src/c.py`",
	} {
		if !hasDecisionFault(faults, want) {
			t.Errorf("missing fault %q in %#v", want, faults)
		}
	}
}

func TestDecisionsCodeTableMustNameItemsWithLowercaseDigests(t *testing.T) {
	text := `
[[waive]]
adr = "ADR-001"
date = "2026-11-26"
reason = "r"
items = ["export:a#f"]
code = { "export:a#f" = "XYZ", "export:b#g" = "9f3a0c1d2b4e5f60" }
`
	faults := decisionFaults(t, text, decisionsTitled("ADR-001"))
	for _, want := range []string{
		"[[waive]] #1: `code` names `export:b#g`, which is not in `items`",
		"[[waive]] #1: the `code` of `export:a#f` is not 16 lowercase hexadecimal digits",
	} {
		if !hasDecisionFault(faults, want) {
			t.Errorf("missing fault %q in %#v", want, faults)
		}
	}
	notTable := strings.Replace(text, `code = { "export:a#f" = "XYZ", "export:b#g" = "9f3a0c1d2b4e5f60" }`, "code = 3", 1)
	faults = decisionFaults(t, notTable, decisionsTitled("ADR-001"))
	if !hasDecisionFault(faults, "[[waive]] #1: `code` must be a table of digests, one per item") {
		t.Errorf("missing code shape fault: %#v", faults)
	}
}

func TestDecisionsReasonIsOneNonEmptyPrintableLine(t *testing.T) {
	if fault := decisionReasonFault("because"); fault != "" {
		t.Fatalf("valid reason fault=%q", fault)
	}
	for _, reason := range []string{"", "   ", "a\nb", "a\rb", "a\x00b", "a\x1bb"} {
		if fault := decisionReasonFault(reason); fault == "" {
			t.Errorf("reason %q unexpectedly accepted", reason)
		}
	}
}

func TestDecisionsReadRepositoryAndRefuseLinksLeavingIt(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "rust"), 0o755); err != nil {
		t.Fatal(err)
	}
	decisionsPath := filepath.Join(dir, filepath.FromSlash(DecisionFile))
	journalPath := filepath.Join(dir, filepath.FromSlash(ADRFile))
	if err := os.WriteFile(decisionsPath, []byte(goodDecisions), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(journalPath, []byte(decisionsTitled("ADR-001", "ADR-002")), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := ReadDecisions(dir)
	if err != nil || len(d.Waives) != 1 || len(d.Attests) != 1 {
		t.Fatalf("decisions=%+v err=%v", d, err)
	}

	if err := os.Remove(decisionsPath); err != nil {
		t.Fatal(err)
	}
	if d, err = ReadDecisions(dir); err != nil || len(d.Waives) != 0 || len(d.Attests) != 0 {
		t.Fatalf("missing decisions=%+v err=%v", d, err)
	}

	outside := filepath.Join(t.TempDir(), "outside.toml")
	if err := os.WriteFile(outside, []byte(goodDecisions), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, decisionsPath); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadDecisions(dir); err == nil ||
		!strings.Contains(err.Error(), DecisionFile+" is not opened: a link that leaves the repository") {
		t.Fatalf("outside link error=%v", err)
	}

	if err := os.Remove(decisionsPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(decisionsPath, []byte(goodDecisions), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(journalPath); err != nil {
		t.Fatal(err)
	}
	outsideJournal := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outsideJournal, []byte(decisionsTitled("ADR-001", "ADR-002")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideJournal, journalPath); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadDecisions(dir); err == nil ||
		!strings.Contains(err.Error(), ADRFile+" is not opened: a link that leaves the repository") {
		t.Fatalf("outside journal link error=%v", err)
	}

	if err := os.Remove(journalPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(decisionsPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(decisionsPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadDecisions(dir); err == nil ||
		!strings.Contains(err.Error(), DecisionFile+" is not opened: not a regular file") {
		t.Fatalf("directory decisions error=%v", err)
	}
}

func TestDecisionsReopenDropsChangedCodeAndKeepsUntiedItems(t *testing.T) {
	dir := t.TempDir()
	file := "a.go"
	source := "package a\n\nfunc F(x int) int {\n\treturn x + 1\n}\n"
	path := filepath.Join(dir, file)
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	id := "export:a.go#F"
	digest := ReadCodeSource(LangGo, file, source).Digest(id)
	text := fmt.Sprintf(`
[[waive]]
adr = "ADR-001"
date = "2026-11-26"
reason = "r"
items = ["%s", "command"]
code = { "%s" = "%s" }
`, id, id, digest)
	journal := decisionsJournalOf(decisionJournalEntry{id: "ADR-001", names: []string{id}})
	d, err := ParseDecisions(text, journal)
	if err != nil {
		t.Fatal(err)
	}
	d.Reopen(dir, LangGo)
	if _, ok := d.Waived()[id]; !ok {
		t.Fatal("unchanged code reopened")
	}
	if len(d.Reopened) != 0 {
		t.Fatalf("reopened unchanged=%v", d.Reopened)
	}

	changed := strings.Replace(source, "return x + 1", "return x + 2", 1)
	if err := os.WriteFile(path, []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	d.Reopen(dir, LangGo)
	if _, ok := d.Waived()[id]; ok {
		t.Fatal("changed code stayed waived")
	}
	if _, ok := d.Waived()["command"]; !ok {
		t.Fatal("an item without a digest was reopened")
	}
	if got := d.Reopened[id]; got != "ADR-001" {
		t.Fatalf("reopened=%v want %s under ADR-001", d.Reopened, id)
	}
}

func TestDecisionsReopenDoesNotReportAnItemAnotherWaiverHolds(t *testing.T) {
	dir := t.TempDir()
	file := "a.go"
	source := "package a\n\nfunc F(x int) int {\n\treturn x + 1\n}\n"
	if err := os.WriteFile(filepath.Join(dir, file), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	id := "export:a.go#F"
	current := ReadCodeSource(LangGo, file, source).Digest(id)
	text := fmt.Sprintf(`
[[waive]]
adr = "ADR-001"
date = "2026-11-26"
reason = "old"
items = ["%s"]
code = { "%s" = "0000000000000000" }

[[waive]]
adr = "ADR-002"
date = "2026-11-27"
reason = "current"
items = ["%s"]
code = { "%s" = "%s" }
`, id, id, id, id, current)
	journal := decisionsJournalOf(
		decisionJournalEntry{id: "ADR-001", names: []string{id}},
		decisionJournalEntry{id: "ADR-002", names: []string{id}},
	)
	d, err := ParseDecisions(text, journal)
	if err != nil {
		t.Fatal(err)
	}
	d.Reopen(dir, LangGo)
	if len(d.Waives[0].Items) != 0 {
		t.Fatalf("stale waiver kept its item: %+v", d.Waives[0])
	}
	if got := d.Waived()[id]; got == nil || got.ADR != "ADR-002" {
		t.Fatalf("held waiver=%+v", got)
	}
	if len(d.Reopened) != 0 {
		t.Fatalf("a held item was reported reopened: %v", d.Reopened)
	}
}

func TestDecisionsResolveClassAliasesMovesDigest(t *testing.T) {
	text := `
[[waive]]
adr = "ADR-001"
date = "2026-11-26"
reason = "r"
items = ["export:alias#f"]
code = { "export:alias#f" = "9f3a0c1d2b4e5f60" }
`
	journal := decisionsJournalOf(
		decisionJournalEntry{id: "ADR-001", names: []string{"export:alias#f"}})
	d, err := ParseDecisions(text, journal)
	if err != nil {
		t.Fatal(err)
	}
	d.ResolveClassAliases(map[string]string{"export:alias#f": "export:real#f"})
	w := d.Waives[0]
	if got, want := fmt.Sprint(w.Items), "[export:real#f]"; got != want {
		t.Fatalf("items=%s want %s", got, want)
	}
	if w.Code["export:real#f"] != "9f3a0c1d2b4e5f60" {
		t.Fatalf("digest was not moved: %v", w.Code)
	}
	if _, ok := w.Code["export:alias#f"]; ok {
		t.Fatalf("old digest key remained: %v", w.Code)
	}
}
