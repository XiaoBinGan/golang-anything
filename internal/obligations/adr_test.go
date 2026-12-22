package obligations

import (
	"fmt"
	"strings"
	"testing"
)

func adrJournalOf(entries []struct {
	id    string
	names []string
}) adrJournal {
	var text strings.Builder
	text.WriteString("# Decisions\n")
	for _, entry := range entries {
		fmt.Fprintf(&text, "\n## %s: a decision\nStatus: accepted\n", entry.id)
		for _, name := range entry.names {
			fmt.Fprintf(&text, "Decision: `%s`\n", name)
		}
	}
	return parseADRJournal(text.String())
}

func adrTitled(ids ...string) adrJournal {
	all := []string{"export:a#f", "command", "export:b#g", "flag"}
	entries := make([]struct {
		id    string
		names []string
	}, 0, len(ids))
	for _, id := range ids {
		entries = append(entries, struct {
			id    string
			names []string
		}{id: id, names: all})
	}
	return adrJournalOf(entries)
}

func adrSectionText(t *testing.T, journal adrJournal, id string) string {
	t.Helper()
	section, ok := journal.section(id)
	if !ok {
		t.Fatalf("ADR %s is not uniquely titled", id)
	}
	return section
}

func TestADRDateHelpers(t *testing.T) {
	dates := []struct {
		secs uint64
		want string
	}{
		{0, "1970-01-01"},
		{86_399, "1970-01-01"},
		{86_400, "1970-01-02"},
		// The leap day, a year end and the first day of the next year.
		{951_782_400, "2000-02-29"},
		{1_704_067_199, "2023-12-31"},
		{1_704_067_200, "2024-01-01"},
		{1_709_164_800, "2024-02-29"},
		{1_709_251_200, "2024-03-01"},
		// The day the upstream module was written.
		{1_795_651_200, "2026-11-26"},
	}
	for _, tt := range dates {
		if got := dateOfADR(tt.secs); got != tt.want {
			t.Errorf("dateOfADR(%d) = %q, want %q", tt.secs, got, tt.want)
		}
	}
}

func TestADRDateValidation(t *testing.T) {
	for _, ok := range []string{"2026-11-26", "2024-02-29", "2000-02-29", "1999-12-31"} {
		if !isADRDate(ok) {
			t.Errorf("isADRDate(%q) = false, want true", ok)
		}
	}
	for _, bad := range []string{
		"2026-02-29",
		"1900-02-29",
		"2026-13-01",
		"2026-00-10",
		"2026-04-31",
		"2026-4-1",
		"26-04-01",
		"2026/04/01",
		"2026-04-01 ",
		"",
	} {
		if isADRDate(bad) {
			t.Errorf("isADRDate(%q) = true, want false", bad)
		}
	}
}

