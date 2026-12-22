// This file ports the decision journal reader and writer helpers from upstream
// src/obligations/standing/adr.rs. An ADR section is a `## ADR-NNN` title outside a Markdown
// code fence; numbered ties are compared by value, and a waiver or attestation only holds when
// its section names each thing it decides between backticks. Opening the repository file under
// upstream's link guard stays with the caller that carries that guard.

package obligations

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// ADRFile is the decision journal, from the repository root.
const ADRFile = "rust/DECISIONS.md"

type adrSection struct {
	number uint64
	// line is the title's line number, counting from 1.
	line int
	// text is the title and everything after it up to the next `## ` title.
	text string
}

// adrJournal holds the titled sections of a journal in order. A line in a code block is neither
// a title nor the end of a section.
type adrJournal struct {
	sections []adrSection
	// unclosed reports that the text ends inside a code block that nothing closes.
	unclosed bool
}

// adrRecord is what a section says; each field is one or more lines.
type adrRecord struct {
	Title        string
	Context      string
	Decision     string
	Consequences string
}

// adrFence reads a code block fence line: its character, its length and what follows. At most
// three spaces may precede it; otherwise it is an indented block, not a fence.
func adrFence(line string) (byte, int, string, bool) {
	trimmed := strings.TrimLeft(line, " ")
	if len(line)-len(trimmed) > 3 || trimmed == "" {
		return 0, 0, "", false
	}
	ch := trimmed[0]
	if ch != '`' && ch != '~' {
		return 0, 0, "", false
	}
	run := 0
	for run < len(trimmed) && trimmed[run] == ch {
		run++
	}
	if run < 3 {
		return 0, 0, "", false
	}
	return ch, run, trimmed[run:], true
}

// adrTextLines splits text the way Rust's str::lines does: on '\n' or "\r\n", without the
// terminator, and without an extra empty line after a final newline.
func adrTextLines(text string) []string {
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	terminated := strings.HasSuffix(text, "\n")
	if terminated {
		lines = lines[:len(lines)-1]
	}
	for i := range lines {
		if i < len(lines)-1 || terminated {
			lines[i] = strings.TrimSuffix(lines[i], "\r")
		}
	}
	return lines
}

func adrTitleNumber(line string) (uint64, bool) {
	const prefix = "## ADR-"
	if !strings.HasPrefix(line, prefix) {
		return 0, false
	}
	rest := line[len(prefix):]
	end := 0
	for end < len(rest) {
		r, size := utf8.DecodeRuneInString(rest[end:])
		if !unicode.IsDigit(r) {
			break
		}
		end += size
	}
	if end == 0 {
		return 0, false
	}
	if end < len(rest) {
		r, _ := utf8.DecodeRuneInString(rest[end:])
		if r != ':' && !unicode.IsSpace(r) {
			return 0, false
		}
	}
	return adrParseNumber(rest[:end]), true
}

// adrParseNumber parses ASCII digits and returns the same saturating fallback as Rust's
// parse::<u64>().unwrap_or(u64::MAX). Unicode digits are accepted by the title shape but are not
// digits to u64, so they also give the fallback.
func adrParseNumber(text string) uint64 {
	var value uint64
	overflow := false
	for i := 0; i < len(text); i++ {
		if text[i] < '0' || text[i] > '9' {
			overflow = true
			break
		}
		digit := uint64(text[i] - '0')
		if overflow {
			continue
		}
		if value > (math.MaxUint64-digit)/10 {
			overflow = true
			continue
		}
		value = value*10 + digit
	}
	if overflow {
		return math.MaxUint64
	}
	return value
}

func adrAppend(sections []adrSection, current bool, line string) {
	if current && len(sections) > 0 {
		sections[len(sections)-1].text += line + "\n"
	}
}

func parseADRJournal(text string) adrJournal {
	journal := adrJournal{}
	var openChar byte
	var openLen int
	open := false
	current := false
	for i, line := range adrTextLines(text) {
		if open {
			// Only a fence of the same character, at least as long and with nothing after it,
			// closes the block.
			if ch, n, rest, ok := adrFence(line); ok && ch == openChar && n >= openLen && strings.TrimSpace(rest) == "" {
				open = false
			}
			adrAppend(journal.sections, current, line)
			continue
		}
		if ch, n, rest, ok := adrFence(line); ok && !(ch == '`' && strings.Contains(rest, "`")) {
			open, openChar, openLen = true, ch, n
			adrAppend(journal.sections, current, line)
			continue
		}
		// A level 1 title also closes the current section.
		if line == "#" || strings.HasPrefix(line, "# ") {
			current = false
			continue
		}
		if line == "##" || strings.HasPrefix(line, "## ") {
			current = false
			if number, ok := adrTitleNumber(line); ok {
				journal.sections = append(journal.sections, adrSection{
					number: number,
					line:   i + 1,
					text:   line + "\n",
				})
				current = true
			}
			continue
		}
		adrAppend(journal.sections, current, line)
	}
	journal.unclosed = open
	return journal
}

// linesOf returns the lines of the titles of id: empty if the ADR is not titled, two or more if
// it is titled twice. Numbers are compared by value: ADR-007 and ADR-0007 are the same ADR.
func (j adrJournal) linesOf(id string) []int {
	number, ok := adrNumberOf(id)
	if !ok {
		return nil
	}
	var lines []int
	for _, section := range j.sections {
		if section.number == number {
			lines = append(lines, section.line)
		}
	}
	return lines
}

