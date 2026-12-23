// This file ports the remaining in-memory half of upstream
// src/obligations/evidence/unit.rs: manifest coverage, export/class/method and error-message
// verdicts, thrown-message parsing, failure reading, rival-message ambiguity, and reach. Reading
// manifests and cases from disk, and the full evidence report, stay outside this bounded port;
// callers supply already-read crates and, when TypeScript aliases matter, original source text.

package obligations

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/XiaoBinGan/golang-anything/internal/recording"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

const (
	evidenceUnitCandidateStatement = 80
	evidenceUnitTemplateFixed      = 3

	// Go's regexp package spells Unicode whitespace explicitly. Upstream's `\s` is Unicode
	// Whitespace, while Go's `\s` is ASCII only.
	evidenceUnitSpaceClass = `[\t\n\f\r \x{0085}\x{00A0}\x{1680}\x{2000}-\x{200A}\x{2028}\x{2029}\x{202F}\x{205F}\x{3000}]`
)

// evidenceUnitVerdict is upstream evidence::Verdict for one unit obligation.
type evidenceUnitVerdict struct {
	Rule      string
	Cases     []string
	Note      string
	Candidate string
}

func (v evidenceUnitVerdict) matched() bool {
	return v.Rule != "" && len(v.Cases) > 0
}

type evidenceUnitThrownKind uint8

const (
	evidenceThrownSimple evidenceUnitThrownKind = iota
	evidenceThrownTemplate
	evidenceThrownUnreadable
)

// evidenceUnitThrown is what is read from a statement that throws.
type evidenceUnitThrown struct {
	Kind    evidenceUnitThrownKind
	Ty      string
	Message string
	Parts   []string
	Why     string
}

func evidenceUnitUnreadable(why string) evidenceUnitThrown {
	return evidenceUnitThrown{Kind: evidenceThrownUnreadable, Why: why}
}

// evidenceUnitThrownParse reads `throw new T('msg')`, `throw T('msg')`,
// `raise T("msg")`, or a template literal in their place. A final semicolon is allowed.
func evidenceUnitThrownParse(statement string) evidenceUnitThrown {
	s := strings.TrimSpace(statement)
	rest := ""
	switch {
	case strings.HasPrefix(s, "throw"):
		rest = s[len("throw"):]
	case strings.HasPrefix(s, "raise"):
		rest = s[len("raise"):]
	default:
		return evidenceUnitUnreadable("not a throw or raise statement")
	}
	if rest == "" {
		return evidenceUnitUnreadable("not a throw or raise statement")
	}
	first, _ := utf8.DecodeRuneInString(rest)
	if !unicode.IsSpace(first) {
		return evidenceUnitUnreadable("not a throw or raise statement")
	}
	rest = strings.TrimLeftFunc(rest, unicode.IsSpace)
	if strings.HasPrefix(rest, "new") {
		after := rest[len("new"):]
		if after != "" {
			r, _ := utf8.DecodeRuneInString(after)
			if unicode.IsSpace(r) {
				rest = strings.TrimLeftFunc(after, unicode.IsSpace)
			}
		}
	}
	end := 0
	for end < len(rest) {
		r, size := utf8.DecodeRuneInString(rest[end:])
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '.' || r == '$') {
			break
		}
		end += size
	}
	ty := rest[:end]
	args := strings.TrimLeftFunc(rest[end:], unicode.IsSpace)
	if ty == "" || !strings.HasPrefix(args, "(") {
		return evidenceUnitUnreadable("not an error built with a message literal")
	}
	args = strings.TrimLeftFunc(args[1:], unicode.IsSpace)
	if args == "" {
		return evidenceUnitUnreadable("a message that is not a plain string literal")
	}
	quote, _ := utf8.DecodeRuneInString(args)
	if quote == '`' {
		return evidenceUnitTemplateParse(ty, args[1:])
	}
	if quote != '\'' && quote != '"' {
		return evidenceUnitUnreadable("a message that is not a plain string literal")
	}
	q := string(quote)
	if strings.HasPrefix(args, strings.Repeat(q, 3)) {
		return evidenceUnitUnreadable("a triple-quoted string")
	}
	body := args[len(q):]
	close := strings.Index(body, q)
	if close < 0 {
		return evidenceUnitUnreadable("an unterminated string")
	}
	message := body[:close]
	if strings.Contains(message, `\`) {
		return evidenceUnitUnreadable("a string with an escape")
	}
	if message == "" {
		return evidenceUnitUnreadable("an empty message")
	}
	if !evidenceUnitClosesCall(body[close+1:]) {
		return evidenceUnitUnreadable("more than a single message literal in the call")
	}
	return evidenceUnitThrown{Kind: evidenceThrownSimple, Ty: ty, Message: message}
}

func evidenceUnitClosesCall(tail string) bool {
	tail = strings.TrimSpace(tail)
	tail = strings.TrimSuffix(tail, ";")
	tail = strings.TrimRightFunc(tail, unicode.IsSpace)
	return tail == ")"
}

// evidenceUnitTemplateParse reads the template literal whose text starts at body, after its
// opening backtick. Expressions in ${} may hold braces and plain strings.
func evidenceUnitTemplateParse(ty, body string) evidenceUnitThrown {
	parts := make([]string, 0, 2)
	start, i := 0, 0
	close := -1
	for {
		if i >= len(body) {
			return evidenceUnitUnreadable("an unterminated template literal")
		}
		switch body[i] {
		case '\\':
			return evidenceUnitUnreadable("a template literal with an escape")
		case '`':
			close = i
		case '$':
			if i+1 < len(body) && body[i+1] == '{' {
				parts = append(parts, body[start:i])
				end := evidenceUnitHoleEnd(body, i+1)
				if end < 0 {
					return evidenceUnitUnreadable("a template literal with an expression not read")
				}
				start, i = end+1, end+1
				continue
			}
		}
		if close >= 0 {
			break
		}
		i++
	}
	parts = append(parts, body[start:close])
	if !evidenceUnitClosesCall(body[close+1:]) {
		return evidenceUnitUnreadable("more than a single message literal in the call")
	}
	if len(parts) == 1 && parts[0] == "" {
		return evidenceUnitUnreadable("an empty message")
	}
	return evidenceUnitThrown{Kind: evidenceThrownTemplate, Ty: ty, Parts: parts}
}

