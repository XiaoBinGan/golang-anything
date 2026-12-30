package ts

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// NodeEmitsWarning is the warning an export that calls process.emitWarning carries.
const NodeEmitsWarning = "calls `process.emitWarning`: the port emits no warning, so " +
	"`process.on('warning')` listeners never see it, and under `--throw-deprecation` a " +
	"`DeprecationWarning` is thrown as an uncaught exception, so behavior can differ"

// tsMutators are container methods that change the receiver in place.
var tsMutators = map[string]bool{
	"push": true, "pop": true, "shift": true, "unshift": true, "splice": true,
	"sort": true, "reverse": true, "fill": true, "copywithin": true, "set": true,
	"add": true, "delete": true, "clear": true, "append": true, "extend": true,
	"insert": true, "remove": true, "discard": true, "update": true,
	"setdefault": true, "popitem": true, "popleft": true, "appendleft": true,
	"extendleft": true, "put": true, "putall": true, "putifabsent": true,
	"addall": true, "removeall": true, "retainall": true, "removeif": true,
	"offer": true, "poll": true, "addfirst": true, "addlast": true,
	"removefirst": true, "removelast": true, "addrange": true, "removeat": true,
	"removerange": true, "setlength": true, "sortby": true, "sortwith": true,
	"shuffle": true, "swap": true, "prepend": true, "delete_at": true,
	"delete_if": true, "keep_if": true, "store": true, "write": true,
}

var tsPrints = []string{
	"console.log(", "console.error(", "console.warn(", "console.info(",
	"console.debug(", "console.table(", "console.dir(", "console.dirxml(",
	"console.count(", "console.group(", "console.groupCollapsed(",
	"console.timeEnd(", "console.timeLog(", "console.trace(", "console.assert(",
	"process.stdout.write(", "process.stderr.write(",
}

var tsStdoutPrinters = map[string]bool{
	"console.log(": true, "console.info(": true, "console.debug(": true,
	"console.dir(": true, "console.dirxml(": true, "process.stdout.write(": true,
}

var tsEnvironment = []string{
	"process.env",
	"process.cwd(",
	"path.resolve(",
	"path.posix.resolve(",
	"path.win32.resolve(",
	"os.homedir(",
	"os.hostname(",
	"os.tmpdir(",
	"os.userInfo(",
	"process.pid",
	"process.ppid",
	"process.argv",
	"process.argv0",
	"process.execArgv",
	"process.execPath",
	"process.getuid(",
	"process.geteuid(",
	"process.getgid(",
	"process.getegid(",
	"process.getgroups(",
	"os.cpus(",
	"os.availableParallelism(",
	"os.freemem(",
	"os.totalmem(",
	"os.loadavg(",
	"os.uptime(",
	"os.platform(",
	"os.type(",
	"os.release(",
	"os.version(",
	"os.arch(",
	"os.machine(",
	"os.networkInterfaces(",
	"process.platform",
	"process.arch",
	"process.version",
	"process.versions",
	"process.memoryUsage",
	"process.cpuUsage",
	"process.resourceUsage",
}

var tsClockAndRandom = []string{
	"Date.now(",
	"new Date(",
	"Math.random(",
	"performance.now(",
	"crypto.randomUUID(",
	"crypto.getRandomValues(",
	"crypto.randomBytes(",
	"crypto.randomFillSync(",
	"crypto.randomFill(",
	"crypto.randomInt(",
	"process.hrtime",
	"process.uptime(",
	"Date(",
}

var tsWholeMembers = map[string]bool{
	"process.pid": true, "process.ppid": true, "process.argv": true,
	"process.argv0": true, "process.execArgv": true, "process.execPath": true,
	"process.platform": true, "process.arch": true, "process.version": true,
	"process.versions": true, "process.memoryUsage": true,
	"process.cpuUsage": true, "process.resourceUsage": true,
}

// ObservedEffects returns what a TS/JS function body changes in place and whether it writes to
// standard output. Value parameters (strings, numbers, booleans and bigints) cannot change in
// place and are not reported. The scan ignores comments and string literal text.
func ObservedEffects(params []Param, code string) ([]string, bool) {
	names := make([]string, 0, len(params))
	for _, p := range params {
		switch p.Type {
		case "string", "number", "boolean", "bigint":
			continue
		}
		names = append(names, p.Name)
	}
	return tsObserved(names, code, nil)
}

func tsIsIdentRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '$'
}

func tsStartsWithIdent(s string) bool {
	if s == "" {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s)
	return tsIsIdentRune(r)
}

