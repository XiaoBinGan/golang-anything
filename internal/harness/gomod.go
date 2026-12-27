package harness

import (
	"strconv"
	"strings"
)

// GoModDirective returns the first value on a single-line directive in go.mod.
// It mirrors upstream lang::go::mod_directive: a leading UTF-8 BOM is ignored,
// a // starts a comment, and directives are compared as whole words. Lines
// without a value do not hide a later directive with the same name.
func GoModDirective(goMod, directive string) (string, bool) {
	goMod = strings.TrimPrefix(goMod, "\ufeff")
	for _, line := range strings.Split(goMod, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if comment := strings.Index(line, "//"); comment >= 0 {
			line = line[:comment]
		}
		words := strings.Fields(line)
		if len(words) < 2 || words[0] != directive {
			continue
		}
		return words[1], true
	}
	return "", false
}

// GoModulePath returns the module path declared in a go.mod. Quoted paths use
// Go string-literal escapes; an invalid quoted literal is not a module path.
// It mirrors upstream lang::go::module_path.
func GoModulePath(goMod string) (string, bool) {
	value, ok := GoModDirective(goMod, "module")
	if !ok {
		return "", false
	}
	if !strings.HasPrefix(value, `"`) {
		return value, true
	}
	path, err := strconv.Unquote(value)
	if err != nil {
		return "", false
	}
	return path, true
}

// LocalModuleVersion is the version a local replace for module carries so Go
// accepts its major-version suffix: gopkg.in modules end in .vN and other
// modules in /vN. It mirrors upstream harness_go::local_module_version;
// modules without a parseable major suffix use v0.0.0.
func LocalModuleVersion(module string) string {
	var major string
	if strings.HasPrefix(module, "gopkg.in/") {
		path := module
		// Rust's trim_end_matches removes every trailing occurrence.
		for strings.HasSuffix(path, "-unstable") {
			path = strings.TrimSuffix(path, "-unstable")
		}
		if at := strings.LastIndex(path, ".v"); at >= 0 {
			major = path[at+2:]
		}
	} else if at := strings.LastIndex(module, "/v"); at >= 0 {
		major = module[at+2:]
	}
	number, err := strconv.ParseUint(major, 10, 64)
	if err != nil {
		return "v0.0.0"
	}
	return "v" + strconv.FormatUint(number, 10) + ".0.0"
}
