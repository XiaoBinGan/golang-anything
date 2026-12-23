// This file ports the case-admission half of upstream
// src/obligations/evidence/cli.rs: building the CLI evidence index from the ledger's command
// and flag obligations, deciding which recorded cases may credit an obligation, and explaining
// a command line that no case records. Binding commands, flags and environment variables to
// cases, with their notes and candidates, is in evidence_cli_verdict.go; the full evidence
// report presentation remains outside this bounded port.

package obligations

import (
	"fmt"
	"strings"
	"unicode"
)

// evidenceCLIInformationalSpellings is upstream INFORMATIONAL: spellings that make the program
// print something and stop. They never credit an obligation.
var evidenceCLIInformationalSpellings = []string{"--help", "-h", "--version", "-V"}

// evidenceCLICommand is a command obligation with its writable forms. Each variant replaces
// the last word of the name with an alias.
type evidenceCLICommand struct {
	ID       string
	File     string
	Name     string
	Variants [][]string
}

// evidenceCLIDeclared is a declared flag: its command (nil if global), its file, its spellings,
// the name of a positional that can swallow later options, and whether it is an option that
// can swallow the rest of the line.
type evidenceCLIDeclared struct {
	Scope      *string
	File       string
	Tokens     []string
	Remainder  *string
	RestOption bool
}

// evidenceCLIWinKind is the command window a case names.
type evidenceCLIWinKind uint8

const (
	evidenceCLIWinNone evidenceCLIWinKind = iota
	evidenceCLIWinOne
	evidenceCLIWinMany
)

// evidenceCLIWin is the command named by the first words of a case. After is the position
// following the matched command words.
type evidenceCLIWin struct {
	Kind    evidenceCLIWinKind
	Command int
	All     []int
	After   int
}

// evidenceCLIPrepared is a recorded case with the reason it is not read, if any. Only cases
// with no unread reason credit an obligation.
type evidenceCLIPrepared struct {
	Reference string
	Args      []string
	Env       map[string]string
	Unread    string
}

// evidenceCLIIndex is the loader half of upstream cli::Index. Commands, declared flags and
// prepared cases are all derived from the ledger and the already-read recorded cases.
type evidenceCLIIndex struct {
	cases                 []evidenceCLIPrepared
	commands              []evidenceCLICommand
	wins                  []evidenceCLIWin
	flagNames             map[evidenceCLIFlagKey]int
	flagSites             [][2]string
	declared              []evidenceCLIDeclared
	subcommandOwnsOptions bool
	closed                string
}

type evidenceCLIFlagKey struct {
	Scope    string
	HasScope bool
	Name     string
}

// evidenceCLIFileOf is upstream file_of: the site without its final line number.
func evidenceCLIFileOf(o Obligation) string {
	if cut := strings.LastIndex(o.Site, ":"); cut >= 0 {
		return o.Site[:cut]
	}
	return o.Site
}

// evidenceCLIAliases returns the aliases a command's detail declares: `alias s, t` (TS) or
// `aliases: a, b` (Python).
func evidenceCLIAliases(o Obligation) []string {
	detail := ""
	if o.Detail != nil {
		detail = *o.Detail
	}
	out := make([]string, 0)
	for _, segment := range strings.Split(detail, "; ") {
		segment = strings.TrimSpace(segment)
		list, ok := strings.CutPrefix(segment, "aliases: ")
		if !ok {
			list, ok = strings.CutPrefix(segment, "alias ")
		}
		if !ok {
			continue
		}
		for _, alias := range strings.Split(list, ",") {
			alias = strings.TrimSpace(alias)
			if alias != "" {
				out = append(out, alias)
			}
		}
	}
	return out
}

// evidenceCLIVariants returns the ways to write a command: its name, and each alias in place
// of its last word.
func evidenceCLIVariants(o Obligation) [][]string {
	words := strings.Fields(o.Name)
	out := make([][]string, 0, 1)
	out = append(out, append([]string(nil), words...))
	for _, alias := range evidenceCLIAliases(o) {
		variant := append([]string(nil), words...)
		if len(variant) > 0 {
			variant = variant[:len(variant)-1]
		}
		variant = append(variant, strings.Fields(alias)...)
		if len(variant) == 0 {
			continue
		}
		seen := false
		for _, existing := range out {
			if strings.Join(existing, "\x00") == strings.Join(variant, "\x00") {
				seen = true
				break
			}
		}
		if !seen {
			out = append(out, variant)
		}
	}
	return out
}