func tsLastRune(s string) (rune, bool) {
	if s == "" {
		return 0, false
	}
	r, _ := utf8.DecodeLastRuneInString(s)
	return r, true
}

func tsTrimSpaceTabs(s string) string { return strings.TrimLeft(s, " \t") }

// tsFindAll finds needle in hay where it does not continue a longer identifier on the left or
// right, and where a call needle (one ending in `(`) is followed by an opening parenthesis.
func tsFindAll(hay, needle string) []int {
	if needle == "" {
		return nil
	}
	out := make([]int, 0, 1)
	last, _ := tsLastRune(needle)
	method := strings.HasPrefix(needle, ".") && tsIsIdentRune(last)
	whole := tsWholeMembers[needle]
	search := needle
	callOpen := false
	if strings.HasSuffix(needle, "(") && len(needle) > 1 {
		search = needle[:len(needle)-1]
		callOpen = true
	}
	first, _ := utf8.DecodeRuneInString(needle)
	for pos := 0; pos+len(search) <= len(hay); {
		rel := strings.Index(hay[pos:], search)
		if rel < 0 {
			break
		}
		i := pos + rel
		pos = i + len(search)
		before := hay[:i]
		rest := hay[i+len(search):]
		spread := strings.HasSuffix(before, "...")
		continues := false
		if prev, ok := tsLastRune(before); ok {
			if tsIsIdentRune(first) && tsIsIdentRune(prev) && !spread {
				continues = true
			}
			if strings.HasSuffix(before, ".") && !spread {
				continues = true
			}
		}
		callOK := !callOpen || strings.HasPrefix(tsTrimSpaceTabs(rest), "(")
		longer := (method || whole) && tsStartsWithIdent(rest)
		if !continues && callOK && !longer {
			out = append(out, i)
		}
	}
	return out
}

// tsCallArgs returns the arguments after a call's `(`, allowing spaces and tabs before it.
func tsCallArgs(rest string) (string, bool) {
	r := tsTrimSpaceTabs(rest)
	if !strings.HasPrefix(r, "(") {
		return "", false
	}
	return r[1:], true
}

func tsFindOpen(hay, needle string) bool { return len(tsFindAll(hay, needle)) > 0 }

func tsAfterBrackets(s string) (string, bool) {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return s[i+1:], true
			}
		}
	}
	return "", false
}

func tsAssigns(after string) bool {
	a := strings.TrimLeft(after, " \t")
	if a == "" {
		return false
	}
	first := a[0]
	second := byte(0)
	if len(a) > 1 {
		second = a[1]
	}
	switch first {
	case '=':
		return second != '=' && second != '>' && second != '~'
	case '+', '-':
		return second == '=' || second == first
	case '*', '/', '%', '|', '&', '^':
		return second == '='
	case '<', '>':
		return strings.HasPrefix(a, "<<=") || strings.HasPrefix(a, ">>=")
	default:
		return false
	}
}

func tsThroughRestCopy(after string) string {
	after = strings.TrimLeftFunc(after, unicode.IsSpace)
	var tail string
	if strings.HasPrefix(after, ".") {
		member := strings.TrimLeftFunc(after[1:], unicode.IsSpace)
		member = strings.TrimLeftFunc(member, tsIsIdentRune)
		tail = member
	} else if strings.HasPrefix(after, "[") {
		var ok bool
		tail, ok = tsAfterBrackets(after)
		if !ok {
			return ""
		}
	} else {
		return ""
	}
	tail = strings.TrimLeftFunc(tail, unicode.IsSpace)
	if strings.HasPrefix(tail, ".") || strings.HasPrefix(tail, "[") {
		return tail
	}
	return ""
}

