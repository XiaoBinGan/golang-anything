// This file ports upstream src/obligations/source.rs: the strict reader of
// rust/obligations-source.toml. The file names the original's language, executables and the
// commands and flags no detector can see. Every fault is reported at once; a wrong declaration
// must not make the registry read nothing and call it empty.
package obligations

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cache"
)

// SourceFile is where the source declaration lives, from the repository root.
const SourceFile = "rust/obligations-source.toml"

// Source is what rust/obligations-source.toml says. A missing file says nothing.
type Source struct {
	Lang     *Language
	Entries  []string
	Commands []string
	// Flags are (command, flag); command is nil for a global flag.
	Flags [][2]*string
}

var sourceKeys = map[string]bool{"lang": true, "entry": true, "commands": true, "flags": true}

var sourceLanguages = []string{"ts", "python", "c", "go", "ruby", "java", "kotlin", "php", "csharp", "powershell", "swift"}

// ReadSource reads rust/obligations-source.toml under root. A missing file declares nothing.
func ReadSource(root string) (Source, error) {
	canonical, err := canonicalRepositoryRoot(root)
	if err != nil {
		return Source{}, err
	}
	file, err := openRepositoryFile(canonical, SourceFile)
	if err != nil {
		return Source{}, err
	}
	if file.absent {
		return Source{}, nil
	}
	if file.refusal != "" {
		return Source{}, fmt.Errorf("%s is not opened: %s", SourceFile, file.refusal)
	}
	return parseSource(canonical, file.text)
}

func sourceStrings(doc cache.TOMLDocument, key string, faults *[]string) []string {
	raw, present := doc.Values[key]
	if !present {
		return []string{}
	}
	list, ok := raw.([]any)
	if !ok {
		*faults = append(*faults, fmt.Sprintf("`%s` must be an array of strings", key))
		return []string{}
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		text, ok := item.(string)
		if !ok {
			*faults = append(*faults, fmt.Sprintf("`%s` holds a value that is not a string", key))
			continue
		}
		out = append(out, strings.TrimSpace(text))
	}
	return out
}

func sourceIsLanguage(name string) bool {
	for _, lang := range sourceLanguages {
		if name == lang {
			return true
		}
	}
	return false
}

func sourceFlagWord(word string) bool {
	return len(word) > 1 && strings.HasPrefix(word, "-") && word != "--"
}

// sourceEntryFault says why entry cannot be read as a file of the repository.
func sourceEntryFault(root, entry string) string {
	if entry == "" || filepath.IsAbs(entry) || strings.Contains(entry, `\`) {
		return fmt.Sprintf("entry `%s` must be a path from the root of the repository, with `/` and no `..`", entry)
	}
	for _, part := range strings.Split(entry, "/") {
		if part == "" || part == "." || part == ".." {
			return fmt.Sprintf("entry `%s` must be a path from the root of the repository, with `/` and no `..`", entry)
		}
	}
	opened := evidenceOpen(root, entry)
	switch {
	case opened.absent:
		return fmt.Sprintf("entry `%s` does not exist", entry)
	case opened.refusal != "":
		return fmt.Sprintf("entry `%s` is not opened: %s", entry, opened.refusal)
	}
	return ""
}

func parseSource(root, text string) (Source, error) {
	doc, err := cache.ParseTOMLDocument([]byte(text))
	if err != nil {
		return Source{}, fmt.Errorf("invalid %s: %w", SourceFile, err)
	}
	faults := []string{}
	unknown := make([]string, 0)
	for key := range doc.Values {
		if !sourceKeys[key] {
			unknown = append(unknown, key)
		}
	}
	sort.Strings(unknown)
	for _, key := range unknown {
		faults = append(faults, fmt.Sprintf("unknown key `%s` (one of lang, entry, commands, flags)", key))
	}
	source := Source{}
	if raw, present := doc.Values["lang"]; present {
		name, ok := raw.(string)
		if !ok {
			faults = append(faults, "`lang` must be a string")
		} else if !sourceIsLanguage(name) {
			faults = append(faults, fmt.Sprintf("`lang = \"%s\"` is not a language (one of %s)", name, strings.Join(sourceLanguages, ", ")))
		} else {
			lang := Language(name)
			source.Lang = &lang
		}
	}
	for _, entry := range sourceStrings(doc, "entry", &faults) {
		if fault := sourceEntryFault(root, entry); fault != "" {
			faults = append(faults, fault)
		} else if strings.Contains("\x00"+strings.Join(source.Entries, "\x00")+"\x00", "\x00"+entry+"\x00") {
			faults = append(faults, fmt.Sprintf("entry `%s` is listed twice", entry))
		} else {
			source.Entries = append(source.Entries, entry)
		}
	}
	for _, command := range sourceStrings(doc, "commands", &faults) {
		switch {
		case command == "" || strings.HasPrefix(command, "-") || strings.ContainsAny(command, " \t\r\n"):
			faults = append(faults, fmt.Sprintf("command `%s` must be one word that does not start with `-`", command))
		case !sourceContainsString(source.Commands, command):
			source.Commands = append(source.Commands, command)
		}
	}
	for _, flag := range sourceStrings(doc, "flags", &faults) {
		words := strings.Fields(flag)
		var command, name *string
		switch {
		case len(words) == 1 && sourceFlagWord(words[0]):
			value := words[0]
			name = &value
		case len(words) == 2 && !strings.HasPrefix(words[0], "-") && sourceFlagWord(words[1]):
			cmd, value := words[0], words[1]
			command, name = &cmd, &value
		}
		if name == nil {
			faults = append(faults, fmt.Sprintf("flag `%s` must be `--name`, `-n` or `<command> --name`", flag))
			continue
		}
		dup := false
		for _, existing := range source.Flags {
			if existing[1] != nil && *existing[1] == *name &&
				((existing[0] == nil && command == nil) ||
					(existing[0] != nil && command != nil && *existing[0] == *command)) {
				dup = true
				break
			}
		}
		if !dup {
			source.Flags = append(source.Flags, [2]*string{command, name})
		}
	}
	if len(faults) > 0 {
		return Source{}, fmt.Errorf("invalid %s:\n  - %s", SourceFile, strings.Join(faults, "\n  - "))
	}
	return source, nil
}

func sourceContainsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}