// evidenceCLIScopeAndName reads the command scope and flag name from a flag obligation's id,
// `flag:<file>#<command>/<name>` or `flag:<file>#<name>`, dropping a `~N` suffix.
func evidenceCLIScopeAndName(o Obligation) (string, bool, string) {
	file := evidenceCLIFileOf(o)
	rest := o.Name
	if prefix := "flag:" + file + "#"; strings.HasPrefix(o.ID, prefix) {
		rest = o.ID[len(prefix):]
	}
	if cut := strings.LastIndexByte(rest, '~'); cut >= 0 {
		suffix := rest[cut+1:]
		digits := suffix != ""
		for _, r := range suffix {
			if r < '0' || r > '9' {
				digits = false
				break
			}
		}
		if digits {
			rest = rest[:cut]
		}
	}
	if cut := strings.LastIndexByte(rest, '/'); cut >= 0 {
		return rest[:cut], true, rest[cut+1:]
	}
	return "", false, rest
}

// evidenceCLITokens returns the `-x` spellings in the name and detail of a flag.
func evidenceCLITokens(o Obligation) []string {
	detail := ""
	if o.Detail != nil {
		detail = *o.Detail
	}
	out := make([]string, 0)
	consider := func(token string) {
		if len(token) <= 1 || !strings.HasPrefix(token, "-") {
			return
		}
		for _, existing := range out {
			if existing == token {
				return
			}
		}
		out = append(out, token)
	}
	consider(o.Name)
	fields := strings.FieldsFunc(detail, func(r rune) bool {
		return unicode.IsSpace(r) || r == ',' || r == ';'
	})
	for _, token := range fields {
		consider(token)
	}
	return out
}

// evidenceCLIPositionalWord returns the word of a positional written `<rest...>`, `[rest]`
// or `<rest>`.
func evidenceCLIPositionalWord(name string) string {
	name = strings.Trim(name, "<>[]")
	for strings.HasSuffix(name, "...") {
		name = strings.TrimSuffix(name, "...")
	}
	return name
}

// evidenceCLIBeforeSeparator returns the arguments before `--`.
func evidenceCLIBeforeSeparator(args []string) []string {
	for i, arg := range args {
		if arg == "--" {
			return args[:i]
		}
	}
	return args
}

// evidenceCLIStartsWithOption reports an option (`-x`, `--x`) first, as opposed to a word,
// `--` or a lone `-`.
func evidenceCLIStartsWithOption(args []string) bool {
	if len(args) == 0 {
		return false
	}
	a := args[0]
	return strings.HasPrefix(a, "-") && len(a) > 1 && a != "--"
}

// evidenceCLIInformationalName returns the name an informational check compares: a long option
// with an `=value` suffix is compared without the suffix.
func evidenceCLIInformationalName(arg string) string {
	if strings.HasPrefix(arg, "--") {
		if cut := strings.IndexByte(arg, '='); cut >= 0 {
			return arg[:cut]
		}
	}
	return arg
}

// evidenceCLIInformational reports a help or version spelling, alone or as `--name=value`.
func evidenceCLIInformational(arg string) bool {
	name := evidenceCLIInformationalName(arg)
	for _, spelling := range evidenceCLIInformationalSpellings {
		if name == spelling {
			return true
		}
	}
	return false
}

