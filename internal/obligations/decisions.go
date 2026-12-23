// This file ports the strict TOML decision reader and its lookup helpers from upstream
// src/obligations/standing/decisions.rs. It reads waivers, attestations and size allowances,
// checks every field and every cited ADR, and only returns a Decisions value when the whole file
// is sound. Reading a repository file under the same link guard as upstream lives here too.
// The guarded atomic write path from `act.rs` lives in act.go. Choosing waivable ids,
// resolving waiver arguments and fingerprinting families for attestation live in
// standing_world.go; the bindings reader lives in bindings.go. Ledger-built class alias tables
// and the automatic evidence scanners remain outside this bounded port.

package obligations

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/XiaoBinGan/golang-anything/internal/cache"
)

// DecisionFile is where the human decisions are stored, from the repository root.
const DecisionFile = "rust/obligations-decisions.toml"

// MaxGrowth is the number of times the original's lines a port may take without a size
// allowance. It matches upstream gate::MAX_GROWTH.
const MaxGrowth = 3.0

var (
	decisionWaiveKeys  = []string{"adr", "date", "reason", "pattern", "items", "code"}
	decisionSizeKeys   = []string{"adr", "date", "reason", "unit", "max"}
	decisionAttestKeys = []string{
		"adr", "date", "family", "reason", "state", "obligations", "unlisted", "fingerprint",
	}
)

// Waive is the obligations a person waives, with its ADR.
type Waive struct {
	ADR string
	// Date is the decision date written YYYY-MM-DD.
	Date string
	// Reason is one non-empty printable line.
	Reason string
	// Pattern is what was typed when the waiver came from a pattern.
	Pattern *string
	// Items are the concrete obligation ids the waiver holds.
	Items []string
	// Code maps an item to the semantic digest it was waived at. An item without an entry here
	// stays waived when its code changes.
	Code map[string]string
}

// Attest is the state of a family a person attests, with its ADR.
type Attest struct {
	ADR    string
	Date   string
	Family Family
	Reason string
	// State is the family's completeness when the attestation was written.
	State       Completeness
	Obligations int
	Unlisted    int
	Fingerprint string
}

// Size is a person's allowance for a unit larger than the default growth cap.
type Size struct {
	ADR    string
	Date   string
	Reason string
	Unit   string
	Max    float64
}

// Decisions is the complete, validated contents of DecisionFile in file order.
type Decisions struct {
	Waives   []Waive
	Attests  []Attest
	Sizes    []Size
	Reopened map[string]string
}

// ResolveClassAliases replaces class aliases in waiver items with their canonical ids, carrying
// any code digest with the item. The ledger's alias table is supplied by the caller because this
// Go registry does not carry upstream's fallback class aliases yet.
func (d *Decisions) ResolveClassAliases(aliases map[string]string) {
	for i := range d.Waives {
		w := &d.Waives[i]
		for j, id := range w.Items {
			canonical, ok := aliases[id]
			if !ok {
				continue
			}
			if digest, ok := w.Code[id]; ok {
				delete(w.Code, id)
				w.Code[canonical] = digest
			}
			w.Items[j] = canonical
		}
	}
}

// Reopen removes waived items whose recorded semantic digest no longer matches the source and
// records the ADR that named each removed item. Items without a digest stay waived. The source
// is read under root and ids that are not exports or error paths have no digest, as upstream
// code::digests.
func (d *Decisions) Reopen(root string, lang Language) {
	tied := map[string]bool{}
	for _, w := range d.Waives {
		for id := range w.Code {
			tied[id] = true
		}
	}
	now := decisionDigests(root, lang, tied)
	moved := map[string]string{}
	for i := range d.Waives {
		w := &d.Waives[i]
		kept := make([]string, 0, len(w.Items))
		for _, id := range w.Items {
			was, tied := w.Code[id]
			if !tied || now[id] == was {
				kept = append(kept, id)
				continue
			}
			moved[id] = w.ADR
		}
		w.Items = kept
	}
	held := d.Waived()
	for id := range moved {
		if _, ok := held[id]; ok {
			delete(moved, id)
		}
	}
	d.Reopened = moved
}

// Waived returns each waived id with the first waiver that names it.
func (d *Decisions) Waived() map[string]*Waive {
	out := map[string]*Waive{}
	for i := range d.Waives {
		w := &d.Waives[i]
		for _, item := range w.Items {
			if _, exists := out[item]; !exists {
				out[item] = w
			}
		}
	}
	return out
}

