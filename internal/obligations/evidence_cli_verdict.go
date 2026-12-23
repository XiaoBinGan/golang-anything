// This file ports the verdict half of upstream src/obligations/evidence/cli.rs: binding a
// command, flag or environment obligation to the recorded cases that read_case admits, and
// writing the note and candidate line of an obligation no case binds. The index it reads is the
// already-loaded evidenceCLIIndex; the binding does not re-read the ledger. Presentation of the
// whole evidence report and environment evidence from HTTP servers stay outside this bounded
// port.

package obligations

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// evidenceCLIVerdict is upstream evidence::Verdict for one CLI obligation. Rule and Cases are
// set only when a rule bound at least one case; otherwise Note explains why and Candidate is
// the JSON case line that would bind it.
type evidenceCLIVerdict struct {
	Rule      string
	Cases     []string
	Note      string
	Candidate string
}

func (v evidenceCLIVerdict) matched() bool {
	return v.Rule != "" && len(v.Cases) > 0
}

// evidenceCLICite is upstream evidence::cite: the first three sorted cases, then a count.
func evidenceCLICite(cases []string) string {
	sorted := append([]string(nil), cases...)
	sort.Strings(sorted)
	shown := sorted
	if len(shown) > 3 {
		shown = shown[:3]
	}
	list := strings.Join(shown, ", ")
	if more := len(sorted) - len(shown); more > 0 {
		return fmt.Sprintf("%s (and %d more)", list, more)
	}
	return list
}

// evidenceCLIUnreadNote is upstream cli::Index::unread_note: the unread cases that would have
// credited an obligation, in sorted order, at most three, then a count. An empty result means
// no unread case would have credited it.
func (index evidenceCLIIndex) evidenceCLIUnreadNote(would func(int, evidenceCLIPrepared) bool) string {
	found := make([]string, 0)
	for i, c := range index.cases {
		if c.Unread == "" || !would(i, c) {
			continue
		}
		found = append(found, fmt.Sprintf("%s is not read: %s", c.Reference, c.Unread))
	}
	if len(found) == 0 {
		return ""
	}
	sort.Strings(found)
	more := len(found) - 3
	if more < 0 {
		more = 0
	}
	if len(found) > 3 {
		found = found[:3]
	}
	note := strings.Join(found, "; ")
	if more > 0 {
		note += fmt.Sprintf(" (and %d more)", more)
	}
	return note
}

// evidenceCLIJSON encodes a candidate case line the way serde_json's json! macro writes it:
// compact, in field order, without HTML escaping.
func evidenceCLIJSON(value any) string {
	var out strings.Builder
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	// The candidates are strings, string slices and a struct of those; a strings.Builder write
	// cannot fail.
	_ = encoder.Encode(value)
	return strings.TrimSuffix(out.String(), "\n")
}

// evidenceCLIValueMarker reads the value marker of a flag, `<n>` or `[x]` (commander) or
// `(number)` (yargs). It is used only to write the candidate line.
func evidenceCLIValueMarker(o Obligation) (string, bool) {
	detail := ""
	if o.Detail != nil {
		detail = *o.Detail
	}
	for _, token := range strings.Fields(detail) {
		inner := ""
		found := false
		if rest, ok := strings.CutPrefix(token, "<"); ok {
			if value, ok := strings.CutSuffix(rest, ">"); ok {
				inner, found = value, true
			}
		}
		if !found {
			if rest, ok := strings.CutPrefix(token, "["); ok {
				if value, ok := strings.CutSuffix(rest, "]"); ok {
					inner, found = value, true
				}
			}
		}
		if !found {
			if rest, ok := strings.CutPrefix(token, "("); ok {
				if value, ok := strings.CutSuffix(rest, ")"); ok {
					inner, found = value, true
				}
			}
		}
		if !found || inner == "" {
			continue
		}
		if strings.HasPrefix(token, "(") && (inner == "boolean" || inner == "count") {
			continue
		}
		return inner, true
	}
	return "", false
}