// evidenceCLIWinOf returns the command named by the first words of args, read from args[0].
// The longest matching variant wins; several commands of the same length are ambiguous.
func evidenceCLIWinOf(commands []evidenceCLICommand, args []string) evidenceCLIWin {
	if len(args) == 0 || evidenceCLIStartsWithOption(args) {
		return evidenceCLIWin{Kind: evidenceCLIWinNone}
	}
	type match struct {
		command int
		length  int
	}
	found := make([]match, 0)
	for i, command := range commands {
		best := -1
		for _, variant := range command.Variants {
			if len(args) < len(variant) {
				continue
			}
			matches := true
			for j, word := range variant {
				if args[j] != word {
					matches = false
					break
				}
			}
			if matches && len(variant) > best {
				best = len(variant)
			}
		}
		if best >= 0 {
			found = append(found, match{command: i, length: best})
		}
	}
	if len(found) == 0 {
		return evidenceCLIWin{Kind: evidenceCLIWinNone}
	}
	longest := found[0].length
	for _, m := range found[1:] {
		if m.length > longest {
			longest = m.length
		}
	}
	winners := make([]int, 0)
	for _, m := range found {
		if m.length == longest {
			winners = append(winners, m.command)
		}
	}
	if len(winners) == 1 {
		return evidenceCLIWin{Kind: evidenceCLIWinOne, Command: winners[0], After: longest}
	}
	return evidenceCLIWin{Kind: evidenceCLIWinMany, All: winners, After: longest}
}

// evidenceCLIInCommand reports whether the flag of the file with the scope belongs to the
// command.
func evidenceCLIInCommand(c evidenceCLICommand, file, scope string) bool {
	return c.File == file && c.Name == scope
}

// evidenceCLIOptionAfterPlainWord reports an option token after a token that is not one.
func evidenceCLIOptionAfterPlainWord(tokens []string) bool {
	plain := false
	for _, token := range tokens {
		if strings.HasPrefix(token, "-") && len(token) > 1 {
			if plain {
				return true
			}
		} else {
			plain = true
		}
	}
	return false
}

// evidenceCLISubcommandProblem says what is wrong after the first after words when those have
// declared subcommands. It returns false when the subcommands are satisfied or none exist.
func evidenceCLISubcommandProblem(commands []evidenceCLICommand, args []string, after int) (bool, bool, string) {
	prefix := args[:after]
	subs := make([][]string, 0)
	for _, command := range commands {
		for _, variant := range command.Variants {
			if len(variant) <= after {
				continue
			}
			same := true
			for j := 0; j < after; j++ {
				if variant[j] != prefix[j] {
					same = false
					break
				}
			}
			if same {
				subs = append(subs, variant)
			}
		}
	}
	if len(subs) == 0 {
		return false, false, ""
	}
	next := ""
	missing := true
	before := evidenceCLIBeforeSeparator(args)
	if after < len(before) {
		next = before[after]
		if !strings.HasPrefix(next, "-") {
			missing = false
		}
	}
	if missing {
		return true, true, ""
	}
	for _, sub := range subs {
		if sub[after] == next {
			return false, false, ""
		}
	}
	return true, false, next
}