// Attestation returns the last attestation written for family. A newer one replaces a stale one
// without deleting the history from the file.
func (d *Decisions) Attestation(family Family) *Attest {
	for i := len(d.Attests) - 1; i >= 0; i-- {
		if d.Attests[i].Family == family {
			return &d.Attests[i]
		}
	}
	return nil
}

// Size returns the last size allowance written for unit.
func (d *Decisions) Size(unit string) *Size {
	for i := len(d.Sizes) - 1; i >= 0; i-- {
		if d.Sizes[i].Unit == unit {
			return &d.Sizes[i]
		}
	}
	return nil
}

// ReadDecisions reads and validates the decisions of the repository root. A missing decisions
// file decides nothing. A file or journal that is not a regular file inside the repository, is
// not UTF-8, or cannot be read is an error. The journal must already exist as ADR sections that
// cite the decisions, but it may be absent when no decision cites it.
func ReadDecisions(root string) (Decisions, error) {
	canonical, err := canonicalRepositoryRoot(root)
	if err != nil {
		return Decisions{}, err
	}
	file, err := openRepositoryFile(canonical, DecisionFile)
	if err != nil {
		return Decisions{}, err
	}
	if file.absent {
		return Decisions{}, nil
	}
	if file.refusal != "" {
		return Decisions{}, fmt.Errorf("%s is not opened: %s", DecisionFile, file.refusal)
	}
	journal, err := readDecisionJournal(canonical)
	if err != nil {
		return Decisions{}, err
	}
	return ParseDecisions(file.text, journal)
}

// ParseDecisions validates decisions text against the ADR journal text. It reports all field
// and citation faults at once and applies none of them; the error starts with
// "invalid rust/obligations-decisions.toml". A malformed TOML document fails during parsing.
func ParseDecisions(text, journalText string) (Decisions, error) {
	document, err := cache.ParseTOMLDocument([]byte(text))
	if err != nil {
		return Decisions{}, fmt.Errorf("invalid %s: %w", DecisionFile, err)
	}
	doc := document.Values
	journal := parseADRJournal(journalText)
	faults := []string{}
	var unknown []string
	for key := range doc {
		if key != "waive" && key != "attest" && key != "size" {
			unknown = append(unknown, key)
		}
	}
	sort.Strings(unknown)
	for _, key := range unknown {
		faults = append(faults, fmt.Sprintf(
			"unknown key `%s` (the tables are `[[waive]]`, `[[attest]]` and `[[size]]`)", key))
	}
	var decisions Decisions
	for _, kind := range []struct {
		key  string
		what string
	}{
		{"waive", "waiver"},
		{"attest", "attestation"},
		{"size", "size allowance"},
	} {
		raw, present := doc[kind.key]
		if !present {
			continue
		}
		tables, ok := raw.([]any)
		if !ok || !document.ArrayTables[kind.key] {
			faults = append(faults, fmt.Sprintf(
				"`%s` must be written as `[[%s]]` tables", kind.key, kind.key))
			continue
		}
		for i, rawTable := range tables {
			table, ok := rawTable.(map[string]any)
			if !ok {
				faults = append(faults, fmt.Sprintf(
					"[[%s]] #%d: table is not a map", kind.key, i+1))
				continue
			}
			fault := func(why string) {
				faults = append(faults, fmt.Sprintf("[[%s]] #%d: %s", kind.key, i+1, why))
			}
			head, headOK := decisionHead(table, journal, kind.what, fault)
			switch kind.key {
			case "waive":
				w := decisionWaive(table, head, headOK, fault)
				if w != nil {
					if len(w.Items) > 0 {
						decisionNamesWhat(journal, w.ADR, w.Items[0], fault)
					}
					decisions.Waives = append(decisions.Waives, *w)
				}
			case "size":
				s := decisionSize(table, head, headOK, fault)
				if s != nil {
					decisionNamesWhat(journal, s.ADR, s.Unit, fault)
					decisions.Sizes = append(decisions.Sizes, *s)
				}
			case "attest":
				a := decisionAttest(table, head, headOK, fault)
				if a != nil {
					decisionNamesWhat(journal, a.ADR, a.Family.Label(), fault)
					decisions.Attests = append(decisions.Attests, *a)
				}
			}
		}
	}
	decisionDuplicates(&decisions, &faults)
	if len(faults) == 0 {
		return decisions, nil
	}
	var list strings.Builder
	for _, fault := range faults {
		list.WriteString("\n  - ")
		list.WriteString(fault)
	}
	return Decisions{}, fmt.Errorf("invalid %s:%s", DecisionFile, list.String())
}