func TestADRNextIDFollowsLargestAndNeverRenumbers(t *testing.T) {
	decisions := "# Decisions\n"
	text := "# D\n\n## ADR-002: b\n\n## ADR-009: a\n\n## ADR-004: c\n"
	wide := "## ADR-0999: x\n## ADR-1000\n### ADR-5000: nested\ntext ## ADR-7000: inline\n"
	for _, tt := range []struct {
		name string
		text *string
		want string
	}{
		{"missing", nil, "ADR-001"},
		{"empty journal", &decisions, "ADR-001"},
		{"unordered", &text, "ADR-010"},
		{"four digits", &wide, "ADR-1001"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := nextADRID(tt.text); got != tt.want {
				t.Fatalf("nextADRID() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestADRNumberTitledTwiceStillGivesLargestPlusOne(t *testing.T) {
	text := "## ADR-003: a\n\n## ADR-007: b\n\n## ADR-007: c\n"
	if got := nextADRID(&text); got != "ADR-008" {
		t.Fatalf("nextADRID() = %q, want ADR-008", got)
	}
	journal := parseADRJournal(text)
	if got, want := fmt.Sprint(journal.linesOf("ADR-007")), "[3 5]"; got != want {
		t.Fatalf("linesOf(ADR-007) = %s, want %s", got, want)
	}
	if _, ok := journal.section("ADR-007"); ok {
		t.Fatal("section(ADR-007) is ambiguous, want missing")
	}
	if _, ok := journal.section("ADR-003"); !ok {
		t.Fatal("section(ADR-003) is unique, want present")
	}
}

func TestADRTitlesAreReadAtLineStartOnly(t *testing.T) {
	text := "## ADR-001: a\nsee ## ADR-002: b\n### ADR-003: c\n## ADR-004: d\n## ADR-0050x\n"
	journal := parseADRJournal(text)
	var found []string
	for _, id := range []string{"ADR-001", "ADR-002", "ADR-003", "ADR-004", "ADR-0050x"} {
		if len(journal.linesOf(id)) != 0 {
			found = append(found, id)
		}
	}
	if got, want := strings.Join(found, ","), "ADR-001,ADR-004"; got != want {
		t.Fatalf("titled ids = %q, want %q", got, want)
	}
}

func TestADRTitleInsideCodeBlockIsNotATitle(t *testing.T) {
	text := "# D\n\n## ADR-001: real\nbody\n\n```md\n## ADR-009: example\n```\n\n~~~\n## ADR-010: tilde example\n~~~\n\n## ADR-002: second\n"
	journal := parseADRJournal(text)
	if len(journal.linesOf("ADR-009")) != 0 || len(journal.linesOf("ADR-010")) != 0 {
		t.Fatal("code block examples were read as titles")
	}
	if got := nextADRID(&text); got != "ADR-003" {
		t.Fatalf("nextADRID() = %q, want ADR-003", got)
	}
	first := adrSectionText(t, journal, "ADR-001")
	if !strings.Contains(first, "ADR-009: example") || !strings.Contains(first, "ADR-010: tilde example") {
		t.Fatalf("section does not include its code blocks: %q", first)
	}
	if strings.Contains(first, "second") {
		t.Fatalf("section runs past the next title: %q", first)
	}
}

func TestADRFenceClosesOnlyWithSameCharacterAndEnoughOfIt(t *testing.T) {
	text := "````\n```\n## ADR-005: still code\n~~~\n````\n## ADR-006: real\n"
	journal := parseADRJournal(text)
	if len(journal.linesOf("ADR-005")) != 0 {
		t.Fatal("a shorter or different fence closed the block")
	}
	if got, want := fmt.Sprint(journal.linesOf("ADR-006")), "[6]"; got != want {
		t.Fatalf("linesOf(ADR-006) = %s, want %s", got, want)
	}

	open := "## ADR-001: a\n```\n## ADR-002: b\n"
	openJournal := parseADRJournal(open)
	if len(openJournal.linesOf("ADR-002")) != 0 || !openJournal.unclosed {
		t.Fatal("an unclosed fence did not cover the end of the text")
	}

	indented := "    ```\n## ADR-003: c\n"
	if got, want := fmt.Sprint(parseADRJournal(indented).linesOf("ADR-003")), "[2]"; got != want {
		t.Fatalf("indented fence linesOf(ADR-003) = %s, want %s", got, want)
	}

	inline := "```a`b\n## ADR-004: d\n"
	if got, want := fmt.Sprint(parseADRJournal(inline).linesOf("ADR-004")), "[2]"; got != want {
		t.Fatalf("backtick info line linesOf(ADR-004) = %s, want %s", got, want)
	}
}

func TestADRSectionRunsToNextLevelTwoHeading(t *testing.T) {
	text := "## ADR-001: a\none `x`\n### sub\nstill `y`\n## Notes\nnot part\n## ADR-002: b\n"
	journal := parseADRJournal(text)
	a := adrSectionText(t, journal, "ADR-001")
	if !adrNames(a, "x") || !adrNames(a, "y") {
		t.Fatalf("section lost a name under a level three heading: %q", a)
	}
	if strings.Contains(a, "not part") {
		t.Fatalf("section runs past a non-ADR level two heading: %q", a)
	}
	// A name is named only in full and between backticks.
	if adrNames("`export:a#fg`", "export:a#f") || adrNames("export:a#f", "export:a#f") {
		t.Fatal("adrNames matched a longer name or an unquoted name")
	}
}

func TestADRWithSectionUsesProjectFormat(t *testing.T) {
	rec := adrRecord{
		Title:        "Waive 2 obligations",
		Context:      "two things",
		Decision:     "waived",
		Consequences: "nothing proves them",
	}
	first := withADRSection(nil, "ADR-001", "2026-11-26", rec)
	wantFirst := "# Decisions\n\n## ADR-001: Waive 2 obligations\nStatus: accepted (2026-11-26)\nContext: two things\nDecision: waived\nConsequences: nothing proves them\n"
	if first != wantFirst {
		t.Fatalf("first journal = %q, want %q", first, wantFirst)
	}
	second := withADRSection(&first, "ADR-002", "2026-11-27", rec)
	if !strings.HasPrefix(second, first) {
		t.Fatalf("second journal changed the first section: %q", second)
	}
	if !strings.Contains(second, "\n\n## ADR-002: Waive 2 obligations\nStatus: accepted (2026-11-27)\n") {
		t.Fatalf("second section is not separated by a blank line: %q", second)
	}

	looseText := "# Mine\n\nnotes"
	loose := withADRSection(&looseText, "ADR-001", "2026-11-26", rec)
	if !strings.HasPrefix(loose, "# Mine\n\nnotes\n\n## ADR-001:") {
		t.Fatalf("loose text did not get a blank line: %q", loose)
	}
	manyText := "# Mine\n\n\n\n"
	many := withADRSection(&manyText, "ADR-001", "2026-11-26", rec)
	if !strings.HasPrefix(many, "# Mine\n\n## ADR-001:") {
		t.Fatalf("multiple trailing newlines were not trimmed: %q", many)
	}
}

func TestADRJournalFromNamedDecisions(t *testing.T) {
	journal := adrTitled("ADR-001", "ADR-002")
	for _, id := range []string{"ADR-001", "ADR-002"} {
		section := adrSectionText(t, journal, id)
		for _, name := range []string{"export:a#f", "command", "export:b#g", "flag"} {
			if !adrNames(section, name) {
				t.Errorf("%s does not name %q", id, name)
			}
		}
	}
}

func TestADRJournalFromNamedDecisionsRejectsExtraID(t *testing.T) {
	journal := adrTitled("ADR-001")
	if _, ok := journal.section("ADR-002"); ok {
		t.Fatal("journal unexpectedly has ADR-002")
	}
}

func TestADRNumbersAreComparedByValue(t *testing.T) {
	text := "## ADR-007: a\n`x`\n\n## ADR-0007: b\n`y`\n"
	journal := parseADRJournal(text)
	// The same number, titled twice, however the one citing it writes it.
	for _, cited := range []string{"ADR-007", "ADR-0007", "ADR-7"} {
		if got, want := fmt.Sprint(journal.linesOf(cited)), "[1 4]"; got != want {
			t.Errorf("linesOf(%q) = %s, want %s", cited, got, want)
		}
		if _, ok := journal.section(cited); ok {
			t.Errorf("section(%q) is ambiguous, want missing", cited)
		}
	}
	// A single title: ADR-7 and ADR-007 both designate it.
	one := parseADRJournal("## ADR-007: a\n`x`\n")
	if got, want := fmt.Sprint(one.linesOf("ADR-7")), "[1]"; got != want {
		t.Errorf("single linesOf(ADR-7) = %s, want %s", got, want)
	}
	if _, ok := one.section("ADR-0007"); !ok {
		t.Error("single section(ADR-0007) is missing")
	}
	if len(one.linesOf("ADR-8")) != 0 {
		t.Error("linesOf(ADR-8) is not empty")
	}
	// What is not an ADR id designates nothing.
	for _, odd := range []string{"", "ADR-", "ADR-x", "adr-7", "ADR-7a", " ADR-7"} {
		if len(one.linesOf(odd)) != 0 {
			t.Errorf("linesOf(%q) = %v, want empty", odd, one.linesOf(odd))
		}
	}
}

func TestADRLevelOneHeadingClosesSectionButNotInsideCodeBlock(t *testing.T) {
	text := "## ADR-001: a\n`x`\n# Other\n`y`\n"
	a := adrSectionText(t, parseADRJournal(text), "ADR-001")
	if !adrNames(a, "x") || adrNames(a, "y") {
		t.Fatalf("level one heading did not close the section: %q", a)
	}
	fenced := "## ADR-001: a\n`x`\n```\n# not a heading\n```\n`y`\n"
	a = adrSectionText(t, parseADRJournal(fenced), "ADR-001")
	if !adrNames(a, "x") || !adrNames(a, "y") {
		t.Fatalf("fenced level one heading closed the section: %q", a)
	}
}

func TestADRVerifyRefusesAJournalReaderWouldNotShowNewADRIn(t *testing.T) {
	rec := adrRecord{
		Title:        "Waive 1 obligation",
		Context:      "c",
		Decision:     "d",
		Consequences: "e",
	}
	compose := func(existing *string) (string, string) {
		id := nextADRID(existing)
		return id, withADRSection(existing, id, "2026-11-26", rec)
	}

	// An unclosed block: the ADR would fall inside it.
	openText := "# D\n\n```md\n## ADR-001: example\n"
	open := &openText
	id, composed := compose(open)
	err := verifyADRs(open, composed, id, nil)
	if err == nil || !strings.Contains(err.Error(), "not closed") || !strings.Contains(err.Error(), "nothing was written") {
		t.Fatalf("unclosed journal error = %v", err)
	}

	// A sound journal: the ADR is seen, once, and names what it cites.
	baseText := "# D\n"
	base := &baseText
	id, composed = compose(base)
	if err := verifyADRs(base, composed, id, nil); err != nil {
		t.Fatalf("sound journal: %v", err)
	}
	if err := verifyADRs(base, composed, id, []string{"export:a#f"}); err == nil || !strings.Contains(err.Error(), "would not name") {
		t.Fatalf("unnamed decision error = %v", err)
	}
	named := strings.Replace(composed, "Context: c", "Context: `export:a#f`", 1)
	if err := verifyADRs(base, named, id, []string{"export:a#f"}); err != nil {
		t.Fatalf("named decision: %v", err)
	}

	// A missing journal: it starts with its title, and the ADR is seen in it.
	id, composed = compose(nil)
	if err := verifyADRs(nil, composed, id, nil); err != nil {
		t.Fatalf("missing journal: %v", err)
	}
}

func TestADRTextLinesMatchRustLineEndings(t *testing.T) {
	lines := adrTextLines("a\r\nb\n\nc")
	if got, want := fmt.Sprint(lines), `[a b  c]`; got != want {
		t.Fatalf("adrTextLines() = %s, want %s", got, want)
	}
	if len(adrTextLines("")) != 0 {
		t.Fatal("empty text has lines")
	}
}