// evidenceCLIReadCase is upstream read_case: is a recorded case read? An empty result means
// the registry explains every token before `--`; otherwise the result is the reason it does
// not. Nothing is read until each condition is met.
func evidenceCLIReadCase(commands []evidenceCLICommand, flags []evidenceCLIDeclared, status evidenceRecordedStatus, args []string, window evidenceCLIWin) string {
	// 0. A case proves nothing if it does not record exit 0.
	switch status.kind {
	case evidenceStatusCode:
		if status.code != 0 {
			return fmt.Sprintf("it records exit code %d", status.code)
		}
	case evidenceStatusFailed:
		return "it records a failed run"
	case evidenceStatusInterrupted:
		return "it records an interrupted run"
	case evidenceStatusSkipped:
		return "it is skipped"
	default:
		return "it records an unknown run"
	}
	before := evidenceCLIBeforeSeparator(args)
	// 2. Help and version: the list removes, it never allows.
	for _, arg := range before {
		if evidenceCLIInformational(arg) {
			return fmt.Sprintf("`%s` is a help or version spelling", arg)
		}
	}
	// 3. Command words, when the registry declares any.
	if len(commands) > 0 {
		if len(before) == 0 {
			return "it has no arguments before `--`"
		}
		if evidenceCLIStartsWithOption(args) {
			return "it puts an option before the command"
		}
		switch window.Kind {
		case evidenceCLIWinNone:
			return fmt.Sprintf("`%s` is not a declared command or alias", args[0])
		case evidenceCLIWinOne, evidenceCLIWinMany:
			problem, missing, word := evidenceCLISubcommandProblem(commands, args, window.After)
			if problem {
				parent := strings.Join(args[:window.After], " ")
				if missing {
					return fmt.Sprintf("`%s` is given no subcommand", parent)
				}
				return fmt.Sprintf("`%s` is not a declared subcommand of `%s`", word, parent)
			}
		default:
			return "it has no command window"
		}
	}
	// 1. Options: each one is a spelling declared for the case's scope.
	spellings := make(map[string]bool)
	swallowing := ""
	hasSwallowing := false
	restOptions := make(map[string]bool)
	for _, declared := range flags {
		inScope := false
		if declared.Scope == nil {
			inScope = true
		} else {
			scope := *declared.Scope
			switch window.Kind {
			case evidenceCLIWinOne:
				inScope = evidenceCLIInCommand(commands[window.Command], declared.File, scope)
			case evidenceCLIWinMany:
				for _, index := range window.All {
					if evidenceCLIInCommand(commands[index], declared.File, scope) {
						inScope = true
						break
					}
				}
			}
		}
		if !inScope {
			continue
		}
		for _, token := range declared.Tokens {
			spellings[token] = true
			if declared.RestOption {
				restOptions[token] = true
			}
		}
		if !hasSwallowing && declared.Remainder != nil {
			swallowing = *declared.Remainder
			hasSwallowing = true
		}
	}
	for _, arg := range before {
		if !strings.HasPrefix(arg, "-") || len(arg) < 2 {
			continue
		}
		name := arg
		if strings.HasPrefix(arg, "--") {
			if cut := strings.IndexByte(arg, '='); cut >= 0 {
				name = arg[:cut]
			}
		}
		if !spellings[name] {
			return fmt.Sprintf("`%s` is not a declared option", arg)
		}
	}
	// 5. An option that takes the rest of the line swallows the options after it.
	for at, arg := range before {
		name := arg
		if strings.HasPrefix(arg, "--") {
			if cut := strings.IndexByte(arg, '='); cut >= 0 {
				name = arg[:cut]
			}
		}
		if !restOptions[name] {
			continue
		}
		for _, next := range before[at+1:] {
			if strings.HasPrefix(next, "-") && len(next) > 1 {
				return fmt.Sprintf("`%s` takes the rest of the line: `%s` after it may belong to it", before[at], next)
			}
		}
		break
	}
	// 4. A positional that takes the rest of the line swallows the options written after a
	// word. Overcautious on purpose: when in doubt, the case is not read.
	if hasSwallowing {
		words := 0
		if window.Kind == evidenceCLIWinOne || window.Kind == evidenceCLIWinMany {
			words = window.After
		}
		rest := []string(nil)
		if words < len(before) {
			rest = before[words:]
		}
		if evidenceCLIOptionAfterPlainWord(rest) {
			return fmt.Sprintf("its command takes the rest of the line (`%s`): an option after a plain word may belong to it", swallowing)
		}
	}
	return ""
}

// evidenceCLIClosedReason is upstream closed_reason: why the registry's commands and flags do
// not allow explaining a command line that no case records. An empty result allows it.
func evidenceCLIClosedReason(ledger Ledger) string {
	for _, family := range []Family{FamilyCommand, FamilyFlag} {
		found := false
		for _, report := range ledger.Families {
			if report.Family != family {
				continue
			}
			found = true
			if report.Completeness.IsOpen() {
				return fmt.Sprintf("the %s family is %s", family.Label(), report.Completeness.Label())
			}
			break
		}
		if !found {
			return fmt.Sprintf("the ledger has no %s family", family.Label())
		}
		for _, unresolved := range ledger.Unresolved {
			if unresolved.Family == family {
				return fmt.Sprintf("a %s site is not read (`%s`)", family.Label(), unresolved.Site)
			}
		}
	}
	return ""
}