type decisionHeadFields struct {
	adr    string
	date   string
	reason string
}

func decisionText(table map[string]any, key string) (string, bool) {
	value, ok := table[key].(string)
	if !ok || strings.TrimSpace(value) == "" {
		return "", false
	}
	return value, true
}

func decisionReasonFault(reason string) string {
	switch {
	case strings.TrimSpace(reason) == "":
		return "the reason is empty: say why"
	case strings.ContainsAny(reason, "\n\r"):
		return "the reason must be on one line"
	}
	for _, r := range reason {
		if r != '\t' && unicode.IsControl(r) {
			return "the reason must be printable text: it holds a control character"
		}
	}
	return ""
}

func decisionNamesWhat(journal adrJournal, adrID, what string, fault func(string)) {
	section, ok := journal.section(adrID)
	if ok && !adrNames(section, what) {
		fault(fmt.Sprintf(
			"%s does not mention `%s`: the section must name what the decision decides", adrID, what))
	}
}

func decisionHead(table map[string]any, journal adrJournal, what string, fault func(string)) (decisionHeadFields, bool) {
	var head decisionHeadFields
	ok := true
	adr, present := decisionText(table, "adr")
	if !present {
		fault("`adr` is missing or empty: name the decision record")
		ok = false
	} else {
		lines := journal.linesOf(adr)
		switch {
		case len(lines) == 0:
			fault(fmt.Sprintf(
				"%s is not in %s: a %s only holds with its decision record", adr, ADRFile, what))
			ok = false
		case len(lines) > 1:
			at := make([]string, len(lines))
			for i, line := range lines {
				at[i] = fmt.Sprint(line)
			}
			fault(fmt.Sprintf(
				"%s is titled %d times in %s (lines %s): a %s needs one record, not an ambiguous one",
				adr, len(lines), ADRFile, strings.Join(at, ", "), what))
			ok = false
		}
		head.adr = adr
	}
	date, present := decisionText(table, "date")
	switch {
	case !present:
		fault("`date` is missing or empty")
		ok = false
	case !isADRDate(date):
		fault(fmt.Sprintf("`date` `%s` is not a date written YYYY-MM-DD", date))
		ok = false
	default:
		head.date = date
	}
	reason, present := table["reason"].(string)
	if !present {
		fault("`reason` is missing: say why")
		ok = false
	} else {
		if why := decisionReasonFault(reason); why != "" {
			fault("`reason`: " + why)
			ok = false
		}
		head.reason = reason
	}
	return head, ok
}

func decisionUnknownKeys(table map[string]any, allowed []string, fault func(string)) {
	var unknown []string
	for key := range table {
		found := false
		for _, name := range allowed {
			if key == name {
				found = true
				break
			}
		}
		if !found {
			unknown = append(unknown, key)
		}
	}
	sort.Strings(unknown)
	for _, key := range unknown {
		fault(fmt.Sprintf("unknown key `%s`", key))
	}
}

func decisionIsDigest(text string) bool {
	if len(text) != 16 {
		return false
	}
	for i := 0; i < len(text); i++ {
		if !(text[i] >= '0' && text[i] <= '9' || text[i] >= 'a' && text[i] <= 'f') {
			return false
		}
	}
	return true
}

func decisionHasString(list []string, want string) bool {
	for _, value := range list {
		if value == want {
			return true
		}
	}
	return false
}