// section returns the section of id when a single title carries it, with numbers compared by
// value.
func (j adrJournal) section(id string) (string, bool) {
	number, ok := adrNumberOf(id)
	if !ok {
		return "", false
	}
	found := false
	text := ""
	for _, section := range j.sections {
		if section.number != number {
			continue
		}
		if found {
			return "", false
		}
		found = true
		text = section.text
	}
	return text, found
}

// adrNumberOf reads an ADR-NNN id, accepting as many ASCII digits as wanted. A number too large
// to fit gives the same fallback as the title parser.
func adrNumberOf(id string) (uint64, bool) {
	digits, ok := strings.CutPrefix(id, "ADR-")
	if !ok || digits == "" {
		return 0, false
	}
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return 0, false
		}
	}
	return adrParseNumber(digits), true
}

// adrNames reports whether section names thing between backticks. That is what waive and attest
// write, and the form that is not confused with a longer id.
func adrNames(section, thing string) bool {
	return strings.Contains(section, "`"+thing+"`")
}

// verifyADRs checks a journal before writing: the composed text, read back with the reader,
// must show the new ADR once and show it naming every thing its decision cites. Otherwise the
// write would produce an ADR that its own reading does not see.
func verifyADRs(existing *string, composed, id string, decided []string) error {
	beforeText := ""
	if existing != nil {
		beforeText = *existing
	}
	before := parseADRJournal(beforeText)
	if before.unclosed {
		return fmt.Errorf("%s ends inside a code block that is not closed: close the block (a line with ``` or ~~~), then run the command again; nothing was written", ADRFile)
	}
	journal := parseADRJournal(composed)
	if journal.unclosed || len(journal.sections) != len(before.sections)+1 {
		return fmt.Errorf("%s would change more of %s than its own section once written (a name it cites holds a line break, a title or a code fence), so it would not be read back as written: nothing was written", id, ADRFile)
	}
	lines := journal.linesOf(id)
	section, ok := journal.section(id)
	if !ok {
		return fmt.Errorf("%s would be titled %d times in %s once written, so it would not be read back: fix the journal, then run the command again; nothing was written", id, len(lines), ADRFile)
	}
	for _, what := range decided {
		if !adrNames(section, what) {
			return fmt.Errorf("%s would not name `%s` in %s once written, so the decision would not hold: fix the journal, then run the command again; nothing was written", id, what, ADRFile)
		}
	}
	return nil
}

// nextADRID returns the largest title number plus one, on at least three digits. A number titled
// twice changes nothing: the new one is always beyond the largest.
func nextADRID(text *string) string {
	source := ""
	if text != nil {
		source = *text
	}
	var largest uint64
	for _, section := range parseADRJournal(source).sections {
		if section.number > largest {
			largest = section.number
		}
	}
	if largest == math.MaxUint64 {
		return fmt.Sprintf("ADR-%03d", largest)
	}
	return fmt.Sprintf("ADR-%03d", largest+1)
}

// withADRSection returns the journal text once the section is added. A missing journal starts
// with a title; the section always follows a blank line, whatever the end of the existing text.
func withADRSection(existing *string, id, date string, rec adrRecord) string {
	out := "# Decisions"
	if existing != nil {
		out = strings.TrimRight(*existing, "\n")
	}
	out += fmt.Sprintf("\n\n## %s: %s\nStatus: accepted (%s)\nContext: %s\nDecision: %s\nConsequences: %s\n",
		id, rec.Title, date, rec.Context, rec.Decision, rec.Consequences)
	return out
}

// todayADR returns today's date in UTC in the format YYYY-MM-DD.
func todayADR() string {
	return dateOfADR(uint64(time.Now().Unix()))
}

// dateOfADR returns the UTC date secs seconds after the Unix epoch, using Howard Hinnant's
// civil_from_days conversion as upstream audit::utc does.
func dateOfADR(secs uint64) string {
	days := int64(secs / 86_400)
	z := days + 719_468
	era := z / 146_097
	doe := z - era*146_097
	yoe := (doe - doe/1_460 + doe/36_524 - doe/146_096) / 365
	doy := doe - (365*yoe + yoe/4 - yoe/100)
	mp := (5*doy + 2) / 153
	day := doy - (153*mp+2)/5 + 1
	month := mp + 3
	if mp >= 10 {
		month = mp - 9
	}
	year := yoe + era*400
	if month <= 2 {
		year++
	}
	return fmt.Sprintf("%04d-%02d-%02d", year, month, day)
}

// isADRDate reports whether text is a YYYY-MM-DD date that exists in the calendar, leap years
// included.
func isADRDate(text string) bool {
	parts := strings.Split(text, "-")
	if len(parts) != 3 {
		return false
	}
	y, m, d := parts[0], parts[1], parts[2]
	if len(y) != 4 || len(m) != 2 || len(d) != 2 {
		return false
	}
	year, err := strconv.ParseInt(y, 10, 64)
	if err != nil {
		return false
	}
	// Rust's unsigned FromStr accepts the leading `+` that strconv.ParseUint refuses.
	month, err := strconv.ParseUint(strings.TrimPrefix(m, "+"), 10, 32)
	if err != nil {
		return false
	}
	day, err := strconv.ParseUint(strings.TrimPrefix(d, "+"), 10, 32)
	if err != nil {
		return false
	}
	leap := (year%4 == 0 && year%100 != 0) || year%400 == 0
	var days uint64
	switch month {
	case 1, 3, 5, 7, 8, 10, 12:
		days = 31
	case 4, 6, 9, 11:
		days = 30
	case 2:
		days = 28
		if leap {
			days = 29
		}
	default:
		return false
	}
	return day >= 1 && day <= days
}