// newEvidenceCLIIndex loads the command and flag declarations from the ledger and prepares
// each recorded case that is not skipped. A case's unread reason is decided by read_case at
// load time, so later answers only consult the prepared form.
func newEvidenceCLIIndex(ledger Ledger, recorded []evidenceRecordedCase) evidenceCLIIndex {
	commands := make([]evidenceCLICommand, 0)
	declared := make([]evidenceCLIDeclared, 0)
	flagNames := make(map[evidenceCLIFlagKey]int)
	for _, o := range ledger.Obligations {
		switch o.Family {
		case FamilyCommand:
			commands = append(commands, evidenceCLICommand{
				ID: o.ID, File: evidenceCLIFileOf(o), Name: o.Name, Variants: evidenceCLIVariants(o),
			})
		case FamilyFlag:
			scope, hasScope, name := evidenceCLIScopeAndName(o)
			key := evidenceCLIFlagKey{Name: name}
			if hasScope {
				key.Scope = scope
				key.HasScope = true
			}
			flagNames[key]++
			declaredFlag := evidenceCLIDeclared{
				File: evidenceCLIFileOf(o), Tokens: evidenceCLITokens(o), RestOption: o.IsRemainderOption(),
			}
			if hasScope {
				declaredFlag.Scope = &scope
			}
			if o.IsRemainder() {
				word := evidenceCLIPositionalWord(name)
				declaredFlag.Remainder = &word
			}
			declared = append(declared, declaredFlag)
		}
	}
	cases := make([]evidenceCLIPrepared, 0, len(recorded))
	wins := make([]evidenceCLIWin, 0, len(recorded))
	for _, c := range recorded {
		if c.Status.kind == evidenceStatusSkipped {
			continue
		}
		window := evidenceCLIWinOf(commands, c.Args)
		cases = append(cases, evidenceCLIPrepared{
			Reference: "cli:" + c.Name,
			Args:      c.Args,
			Env:       c.EnvAdd,
			Unread:    evidenceCLIReadCase(commands, declared, c.Status, c.Args, window),
		})
		wins = append(wins, window)
	}
	flagSites := make([][2]string, 0)
	for _, u := range ledger.Unresolved {
		if u.Family == FamilyFlag {
			flagSites = append(flagSites, [2]string{u.Site, u.Reason})
		}
	}
	return evidenceCLIIndex{
		cases:                 cases,
		commands:              commands,
		wins:                  wins,
		flagNames:             flagNames,
		flagSites:             flagSites,
		declared:              declared,
		subcommandOwnsOptions: normalizeLanguage(string(ledger.Language)) == LangPython,
		closed:                evidenceCLIClosedReason(ledger),
	}
}

// explains is upstream cli::Index::explains: does the registry explain a command line that no
// case records? An empty result means it does. When no command is declared, the line needs at
// least one declared option before `--`.
func (index evidenceCLIIndex) explains(args []string) string {
	if index.closed != "" {
		return index.closed
	}
	window := evidenceCLIWinOf(index.commands, args)
	if why := evidenceCLIReadCase(index.commands, index.declared, evidenceRecordedStatus{kind: evidenceStatusCode, code: 0}, args, window); why != "" {
		return why
	}
	if len(index.commands) == 0 {
		spelled := false
		for _, arg := range evidenceCLIBeforeSeparator(args) {
			if !strings.HasPrefix(arg, "-") || len(arg) <= 1 {
				continue
			}
			name := evidenceCLIInformationalName(arg)
			for _, declared := range index.declared {
				for _, token := range declared.Tokens {
					if token == name {
						spelled = true
						break
					}
				}
				if spelled {
					break
				}
			}
			if spelled {
				break
			}
		}
		if !spelled {
			return "the registry lists no command and the line names no declared option"
		}
	}
	return ""
}

// evidenceCLIReadCaseReferences returns the references of cases read by read_case. The order is
// the recorded order, as upstream's read_ones iterator.
func (index evidenceCLIIndex) evidenceCLIReadCaseReferences() []string {
	out := make([]string, 0, len(index.cases))
	for _, c := range index.cases {
		if c.Unread == "" {
			out = append(out, c.Reference)
		}
	}
	return out
}
