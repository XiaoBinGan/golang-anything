//go:build cgo

package obligations

import (
	"strings"
	"unicode"

	sitter "github.com/smacker/go-tree-sitter"
)

// This file ports upstream src/obligations/python/expand.rs: environment variables expanded by a
// shell or os.path.expandvars, and the standard-library calls that read named variables when the
// call supplies no replacement. It is the environment effect half that os.environ/getenv alone
// does not cover.

const (
	pyShellNotLiteral      = "a command run by a shell is not a string literal; the environment variables it expands are not enumerated"
	pyShellMaybe           = "a command may be run by a shell (shell= is not a literal); the environment variables it expands are not enumerated"
	pyShellEnv             = "a command run by a shell is given an environment that is not a literal; which variables it expands from the environment is not known"
	pyExpandvarsNotLiteral = "a string whose environment variables are expanded (expandvars) is not a literal; they are not enumerated"
	pyExpanduserNotLiteral = "a path is expanded with expanduser; whether it reads the home directory variable is not known"
)

var (
	pyTmpNames     = []string{"TMPDIR", "TEMP", "TMP"}
	pyGettextNames = []string{"LANGUAGE", "LC_ALL", "LC_MESSAGES", "LANG"}
	pyShellNames   = []string{"sh", "bash", "zsh", "dash", "ksh", "ash", "mksh"}
)

type pyStdlibRead struct {
	qualified   string
	names       []string
	hasOverride bool
	index       int
	keyword     string
}

// The standard-library functions (Python 3.13) that read the variables listed when the argument
// that replaces them is missing or is None.
var pyStdlibReads = []pyStdlibRead{
	{"getpass.getuser", []string{"LOGNAME", "USER", "LNAME", "USERNAME"}, false, 0, ""},
	{"tempfile.gettempdir", pyTmpNames, false, 0, ""},
	{"tempfile.gettempdirb", pyTmpNames, false, 0, ""},
	{"tempfile.mkstemp", pyTmpNames, true, 2, "dir"},
	{"tempfile.mkdtemp", pyTmpNames, true, 2, "dir"},
	{"tempfile.mktemp", pyTmpNames, true, 2, "dir"},
	{"tempfile.TemporaryDirectory", pyTmpNames, true, 2, "dir"},
	{"tempfile.TemporaryFile", pyTmpNames, true, 6, "dir"},
	{"tempfile.NamedTemporaryFile", pyTmpNames, true, 6, "dir"},
	{"tempfile.SpooledTemporaryFile", pyTmpNames, true, 7, "dir"},
	{"webbrowser.open", []string{"BROWSER"}, false, 0, ""},
	{"webbrowser.open_new", []string{"BROWSER"}, false, 0, ""},
	{"webbrowser.open_new_tab", []string{"BROWSER"}, false, 0, ""},
	{"webbrowser.get", []string{"BROWSER"}, false, 0, ""},
	{"shutil.get_terminal_size", []string{"COLUMNS", "LINES"}, false, 0, ""},
	{"locale.getdefaultlocale", []string{"LC_ALL", "LC_CTYPE", "LANG", "LANGUAGE"}, true, 0, "envvars"},
	{"gettext.find", pyGettextNames, true, 2, "languages"},
	{"gettext.translation", pyGettextNames, true, 2, "languages"},
	{"gettext.install", pyGettextNames, false, 0, ""},
	{"time.tzset", []string{"TZ"}, false, 0, ""},
	{"shutil.which", []string{"PATH", "PATHEXT"}, true, 2, "path"},
	{"os.get_exec_path", []string{"PATH"}, true, 0, "env"},
}

