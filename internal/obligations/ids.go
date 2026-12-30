package obligations

import (
	"regexp"
	"strings"
	"sync"
)

// Found is a surface item as the detector reports it. It is only the input to SurfaceID here;
// the Go port has no command/flag/route/env detector yet.
type Found struct {
	Family Family
	Name   string
	Line   uint32
	// Scope is the command a flag belongs to; nil for a global flag.
	Scope  *string
	Detail *string
}

// ExportID is the stable identifier of an export. It names the declaring file, not a line.
func ExportID(file, name string) string { return "export:" + file + "#" + name }

// SurfaceID is the identifier of a command, flag, route or variable. It returns "" for the
// families that do not come from a surface detector. A command, flag and route carry the file
// that declares them, not a package; an environment variable is global.
func SurfaceID(found Found, file string) string {
	switch found.Family {
	case FamilyCommand:
		return "command:" + file + "#" + found.Name
	case FamilyFlag:
		if found.Scope != nil {
			return "flag:" + file + "#" + *found.Scope + "/" + found.Name
		}
		return "flag:" + file + "#" + found.Name
	case FamilyRoute:
		return "route:" + file + "#" + found.Name
	case FamilyEnv:
		return "env:" + found.Name
	}
	return ""
}

var raisingOnce sync.Once
var raisingCache *regexp.Regexp

func raising() *regexp.Regexp {
	raisingOnce.Do(func() { raisingCache = regexp.MustCompile(`\b(?:throw|raise)\b`) })
	return raisingCache
}

// collapse joins whitespace-separated fields with one space, as upstream facts::collapse.
func collapse(text string) string { return strings.Join(strings.Fields(text), " ") }

// Statement is the statement that raises an error in a line read without a tree: from the
// keyword on, whitespace collapsed to one space; the whole line when no keyword is present.
func Statement(line string) string {
	from := 0
	if loc := raising().FindStringIndex(line); loc != nil {
		from = loc[0]
	}
	return collapse(line[from:])
}

// ErrorID is the stable identifier of an error path. The statement slug is cut to SLUG
// characters (runes, not bytes).
func ErrorID(file, owner, statement string) string {
	runes := []rune(statement)
	if len(runes) > SLUG {
		runes = runes[:SLUG]
	}
	return "error:" + file + "#" + owner + ":" + string(runes)
}