func decisionWaive(table map[string]any, head decisionHeadFields, headOK bool, fault func(string)) *Waive {
	decisionUnknownKeys(table, decisionWaiveKeys, fault)
	ok := true
	var items []string
	rawItems, present := table["items"]
	list, isList := rawItems.([]any)
	switch {
	case !present || !isList:
		fault("`items` must be a non-empty array of obligation ids")
		ok = false
	case len(list) == 0:
		fault("`items` is empty")
		ok = false
	default:
		seen := map[string]bool{}
		for _, raw := range list {
			value, isString := raw.(string)
			if !isString || strings.TrimSpace(value) == "" {
				fault("`items` holds something that is not a non-empty string")
				ok = false
				continue
			}
			if seen[value] {
				fault(fmt.Sprintf("`%s` is listed twice in `items`", value))
				ok = false
				continue
			}
			seen[value] = true
			items = append(items, value)
		}
	}
	var pattern *string
	if raw, present := table["pattern"]; present {
		value, isString := raw.(string)
		if !isString || strings.TrimSpace(value) == "" {
			fault("`pattern` must be a non-empty string when it is there")
			ok = false
		} else {
			pattern = &value
		}
	}
	digests := map[string]string{}
	if raw, present := table["code"]; present {
		entries, isTable := raw.(map[string]any)
		if !isTable {
			fault("`code` must be a table of digests, one per item")
			ok = false
		} else {
			keys := make([]string, 0, len(entries))
			for id := range entries {
				keys = append(keys, id)
			}
			sort.Strings(keys)
			for _, id := range keys {
				value := entries[id]
				if !decisionHasString(items, id) {
					fault(fmt.Sprintf("`code` names `%s`, which is not in `items`", id))
					ok = false
					continue
				}
				digest, isString := value.(string)
				if !isString || !decisionIsDigest(digest) {
					fault(fmt.Sprintf(
						"the `code` of `%s` is not 16 lowercase hexadecimal digits", id))
					ok = false
					continue
				}
				digests[id] = digest
			}
		}
	}
	if !headOK || !ok {
		return nil
	}
	return &Waive{
		ADR: head.adr, Date: head.date, Reason: head.reason,
		Pattern: pattern, Items: items, Code: digests,
	}
}

func decisionSize(table map[string]any, head decisionHeadFields, headOK bool, fault func(string)) *Size {
	decisionUnknownKeys(table, decisionSizeKeys, fault)
	ok := true
	unit, present := decisionText(table, "unit")
	if !present {
		fault("`unit` is missing or empty: name the unit as its `rust-anything.json` does")
		ok = false
	}
	var max float64
	validMax := false
	switch value := table["max"].(type) {
	case float64:
		max, validMax = value, true
	case int64:
		max, validMax = float64(value), true
	}
	validMax = validMax && !math.IsNaN(max) && !math.IsInf(max, 0) && max > MaxGrowth
	if !validMax {
		fault(fmt.Sprintf(
			"`max` must be a number greater than %g, the times the original's lines a port may take without a decision",
			MaxGrowth))
		ok = false
	}
	if !headOK || !ok {
		return nil
	}
	return &Size{ADR: head.adr, Date: head.date, Reason: head.reason, Unit: unit, Max: max}
}

func decisionCount(table map[string]any, key string, fault func(string)) (int, bool) {
	value, ok := table[key].(int64)
	if !ok || value < 0 || uint64(value) > uint64(^uint(0)>>1) {
		fault(fmt.Sprintf("`%s` must be a whole number, zero or more", key))
		return 0, false
	}
	return int(value), true
}

func decisionAttest(table map[string]any, head decisionHeadFields, headOK bool, fault func(string)) *Attest {
	decisionUnknownKeys(table, decisionAttestKeys, fault)
	ok := true
	var family Family
	rawFamily, present := decisionText(table, "family")
	if !present {
		fault("`family` is missing or empty")
		ok = false
	} else if parsed, err := ParseFamily(rawFamily); err != nil {
		fault(err.Error())
		ok = false
	} else {
		family = parsed
	}
	var state Completeness
	rawState, present := decisionText(table, "state")
	switch {
	case !present:
		fault("`state` is missing or empty")
		ok = false
	default:
		parsed, err := ParseCompleteness(rawState)
		switch {
		case err != nil:
			fault(err.Error())
			ok = false
		case parsed == Complete:
			fault("`state` is `complete`: a complete family needs no attestation")
			ok = false
		default:
			state = parsed
		}
	}
	obligations, obligationsOK := decisionCount(table, "obligations", fault)
	unlisted, unlistedOK := decisionCount(table, "unlisted", fault)
	if !obligationsOK || !unlistedOK {
		ok = false
	}
	var fingerprint string
	rawFingerprint, present := decisionText(table, "fingerprint")
	switch {
	case !present:
		fault("`fingerprint` is missing or empty")
		ok = false
	case !decisionIsDigest(rawFingerprint):
		fault(fmt.Sprintf("`fingerprint` `%s` is not 16 lowercase hexadecimal digits", rawFingerprint))
		ok = false
	default:
		fingerprint = rawFingerprint
	}
	if !headOK || !ok {
		return nil
	}
	return &Attest{
		ADR: head.adr, Date: head.date, Family: family, Reason: head.reason,
		State: state, Obligations: obligations, Unlisted: unlisted, Fingerprint: fingerprint,
	}
}

