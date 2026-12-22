package app

import (
	"os"
	"runtime"
	"strings"
	"unicode"
)

type hintWord int

const (
	hintBarePath hintWord = iota
	hintQuotedPath
	hintArgument
)

func isWordAlphaNumeric(r rune) bool {
	// Rust's char::is_alphanumeric covers Unicode numbers and Other_Alphabetic
	// characters, not just letters and decimal digits.
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.Other_Alphabetic, r)
}

// ShellQuote renders one argument as a POSIX shell word. Plain words are left
// unchanged; everything else is single quoted, with embedded quotes escaped.
func ShellQuote(word string) string {
	plain := word != ""
	if plain {
		for _, r := range word {
			if !isWordAlphaNumeric(r) && !strings.ContainsRune("-_./=:,+@%", r) {
				plain = false
				break
			}
		}
	}
	if plain {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

// CLIPath formats a path for a suggested command. A leading dash gets a ./ so
// the path is not read as an option. On native Windows the hint uses a spelling
// accepted by PowerShell and cmd; Git Bash keeps the POSIX form.
func CLIPath(path string) string {
	if strings.HasPrefix(path, "-") {
		return formatCLIWord("./"+path, hintBarePath)
	}
	return formatCLIWord(path, hintBarePath)
}

func quotedCLIPath(path string) string {
	return formatCLIWord(path, hintQuotedPath)
}

// CLIArg formats a non-path argument for a suggested command.
func CLIArg(word string) string {
	return formatCLIWord(word, hintArgument)
}

// CLIRootArg formats a repository path argument, omitting it for ".". The
// returned string includes its leading separator, as upstream's cli_root_arg.
func CLIRootArg(root string) string {
	if root == "." {
		return ""
	}
	return " " + quotedCLIPath(root)
}

func formatCLIWord(word string, kind hintWord) string {
	nativeWindows := runtime.GOOS == "windows" && os.Getenv("MSYSTEM") == ""
	return cliWord(word, nativeWindows, kind)
}

// cliWord is separate from the host check so the native Windows spelling can be
// tested on every platform.
func cliWord(word string, nativeWindows bool, kind hintWord) string {
	if !nativeWindows {
		return ShellQuote(word)
	}
	// A terminal separator describes a directory. The dot keeps the closing
	// quote away from the backslash in the native argument parser.
	if kind != hintArgument && strings.HasSuffix(word, `\`) && !strings.HasPrefix(word, `\\?\`) {
		return cliWord(word+".", true, kind)
	}
	bare := word != ""
	if bare {
		for _, r := range word {
			if !isWordAlphaNumeric(r) && !strings.ContainsRune("/:.-_+=", r) {
				bare = false
				break
			}
		}
	}
	if bare {
		return word
	}
	if strings.ContainsAny(word, "\"“”„`") || strings.HasSuffix(word, `\`) {
		// cmd reads PowerShell's single quotes literally. Preserve a previously
		// bare path when it contains no whitespace, interpolation or operators.
		if kind == hintBarePath && !strings.HasSuffix(word, "`") {
			plain := true
			for _, r := range word {
				if !isWordAlphaNumeric(r) && !strings.ContainsRune("\\/:._-+=“”„`", r) {
					plain = false
					break
				}
			}
			if plain {
				return word
			}
		}
		return powershellLiteral(word)
	}
	if !strings.Contains(word, "$") {
		return `"` + word + `"`
	}
	// PowerShell expands $name inside double quotes. Leave each dollar just
	// outside quoted segments, where it cannot start a variable; cmd joins the
	// same pieces. Start with an unquoted prefix so PowerShell keeps one argument.
	plain := len(word)
	for index, r := range word {
		if !isWordAlphaNumeric(r) && !strings.ContainsRune(`\/:._-`, r) {
			plain = index
			break
		}
	}
	first := len(strings.TrimRight(word[:plain], `\`))
	if strings.HasPrefix(word[plain:], "$") {
		first = plain
	}
	var out strings.Builder
	if first == 0 && !strings.HasPrefix(word, "$") {
		if kind == hintArgument || plain > 1 {
			// A literal ID cannot gain a path prefix. Keep UNC and device prefixes.
			return powershellLiteral(word)
		}
		if plain == 1 {
			// A rooted dot anchors a quoted segment that starts with the root
			// separator without putting a backslash directly before the quote.
			out.WriteString(`\.`)
		} else {
			out.WriteString("./")
		}
	} else {
		out.WriteString(word[:first])
	}
	for index, part := range strings.Split(word[first:], "$") {
		if index != 0 {
			out.WriteByte('$')
		}
		if index == 0 && part == "" {
			continue
		}
		body := strings.TrimRight(part, `\`)
		out.WriteByte('"')
		out.WriteString(body)
		out.WriteByte('"')
		out.WriteString(part[len(body):])
	}
	return out.String()
}

func powershellLiteral(word string) string {
	var out strings.Builder
	out.WriteByte('\'')
	for _, r := range word {
		switch r {
		case '\'', '‘', '’', '‚', '‛':
			out.WriteByte('\'')
		}
		out.WriteRune(r)
	}
	out.WriteByte('\'')
	return out.String()
}
