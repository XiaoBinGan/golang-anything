package fuzz

import (
	"fmt"
	"strings"
)

// SplitCommandLine splits a generator command into words the way upstream's shell splitter
// does: single quotes are literal, double quotes accept \\ \" \$ \` escapes, a backslash escapes
// the next character outside quotes, and unquoted shell operators, backticks, command
// substitutions and comments are rejected. No shell is involved.
//
// The returned words are what an external generator is executed with; the original line is kept
// separately for messages so a quoted path still prints the way the user wrote it.
func SplitCommandLine(line string) ([]string, error) {
	runes := []rune(line)
	var args []string
	var cur strings.Builder
	inToken := false
	flush := func() {
		if inToken {
			args = append(args, cur.String())
			cur.Reset()
			inToken = false
		}
	}
	for i := 0; i < len(runes); i++ {
		switch c := runes[i]; c {
		case ' ', '\t':
			flush()
		case '\'':
			inToken = true
			i++
			for {
				if i >= len(runes) {
					return nil, fmt.Errorf("cannot split `%s`: unterminated single quote", line)
				}
				if runes[i] == '\'' {
					break
				}
				cur.WriteRune(runes[i])
				i++
			}
		case '"':
			inToken = true
			i++
			for {
				if i >= len(runes) {
					return nil, fmt.Errorf("cannot split `%s`: unterminated double quote", line)
				}
				ch := runes[i]
				if ch == '"' {
					break
				}
				if ch == '\\' {
					i++
					if i >= len(runes) {
						return nil, fmt.Errorf("cannot split `%s`: unterminated escape", line)
					}
					switch runes[i] {
					case '"', '\\', '$', '`':
						cur.WriteRune(runes[i])
					default:
						cur.WriteRune('\\')
						cur.WriteRune(runes[i])
					}
					i++
					continue
				}
				if ch == '`' {
					return nil, fmt.Errorf("cannot split `%s`: shell substitution is not allowed in a generator command", line)
				}
				if ch == '$' && i+1 < len(runes) && runes[i+1] == '(' {
					return nil, fmt.Errorf("cannot split `%s`: shell substitution is not allowed in a generator command", line)
				}
				cur.WriteRune(ch)
				i++
			}
		case '\\':
			inToken = true
			if i+1 < len(runes) {
				i++
				cur.WriteRune(runes[i])
			}
		case '|', '<', '>', ';', '&':
			flush()
			op := string(c)
			for i+1 < len(runes) && strings.ContainsRune("|<>&", runes[i+1]) {
				i++
				op += string(runes[i])
			}
			return nil, fmt.Errorf("`%s` uses the shell operator `%s`: put the pipeline in a script and give its path", line, op)
		case '#':
			if !inToken {
				i = len(runes)
			} else {
				cur.WriteRune(c)
			}
		case '`':
			return nil, fmt.Errorf("cannot split `%s`: shell substitution is not allowed in a generator command", line)
		case '$':
			if i+1 < len(runes) && runes[i+1] == '(' {
				return nil, fmt.Errorf("cannot split `%s`: shell substitution is not allowed in a generator command", line)
			}
			inToken = true
			cur.WriteRune(c)
		default:
			inToken = true
			cur.WriteRune(c)
		}
	}
	flush()
	return args, nil
}