// expansionCall handles the calls that expand environment variables or read named variables on
// behalf of the application.
func (c *pythonContext) expansionCall(call *sitter.Node) {
	function := pyField(call, "function")
	if function == nil {
		return
	}
	args := c.args(call)
	at := pyLine(call)
	if qualified := c.qualify(function); qualified != "" {
		c.qualifiedExpansion(qualified, args, at)
		return
	}
	receiver, method, ok := pyCallMethod(call, c.source)
	if !ok {
		return
	}
	switch method {
	case "subprocess_shell":
		c.shellCommand(pyArgAt(args, 1, "cmd"), args, at, "loop.subprocess_shell")
	case "expanduser":
		if len(args.positional) != 0 || !c.importsModule("pathlib") {
			return
		}
		var literal *sitter.Node
		if receiver.Type() == "call" {
			fn := pyField(receiver, "function")
			if qualified := c.qualify(fn); qualified != "" && pyHead(qualified) == "pathlib" {
				recvArgs := c.args(receiver)
				literal = recvArgs.positionalAt(0)
			}
		}
		unknown := literal == nil
		c.expanduser(literal, []string{"HOME", "USERPROFILE"}, at, "Path.expanduser", unknown)
	}
}

func (c *pythonContext) qualifiedExpansion(qualified string, args pyArgs, at uint32) {
	switch qualified {
	case "os.path.expandvars", "posixpath.expandvars", "ntpath.expandvars":
		node := pyArgAt(args, 0, "path")
		if node == nil {
			return
		}
		text, ok := c.literalString(node)
		if !ok {
			c.unresolved(FamilyEnv, at, pyExpandvarsNotLiteral)
			return
		}
		detail := "expanded by " + qualified
		for _, name := range pyExpandvarsNames(text, strings.HasPrefix(qualified, "ntpath")) {
			value := detail
			c.found(FamilyEnv, name, at, nil, &value)
		}
	case "os.system", "os.popen", "posix.system", "nt.system":
		command := pyArgAt(args, 0, "command")
		if command == nil {
			command = args.keyword("cmd")
		}
		c.shellCommand(command, args, at, qualified)
	case "subprocess.getoutput", "subprocess.getstatusoutput":
		c.shellCommand(pyArgAt(args, 0, "cmd"), args, at, qualified)
	case "asyncio.create_subprocess_shell":
		c.shellCommand(pyArgAt(args, 0, "cmd"), args, at, qualified)
	case "subprocess.run", "subprocess.call", "subprocess.check_call", "subprocess.check_output", "subprocess.Popen":
		c.subprocess(args, at, qualified)
	case "asyncio.create_subprocess_exec":
		c.shellList(args.positional, args, at, qualified)
	case "os.path.expanduser", "pathlib.Path.home", "pathlib.PosixPath.home", "pathlib.WindowsPath.home":
		home := pyLast(qualified) == "home"
		var path *sitter.Node
		if !home {
			path = pyArgAt(args, 0, "path")
		}
		c.expanduser(path, []string{"HOME", "USERPROFILE"}, at, qualified, !home && path == nil)
	case "posixpath.expanduser":
		c.expanduser(pyArgAt(args, 0, "path"), []string{"HOME"}, at, qualified, false)
	case "ntpath.expanduser":
		c.expanduser(pyArgAt(args, 0, "path"), []string{"USERPROFILE"}, at, qualified, false)
	case "locale.setlocale":
		location := pyArgAt(args, 1, "locale")
		if empty, ok := c.literalString(location); ok && empty == "" {
			c.unresolved(FamilyEnv, at,
				"the locale is taken from the environment (setlocale with \"\"): LC_ALL, the category's LC_* variable and LANG")
		}
	default:
		c.stdlibRead(qualified, args, at)
	}
}

