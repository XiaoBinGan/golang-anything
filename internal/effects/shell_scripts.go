package effects

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"
)

// scriptExtensions are the files with_repo_scripts treats as repository scripts, matching
// upstream's SCRIPTS table.
var scriptExtensions = map[string]bool{
	"py": true, "sh": true, "bash": true, "js": true, "mjs": true, "cjs": true, "ts": true,
	"rb": true, "php": true, "pl": true, "ps1": true, "bat": true, "cmd": true, "sql": true,
}

type shellWord struct {
	start int
	end   int
	text  string
	op    bool
}

type hereDocument struct {
	delimiter string
	tabs      bool
}

// withRepoScripts points relative script names in a database command at the repository's copy.
// The database command runs in the case folder, so `python reset.py` and `sqlite3 db < schema.sql`
// still find scripts kept beside the app. Outputs, here-document bodies and here-strings name the
// case's own files or are input, and are left as written.
func withRepoScripts(command, repo string) string {
	var out strings.Builder
	kept := 0
	skipNext := false
	for _, word := range shellWords(command, runtime.GOOS != "windows") {
		if word.op {
			skipNext = strings.Contains(word.text, ">") || strings.HasPrefix(word.text, "<<")
			continue
		}
		if skipNext {
			skipNext = false
			continue
		}
		path := word.text
		extension := strings.ToLower(filepath.Ext(path))
		inRepo := filepath.Join(repo, path)
		info, err := os.Stat(inRepo)
		if scriptExtensions[strings.TrimPrefix(extension, ".")] && !filepath.IsAbs(path) &&
			err == nil && info.Mode().IsRegular() {
			out.WriteString(command[kept:word.start])
			out.WriteString(quoteScriptPath(inRepo))
			kept = word.end
		}
	}
	out.WriteString(command[kept:])
	return out.String()
}

func quoteScriptPath(path string) string {
	if runtime.GOOS == "windows" {
		return `"` + strings.ReplaceAll(path, `"`, `\"`) + `"`
	}
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

// shellWords splits a command into shell words while recording where each sits in the original.
// It follows upstream's small parser: quotes group without becoming text, whitespace and command
// separators end words, redirects are their own words, and here-document bodies contribute none.
func shellWords(command string, unix bool) []shellWord {
	var words []shellWord
	var heredocs []hereDocument
	var word *shellWord
	var quote rune
	blocks := 0
	i := 0
	for i < len(command) {
		c, size := utf8.DecodeRuneInString(command[i:])
		escape := '\\'
		if !unix {
			escape = '^'
		}
		if quote == 0 && c == escape {
			rest := command[i+size:]
			if strings.HasPrefix(rest, "\r\n") {
				i += size + 2
				continue
			}
			if strings.HasPrefix(rest, "\n") {
				i += size + 1
				continue
			}
		}
		inOperator := word != nil && word.op
		redirect := quote == 0 && (c == '<' || c == '>')
		opens := !unix && quote == 0 && c == '(' && word == nil
		closes := !unix && quote == 0 && c == ')' && blocks > 0
		separator := quote == 0 && (unicode.IsSpace(c) || c == ';' || c == '&' || c == '|' ||
			(unix && (c == '(' || c == ')')) || opens || closes)
		if opens {
			blocks++
		} else if closes {
			blocks--
		}
		operatorContinues := redirect || (c == '-' && word != nil && word.text == "<<")
		if separator || (redirect && !inOperator) || (inOperator && !operatorContinues) {
			finishShellWord(&words, &heredocs, word)
			word = nil
		}
		if unix && c == '#' && quote == 0 && word == nil {
			if newline := strings.IndexByte(command[i:], '\n'); newline >= 0 {
				i += newline
			} else {
				i = len(command)
			}
			continue
		}
		if separator {
			i += size
			if c == '\n' && len(heredocs) > 0 {
				i = pastHereDocuments(command, i, heredocs)
				heredocs = nil
			}
			continue
		}
		if word == nil {
			word = &shellWord{start: i, end: i, op: redirect}
		}
		switch {
		case quote != 0 && c == quote:
			quote = 0
		case quote == '"' && c == '\\' && unix:
			next, nextSize := utf8.DecodeRuneInString(command[i+size:])
			if nextSize > 0 && strings.ContainsRune("$`\"\\\n", next) {
				if next != '\n' {
					word.text += string(next)
				}
				i += size + nextSize
				word.end = i
				continue
			}
			word.text += `\`
		case quote != 0:
			word.text += string(c)
		case c == '"':
			quote = '"'
		case c == '\'' && unix:
			quote = '\''
		case c == escape:
			next, nextSize := utf8.DecodeRuneInString(command[i+size:])
			if nextSize > 0 {
				word.text += string(next)
				i += size + nextSize
				word.end = i
				continue
			}
		default:
			word.text += string(c)
		}
		i += size
		word.end = i
	}
	finishShellWord(&words, &heredocs, word)
	return words
}

func finishShellWord(words *[]shellWord, heredocs *[]hereDocument, word *shellWord) {
	if word == nil || word.end <= word.start {
		return
	}
	if previous := len(*words) - 1; previous >= 0 && (*words)[previous].op && !word.op {
		operator := (*words)[previous].text
		if operator == "<<" || operator == "<<-" {
			*heredocs = append(*heredocs, hereDocument{delimiter: word.text, tabs: operator == "<<-"})
		}
	}
	*words = append(*words, *word)
}

func pastHereDocuments(command string, from int, heredocs []hereDocument) int {
	for _, document := range heredocs {
		for from < len(command) {
			end := strings.IndexByte(command[from:], '\n')
			if end >= 0 {
				end += from
			} else {
				end = len(command)
			}
			line := strings.TrimSuffix(command[from:end], "\r")
			if document.tabs {
				line = strings.TrimLeft(line, "\t")
			}
			from = end + 1
			if from > len(command) {
				from = len(command)
			}
			if line == document.delimiter {
				break
			}
		}
	}
	return from
}