func decisionDuplicates(decisions *Decisions, faults *[]string) {
	before := map[string][]*Waive{}
	for i := range decisions.Waives {
		w := &decisions.Waives[i]
		for _, item := range w.Items {
			earlier := before[item]
			var again *Waive
			for _, e := range earlier {
				was, had := e.Code[item]
				now, has := w.Code[item]
				if !had || !has || was == now {
					again = e
					break
				}
			}
			if again != nil {
				if again.ADR != w.ADR {
					*faults = append(*faults, fmt.Sprintf(
						"`%s` is waived twice (%s and %s)", item, again.ADR, w.ADR))
				} else {
					*faults = append(*faults, fmt.Sprintf(
						"`%s` is waived twice (both under %s)", item, w.ADR))
				}
				continue
			}
			before[item] = append(earlier, w)
		}
	}
	seen := map[string]bool{}
	for i := range decisions.Attests {
		a := &decisions.Attests[i]
		key := a.Family.Label() + "\x00" + a.Fingerprint
		if seen[key] {
			*faults = append(*faults, fmt.Sprintf(
				"family `%s` is attested twice with the same fingerprint", a.Family.Label()))
		}
		seen[key] = true
	}
}

func decisionDigests(root string, lang Language, ids map[string]bool) map[string]string {
	byFile := map[string][]string{}
	for id := range ids {
		file, _, ok := namedID(id)
		if !ok {
			continue
		}
		byFile[file] = append(byFile[file], id)
	}
	files := make([]string, 0, len(byFile))
	for file := range byFile {
		files = append(files, file)
	}
	sort.Strings(files)
	canonical, err := canonicalRepositoryRoot(root)
	if err != nil {
		return map[string]string{}
	}
	out := map[string]string{}
	for _, file := range files {
		opened, err := openRepositoryFile(canonical, file)
		if err != nil || opened.absent || opened.refusal != "" {
			continue
		}
		source := ReadCodeSource(lang, file, opened.text)
		sort.Strings(byFile[file])
		for _, id := range byFile[file] {
			out[id] = source.Digest(id)
		}
	}
	return out
}

type repositoryFile struct {
	absent  bool
	text    string
	refusal string
}

func canonicalRepositoryRoot(root string) (string, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("could not resolve repository root %s: %w", root, err)
	}
	canonical, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("could not resolve repository root %s: %w", root, err)
	}
	return canonical, nil
}

// openRepositoryFile opens rel under the canonical root only while it stays there after its
// links are resolved, mirrors upstream obligations::evidence::open. The returned error is only
// for an unexpected inspection failure; every policy refusal is in refusal.
func openRepositoryFile(root, rel string) (repositoryFile, error) {
	path := filepath.Join(root, filepath.FromSlash(rel))
	_, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return repositoryFile{absent: true}, nil
		}
		return repositoryFile{refusal: "could not be examined: " + err.Error()}, nil
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return repositoryFile{refusal: "a link to nothing"}, nil
	}
	inside, err := filepath.Rel(root, resolved)
	if err != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) || filepath.IsAbs(inside) {
		return repositoryFile{refusal: "a link that leaves the repository"}, nil
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return repositoryFile{refusal: "a link to nothing"}, nil
	}
	if !info.Mode().IsRegular() {
		return repositoryFile{refusal: "not a regular file"}, nil
	}
	raw, err := os.ReadFile(resolved)
	if err != nil {
		return repositoryFile{refusal: "could not be read"}, nil
	}
	if !utf8.Valid(raw) {
		return repositoryFile{refusal: "could not be read as text"}, nil
	}
	return repositoryFile{text: string(raw)}, nil
}

func readDecisionJournal(canonical string) (string, error) {
	file, err := openRepositoryFile(canonical, ADRFile)
	if err != nil {
		return "", err
	}
	if file.refusal != "" {
		return "", fmt.Errorf("%s is not opened: %s", ADRFile, file.refusal)
	}
	if file.absent {
		return "", nil
	}
	return file.text, nil
}