func tsMutatedParam(params []string, code string, copies map[string]bool) string {
	for _, p := range params {
		if p == "" {
			continue
		}
		found := func(what string) string {
			return fmt.Sprintf("mutates its argument `%s` in place (%s)", p, what)
		}
		for _, at := range tsFindAll(code, p) {
			after := code[at+len(p):]
			if tsStartsWithIdent(after) {
				continue
			}
			if copies[p] {
				nested := tsThroughRestCopy(after)
				if nested == "" {
					continue
				}
				after = nested
			}
			member := ""
			switch {
			case strings.HasPrefix(after, "."):
				member = after[1:]
			case strings.HasPrefix(after, "->"):
				member = after[2:]
			case strings.HasPrefix(after, "?."):
				member = after[2:]
			}
			if member != "" {
				end := 0
				for end < len(member) {
					r, size := utf8.DecodeRuneInString(member[end:])
					if !tsIsIdentRune(r) {
						break
					}
					end += size
				}
				method := member[:end]
				tail := tsTrimSpaceTabs(member[end:])
				if _, ok := tsCallArgs(tail); ok || strings.HasPrefix(tail, "!") {
					lower := strings.ToLower(method)
					setter := strings.HasPrefix(method, "set") && len(method) > 3 &&
						method[3] >= 'A' && method[3] <= 'Z'
					if tsMutators[lower] || setter {
						return found(fmt.Sprintf(".%s()", method))
					}
				} else if tsAssigns(tail) {
					return found(fmt.Sprintf("assigns `%s`", method))
				}
				rest := tail
				for strings.HasPrefix(rest, ".") {
					r := rest[1:]
					e := 0
					for e < len(r) {
						ru, size := utf8.DecodeRuneInString(r[e:])
						if !tsIsIdentRune(ru) {
							break
						}
						e += size
					}
					rest = r[e:]
				}
				if len(rest) != len(tail) && tsAssigns(rest) {
					return found("assigns a field")
				}
				if strings.HasPrefix(rest, "[") {
					if r, ok := tsAfterBrackets(rest); ok && tsAssigns(r) {
						return found("assigns an element")
					}
				}
			} else if strings.HasPrefix(after, "[") {
				if r, ok := tsAfterBrackets(after); ok && tsAssigns(r) {
					return found("assigns an element")
				}
			}
		}
		for _, pat := range []string{"del " + p, "delete " + p} {
			for _, at := range tsFindAll(code, pat) {
				after := code[at+len(pat):]
				if tsStartsWithIdent(after) {
					continue
				}
				if copies[p] && tsThroughRestCopy(after) == "" {
					continue
				}
				return found("deletes from it")
			}
		}
	}
	return ""
}

func tsObserved(params []string, code string, copies []string) ([]string, bool) {
	code = tsBlank(code)
	copySet := make(map[string]bool, len(copies))
	for _, c := range copies {
		copySet[c] = true
	}
	var mutates []string
	for _, p := range params {
		if p == "" {
			continue
		}
		if tsMutatedParam([]string{p}, code, copySet) != "" {
			mutates = append(mutates, p)
		}
	}
	prints := false
	for _, p := range tsPrints {
		if tsStdoutPrinters[p] && tsFindOpen(code, p) {
			prints = true
			break
		}
	}
	if mutates == nil {
		mutates = []string{}
	}
	return mutates, prints
}

func tsSqueezeDots(code string) string {
	var out strings.Builder
	s := code
	for {
		at := strings.IndexFunc(s, unicode.IsSpace)
		if at < 0 {
			out.WriteString(s)
			return out.String()
		}
		out.WriteString(s[:at])
		tail := strings.TrimLeftFunc(s[at:], unicode.IsSpace)
		gap := s[at : len(s)-len(tail)]
		joined := strings.HasSuffix(out.String(), ".")
		if !joined && strings.HasPrefix(tail, ".") && !strings.HasPrefix(tail, "..") {
			joined = true
		}
		if !joined {
			out.WriteString(gap)
		}
		s = tail
	}
}

func tsUnobservedPrint(code string, reviewStdout bool) string {
	for _, p := range tsPrints {
		found := tsFindOpen(code, p)
		if reviewStdout && tsStdoutPrinters[p] {
			// Standard output is observed by the recorder, so only other streams block.
			found = false
		}
		if found {
			return strings.TrimRight(p, "( .")
		}
	}
	return ""
}

func tsCheckEffects(params []string, code string, observed, reviewStdout bool) string {
	code = tsBlank(code)
	if !observed {
		if why := tsMutatedParam(params, code, nil); why != "" {
			return why + ": the recording only compares return values, not the arguments after the call"
		}
	}
	state := tsSqueezeDots(code)
	find := func(needles []string) string {
		for _, n := range needles {
			if (containsString(params, "process") && strings.HasPrefix(n, "process.")) ||
				(containsString(params, "os") && strings.HasPrefix(n, "os.")) {
				continue
			}
			if tsFindOpen(state, n) {
				return strings.TrimRight(n, "( .")
			}
		}
		return ""
	}
	if what := find(tsEnvironment); what != "" {
		return fmt.Sprintf("reads the environment (`%s`): the recording would hold this machine's value", what)
	}
	if len(params) == 0 {
		if what := find(tsClockAndRandom); what != "" {
			return fmt.Sprintf("takes nothing and reads the clock or randomness (`%s`): one recorded case is one moment", what)
		}
	}
	if p := tsUnobservedPrint(code, reviewStdout); p != "" {
		return fmt.Sprintf("prints (`%s`): the recording only compares return values, not output", p)
	}
	return ""
}