// evidenceUnitHoleEnd returns the index of the `}` closing the `${` whose `{` is at open. It
// skips braces and plain strings; a backtick, escape, slash, or missing end is unreadable.
func evidenceUnitHoleEnd(body string, open int) int {
	depth, i := 0, open
	for i < len(body) {
		switch body[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		case '\'', '"':
			q := body[i]
			i++
			found := false
			for i < len(body) {
				if body[i] == '\\' {
					return -1
				}
				if body[i] == q {
					found = true
					break
				}
				i++
			}
			if !found {
				return -1
			}
		case '`', '\\', '/':
			return -1
		}
		i++
	}
	return -1
}

// evidenceUnitPattern returns a regexp matching the messages a template can write. Spaces in a
// fixed part stand for one or more Unicode whitespace characters, and ${} stands for any text.
func evidenceUnitPattern(parts []string) (*regexp.Regexp, bool) {
	escaped := make([]string, 0, len(parts))
	for _, p := range parts {
		words := strings.Split(p, " ")
		for i, word := range words {
			words[i] = regexp.QuoteMeta(word)
		}
		escaped = append(escaped, strings.Join(words, evidenceUnitSpaceClass+"+"))
	}
	body := strings.Join(escaped, `(?s:.*)`)
	re, err := regexp.Compile("^(?:" + body + ")$")
	return re, err == nil
}

func evidenceUnitFixedChars(part string) int {
	count := 0
	for _, r := range part {
		if !unicode.IsSpace(r) {
			count++
		}
	}
	return count
}

func evidenceUnitSimpleName(ty string) string {
	if dot := strings.LastIndexByte(ty, '.'); dot >= 0 {
		return ty[dot+1:]
	}
	return ty
}

type evidenceUnitOutcomeKind uint8

const (
	evidenceOutcomePassed evidenceUnitOutcomeKind = iota
	evidenceOutcomeFailed
	evidenceOutcomeOpaque
)

type evidenceUnitOutcome struct {
	Kind    evidenceUnitOutcomeKind
	Ty      *string
	Message string
}

func evidenceUnitOutcomeOf(value map[string]any, python bool) evidenceUnitOutcome {
	if _, ok := value["panic"]; ok {
		return evidenceUnitOutcome{Kind: evidenceOutcomeOpaque}
	}
	raw, ok := value["error"]
	if !ok {
		return evidenceUnitOutcome{Kind: evidenceOutcomePassed}
	}
	switch errorValue := raw.(type) {
	case string:
		if python {
			cut := strings.Index(errorValue, ": ")
			if cut < 0 || cut == 0 {
				return evidenceUnitOutcome{Kind: evidenceOutcomeOpaque}
			}
			ty, message := errorValue[:cut], errorValue[cut+2:]
			if strings.IndexFunc(ty, unicode.IsSpace) >= 0 {
				return evidenceUnitOutcome{Kind: evidenceOutcomeOpaque}
			}
			return evidenceUnitOutcome{Kind: evidenceOutcomeFailed, Ty: &ty, Message: message}
		}
		var ty *string
		if errorType, ok := value["error_type"].(string); ok {
			ty = &errorType
		}
		return evidenceUnitOutcome{Kind: evidenceOutcomeFailed, Ty: ty, Message: errorValue}
	case map[string]any:
		message, ok := errorValue["message"].(string)
		if !ok {
			return evidenceUnitOutcome{Kind: evidenceOutcomeOpaque}
		}
		var ty *string
		for _, key := range []string{"name", "type"} {
			if name, ok := errorValue[key].(string); ok {
				ty = &name
				break
			}
		}
		return evidenceUnitOutcome{Kind: evidenceOutcomeFailed, Ty: ty, Message: message}
	default:
		return evidenceUnitOutcome{Kind: evidenceOutcomeOpaque}
	}
}

