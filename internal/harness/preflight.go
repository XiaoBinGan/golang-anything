package harness

import (
	"fmt"
)

// CheckNodeFlags refuses the Node-only recording options on a unit that is not
// TypeScript/JavaScript: --module, --node-arg and --resolve-from would be
// misread by another language's driver or silently ignored. It mirrors
// upstream's harness::check_node_flags.
func CheckNodeFlags(opts RecordOptions, manifest Manifest) error {
	if manifest.Language == "" || isNodeLanguage(string(manifest.Language)) {
		return nil
	}
	flags := []struct {
		present bool
		name    string
	}{
		{opts.Module != "", "--module"},
		{len(opts.NodeArgs) > 0, "--node-arg"},
		{opts.ResolveFrom != "", "--resolve-from"},
	}
	for _, flag := range flags {
		if flag.present {
			return fmt.Errorf("%s is for TS/JS crates, and this crate is %s", flag.name, languageName(string(manifest.Language)))
		}
	}
	return nil
}

// CheckCount refuses a run with no inputs and a count of zero. It would record
// nothing and replace cases.jsonl with an empty file, so upstream refuses it
// before touching anything. It mirrors upstream's harness::check_count.
func CheckCount(opts RecordOptions) error {
	if opts.Count == 0 && opts.Inputs == "" {
		return fmt.Errorf("`--count 0` records nothing: pass --count 1 or more, or give cases with --inputs or --from-tests")
	}
	return nil
}
