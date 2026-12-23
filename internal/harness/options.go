package harness

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// CheckCount refuses `--count 0` with no inputs: the run would record nothing
// and replace cases.jsonl with an empty file. It is the Go form of upstream's
// check_count; cases given through --inputs are the one way to run with zero
// generated cases.
func CheckCount(opts RecordOptions) error {
	if opts.Count == 0 && opts.Inputs == "" {
		return errors.New("`--count 0` records nothing: pass --count 1 or more, or give cases with --inputs")
	}
	return nil
}

// CheckNodeFlags refuses --module, --node-arg and --resolve-from on crates
// whose language is not TS/JS: another driver would misread them or silently
// ignore them. It is the Go form of upstream's check_node_flags. The language
// is read from manifest.Language, accepting both the analyzing names
// ("typescript", "javascript") and the short forms ("ts", "js").
func CheckNodeFlags(opts RecordOptions, manifest Manifest) error {
	if isNodeLanguage(manifest.Language) {
		return nil
	}
	for _, flag := range []struct {
		present bool
		name    string
	}{
		{opts.Module != "", "--module"},
		{len(opts.NodeArgs) > 0, "--node-arg"},
		{opts.ResolveFrom != "", "--resolve-from"},
	} {
		if flag.present {
			return fmt.Errorf("%s is for TS/JS crates, and this crate is %s", flag.name, languageName(manifest.Language))
		}
	}
	return nil
}

// CheckOriginal refuses a recording with no original to run: the unit is not
// where the manifest says, and a driver would record its failure to load it.
// A given opts.Module replaces the source file, so the file need not exist
// then. Only a missing unit is refused; other stat failures are left to the
// driver, as upstream's try_exists does. It is the Go form of upstream's
// check_original.
func CheckOriginal(opts RecordOptions, manifest Manifest) error {
	if opts.Module != "" {
		return nil
	}
	unit := filepath.Join(manifest.Root, manifest.Unit)
	if _, err := os.Stat(unit); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf(
			"the original %s is not at %s: there is nothing to record. If the repository moved or was cloned since `bridge`, run `golang-anything bridge` again from where it is now",
			manifest.Unit, unit)
	}
	return nil
}

// AllowDropped is the number of generated inputs a recording may leave out:
// allowed, or the non-negative integer in RUST_ANYTHING_ALLOW_DROPPED when
// that is larger. An absent or malformed variable adds nothing. It is the Go
// form of upstream's allow_dropped.
func AllowDropped(allowed int) int {
	if allowed < 0 {
		allowed = 0
	}
	value, err := strconv.Atoi(strings.TrimSpace(os.Getenv("RUST_ANYTHING_ALLOW_DROPPED")))
	if err != nil || value < 0 {
		return allowed
	}
	if value > allowed {
		return value
	}
	return allowed
}

// isNodeLanguage reports whether a manifest language is TS/JS.
func isNodeLanguage(language string) bool {
	switch strings.ToLower(language) {
	case "ts", "typescript", "js", "javascript":
		return true
	}
	return false
}

// languageName is upstream Lang::name for the languages callers write into a
// manifest, falling back to the value as written for an unknown one.
func languageName(language string) string {
	switch strings.ToLower(language) {
	case "ts", "typescript", "js", "javascript":
		return "TypeScript/JavaScript"
	case "python":
		return "Python"
	case "c":
		return "C"
	case "go":
		return "Go"
	case "ruby":
		return "Ruby"
	case "java":
		return "Java"
	case "kotlin":
		return "Kotlin"
	case "php":
		return "PHP"
	case "csharp":
		return "C#"
	case "powershell":
		return "PowerShell"
	case "swift":
		return "Swift"
	}
	if language == "" {
		return "unknown"
	}
	return language
}