type evidenceUnitFailure struct {
	Reference string
	Ty        *string
	Message   string
}

type evidenceUnitSeen struct {
	Failures []evidenceUnitFailure
	Opaque   map[string]bool
}

func (seen *evidenceUnitSeen) record(reference string, value map[string]any, python bool) {
	if seen.Opaque == nil {
		seen.Opaque = make(map[string]bool)
	}
	outcome := evidenceUnitOutcomeOf(value, python)
	switch outcome.Kind {
	case evidenceOutcomeFailed:
		seen.Failures = append(seen.Failures, evidenceUnitFailure{
			Reference: reference,
			Ty:        outcome.Ty,
			Message:   outcome.Message,
		})
	case evidenceOutcomeOpaque:
		seen.Opaque[reference] = true
	}
}

type evidenceUnitSibling struct {
	ID        string
	Thrown    evidenceUnitThrown
	Writes    *regexp.Regexp
	Statement string
}

type evidenceUnitSiblingKey struct {
	File  string
	Owner string
}

// evidenceUnitIndexCrate is one already-read manifest with its unit cases. The source reader is
// held by the index, not the crate, so the same data can be tested without touching the disk.
type evidenceUnitIndexCrate struct {
	Folder   string
	Manifest evidenceUnitManifest
	Cases    []evidenceUnitCase
}

type evidenceUnitIndex struct {
	crates   []evidenceUnitIndexCrate
	siblings map[evidenceUnitSiblingKey][]evidenceUnitSibling
	python   bool
	original func(file string) (string, bool)
	locals   map[string][][2]string
}

func newEvidenceUnitIndex(crates []evidenceUnitIndexCrate, ledger Ledger, original func(string) (string, bool)) evidenceUnitIndex {
	errors := make([]Obligation, 0)
	for _, o := range ledger.Obligations {
		if o.Family == FamilyErrorPath {
			errors = append(errors, o)
		}
	}
	return newEvidenceUnitIndexFor(crates, ledger.Language, errors, original)
}

// newEvidenceUnitIndexFor is Index::of: the caller has already selected the error obligations.
// The reach helper uses it so its inputs are not filtered a second time.
func newEvidenceUnitIndexFor(crates []evidenceUnitIndexCrate, language Language, errors []Obligation, original func(string) (string, bool)) evidenceUnitIndex {
	index := evidenceUnitIndex{
		crates:   crates,
		siblings: make(map[evidenceUnitSiblingKey][]evidenceUnitSibling),
		python:   language == LangPython,
		original: original,
		locals:   make(map[string][][2]string),
	}
	for _, o := range errors {
		statement := ""
		if o.Detail != nil {
			statement = *o.Detail
		}
		thrown := evidenceUnitThrownParse(statement)
		var writes *regexp.Regexp
		switch thrown.Kind {
		case evidenceThrownSimple:
			writes, _ = evidenceUnitPattern([]string{thrown.Message})
		case evidenceThrownTemplate:
			writes, _ = evidenceUnitPattern(thrown.Parts)
		}
		key := evidenceUnitSiblingKey{File: evidenceUnitFileOf(o), Owner: o.Name}
		index.siblings[key] = append(index.siblings[key], evidenceUnitSibling{
			ID: o.ID, Thrown: thrown, Writes: writes, Statement: statement,
		})
	}
	return index
}

func evidenceUnitFileOf(o Obligation) string {
	if cut := strings.LastIndexByte(o.Site, ':'); cut >= 0 {
		return o.Site[:cut]
	}
	return o.Site
}