func containsString(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}

// tsFunctionReason is why a top-level function cannot be checked by its return value alone:
// stdout and argument mutations are observed by the recorder, other output and state reads are not.
func tsFunctionReason(params []string, code string) string {
	return tsCheckEffects(params, code, true, true)
}

// tsReason is the stricter check for class methods, which the class recorder does not observe.
func tsReason(params []string, code string) string {
	return tsCheckEffects(params, code, false, false)
}

// tsConstructorReason rejects argument mutations and non-stdout output from a constructor.
func tsConstructorReason(params []string, code string) string {
	return tsCheckEffects(params, code, false, true)
}

// tsReturnsNothingReason is upstream's shared reason for an export whose return value cannot
// show whether the port did anything: a function that returns nothing is matched by a port that
// does nothing. A recorder that sees the arguments after the call and standard output still
// observes printing and mutation, so those exports are bridged.
const tsReturnsNothingReason = "returns nothing: the recording only compares return values, so a port that does nothing would pass"

// tsReturnsNothing reports whether a return type names no value. The Promise wrapper of an
// async function is unwrapped, as upstream's shared returns_nothing rule does.
func tsReturnsNothing(returns string) bool {
	inner := strings.TrimSpace(returns)
	if strings.HasPrefix(inner, "Promise<") && strings.HasSuffix(inner, ">") {
		inner = strings.TrimSpace(inner[len("Promise<") : len(inner)-1])
	}
	switch inner {
	case "void", "undefined", "null", "never":
		return true
	}
	return false
}

// tsUnobservedBlocker keeps a function that returns nothing unless the recorder observes what
// it did through a changed argument or standard output, matching upstream's js_only_reason for
// an export without a signature reason.
func tsUnobservedBlocker(blocker, returns string, mutates []string, prints bool) string {
	if blocker != "" || len(mutates) > 0 || prints || !tsReturnsNothing(returns) {
		return blocker
	}
	return tsReturnsNothingReason
}

// tsCalledParam reports an untyped parameter the body calls (or hands to a callback-taking
// method), since a function value cannot cross the bridge as data.
func tsCalledParam(untyped []string, code string) string {
	code = tsBlank(code)
	handedTo := []string{
		".map(", ".forEach(", ".filter(", ".reduce(", ".some(", ".every(", ".find(",
		".findIndex(", ".flatMap(", ".sort(", ".then(", ".catch(", ".replace(", ".replaceAll(",
	}
	for _, name := range untyped {
		for _, m := range handedTo {
			for pos := 0; pos < len(code); {
				rel := strings.Index(code[pos:], m)
				if rel < 0 {
					break
				}
				i := pos + rel
				pos = i + len(m)
				arg := code[i+len(m):]
				trimmed := strings.TrimLeft(arg, " \t\r\n")
				if strings.HasPrefix(trimmed, name) && !tsStartsWithIdent(trimmed[len(name):]) {
					return fmt.Sprintf("hands its parameter `%s` to a method that calls it: a function value cannot cross the bridge", name)
				}
			}
		}
		for _, at := range tsFindAll(code, name) {
			after := code[at+len(name):]
			if _, ok := tsCallArgs(after); !ok || tsStartsWithIdent(after) {
				continue
			}
			lineStart := strings.LastIndexByte(code[:at], '\n') + 1
			head := strings.TrimRight(code[lineStart:at], " \t")
			if !strings.HasSuffix(head, "function") && !strings.HasSuffix(head, "function*") {
				return fmt.Sprintf("calls its parameter `%s`: a function value cannot cross the bridge", name)
			}
			break
		}
	}
	return ""
}

func tsProcessNames(aliases map[string]string) []string {
	out := []string{"process.emitWarning("}
	for local, full := range aliases {
		if full == "process" {
			out = append(out, local+".emitWarning(")
		} else if strings.HasPrefix(full, "process.") && strings.TrimPrefix(full, "process.") == "emitWarning" {
			out = append(out, local+"(")
		}
	}
	return out
}

func tsPortWarnings(code string, aliases map[string]string) []string {
	code = tsBlank(code)
	for _, name := range tsProcessNames(aliases) {
		if tsFindOpen(code, name) {
			return []string{NodeEmitsWarning}
		}
	}
	return nil
}