// evidenceCLICommandCandidate is the JSON case line that would run a command.
func evidenceCLICommandCandidate(o Obligation) string {
	args := append([]string(nil), strings.Fields(o.Name)...)
	detail := ""
	if o.Detail != nil {
		detail = *o.Detail
	}
	for _, segment := range strings.Split(detail, "; ") {
		if strings.HasPrefix(segment, "<") || strings.HasPrefix(segment, "[") {
			args = append(args, strings.Fields(segment)...)
		}
	}
	return evidenceCLIJSON(struct {
		Args []string `json:"args"`
	}{args})
}

// evidenceCLIFlagCandidate is the JSON case line that would pass a flag.
func evidenceCLIFlagCandidate(o Obligation) string {
	args := make([]string, 0)
	scope, hasScope, name := evidenceCLIScopeAndName(o)
	if hasScope {
		args = append(args, strings.Fields(scope)...)
	}
	args = append(args, name)
	if marker, ok := evidenceCLIValueMarker(o); ok {
		args = append(args, "<"+marker+">")
	}
	return evidenceCLIJSON(struct {
		Args []string `json:"args"`
	}{args})
}

// evidenceCLINamesCommand reports whether the command's name or one of its aliases appears
// before `--` in these arguments.
func evidenceCLINamesCommand(c evidenceCLICommand, args []string) bool {
	before := evidenceCLIBeforeSeparator(args)
	for _, variant := range c.Variants {
		if len(variant) == 0 || len(variant) > len(before) {
			continue
		}
		for start := 0; start+len(variant) <= len(before); start++ {
			same := true
			for j, word := range variant {
				if before[start+j] != word {
					same = false
					break
				}
			}
			if same {
				return true
			}
		}
	}
	return false
}

// evidenceCLIScopeCommands returns the commands of the obligation's file that carry the name
// scope.
func evidenceCLIScopeCommands(commands []evidenceCLICommand, o Obligation, scope string) []int {
	file := evidenceCLIFileOf(o)
	out := make([]int, 0)
	for i, c := range commands {
		if c.File == file && c.Name == scope {
			out = append(out, i)
		}
	}
	return out
}

// evidenceCLIFlagHit is the three-way result of upstream cli::Hit.
type evidenceCLIFlagHit uint8

const (
	evidenceCLIFlagAbsent evidenceCLIFlagHit = iota
	evidenceCLIFlagNamed
	evidenceCLIFlagAfterOption
)

// evidenceCLIFlagHitOf is upstream flag_hit: is one of the spellings passed as an argument,
// alone or as `--name=value`, before `--`? The argument before it must not be an option
// (except `--name=value`, which already carries its value): otherwise it may be the value of
// that option. The first argument of the slice has no predecessor.
func evidenceCLIFlagHitOf(args, tokens []string) evidenceCLIFlagHit {
	before := evidenceCLIBeforeSeparator(args)
	afterOption := false
	for i, arg := range before {
		named := false
		for _, token := range tokens {
			if arg == token {
				named = true
				break
			}
			if strings.HasPrefix(token, "--") {
				if rest, ok := strings.CutPrefix(arg, token); ok && strings.HasPrefix(rest, "=") {
					named = true
					break
				}
			}
		}
		if !named {
			continue
		}
		free := i == 0
		if i > 0 {
			prev := before[i-1]
			free = !strings.HasPrefix(prev, "-") ||
				(strings.HasPrefix(prev, "--") && strings.Contains(prev, "="))
		}
		if free {
			return evidenceCLIFlagNamed
		}
		afterOption = true
	}
	if afterOption {
		return evidenceCLIFlagAfterOption
	}
	return evidenceCLIFlagAbsent
}