func evidenceUnitSameFile(manifestFile, file string) bool {
	return strings.ReplaceAll(manifestFile, `\`, "/") == file
}

func evidenceUnitCovers(manifestUnit, file string, unit *string) bool {
	m := strings.ReplaceAll(manifestUnit, `\`, "/")
	if m == "" {
		return false
	}
	dir := m
	if !strings.HasSuffix(dir, "/") {
		dir += "/"
	}
	return m == file || (unit != nil && *unit == m) || strings.HasPrefix(file, dir)
}

func (index *evidenceUnitIndex) covering(file string, unit *string) []*evidenceUnitIndexCrate {
	out := make([]*evidenceUnitIndexCrate, 0)
	for i := range index.crates {
		if evidenceUnitCovers(index.crates[i].Manifest.Unit, file, unit) {
			out = append(out, &index.crates[i])
		}
	}
	return out
}

func evidenceUnitReference(folder string, line int) string {
	return fmt.Sprintf("unit:%s:%d", strings.TrimSuffix(strings.ReplaceAll(folder, `\`, "/"), "/"), line)
}

func evidenceUnitClassHits(covering []*evidenceUnitIndexCrate, file, name string) []struct {
	crate *evidenceUnitIndexCrate
	class *ts.ExportedClass
} {
	out := make([]struct {
		crate *evidenceUnitIndexCrate
		class *ts.ExportedClass
	}, 0)
	for _, crate := range covering {
		for i := range crate.Manifest.Classes {
			class := &crate.Manifest.Classes[i]
			if evidenceUnitSameFile(class.File, file) && class.Name == name {
				out = append(out, struct {
					crate *evidenceUnitIndexCrate
					class *ts.ExportedClass
				}{crate, class})
			}
		}
	}
	return out
}

func evidenceUnitFolders(hits []struct {
	crate *evidenceUnitIndexCrate
	fn    *ts.ExportedFn
}) string {
	seen := make(map[string]bool)
	for _, hit := range hits {
		seen[hit.crate.Folder] = true
	}
	folders := make([]string, 0, len(seen))
	for folder := range seen {
		folders = append(folders, folder)
	}
	sort.Strings(folders)
	return strings.Join(folders, ", ")
}

func evidenceUnitFnCandidate(name string, entry *ts.ExportedFn) string {
	args := []string{"<arg>"}
	if entry != nil {
		args = make([]string, 0, len(entry.Params))
		for _, param := range entry.Params {
			args = append(args, "<"+param.Name+">")
		}
	}
	return evidenceCLIJSON(struct {
		Fn   string   `json:"fn"`
		Args []string `json:"args"`
	}{Fn: name, Args: args})
}

func evidenceUnitClassCandidate(class, method string) string {
	return evidenceCLIJSON(struct {
		Class string `json:"class"`
		Ctor  []any  `json:"ctor"`
		Calls []any  `json:"calls"`
	}{
		Class: class,
		Ctor:  []any{},
		Calls: []any{struct {
			Method string   `json:"method"`
			Args   []string `json:"args"`
		}{Method: method, Args: []string{"<arg>"}}},
	})
}

func evidenceUnitErrorCandidate(owner, statement string) string {
	runes := []rune(statement)
	if len(runes) > evidenceUnitCandidateStatement {
		runes = runes[:evidenceUnitCandidateStatement]
	}
	hint := "<input that reaches: " + string(runes) + ">"
	if cut := strings.IndexByte(owner, '.'); cut >= 0 {
		return evidenceCLIJSON(struct {
			Class string `json:"class"`
			Ctor  []any  `json:"ctor"`
			Calls []any  `json:"calls"`
		}{
			Class: owner[:cut],
			Ctor:  []any{},
			Calls: []any{struct {
				Method string   `json:"method"`
				Args   []string `json:"args"`
			}{Method: owner[cut+1:], Args: []string{hint}}},
		})
	}
	return evidenceCLIJSON(struct {
		Fn   string   `json:"fn"`
		Args []string `json:"args"`
	}{Fn: owner, Args: []string{hint}})
}

func evidenceUnitJSOnlyMatch(crate *evidenceUnitIndexCrate, file, name, head string, method bool) (string, bool) {
	for _, kept := range crate.Manifest.JSOnly {
		if evidenceUnitSameFile(kept.File, file) &&
			(kept.Name == name || (method && kept.Name == head)) {
			return kept.Reason, true
		}
	}
	return "", false
}

func evidenceUnitUncovered(note string, candidate *string) evidenceUnitVerdict {
	v := evidenceUnitVerdict{Note: note}
	if candidate != nil {
		v.Candidate = *candidate
	}
	return v
}

func evidenceUnitMatched(rule string, cases map[string]bool) evidenceUnitVerdict {
	out := make([]string, 0, len(cases))
	for reference := range cases {
		out = append(out, reference)
	}
	sort.Strings(out)
	return evidenceUnitVerdict{Rule: rule, Cases: out}
}

func (index *evidenceUnitIndex) export(o Obligation) evidenceUnitVerdict {
	file := evidenceUnitFileOf(o)
	head, member := o.Name, ""
	hasMember := false
	if cut := strings.IndexByte(o.Name, '.'); cut >= 0 {
		head, member, hasMember = o.Name[:cut], o.Name[cut+1:], true
	}
	covering := index.covering(file, o.Unit)
	candidateOf := func(entry *ts.ExportedFn) *string {
		candidate := evidenceUnitFnCandidate(o.Name, entry)
		return &candidate
	}

	for _, crate := range covering {
		if reason, ok := evidenceUnitJSOnlyMatch(crate, file, o.Name, head, hasMember); ok {
			return evidenceUnitUncovered(
				"kept in the original, not bridged: "+reason,
				candidateOf(nil),
			)
		}
	}

	hits := make([]struct {
		crate *evidenceUnitIndexCrate
		fn    *ts.ExportedFn
	}, 0)
	for _, crate := range covering {
		for i := range crate.Manifest.Exports {
			fn := &crate.Manifest.Exports[i]
			if evidenceUnitSameFile(fn.File, file) && fn.Name == o.Name {
				hits = append(hits, struct {
					crate *evidenceUnitIndexCrate
					fn    *ts.ExportedFn
				}{crate, fn})
			}
		}
	}
	if len(hits) > 0 {
		cases := make(map[string]bool)
		for _, hit := range hits {
			for _, line := range evidenceUnitFnCaseLines(hit.crate.Cases, o.Name) {
				cases[evidenceUnitReference(hit.crate.Folder, line)] = true
			}
		}
		if len(cases) == 0 {
			return evidenceUnitUncovered(
				fmt.Sprintf("bridged in %s, but no recorded case calls `%s`", evidenceUnitFolders(hits), o.Name),
				candidateOf(hits[0].fn),
			)
		}
		return evidenceUnitMatched("unit-fn", cases)
	}

	if !hasMember {
		return index.class(o, covering, file)
	}
	if member == "constructor" {
		candidate := evidenceUnitClassCandidate(head, "<method>")
		return evidenceUnitUncovered("a constructor is not linked automatically: bind a case", &candidate)
	}
	classes := evidenceUnitClassHits(covering, file, head)
	if len(classes) == 0 {
		return index.nowhere(o)
	}
	var entry *ts.ExportedFn
	for i := range classes[0].class.Methods {
		method := &classes[0].class.Methods[i]
		if method.Name == member || method.Name == o.Name {
			entry = method
			break
		}
	}
	if entry == nil {
		candidate := evidenceUnitClassCandidate(head, member)
		return evidenceUnitUncovered("not a method the bridge lists (a getter, a setter, a field or an accessor): bind a case", &candidate)
	}
	cases, unaligned := make(map[string]bool), make(map[string]bool)
	for _, hit := range classes {
		linedUp, off := evidenceUnitMethodCaseLines(hit.crate.Cases, head, member, entry.Name)
		for _, line := range linedUp {
			cases[evidenceUnitReference(hit.crate.Folder, line)] = true
		}
		for _, line := range off {
			unaligned[evidenceUnitReference(hit.crate.Folder, line)] = true
		}
	}
	if len(cases) > 0 {
		return evidenceUnitMatched("unit-method", cases)
	}
	note := fmt.Sprintf("no recorded case calls `%s`", o.Name)
	if len(unaligned) > 0 {
		refs := make([]string, 0, len(unaligned))
		for reference := range unaligned {
			refs = append(refs, reference)
		}
		note = fmt.Sprintf("%s call it, but their recorded results do not line up with the calls (the constructor failed?)", evidenceCLICite(refs))
	}
	candidate := evidenceUnitClassCandidate(head, member)
	return evidenceUnitUncovered(note, &candidate)
}

func (index *evidenceUnitIndex) class(o Obligation, covering []*evidenceUnitIndexCrate, file string) evidenceUnitVerdict {
	classes := evidenceUnitClassHits(covering, file, o.Name)
	if len(classes) == 0 {
		return index.nowhere(o)
	}
	cases := make(map[string]bool)
	for _, hit := range classes {
		for _, line := range evidenceUnitClassCaseLines(hit.crate.Cases, o.Name) {
			cases[evidenceUnitReference(hit.crate.Folder, line)] = true
		}
	}
	if len(cases) == 0 {
		candidate := evidenceUnitClassCandidate(o.Name, "<method>")
		return evidenceUnitUncovered(fmt.Sprintf("no recorded case constructs `%s`", o.Name), &candidate)
	}
	return evidenceUnitMatched("unit-class", cases)
}

func (index *evidenceUnitIndex) nowhere(o Obligation) evidenceUnitVerdict {
	note := "not an export of any bridged unit: bridge it, or bind a case"
	if len(index.crates) == 0 {
		note = "no unit crate under rust/ lists it: bridge the unit and record its cases"
	}
	candidate := evidenceUnitFnCandidate(o.Name, nil)
	return evidenceUnitUncovered(note, &candidate)
}

func (index *evidenceUnitIndex) publicNames(crate *evidenceUnitIndexCrate, file, local string) []string {
	bound, ok := index.locals[file]
	if !ok {
		if index.original != nil {
			if text, read := index.original(file); read {
				bound = ts.ExportLocals(file, text)
			}
		}
		if bound == nil {
			bound = [][2]string{}
		}
		index.locals[file] = bound
	}
	out := make([]string, 0)
	for _, pair := range bound {
		if pair[1] == local {
			out = append(out, pair[0])
		}
	}
	return out
}

func (index *evidenceUnitIndex) calledAs(covering []*evidenceUnitIndexCrate, file, owner string) []string {
	type exportHit struct {
		crate *evidenceUnitIndexCrate
		fn    *ts.ExportedFn
	}
	exports := make([]exportHit, 0)
	for _, crate := range covering {
		for i := range crate.Manifest.Exports {
			fn := &crate.Manifest.Exports[i]
			if evidenceUnitSameFile(fn.File, file) {
				exports = append(exports, exportHit{crate, fn})
			}
		}
	}
	for _, hit := range exports {
		if hit.fn.Name == owner {
			return []string{owner}
		}
	}
	if len(exports) == 0 || languageKey(string(exports[0].crate.Manifest.Language)) != string(LangTS) {
		return []string{}
	}
	names := make([]string, 0)
	for _, name := range index.publicNames(exports[0].crate, file, owner) {
		for _, hit := range exports {
			if hit.fn.Name == name {
				names = append(names, name)
				break
			}
		}
	}
	return names
}

func (index *evidenceUnitIndex) className(covering []*evidenceUnitIndexCrate, file, local string) string {
	bridged := func(name string) bool {
		return len(evidenceUnitClassHits(covering, file, name)) > 0
	}
	if bridged(local) {
		return local
	}
	for _, crate := range covering {
		if languageKey(string(crate.Manifest.Language)) != string(LangTS) {
			continue
		}
		for _, name := range index.publicNames(crate, file, local) {
			if bridged(name) {
				return name
			}
		}
	}
	return local
}

func evidenceUnitRecordClassFailures(at *evidenceUnitIndexCrate, line int, value map[string]any, class, method, full string, python bool, out *evidenceUnitSeen) {
	if !evidenceUnitIsCall(value, "class", class) || !evidenceUnitAligned(value) {
		return
	}
	calls, callsOK := value["calls"].([]any)
	results, resultsOK := value["results"].([]any)
	if !callsOK || !resultsOK {
		return
	}
	for k := 1; k < len(results); k++ {
		if k-1 >= len(calls) {
			continue
		}
		call, ok := calls[k-1].(map[string]any)
		if !ok {
			continue
		}
		named, _ := call["method"].(string)
		if named != method && named != full {
			continue
		}
		result, _ := results[k].(map[string]any)
		out.record(evidenceUnitReference(at.Folder, line), result, python)
	}
}

func (index *evidenceUnitIndex) failures(o Obligation, file, owner string) (evidenceUnitSeen, string) {
	covering := index.covering(file, o.Unit)
	out := evidenceUnitSeen{Opaque: make(map[string]bool)}
	if cut := strings.IndexByte(owner, '.'); cut >= 0 {
		localClass, method := owner[:cut], owner[cut+1:]
		class := index.className(covering, file, localClass)
		classes := evidenceUnitClassHits(covering, file, class)
		listed := false
		for _, hit := range classes {
			for i := range hit.class.Methods {
				name := hit.class.Methods[i].Name
				if name == method || name == owner {
					listed = true
					break
				}
			}
			if listed {
				break
			}
		}
		if !listed {
			return out, fmt.Sprintf("`%s` is not a method of a class bridged from this file: bind a case", owner)
		}
		for _, hit := range classes {
			for _, unitCase := range hit.crate.Cases {
				evidenceUnitRecordClassFailures(hit.crate, unitCase.Line, unitCase.Value, class, method, owner, index.python, &out)
			}
		}
		return out, ""
	}
	names := index.calledAs(covering, file, owner)
	if len(names) == 0 {
		return out, fmt.Sprintf("`%s` is not an exported function of a bridged unit: bind a case", owner)
	}
	for _, crate := range covering {
		for _, unitCase := range crate.Cases {
			for _, name := range names {
				if evidenceUnitIsCall(unitCase.Value, "fn", name) {
					out.record(evidenceUnitReference(crate.Folder, unitCase.Line), unitCase.Value, index.python)
					break
				}
			}
		}
	}
	return out, ""
}

func evidenceUnitCompetes(rival *evidenceUnitSibling, failure *evidenceUnitFailure, fixed []string, want string) bool {
	typed := func(ty string) bool {
		return failure.Ty == nil || evidenceUnitSimpleName(ty) == want
	}
	writes := rival.Writes == nil || rival.Writes.MatchString(failure.Message)
	switch rival.Thrown.Kind {
	case evidenceThrownSimple:
		return (writes || slices.Equal(fixed, []string{rival.Thrown.Message})) && typed(rival.Thrown.Ty)
	case evidenceThrownTemplate:
		return writes && typed(rival.Thrown.Ty)
	default:
		for _, part := range fixed {
			if !strings.Contains(rival.Statement, part) {
				return false
			}
		}
		return true
	}
}

func (index *evidenceUnitIndex) error(o Obligation) evidenceUnitVerdict {
	file := evidenceUnitFileOf(o)
	owner := o.Name
	statement := ""
	if o.Detail != nil {
		statement = *o.Detail
	}
	covering := index.covering(file, o.Unit)
	names := index.calledAs(covering, file, owner)
	called := owner
	if len(names) > 0 {
		called = names[0]
	}
	var candidate *string
	if owner != "(module)" {
		c := evidenceUnitErrorCandidate(called, statement)
		candidate = &c
	}
	uncovered := func(note string) evidenceUnitVerdict {
		return evidenceUnitUncovered(note, candidate)
	}
	if owner == "(module)" {
		return uncovered("raised at module level, outside any function: bind a case")
	}
	thrown := evidenceUnitThrownParse(statement)
	var ty string
	var fixed []string
	var template *regexp.Regexp
	switch thrown.Kind {
	case evidenceThrownSimple:
		ty, fixed = thrown.Ty, []string{thrown.Message}
	case evidenceThrownTemplate:
		re, ok := evidenceUnitPattern(thrown.Parts)
		if !ok {
			return uncovered("the message is a template too long to read: bind a case")
		}
		ty, fixed, template = thrown.Ty, thrown.Parts, re
	default:
		return uncovered(fmt.Sprintf("the message is %s: bind a case", thrown.Why))
	}
	want := evidenceUnitSimpleName(ty)
	anchored := evidenceUnitFixedChars(fixed[0]) >= evidenceUnitTemplateFixed ||
		evidenceUnitFixedChars(fixed[len(fixed)-1]) >= evidenceUnitTemplateFixed
	holes := len(fixed) > 1
	if holes {
		maxFixed := 0
		for _, part := range fixed {
			if count := evidenceUnitFixedChars(part); count > maxFixed {
				maxFixed = count
			}
		}
		if maxFixed < evidenceUnitTemplateFixed {
			return uncovered("the message is a template with too little fixed text: bind a case")
		}
		if !anchored {
			return uncovered("the message is a template that neither starts nor ends with fixed text: bind a case")
		}
	}
	rivals := make([]*evidenceUnitSibling, 0)
	if holes {
		for key := range index.siblings {
			for i := range index.siblings[key] {
				rivals = append(rivals, &index.siblings[key][i])
			}
		}
	} else {
		key := evidenceUnitSiblingKey{File: file, Owner: owner}
		for i := range index.siblings[key] {
			rivals = append(rivals, &index.siblings[key][i])
		}
	}
	seen, note := index.failures(o, file, owner)
	if note != "" {
		return uncovered(note)
	}
	cases, ambiguous := make(map[string]bool), make(map[string]bool)
	for _, failure := range seen.Failures {
		fits := template != nil && template.MatchString(failure.Message)
		if template == nil {
			fits = failure.Message == fixed[0]
		}
		if !fits || (failure.Ty != nil && *failure.Ty != want) {
			continue
		}
		rival := false
		for _, sibling := range rivals {
			if sibling.ID != o.ID && evidenceUnitCompetes(sibling, &failure, fixed, want) {
				rival = true
				break
			}
		}
		if rival {
			ambiguous[failure.Reference] = true
		} else {
			cases[failure.Reference] = true
		}
	}
	if len(cases) > 0 {
		return evidenceUnitMatched("error-message", cases)
	}
	ambiguousRefs := make([]string, 0, len(ambiguous))
	for reference := range ambiguous {
		ambiguousRefs = append(ambiguousRefs, reference)
	}
	switch {
	case len(ambiguous) > 0 && holes:
		note = fmt.Sprintf("%s fail with a message another error path could also write (same type, or a type the case does not record): bind a case", evidenceCLICite(ambiguousRefs))
	case len(ambiguous) > 0:
		note = fmt.Sprintf("%s fail with the same message as another error path of `%s` (same type, or a type the case does not record): bind a case", evidenceCLICite(ambiguousRefs), owner)
	case len(seen.Failures) == 0 && len(seen.Opaque) == 0:
		note = fmt.Sprintf("no recorded case of `%s` fails", owner)
	case len(seen.Failures) == 0:
		opaque := make([]string, 0, len(seen.Opaque))
		for reference := range seen.Opaque {
			opaque = append(opaque, reference)
		}
		note = fmt.Sprintf("the failures recorded for `%s` have a text the rule cannot read (%s): bind a case", owner, evidenceCLICite(opaque))
	case template != nil:
		note = fmt.Sprintf("no recorded failure of `%s` matches this template (`%s`) and this type (`%s`)", owner, strings.Join(fixed, "${…}"), want)
	default:
		note = fmt.Sprintf("no recorded failure of `%s` has exactly this message (`%s`) and this type (`%s`)", owner, fixed[0], want)
	}
	return uncovered(note)
}

// evidenceUnitReachKind is the three-way error-path reachability answer.
type evidenceUnitReachKind uint8

const (
	evidenceUnitReached evidenceUnitReachKind = iota
	evidenceUnitMissed
	evidenceUnitReachUnknown
)

type evidenceUnitReach struct {
	Kind evidenceUnitReachKind
	Note string
}

var evidenceUnitBuiltinErrors = map[string]bool{
	"Error": true, "TypeError": true, "RangeError": true, "SyntaxError": true,
	"ReferenceError": true, "URIError": true, "EvalError": true, "Exception": true,
	"ValueError": true, "KeyError": true, "IndexError": true, "RuntimeError": true,
	"ArithmeticError": true, "ZeroDivisionError": true, "OverflowError": true,
	"NotImplementedError": true, "AssertionError": true, "LookupError": true,
}

func (index *evidenceUnitIndex) constructed(file, owner string) (evidenceUnitSeen, bool) {
	cut := strings.IndexByte(owner, '.')
	if cut < 0 {
		return evidenceUnitSeen{}, false
	}
	class, method := owner[:cut], owner[cut+1:]
	if method != "constructor" && method != "__init__" {
		return evidenceUnitSeen{}, false
	}
	crates := make([]*evidenceUnitIndexCrate, 0, len(index.crates))
	for i := range index.crates {
		crates = append(crates, &index.crates[i])
	}
	out := evidenceUnitSeen{Opaque: make(map[string]bool)}
	classes := evidenceUnitClassHits(crates, file, class)
	for _, hit := range classes {
		for _, unitCase := range hit.crate.Cases {
			if !evidenceUnitIsCall(unitCase.Value, "class", class) {
				continue
			}
			results, _ := unitCase.Value["results"].([]any)
			if len(results) == 0 {
				continue
			}
			first, _ := results[0].(map[string]any)
			out.record(evidenceUnitReference(hit.crate.Folder, unitCase.Line), first, index.python)
		}
	}
	return out, len(classes) > 0
}

func (index *evidenceUnitIndex) reach(o Obligation) evidenceUnitReach {
	verdict := index.error(o)
	if verdict.matched() {
		return evidenceUnitReach{Kind: evidenceUnitReached}
	}
	file := evidenceUnitFileOf(o)
	statement := ""
	if o.Detail != nil {
		statement = *o.Detail
	}
	thrown := evidenceUnitThrownParse(statement)
	if thrown.Kind != evidenceThrownSimple {
		return evidenceUnitReach{Kind: evidenceUnitReachUnknown, Note: verdict.Note}
	}
	seen, constructed := index.constructed(file, o.Name)
	if !constructed {
		var note string
		seen, note = index.failures(o, file, o.Name)
		if note != "" {
			return evidenceUnitReach{Kind: evidenceUnitReachUnknown, Note: verdict.Note}
		}
	}
	quote := "'"
	if strings.Contains(thrown.Message, "'") {
		quote = `"`
	}
	ty := evidenceUnitSimpleName(thrown.Ty)
	quoted := quote + thrown.Message + quote
	key := func(failure *evidenceUnitFailure) bool {
		return ty == "KeyError" && failure.Message == quoted &&
			failure.Ty != nil && *failure.Ty == ty
	}
	own := index.siblings[evidenceUnitSiblingKey{File: file, Owner: o.Name}]
	isThis := func(failure *evidenceUnitFailure) bool {
		typed := failure.Ty == nil || *failure.Ty == ty
		if !(key(failure) || (constructed && failure.Message == thrown.Message && typed)) {
			return false
		}
		for i := range own {
			if own[i].ID != o.ID && evidenceUnitCompetes(&own[i], failure, []string{thrown.Message}, ty) {
				return false
			}
		}
		return true
	}
	for i := range seen.Failures {
		if isThis(&seen.Failures[i]) {
			return evidenceUnitReach{Kind: evidenceUnitReached}
		}
	}
	explained := func(failure *evidenceUnitFailure) bool {
		for i := range own {
			if own[i].ID != o.ID && own[i].Thrown.Kind == evidenceThrownSimple &&
				own[i].Thrown.Message == failure.Message {
				return true
			}
		}
		return false
	}
	mayBeThis := false
	for i := range seen.Failures {
		failure := &seen.Failures[i]
		if failure.Message == thrown.Message || key(failure) ||
			(!evidenceUnitBuiltinErrors[ty] && !explained(failure)) {
			mayBeThis = true
			break
		}
	}
	if mayBeThis || len(seen.Opaque) > 0 {
		return evidenceUnitReach{Kind: evidenceUnitReachUnknown, Note: verdict.Note}
	}
	if cut := strings.IndexByte(o.Name, '.'); cut >= 0 && constructed {
		class := o.Name[:cut]
		hint := "<input that reaches: " + statement + ">"
		candidate := evidenceCLIJSON(struct {
			Class string   `json:"class"`
			Ctor  []string `json:"ctor"`
			Calls []any    `json:"calls"`
		}{Class: class, Ctor: []string{hint}, Calls: []any{}})
		return evidenceUnitReach{Kind: evidenceUnitMissed, Note: candidate}
	}
	return evidenceUnitReach{Kind: evidenceUnitMissed, Note: verdict.Candidate}
}

// evidenceUnitReachErrors is upstream unit::reach for one already-read manifest and its cases.
func evidenceUnitReachErrors(manifest evidenceUnitManifest, cases []evidenceUnitCase, errors []Obligation) []evidenceUnitReach {
	crates := []evidenceUnitIndexCrate{{
		Folder: manifest.Unit, Manifest: manifest, Cases: cases,
	}}
	var original func(string) (string, bool)
	if manifest.Root != "" {
		root := manifest.Root
		original = func(file string) (string, bool) {
			return recording.OriginalText(filepath.Join(root, filepath.FromSlash(file)))
		}
	}
	index := newEvidenceUnitIndexFor(crates, manifest.Language, errors, original)
	out := make([]evidenceUnitReach, 0, len(errors))
	for _, o := range errors {
		out = append(out, index.reach(o))
	}
	return out
}