// stdlibRead files the variables of one pyStdlibReads entry, unless the call supplies the
// argument that replaces them.
func (c *pythonContext) stdlibRead(qualified string, args pyArgs, at uint32) {
	var entry *pyStdlibRead
	for i := range pyStdlibReads {
		if pyStdlibReads[i].qualified == qualified {
			entry = &pyStdlibReads[i]
			break
		}
	}
	if entry == nil {
		return
	}
	if entry.hasOverride {
		override := pyArgAt(args, entry.index, entry.keyword)
		if override != nil && pyText(override, c.source) != "None" {
			return
		}
	}
	if qualified == "shutil.which" {
		if command, ok := c.literalString(pyArgAt(args, 0, "cmd")); ok && strings.ContainsAny(command, `/\`) {
			return
		}
	}
	c.recognised(FamilyEnv, pyHead(qualified))
	for _, name := range entry.names {
		detail := "read by " + qualified
		if name == "PATHEXT" {
			detail = "read by " + qualified + " on Windows"
		}
		value := detail
		c.found(FamilyEnv, name, at, nil, &value)
	}
}

// expanduser files HOME/USERPROFILE only when the path is "~", "~/..." or "~\\...", and a site
// when the path is computed.
func (c *pythonContext) expanduser(path *sitter.Node, names []string, at uint32, what string, unknown bool) {
	tilde := false
	if path == nil {
		if unknown {
			c.unresolved(FamilyEnv, at, pyExpanduserNotLiteral)
			return
		}
		tilde = true
	} else {
		text, ok := c.literalString(path)
		if !ok {
			c.unresolved(FamilyEnv, at, pyExpanduserNotLiteral)
			return
		}
		tilde = text == "~" || strings.HasPrefix(text, "~/") || strings.HasPrefix(text, `~\`)
	}
	if !tilde {
		return
	}
	for _, name := range names {
		detail := "read by " + what
		if name == "USERPROFILE" && len(names) > 1 {
			detail += " on Windows"
		}
		value := detail
		c.found(FamilyEnv, name, at, nil, &value)
	}
}

// subprocess handles subprocess.run and its siblings: shell=True runs the command string through
// the shell, and a list ["sh", "-c", "..."] does the same without the flag.
func (c *pythonContext) subprocess(args pyArgs, at uint32, what string) {
	command := pyArgAt(args, 0, "args")
	shell := args.keyword("shell")
	if shell == nil {
		if command != nil && (command.Type() == "list" || command.Type() == "tuple") {
			c.shellList(pyNamedNonComment(command), args, at, what)
		}
		return
	}
	switch pyText(shell, c.source) {
	case "True":
		c.shellCommand(command, args, at, what)
	case "False", "0", "None":
		if command != nil && (command.Type() == "list" || command.Type() == "tuple") {
			c.shellList(pyNamedNonComment(command), args, at, what)
		}
	default:
		expands := false
		if text, ok := c.literalString(command); ok {
			scan := pyShellScanNames(text)
			expands = len(scan.names) != 0 || scan.opaque != ""
		} else if command != nil && command.Type() != "list" && command.Type() != "tuple" {
			expands = true
		}
		if expands {
			c.unresolved(FamilyEnv, at, pyShellMaybe)
		}
	}
}

func pyNamedNonComment(node *sitter.Node) []*sitter.Node {
	out := make([]*sitter.Node, 0)
	for _, child := range pyNamed(node) {
		if child.Type() != "comment" {
			out = append(out, child)
		}
	}
	return out
}

// shellList handles ["sh", "-c", "cmd"] and create_subprocess_exec: the first program is a shell
// and an option containing c names the command string. Other programs run without a shell.
func (c *pythonContext) shellList(items []*sitter.Node, args pyArgs, at uint32, what string) {
	if len(items) == 0 {
		return
	}
	program, ok := c.literalString(items[0])
	if !ok {
		return
	}
	base := program
	if slash := strings.LastIndexByte(program, '/'); slash >= 0 {
		base = program[slash+1:]
	}
	if !pyListContains(pyShellNames, base) {
		return
	}
	for i := 1; i < len(items); i++ {
		option, ok := c.literalString(items[i])
		if !ok {
			continue
		}
		if strings.HasPrefix(option, "-") && !strings.HasPrefix(option, "--") && strings.Contains(option, "c") {
			if i+1 < len(items) {
				c.shellCommand(items[i+1], args, at, what)
				return
			}
		}
	}
}

// shellCommand files the environment variables expanded by a literal shell command, or a site when
// the command is computed. A literal env= dictionary replaces the shell environment.
func (c *pythonContext) shellCommand(command *sitter.Node, args pyArgs, at uint32, what string) {
	if command == nil {
		return
	}
	if command.Type() == "list" || command.Type() == "tuple" {
		items := pyNamedNonComment(command)
		if len(items) == 0 {
			return
		}
		command = items[0]
	}
	text, ok := c.literalString(command)
	if !ok {
		c.unresolved(FamilyEnv, at, pyShellNotLiteral)
		return
	}
	scan := pyShellScanNames(text)
	if scan.opaque != "" {
		c.unresolved(FamilyEnv, at, scan.opaque)
	}
	if len(scan.names) == 0 {
		return
	}
	names := append([]string(nil), scan.names...)
	if env := args.keyword("env"); env != nil {
		if env.Type() != "dictionary" {
			c.unresolved(FamilyEnv, at, pyShellEnv)
			return
		}
		splat := false
		for _, pair := range pyNamed(env) {
			switch pair.Type() {
			case "pair":
				if key, ok := c.literalString(pyField(pair, "key")); ok {
					filtered := names[:0]
					for _, name := range names {
						if name != key {
							filtered = append(filtered, name)
						}
					}
					names = filtered
				}
			case "dictionary_splat":
				splat = true
			}
		}
		if !splat {
			return
		}
	}
	c.recognised(FamilyEnv, "os")
	detail := "expanded by the shell in " + what
	for _, name := range names {
		value := detail
		c.found(FamilyEnv, name, at, nil, &value)
	}
}

// pyShellScanResult is what a shell command reads from the environment: named expansions in
// order without duplicates, and the reason for an expansion that cannot be named.
type pyShellScanResult struct {
	names  []string
	opaque string
}

// pyShellScanNames reads $NAME, ${NAME}, ${NAME:-default} and a leading ~; shell parameters,
// single-quoted text, escaped characters and variables the command assigns itself are not reads.
func pyShellScanNames(command string) pyShellScanResult {
	chars := []rune(command)
	assigned := pyShellAssignedNames(command)
	scan := pyShellScanResult{}
	push := func(name string) {
		if name == "" || pyListContains(assigned, name) || pyListContains(scan.names, name) {
			return
		}
		scan.names = append(scan.names, name)
	}
	single, double := false, false
	for i := 0; i < len(chars); {
		ch := chars[i]
		switch {
		case ch == '\\' && !single:
			i += 2
			continue
		case ch == '\'' && !double:
			single = !single
		case ch == '"' && !single:
			double = !double
		case ch == '~' && !single && !double && pyShellWordStart(chars, i):
			if i+1 == len(chars) || chars[i+1] == '/' || unicode.IsSpace(chars[i+1]) || strings.ContainsRune(";|&)", chars[i+1]) {
				push("HOME")
			}
		case ch == '%' && !single:
			name := pyShellIdentifier(string(chars[i+1:]))
			closed := i+1+len([]rune(name)) < len(chars) && chars[i+1+len([]rune(name))] == '%'
			if closed && len(name) > 0 && (pyASCIIAlpha(name[0]) || name[0] == '_') && scan.opaque == "" {
				scan.opaque = "a command run by a shell contains %NAME%, which cmd.exe expands on Windows; it is not enumerated"
			}
		case ch == '$' && !single:
			var next rune
			hasNext := i+1 < len(chars)
			if hasNext {
				next = chars[i+1]
			}
			switch {
			case hasNext && next == '{':
				start := i + 2
				body := start
				if body < len(chars) && chars[body] == '#' {
					body++
				}
				if body < len(chars) && chars[body] == '!' {
					if scan.opaque == "" {
						scan.opaque = "a command run by a shell expands a variable indirectly (${!...}); it is not enumerated"
					}
					i = body + 1
					continue
				}
				name := pyShellIdentifier(string(chars[body:]))
				if name == "" {
					i = body
					continue
				}
				push(name)
				i = body + len([]rune(name))
				continue
			case hasNext && next == '(' && i+2 < len(chars) && chars[i+2] == '(':
				if scan.opaque == "" {
					scan.opaque = "a command run by a shell uses arithmetic expansion, which reads variables by bare name; they are not enumerated"
				}
			case hasNext && (pyASCIINameStart(next)):
				name := pyShellIdentifier(string(chars[i+1:]))
				push(name)
				i += 1 + len([]rune(name))
				continue
			}
		}
		i++
	}
	return scan
}

func pyASCIIAlpha(ch byte) bool {
	return ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z'
}

func pyASCIINameStart(ch rune) bool {
	return ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch == '_'
}

// pyShellIdentifier returns the leading POSIX variable name of text, or "".
func pyShellIdentifier(text string) string {
	chars := []rune(text)
	if len(chars) == 0 {
		return ""
	}
	first := chars[0]
	if !(first >= 'a' && first <= 'z' || first >= 'A' && first <= 'Z' || first == '_') {
		return ""
	}
	n := 1
	for n < len(chars) {
		ch := chars[n]
		if ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_' {
			n++
			continue
		}
		break
	}
	return string(chars[:n])
}

func pyShellWordStart(chars []rune, i int) bool {
	if i == 0 {
		return true
	}
	prev := chars[i-1]
	return unicode.IsSpace(prev) || strings.ContainsRune(";|&(=", prev)
}

// pyShellAssignedNames finds variables the command binds itself: X=1, export X=1, for X in, read X,
// select X in and getopts spec X.
func pyShellAssignedNames(command string) []string {
	tokens := strings.FieldsFunc(command, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(";|&()", r)
	})
	out := make([]string, 0)
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		if eq := strings.IndexByte(token, '='); eq >= 0 {
			name := token[:eq]
			if name != "" && pyShellIdentifier(name) == name {
				out = append(out, name)
			}
		}
		switch token {
		case "for", "select":
			if i+1 < len(tokens) {
				out = append(out, pyShellIdentifier(tokens[i+1]))
			}
		case "read":
			for j := i + 1; j < len(tokens); j++ {
				if strings.HasPrefix(tokens[j], "-") {
					continue
				}
				name := pyShellIdentifier(tokens[j])
				if name == "" || name != tokens[j] {
					break
				}
				out = append(out, name)
			}
		case "getopts":
			if i+2 < len(tokens) {
				out = append(out, pyShellIdentifier(tokens[i+2]))
			}
		}
	}
	filtered := out[:0]
	for _, name := range out {
		if name != "" {
			filtered = append(filtered, name)
		}
	}
	return filtered
}

// pyExpandvarsNames finds $name and ${name} in text, and %name% for ntpath. The name is kept only
// when it is a valid shell identifier.
func pyExpandvarsNames(text string, windows bool) []string {
	chars := []rune(text)
	out := make([]string, 0)
	for i := 0; i < len(chars); i++ {
		if chars[i] != '$' && !(windows && chars[i] == '%') {
			continue
		}
		rest := chars[i+1:]
		name := ""
		if chars[i] == '$' && len(rest) > 0 && rest[0] == '{' {
			innerRunes := make([]rune, 0)
			for _, ch := range rest[1:] {
				if ch == '}' {
					break
				}
				innerRunes = append(innerRunes, ch)
			}
			inner := string(innerRunes)
			closed := len(rest) > 1+len(innerRunes) && rest[1+len(innerRunes)] == '}'
			if closed && pyShellIdentifier(inner) == inner {
				name = inner
			}
		} else if chars[i] == '$' {
			name = pyShellIdentifier(string(rest))
		} else if windows {
			innerRunes := make([]rune, 0)
			for _, ch := range rest {
				if ch == '%' {
					break
				}
				innerRunes = append(innerRunes, ch)
			}
			inner := string(innerRunes)
			closed := len(rest) > len(innerRunes) && rest[len(innerRunes)] == '%'
			if closed && pyShellIdentifier(inner) == inner {
				name = inner
			}
		}
		if name != "" && !pyListContains(out, name) {
			out = append(out, name)
		}
	}
	return out
}