// command is upstream cli::Index::command: the cases that uniquely run the command, or why no
// case does.
func (index evidenceCLIIndex) command(o Obligation) evidenceCLIVerdict {
	candidate := evidenceCLICommandCandidate(o)
	me := -1
	for i, c := range index.commands {
		if c.ID == o.ID {
			me = i
			break
		}
	}
	if me < 0 {
		return evidenceCLIVerdict{Note: "not a command the ledger lists", Candidate: candidate}
	}
	cases := make(map[string]bool)
	ambiguous := make(map[string]bool)
	for i, c := range index.cases {
		if c.Unread != "" {
			continue
		}
		window := index.wins[i]
		switch window.Kind {
		case evidenceCLIWinOne:
			if window.Command == me {
				cases[c.Reference] = true
			}
		case evidenceCLIWinMany:
			for _, command := range window.All {
				if command == me {
					ambiguous[c.Reference] = true
					break
				}
			}
		}
	}
	if len(cases) > 0 {
		return evidenceCLIVerdict{Rule: "cli-command", Cases: sortedEvidenceCLIKeys(cases)}
	}
	unread := index.evidenceCLIUnreadNote(func(i int, c evidenceCLIPrepared) bool {
		window := index.wins[i]
		byWindow := (window.Kind == evidenceCLIWinOne && window.Command == me) ||
			(window.Kind == evidenceCLIWinMany && containsEvidenceCLIInt(window.All, me))
		return byWindow || (evidenceCLIStartsWithOption(c.Args) &&
			evidenceCLINamesCommand(index.commands[me], c.Args))
	})
	note := ""
	switch {
	case len(ambiguous) > 0:
		note = fmt.Sprintf("%s could run it or another command of the same name: bind a case",
			evidenceCLICite(sortedEvidenceCLIKeys(ambiguous)))
	case unread != "":
		note = unread + ": bind a case"
	default:
		note = fmt.Sprintf("no recorded case runs `%s`", o.Name)
	}
	return evidenceCLIVerdict{Note: note, Candidate: candidate}
}