// tsSplitBlank blanks comments and the text inside string literals, keeping template
// interpolation code visible and every byte offset and line break in place.
func tsBlank(code string) string {
	b := []byte(code)
	out := append([]byte(nil), b...)
	blankRange := func(from, to int) {
		if from < 0 {
			from = 0
		}
		if to > len(out) {
			to = len(out)
		}
		for k := from; k < to; k++ {
			if out[k] != '\n' {
				if out[k] < 0x80 {
					out[k] = ' '
				} else {
					out[k] = '?'
				}
			}
		}
	}
	for i := 0; i < len(b); {
		if strings.HasPrefix(code[i:], "//") {
			end := len(b)
			if nl := strings.IndexByte(code[i:], '\n'); nl >= 0 {
				end = i + nl
			}
			blankRange(i, end)
			i = end
			continue
		}
		if strings.HasPrefix(code[i:], "/*") {
			end := len(b)
			if close := strings.Index(code[i+2:], "*/"); close >= 0 {
				end = i + 2 + close + 2
			}
			blankRange(i, end)
			i = end
			continue
		}
		if b[i] == '/' && tsRegexCanStart(out[:i]) {
			if end, ok := tsRegexEnd(b, i); ok {
				blankRange(i+1, end-1)
				i = end
				continue
			}
		}
		if b[i] == '"' || b[i] == '\'' || b[i] == '`' {
			quote := b[i]
			j := i + 1
			type span struct{ from, to int }
			var kept []span
			for j < len(b) {
				if quote == '`' && strings.HasPrefix(code[j:], "${") {
					if end := tsInterpolationEnd(b, j); end > 0 {
						kept = append(kept, span{j, end})
						j = end
						continue
					}
				}
				if b[j] == '\n' && quote != '`' {
					break
				}
				if b[j] == '\\' {
					j += 2
					continue
				}
				if b[j] == quote {
					break
				}
				j++
			}
			end := j
			if end > len(b) {
				end = len(b)
			}
			from := i + 1
			for _, k := range kept {
				blankRange(from, k.from)
				from = k.to
			}
			blankRange(from, end)
			i = (end + 1)
			if i > len(b) {
				i = len(b)
			}
			continue
		}
		i++
	}
	return string(out)
}

func tsRegexCanStart(before []byte) bool {
	text := strings.TrimRight(string(before), " \t\r\n\v\f")
	if text == "" {
		return true
	}
	last := text[len(text)-1]
	if (last >= 'a' && last <= 'z') || (last >= 'A' && last <= 'Z') ||
		(last >= '0' && last <= '9') || last == '_' || last == '$' {
		start := len(text)
		for start > 0 {
			c := text[start-1]
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
				(c >= '0' && c <= '9') || c == '_' || c == '$') {
				break
			}
			start--
		}
		switch text[start:] {
		case "return", "typeof", "instanceof", "in", "of", "new", "delete",
			"void", "throw", "case", "do", "else", "yield", "await":
			return true
		}
		return false
	}
	if strings.HasSuffix(text, "++") || strings.HasSuffix(text, "--") {
		return false
	}
	if last == '!' && len(text) > 1 {
		c := text[len(text)-2]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '_' || c == '$' || c == ')' || c == ']' {
			return false
		}
	}
	return strings.IndexByte("(,=:[!&|?{};+-*%<>~^", last) >= 0
}

func tsRegexEnd(b []byte, open int) (int, bool) {
	class := false
	for j := open + 1; j < len(b); j++ {
		switch b[j] {
		case '\n':
			return 0, false
		case '\\':
			j++
		case '[':
			class = true
		case ']':
			class = false
		case '/':
			if !class {
				return j + 1, true
			}
		}
	}
	return 0, false
}

// tsInterpolationEnd returns the offset just past the closing `}` of a template
// interpolation that starts at at, or 0 when it never closes.
func tsInterpolationEnd(b []byte, at int) int {
	if !strings.HasPrefix(string(b[at:]), "${") {
		return 0
	}
	depth := 1
	k := at + 2
	for k < len(b) {
		if b[k] == '/' && k+1 < len(b) && b[k+1] == '*' {
			close := strings.Index(string(b[k+2:]), "*/")
			if close < 0 {
				return 0
			}
			k += 2 + close + 2
			continue
		}
		if b[k] == '/' && k+1 < len(b) && b[k+1] == '/' {
			nl := strings.IndexByte(string(b[k:]), '\n')
			if nl < 0 {
				return 0
			}
			k += nl
			continue
		}
		switch b[k] {
		case '"', '\'':
			q := b[k]
			k++
			for k < len(b) && b[k] != q && b[k] != '\n' {
				if b[k] == '\\' {
					k++
				}
				k++
			}
		case '`':
			q := b[k]
			k++
			for k < len(b) && b[k] != q && b[k] != '\n' {
				if b[k] == '\\' {
					k++
				}
				k++
			}
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return k + 1
			}
		}
		k++
	}
	return 0
}