func containsEvidenceCLIInt(values []int, want int) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func sortedEvidenceCLIKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for key := range set {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

// flag is upstream cli::Index::flag: the read cases that pass the flag where it cannot be the
// value of another option, or why no case does.
func (index evidenceCLIIndex) flag(o Obligation) evidenceCLIVerdict {
	candidate := evidenceCLIFlagCandidate(o)
	uncovered := func(note string) evidenceCLIVerdict {
		return evidenceCLIVerdict{Note: note, Candidate: candidate}
	}
	if len(index.flagSites) > 0 {
		site, reason := index.flagSites[0][0], index.flagSites[0][1]
		and := ""
		if more := len(index.flagSites) - 1; more > 0 {
			and = fmt.Sprintf(" (and %d more)", more)
		}
		return uncovered(fmt.Sprintf(
			"a flag declaration is not read (`%s`: %s)%s: what an argument means on this command line is not known: bind a case",
			site, reason, and))
	}
	scope, hasScope, name := evidenceCLIScopeAndName(o)
	if o.IsPositional() || strings.HasPrefix(name, "<") || strings.HasPrefix(name, "[") {
		return uncovered("a positional argument is not linked automatically: bind a case")
	}
	tokens := evidenceCLITokens(o)
	if len(tokens) == 0 {
		return uncovered(fmt.Sprintf("`%s` has no spelling the rule can look for in the arguments", name))
	}
	for _, token := range tokens {
		if evidenceCLIInformational(token) {
			return uncovered("help and version cases are not read: bind a case explicitly")
		}
	}
	key := evidenceCLIFlagKey{Name: name}
	if hasScope {
		key.Scope = scope
		key.HasScope = true
	}
	if same := index.flagNames[key]; same > 1 {
		return uncovered(fmt.Sprintf("%d obligations share this name; bind a case explicitly", same))
	}
	scopeCommands := make([]int, 0)
	if hasScope {
		scopeCommands = evidenceCLIScopeCommands(index.commands, o, scope)
		if len(scopeCommands) == 0 {
			return uncovered(fmt.Sprintf("its command `%s` is not one the ledger lists: bind a case", scope))
		}
	}
	flagFile := evidenceCLIFileOf(o)
	slice := func(i int, c evidenceCLIPrepared) ([]string, bool) {
		window := index.wins[i]
		if !hasScope {
			if window.Kind == evidenceCLIWinOne && index.subcommandOwnsOptions {
				named := index.commands[window.Command]
				shadowed := false
				for _, declared := range index.declared {
					if declared.File != named.File || declared.Scope == nil || *declared.Scope != named.Name {
						continue
					}
					for _, token := range declared.Tokens {
						for _, mine := range tokens {
							if token == mine {
								shadowed = true
								break
							}
						}
						if shadowed {
							break
						}
					}
					if shadowed {
						break
					}
				}
				if named.File == flagFile && !shadowed {
					return c.Args, true
				}
				return nil, false
			}
			if window.Kind == evidenceCLIWinMany && index.subcommandOwnsOptions {
				return nil, false
			}
			return c.Args, true
		}
		if window.Kind == evidenceCLIWinOne && containsEvidenceCLIInt(scopeCommands, window.Command) &&
			window.After <= len(c.Args) {
			return c.Args[window.After:], true
		}
		return nil, false
	}
	cases := make(map[string]bool)
	afterOption := make(map[string]bool)
	for i, c := range index.cases {
		if c.Unread != "" {
			continue
		}
		args, ok := slice(i, c)
		if !ok {
			continue
		}
		switch evidenceCLIFlagHitOf(args, tokens) {
		case evidenceCLIFlagNamed:
			cases[c.Reference] = true
		case evidenceCLIFlagAfterOption:
			afterOption[c.Reference] = true
		}
	}
	if len(cases) > 0 {
		return evidenceCLIVerdict{Rule: "cli-flag", Cases: sortedEvidenceCLIKeys(cases)}
	}
	at := ""
	if hasScope {
		at = fmt.Sprintf(" of `%s`", scope)
	}
	unread := index.evidenceCLIUnreadNote(func(i int, c evidenceCLIPrepared) bool {
		args, ok := slice(i, c)
		return ok && evidenceCLIFlagHitOf(args, tokens) != evidenceCLIFlagAbsent
	})
	if unread != "" {
		return uncovered(unread + ": bind a case")
	}
	if len(afterOption) == 0 {
		return uncovered(fmt.Sprintf("no recorded case passes `%s`%s", name, at))
	}
	return uncovered(fmt.Sprintf("`%s`%s appears only right after an option that may take it as a value (%s)",
		name, at, evidenceCLICite(sortedEvidenceCLIKeys(afterOption))))
}

// env is upstream cli::Index::env: the read cases that set the environment variable to a
// non-empty value, or why no case does.
func (index evidenceCLIIndex) env(o Obligation) evidenceCLIVerdict {
	candidate := evidenceCLIJSON(struct {
		Args []string          `json:"args"`
		Env  map[string]string `json:"env"`
	}{[]string{}, map[string]string{o.Name: "<value>"}})
	cases := make(map[string]bool)
	empty := make(map[string]bool)
	for _, c := range index.cases {
		if c.Unread != "" {
			continue
		}
		if value, ok := c.Env[o.Name]; ok {
			if strings.TrimSpace(value) != "" {
				cases[c.Reference] = true
			} else {
				empty[c.Reference] = true
			}
		}
	}
	if len(cases) > 0 {
		return evidenceCLIVerdict{Rule: "cli-env", Cases: sortedEvidenceCLIKeys(cases)}
	}
	unread := index.evidenceCLIUnreadNote(func(_ int, c evidenceCLIPrepared) bool {
		value, ok := c.Env[o.Name]
		return ok && strings.TrimSpace(value) != ""
	})
	note := ""
	switch {
	case unread != "":
		note = unread + ": bind a case"
	case len(empty) == 0:
		note = fmt.Sprintf("no recorded CLI case sets `%s`", o.Name)
	default:
		note = fmt.Sprintf("`%s` set to an empty value in %s", o.Name,
			evidenceCLICite(sortedEvidenceCLIKeys(empty)))
	}
	return evidenceCLIVerdict{Note: note, Candidate: candidate}
}
