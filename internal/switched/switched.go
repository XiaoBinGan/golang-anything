// Package switched inserts and removes the block that makes the original call the Go port.
//
// The point is not to rewrite the program: one marked block at the end of a file rebinds the exported
// functions to the port, `disable` takes exactly that block out again, and the file comes back byte for
// byte. This is the step that turns a passing port into a used one, so the tests are about identity of
// the original, not only about the block.
package switched

import (
	"encoding/json"
	"fmt"
	"github.com/XiaoBinGan/golang-anything/internal/fingerprint"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Mode is how the port is called.
type Mode string

const (
	// Sync uses the in-process addon: the original keeps its synchronous signature.
	Sync Mode = "sync"
	// Async awaits the stdio bridge: works without the addon, breaks callers that need a value now.
	Async Mode = "async"
)

// Options is one enable run.
type Options struct {
	CrateDir string
	Unit     string
	Crate    string
	Exports  []string
	Mode     Mode
	// Only limits the switch to these exports; empty means every export the bridge carries.
	Only []string
	// Owners say, for each export, which module or class defines it: a Ruby module function is reached
	// through its owner, a top-level def through Object. Other languages ignore it.
	Owners []Owned
	// Returns says, for each export, what the original answers. A Java or Kotlin block has to reproduce the signature exactly, so
	// it needs the type; every other language ignores this.
	Returns map[string]string
	// Params carries each export's parameter types, for the same reason: a Java wrapper has to spell the signature out.
	Params map[string][]string
}

// Owned is one export and the module or class that defines it.
type Owned struct {
	Name  string
	Owner string
}

// takeover names the block a unit gets, by the language its extension says it is written in. An
// extension with no block is refused rather than given the JavaScript one: `render` would otherwise be
// right about the names and wrong about the file, and nothing downstream would notice until a compiler
// did.
func takeover(unit string) (string, bool) {
	switch strings.ToLower(filepath.Ext(unit)) {
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs":
		return "javascript", true
	case ".rb":
		return "ruby", true
	case ".py":
		return "python", true
	case ".php":
		return "php", true
	case ".cs":
		return "csharp", true
	case ".java":
		return "java", true
	case ".kt":
		return "kotlin", true
	case ".ps1", ".psm1":
		return "powershell", true
	case ".swift":
		return "swift", true
	case ".rs":
		return "rust", true
	case ".sh", ".bash":
		return "bash", true
	case ".lua":
		return "lua", true
	case ".ex", ".exs":
		return "elixir", true
	case ".scala", ".sc":
		return "scala", true
	}
	return "", false
}

// markOpen is the first line of the block: a reader and `disable` both find it by this prefix.
func markOpen(crate string) string {
	return "// >>> golang-anything: " + crate + " is on. `golang-anything disable` removes this block."
}

func markClose(crate string) string { return "// <<< golang-anything: " + crate }

// Enable inserts the block into the unit's file and returns the file it changed.
func Enable(opts Options) (string, error) {
	names := opts.Exports
	if len(opts.Only) > 0 {
		known := map[string]bool{}
		for _, n := range names {
			known[n] = true
		}
		var chosen []string
		for _, n := range opts.Only {
			if !known[n] {
				return "", fmt.Errorf("unknown export %q; the bridge carries %s", n,
					strings.Join(names, ", "))
			}
			chosen = append(chosen, n)
		}
		names = chosen
	}
	if len(names) == 0 {
		return "", fmt.Errorf("nothing to switch on: the crate has no bridgeable export")
	}
	// The block is written in the unit's own language, so a language with no block has no takeover. Each
	// language is a different way of rebinding the same names, and the missing one used to be silent: the
	// JavaScript block went into a .rs file and the run reported success on a file that no longer compiles.
	kind, ok := takeover(opts.Unit)
	if !ok {
		return "", fmt.Errorf("enable has no takeover for %s: the block has to be written in the unit's own "+
			"language, and only TypeScript/JavaScript (.ts .tsx .js .jsx .mjs .cjs), Ruby (.rb), Python (.py), PHP (.php), "+
			"C# (.cs), Java (.java), Kotlin (.kt), PowerShell (.ps1), modules (.psm1), Swift (.swift), Rust (.rs), Bash (.sh .bash) and Lua (.lua) have one",
			opts.Unit)
	}
	// A switched call has to land somewhere: without the wrapper or the binaries the original would
	// fail at its first call, and that is worse than not switching it on.
	// What a switched call needs depends on where the block lands: a JavaScript unit talks to the addon,
	// a Ruby unit talks to the stdio binary through port.rb.
	needed := []string{"index.cjs", "addon.node"}
	how := "golang-anything build --fast"
	if kind == "ruby" {
		needed = []string{"port.rb", "portctl"}
		how = "golang-anything build"
	}
	if kind == "python" {
		needed = []string{"port.py", "portctl"}
		how = "golang-anything build"
	}
	if kind == "php" {
		needed = []string{"port.php", "portctl"}
		how = "golang-anything build"
	}
	if kind == "csharp" {
		needed = []string{"Port.cs", "portctl"}
		how = "golang-anything build"
	}
	if kind == "java" {
		needed = []string{"Port.java", "portctl"}
		how = "golang-anything build"
	}
	if kind == "kotlin" {
		needed = []string{"Port.kt", "portctl"}
		how = "golang-anything build"
	}
	if kind == "powershell" {
		needed = []string{"port.ps1", "portctl"}
		how = "golang-anything build"
	}
	if kind == "swift" {
		needed = []string{"Port.swift", "portctl"}
		how = "golang-anything build"
	}
	if kind == "rust" {
		needed = []string{"portctl"}
		how = "golang-anything build"
	}
	if kind == "bash" {
		needed = []string{"port.sh", "portctl"}
		how = "golang-anything build"
	}
	if kind == "lua" {
		needed = []string{"port.lua", "portctl"}
		how = "golang-anything build"
	}
	if kind == "elixir" {
		needed = []string{"port.exs", "portctl"}
		how = "golang-anything build"
	}
	if kind == "scala" {
		needed = []string{"Port.scala", "portctl"}
		how = "golang-anything build"
	}
	for _, file := range needed {
		if _, err := os.Stat(filepath.Join(opts.CrateDir, file)); err != nil {
			return "", fmt.Errorf("run `golang-anything bridge %s` and `%s %s` first: %s is missing",
				opts.CrateDir, how, opts.CrateDir, file)
		}
	}
	root, err := planRoot(opts.CrateDir, opts.Unit)
	if err != nil {
		return "", err
	}
	path := filepath.Join(root, opts.Unit)
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	crateDir, err := filepath.Abs(opts.CrateDir)
	if err != nil {
		return "", err
	}
	text := string(raw)
	name := filepath.Base(crateDir)
	if strings.Contains(text, markOpen(name)) || strings.Contains(text, "# >>> golang-anything: "+name) ||
		strings.Contains(text, "-- >>> golang-anything: "+name) {
		// Already on: enabling twice must not add a second block.
		return path, nil
	}
	// The block lives in the unit's file, so the module path is relative to that file's folder.
	rel, err := filepath.Rel(filepath.Dir(path), crateDir)
	if err != nil {
		return "", err
	}
	if kind == "php" {
		// PHP cannot rebind a name: the original declaration is renamed so the block can define it again.
		for _, fn := range names {
			text = renamePhp(text, fn)
		}
	}
	if kind == "csharp" {
		// C# cannot rebind a static method either; the declaration is renamed and the block defines the name again.
		for _, fn := range names {
			text = renameCSharp(text, fn)
		}
	}
	if kind == "kotlin" {
		for _, fn := range javaWrappable(opts, names) {
			text = strings.Replace(text, "fun "+fn+"(", "fun __go_anything_original_"+fn+"(", 1)
		}
	}
	if kind == "rust" {
		wrapped := make([]string, 0, len(names))
		for _, fn := range names {
			if err := rustCheck(text, fn); err != nil {
				if len(opts.Only) > 0 {
					return "", err
				}
				continue
			}
			wrapped = append(wrapped, fn)
		}
		if len(wrapped) == 0 {
			return "", fmt.Errorf("nothing among %s can be wrapped by the Rust takeover: no top-level fn with Display arguments and a convertible return", strings.Join(names, ", "))
		}
		for _, fn := range wrapped {
			text = strings.Replace(text, "fn "+fn+"(", "fn __go_anything_original_"+fn+"(", 1)
		}
	}
	if kind == "scala" {
		for _, fn := range scalaWrappable(opts, names) {
			text = strings.Replace(text, "def "+fn+"(", "def __go_anything_original_"+fn+"(", 1)
		}
	}
	if kind == "swift" {
		for _, fn := range javaWrappable(opts, names) {
			if err := swiftCheck(text, fn); err != nil {
				return "", err
			}
		}
		for _, fn := range javaWrappable(opts, names) {
			repl := "func __go_anything_original_" + fn + "("
			switch swiftMemberKind(text, fn) {
			case "static":
				text = strings.Replace(text, "static func "+fn+"(", "static "+repl, 1)
			case "class":
				text = strings.Replace(text, "class func "+fn+"(", "class "+repl, 1)
			default:
				text = strings.Replace(text, "func "+fn+"(", repl, 1)
			}
		}
	}
	if kind == "java" {
		for _, fn := range javaWrappable(opts, names) {
			// The export name is the method name in Java; capitalising it would look for a method that does not exist.
			text = strings.Replace(text, " "+fn+"(", " __go_anything_original_"+fn+"(", 1)
		}
	}
	block := render(opts, names, filepath.ToSlash(rel), text, filepath.Base(crateDir))
	on := insert(text, block)
	if kind == "csharp" || kind == "java" {
		// A C# or Java member cannot sit at the end of the file: it has to be inside the type. A type written on one line keeps its `}` at the end of a line that already holds
		// code, and the block's opening marker would land mid-line, where `disable` does not look — so that shape is refused instead of half-written.
		if i := strings.LastIndex(text, "}"); i < 0 || (i > 0 && text[i-1] != '\n') {
			return "", fmt.Errorf("enable cannot put a block inside %s: the type's closing brace is not on its own line, so the markers would land mid-line "+
				"where `disable` does not look. Put the closing brace on its own line and try again", opts.Unit)
		}
		on = insertBeforeLastBrace(text, block)
	}
	if kind == "elixir" {
		if i := strings.LastIndex(text, "end"); i < 0 {
			return "", fmt.Errorf("enable cannot find the module's closing end in %s", opts.Unit)
		} else {
			on = text[:i] + block + text[i:]
		}
	}
	if kind == "powershell" {
		// A module's Export-ModuleMember runs in source order: a wrapper defined after it is not
		// exported, so a caller outside the module still runs the original. Put the block before
		// that call, where every function it redefines is still part of the export.
		on = insertPowerShell(text, block)
	}
	if kind == "scala" && strings.Contains(text, "object ") {
		if i := strings.LastIndex(text, "}"); i < 0 {
			return "", fmt.Errorf("enable cannot find the object's closing brace in %s", opts.Unit)
		} else {
			on = text[:i] + block + text[i:]
		}
	}
	if kind == "java" {
		on = insertBeforeLastBrace(text, block)
	}
	if kind == "java" {
		// Java has the same rule as C#: a member belongs inside the type.
		on = insertBeforeLastBrace(text, block)
	}
	if kind == "swift" {
		wrap := javaWrappable(opts, names)
		members := 0
		firstAnchor := ""
		ownerClose := -2
		for _, fn := range wrap {
			switch swiftMemberKind(text, "__go_anything_original_"+fn) {
			case "static", "class":
				members++
				anchor := "func __go_anything_original_" + fn + "("
				closeAt := swiftOwnerClose(text, anchor)
				if closeAt < 0 {
					return "", fmt.Errorf("enable cannot find the Swift type around %s", fn)
				}
				if ownerClose == -2 {
					ownerClose, firstAnchor = closeAt, anchor
				} else if ownerClose != closeAt {
					return "", fmt.Errorf("enable cannot put one Swift block inside different types: %s and %s", firstAnchor, fn)
				}
			}
		}
		if members > 0 && members < len(wrap) {
			return "", fmt.Errorf("enable cannot put one Swift block for both top-level functions and type members")
		}
		if members > 0 {
			on = insertInsideOwnerBrace(text, block, firstAnchor)
		}
	}
	if kind == "kotlin" && (strings.Contains(text, "object ") || strings.Contains(text, "class ")) {
		// The wrapper has to sit in the object that owns the function, which is the innermost brace around the declaration we just
		// renamed. The last brace of the file is the outer object in a nested one, and a wrapper there compiles and does nothing.
		owner := javaWrappable(opts, names)
		if len(owner) > 0 {
			on = insertInsideOwnerBrace(text, block, "fun __go_anything_original_"+owner[0]+"(")
		} else {
			on = insertBeforeLastBrace(text, block)
		}
	}
	// `export const f = () => …` cannot be reassigned: the binding has to become mutable first, and the
	// block records which declarations it changed so `disable` can put them back.
	on, changed := loosenConsts(on, names)
	if err := os.WriteFile(path, []byte(on), 0o644); err != nil {
		return "", err
	}
	if len(changed) > 0 {
		if err := writeLoosened(crateDir, path, changed); err != nil {
			return "", err
		}
	}
	return path, nil
}

// Disable removes the block, and reports whether there was one.
func Disable(crateDir, unit, crate string) (string, bool, error) {
	crateName := filepath.Base(crateDir)
	root, err := planRoot(crateDir, unit)
	if err != nil {
		return "", false, err
	}
	path := filepath.Join(root, unit)
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false, err
	}
	// The rename-based blocks list the declarations they renamed; read the list before the block goes. A block without that line
	// was edited by hand, and reverting it would leave `__go_anything_original_*` behind while reporting success.
	renamed := renamedFrom(string(raw))
	if kind, _ := takeover(unit); (kind == "php" || kind == "csharp" || kind == "java" || kind == "kotlin" || kind == "scala") &&
		strings.Contains(string(raw), markOpen(filepath.Base(crateDir))) && len(renamed) == 0 {
		return "", false, fmt.Errorf("%s has the block for %s but not its `golang-anything renamed:` line: "+
			"the block was edited by hand, so nothing was removed", path, crateName)
	}
	off, ok, truncated := removeChecked(string(raw), crateName)
	if truncated {
		return "", false, fmt.Errorf("%s has the opening marker for %s but not the closing one: "+
			"the block was edited by hand, so nothing was removed", path, crateName)
	}
	if !ok {
		return path, false, nil
	}
	// Put back the names the PHP block had to rename, so the file is what it was before.
	for _, fn := range renamed {
		off = strings.Replace(off, "__go_anything_original_"+fn+"(", fn+"(", 1)
	}
	// Put back the `const` the block had to loosen, so the file is what it was before.
	off = tightenConsts(off, readLoosened(crateDir, path))
	if err := os.WriteFile(path, []byte(off), 0o644); err != nil {
		return "", false, err
	}
	clearLoosened(crateDir, path)
	return path, true, nil
}

// IsOn reports whether the block is present.
func IsOn(crateDir, unit, crate string) (bool, error) {
	crateName := filepath.Base(crateDir)
	root, err := planRoot(crateDir, unit)
	if err != nil {
		return false, err
	}
	raw, err := os.ReadFile(filepath.Join(root, unit))
	if err != nil {
		return false, err
	}
	text := string(raw)
	return strings.Contains(text, markOpen(crateName)) || strings.Contains(text, "# >>> golang-anything: "+crateName) ||
		strings.Contains(text, "-- >>> golang-anything: "+crateName), nil
}

// render builds the block. Everything it needs comes from the caller, so the block is the same on every
// run: a stable block is one `disable` can find and a diff can ignore.
func render(opts Options, names []string, rel string, original string, name string) string {
	if kind, _ := takeover(opts.Unit); kind == "ruby" {
		return renderRuby(opts, names, rel, name)
	} else if kind == "python" {
		return renderPython(opts, names, rel, name)
	} else if kind == "php" {
		return renderPHP(opts, names, rel, name)
	} else if kind == "csharp" {
		return renderCSharp(opts, names, rel, name)
	} else if kind == "java" {
		return renderJava(opts, names, rel, name)
	} else if kind == "kotlin" {
		return renderKotlin(opts, names, rel, name)
	} else if kind == "powershell" {
		return renderPowerShell(opts, names, rel, name)
	} else if kind == "swift" {
		return renderSwift(opts, names, rel, original, name)
	} else if kind == "rust" {
		return renderRust(opts, names, rel, original, name)
	} else if kind == "bash" {
		return renderBash(opts, names, rel, name)
	} else if kind == "lua" {
		return renderLua(opts, names, rel, name)
	} else if kind == "elixir" {
		return renderElixir(opts, names, rel, name)
	} else if kind == "scala" {
		return renderScala(opts, names, rel, name)
	}
	var b strings.Builder
	// The marker names the crate folder, not its import path: short enough to read in a diff.
	b.WriteString(markOpen(name) + "\n")
	module := rel + "/index.cjs"
	if !strings.HasPrefix(rel, ".") {
		module = "./" + module
	}
	esm := strings.Contains(original, "export ") || strings.Contains(original, "import ")
	if esm {
		b.WriteString("import { createRequire as __goAnythingRequire } from 'node:module'\n")
		fmt.Fprintf(&b, "const __goAnything = __goAnythingRequire(import.meta.url)(%q)\n", module)
	} else {
		fmt.Fprintf(&b, "const __goAnything = require(%q)\n", module)
	}
	if opts.Mode == Async {
		b.WriteString("// async mode: every switched function now returns a promise\n")
	} else {
		b.WriteString("// sync mode: the in-process addon keeps the original's signature\n")
	}
	sort.Strings(names)
	for _, name := range names {
		if opts.Mode == Async {
			fmt.Fprintf(&b, "%s = (...args) => __goAnything.%s(...args)\n", name, name)
		} else {
			fmt.Fprintf(&b, "%s = (...args) => __goAnything.callSync(%q, ...args)\n", name, name)
		}
	}
	b.WriteString(markClose(name) + "\n")
	return b.String()
}

// insertPowerShell puts the block before Export-ModuleMember when the file calls it, so functions
// defined by the block are exported. Without that call the end of the file is the right place.
func insertPowerShell(text, block string) string {
	offset := 0
	for _, line := range strings.SplitAfter(text, "\n") {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "export-modulemember") {
			return text[:offset] + block + text[offset:]
		}
		offset += len(line)
	}
	return insert(text, block)
}

func psSingleQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// insert puts the block at the end of the file, after a newline, so the declarations above it exist.
func insert(text, block string) string {
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return text + block
}

// remove takes the block out and returns the text with the same bytes it had before `insert`.
func remove(text, crate string) (string, bool) {
	out, ok, _ := removeChecked(text, crate)
	return out, ok
}

// removeChecked also reports a half-removed block: an opening marker without its closing one means the
// file was edited by hand, and saying "nothing to remove" would send a person looking in the wrong place.
func removeChecked(text, crate string) (string, bool, bool) {
	open := markOpen(crate)
	close := markClose(crate)
	if strings.Contains(text, "# >>> golang-anything: "+crate) {
		// The Ruby/Bash blocks say the same thing in that language's comment.
		open = "# >>> golang-anything: " + crate
		close = "# <<< golang-anything: " + crate
	}
	if strings.Contains(text, "-- >>> golang-anything: "+crate) {
		open = "-- >>> golang-anything: " + crate
		close = "-- <<< golang-anything: " + crate
	}
	start := strings.Index(text, open)
	if start < 0 {
		return text, false, false
	}

	end := strings.Index(text[start:], close)
	if end < 0 {
		return text, false, true
	}
	end = start + end + len(close)
	// Take the trailing newline with it, or every disable leaves one more blank line behind.
	if end < len(text) && text[end] == '\n' {
		end++
	}
	return text[:start] + text[end:], true, false
}

// planRoot walks up from the crate until the unit's file is under a parent.
func planRoot(crateDir, rel string) (string, error) {
	dir, err := filepath.Abs(crateDir)
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, rel)); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no folder above %s holds %s", crateDir, rel)
		}
		dir = parent
	}
}

// ExportsOf lists what a manifest can switch on, so the CLI and the tests agree.
func ExportsOf(crateDir string) ([]string, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return nil, err
	}
	var m struct {
		Exports []struct {
			Name    string `json:"name"`
			Blocked string `json:"blocked"`
		} `json:"exports"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	var out []string
	for _, e := range m.Exports {
		if e.Blocked == "" {
			out = append(out, e.Name)
		}
	}
	return out, nil
}

// UnitOf reads the unit a manifest names.
func UnitOf(crateDir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return "", err
	}
	var m struct {
		Unit string `json:"unit"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", err
	}
	return m.Unit, nil
}

// loosenConsts turns `export const <name> =` into `export let <name> =` for the exports a block
// reassigns, and answers which ones it changed. A function declaration is already assignable.
func loosenConsts(text string, names []string) (string, []string) {
	var changed []string
	for _, name := range names {
		for _, prefix := range []string{"export const " + name + " ", "export const " + name + "="} {
			at := strings.Index(text, prefix)
			if at < 0 {
				continue
			}
			// Only the declaration, not a mention of the name in a comment or a string.
			lineStart := strings.LastIndexByte(text[:at], '\n') + 1
			if strings.TrimSpace(text[lineStart:at]) != "" {
				continue
			}
			text = text[:at] + "export let " + text[at+len("export const "):]
			changed = append(changed, name)
			break
		}
	}
	return text, changed
}

// tightenConsts is the reverse: `export let <name> =` back to `export const <name> =`.
func tightenConsts(text string, names []string) string {
	for _, name := range names {
		text = strings.Replace(text, "export let "+name+" ", "export const "+name+" ", 1)
	}
	return text
}

// loosenedPath is where the record of changed declarations lives: next to the crate, not in the source.
func loosenedPath(crateDir, unitPath string) string {
	sum := fingerprint.Of([]byte(unitPath))
	return filepath.Join(crateDir, "work", "enabled-"+sum[:6]+".json")
}

func writeLoosened(crateDir, unitPath string, names []string) error {
	path := loosenedPath(crateDir, unitPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	body, err := json.Marshal(names)
	if err != nil {
		return err
	}
	return os.WriteFile(path, body, 0o644)
}

func readLoosened(crateDir, unitPath string) []string {
	body, err := os.ReadFile(loosenedPath(crateDir, unitPath))
	if err != nil {
		return nil
	}
	var names []string
	if json.Unmarshal(body, &names) != nil {
		return nil
	}
	return names
}

func clearLoosened(crateDir, unitPath string) { os.Remove(loosenedPath(crateDir, unitPath)) }

// renderRuby writes the block for a Ruby unit: require the wrapper, reopen the owner, redefine each function.
//
// Ruby lets a module or a class be reopened and a method redefined, so the block can live at the end of the
// file and `disable` can lift it out byte for byte. A top-level `def` is a private method of Object, which is
// reopened the same way.
// renamedFrom reads the list `renderPHP` wrote into the block, so `disable` can undo the renames.
func renamedFrom(text string) []string {
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "// golang-anything renamed: ") {
			return strings.Fields(strings.TrimPrefix(line, "// golang-anything renamed: "))
		}
	}
	return nil
}

// renderPHP shadows the module-level functions. PHP cannot rebind a name the way Python can, so the original declaration is
// renamed first (see renamePhp) and this block defines the same name again; `disable` reads the rename list out of the block and
// puts the names back, which is what makes it byte-identical.
func renderPHP(opts Options, names []string, rel, name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "// >>> golang-anything: %s is on. `golang-anything disable` removes this block.\n", name)
	fmt.Fprintf(&b, "// golang-anything renamed: %s\n", strings.Join(sortedCopy(names), " "))
	fmt.Fprintf(&b, "require_once __DIR__ . %q;\n", "/"+rel+"/port.php")
	for _, fn := range sortedCopy(names) {
		fmt.Fprintf(&b, "function %s(...$args) { return GoPort::%s(...$args); }\n", fn, fn)
	}
	fmt.Fprintf(&b, "// <<< golang-anything: %s\n", name)
	return b.String()
}

// javaWrappable keeps the exports a Java block can reproduce: the wrapper returns the original's type, so only types with a text
// conversion qualify. A name that is not here is left untouched rather than given a wrapper that does not compile.
func javaWrappable(opts Options, names []string) []string {
	var out []string
	for _, fn := range names {
		if javaConvert(opts.Returns[fn]) != "" {
			out = append(out, fn)
		}
	}
	return out
}

// javaSignature spells a parameter list and the arguments that forward it. Types the port cannot name stay `Object`, which any
// caller can pass.
func javaSignature(params []string) (string, string) {
	if len(params) == 0 {
		return "", ""
	}
	var decls, args []string
	for i, p := range params {
		name := fmt.Sprintf("a%d", i)
		typ := "Object"
		switch strings.TrimSpace(p) {
		case "int", "int32", "integer":
			typ = "int"
		case "long", "int64":
			typ = "long"
		case "double", "float64", "float", "float32", "number":
			typ = "double"
		case "bool", "boolean":
			typ = "boolean"
		case "string", "String", "char":
			typ = "String"
		}
		decls = append(decls, typ+" "+name)
		args = append(args, ", "+name)
	}
	return strings.Join(decls, ", "), strings.Join(args, "")
}

// javaConvert maps a return type to the expression that turns the port's text into it. "" means the type has no conversion.
func javaConvert(returns string) string {
	switch strings.TrimSpace(returns) {
	case "int", "int32", "integer", "long", "int64":
		return "parseInt"
	case "string", "String", "char":
		return "text"
	case "double", "float64", "float", "float32", "number":
		return "parseDouble"
	case "bool", "boolean":
		return "parseBoolean"
	}
	return ""
}

func exported(name string) string {
	if name == "" {
		return ""
	}
	r := []rune(name)
	if r[0] >= 'a' && r[0] <= 'z' {
		r[0] -= 'a' - 'A'
	}
	return string(r)
}

// renderPowerShell redefines the functions after their originals. PowerShell resolves a later definition in the same scope, so no rename is
// needed — which also makes `disable` a plain block removal.
func renderPowerShell(opts Options, names []string, rel, name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# >>> golang-anything: %s is on. `golang-anything disable` removes this block.\n", name)
	// Single quotes are literal in PowerShell. %q would let a $ in the crate path expand.
	fmt.Fprintf(&b, ". (Join-Path $PSScriptRoot %s)\n", psSingleQuote("/"+rel+"/port.ps1"))
	for _, fn := range sortedCopy(names) {
		fmt.Fprintf(&b, "function %s { Invoke-GoPort %q $args }\n", fn, fn)
	}
	fmt.Fprintf(&b, "# <<< golang-anything: %s\n", name)
	return b.String()
}

// renderKotlin defines the same names again over `Port.kt`. Kotlin keeps top-level functions in the file's package, so the block
// simply follows them; a unit whose functions belong to an object or class is refused above rather than given a wrapper nobody sees.
func renderKotlin(opts Options, names []string, rel, name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "// >>> golang-anything: %s is on. `golang-anything disable` removes this block.\n", name)
	wrap := javaWrappable(opts, names)
	fmt.Fprintf(&b, "// golang-anything renamed: %s\n", strings.Join(sortedCopy(wrap), " "))
	for _, fn := range sortedCopy(wrap) {
		sig, args := kotlinSignature(opts.Params[fn])
		switch javaConvert(opts.Returns[fn]) {
		case "parseInt":
			if strings.Contains(opts.Returns[fn], "long") || strings.Contains(opts.Returns[fn], "int64") {
				fmt.Fprintf(&b, "fun %s(%s): Long = Port.call(%q%s).toLong()\n", fn, sig, fn, args)
			} else {
				fmt.Fprintf(&b, "fun %s(%s): Int = Port.call(%q%s).toInt()\n", fn, sig, fn, args)
			}
		case "parseDouble":
			fmt.Fprintf(&b, "fun %s(%s): Double = Port.call(%q%s).toDouble()\n", fn, sig, fn, args)
		case "parseBoolean":
			fmt.Fprintf(&b, "fun %s(%s): Boolean = Port.call(%q%s).toBoolean()\n", fn, sig, fn, args)
		default:
			fmt.Fprintf(&b, "fun %s(%s): String = Port.call(%q%s)\n", fn, sig, fn, args)
		}
	}
	fmt.Fprintf(&b, "// <<< golang-anything: %s\n", name)
	return b.String()
}

// kotlinSignature spells a parameter list and the arguments that forward it.
func kotlinSignature(params []string) (string, string) {
	if len(params) == 0 {
		return "", ""
	}
	var decls, args []string
	for i, p := range params {
		name := fmt.Sprintf("a%d", i)
		typ := "Any?"
		switch strings.TrimSpace(p) {
		case "int", "int32", "integer":
			typ = "Int"
		case "long", "int64":
			typ = "Long"
		case "double", "float64", "float", "float32", "number":
			typ = "Double"
		case "bool", "boolean":
			typ = "Boolean"
		case "string", "String", "char":
			typ = "String"
		}
		decls = append(decls, name+": "+typ)
		args = append(args, ", "+name)
	}
	return strings.Join(decls, ", "), strings.Join(args, "")
}

// renderJava shadows the static methods with wrappers that speak the port's answer in the original's type.
func renderJava(opts Options, names []string, rel, name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "// >>> golang-anything: %s is on. `golang-anything disable` removes this block.\n", name)
	wrap := javaWrappable(opts, names)
	fmt.Fprintf(&b, "// golang-anything renamed: %s\n", strings.Join(sortedCopy(wrap), " "))
	for _, fn := range sortedCopy(wrap) {
		// The wrapper keeps the original's name: callers ask for `twice`, not `Twice`.
		gname := fn
		sig, args := javaSignature(opts.Params[fn])
		switch javaConvert(opts.Returns[fn]) {
		case "parseInt":
			if strings.Contains(opts.Returns[fn], "long") || strings.Contains(opts.Returns[fn], "int64") {
				fmt.Fprintf(&b, "public static long %s(%s) throws Exception { return Long.parseLong(Port.call(%q%s)); }\n", gname, sig, fn, args)
			} else {
				fmt.Fprintf(&b, "public static int %s(%s) throws Exception { return Integer.parseInt(Port.call(%q%s)); }\n", gname, sig, fn, args)
			}
		case "parseDouble":
			fmt.Fprintf(&b, "public static double %s(%s) throws Exception { return Double.parseDouble(Port.call(%q%s)); }\n", gname, sig, fn, args)
		case "parseBoolean":
			fmt.Fprintf(&b, "public static boolean %s(%s) throws Exception { return Boolean.parseBoolean(Port.call(%q%s)); }\n", gname, sig, fn, args)
		default:
			fmt.Fprintf(&b, "public static String %s(%s) throws Exception { return Port.call(%q%s); }\n", gname, sig, fn, args)
		}
	}
	fmt.Fprintf(&b, "// <<< golang-anything: %s\n", name)
	return b.String()
}

func exportedAll(names []string) []string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		out = append(out, exported(n))
	}
	sort.Strings(out)
	return out
}

// renderCSharp shadows the static methods the same way PHP shadows functions: the original declaration is renamed and the name is
// defined again over `Port.cs`, which has to be part of the caller's compilation.
func renderCSharp(opts Options, names []string, rel, name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "// >>> golang-anything: %s is on. `golang-anything disable` removes this block.\n", name)
	// The list has to carry the names that were actually renamed — `renameCSharp` capitalises — or `disable` looks for
	// `__go_anything_original_pad` while the file holds `__go_anything_original_Pad` and reports a clean revert that never happened.
	listed := make([]string, 0, len(names))
	for _, fn := range names {
		listed = append(listed, strings.ToUpper(fn[:1])+fn[1:])
	}
	fmt.Fprintf(&b, "// golang-anything renamed: %s\n", strings.Join(sortedCopy(listed), " "))
	for _, fn := range sortedCopy(names) {
		gname := strings.ToUpper(fn[:1]) + fn[1:]
		// `object` rather than `object?`: the unit's own file may have no `#nullable enable`, and a nullable annotation there is a
		// warning turned error in some projects.
		fmt.Fprintf(&b, "public static object %s(params object[] args) => GoPort.%s(args);\n", gname, gname)
	}
	fmt.Fprintf(&b, "// <<< golang-anything: %s\n", name)
	return b.String()
}

// insertInsideOwnerBrace puts the block before the `}` that closes the innermost `{` containing anchor. A nested type would otherwise
// receive the wrapper at the outer level: it compiles, the call site still runs the original, and nothing says so.
func insertInsideOwnerBrace(text, block, anchor string) string {
	i := strings.Index(text, anchor)
	if i < 0 {
		return insertBeforeLastBrace(text, block)
	}
	depth, open := 0, -1
	for j := i; j >= 0; j-- {
		switch text[j] {
		case '}':
			depth++
		case '{':
			if depth == 0 {
				open = j
			} else {
				depth--
			}
		}
		if open >= 0 {
			break
		}
	}
	if open < 0 {
		return insertBeforeLastBrace(text, block)
	}
	depth = 0
	for j := open; j < len(text); j++ {
		switch text[j] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return text[:j] + block + text[j:]
			}
		}
	}
	return insertBeforeLastBrace(text, block)
}

// insertBeforeLastBrace puts the block inside the type it belongs to. `insert` appends at the end of the file, which is right for
// a PHP file full of top-level functions and wrong for a class: C# refuses a member outside a type.
func insertBeforeLastBrace(text, block string) string {
	i := strings.LastIndex(text, "}")
	if i < 0 {
		return insert(text, block)
	}
	// No trimming and no extra newline: the block carries its own trailing newline, so removing it leaves the bytes it found. A type written on one line keeps its `}` at the
	// end of a line that already holds code, and the block's opening marker then lands mid-line; `enable` refuses that shape (see the note in ROADMAP) rather than write a
	// block `disable` cannot find.
	return text[:i] + block + text[i:]
}

// renameCSharp renames one static method declaration so the block can define the same name again.
func renameCSharp(text, fn string) string {
	gname := strings.ToUpper(fn[:1]) + fn[1:]
	needle := " " + gname + "("
	return strings.Replace(text, needle, " __go_anything_original_"+gname+"(", 1)
}

// renamePhp renames one top-level function declaration so the block can define the same name again. The marker prefix is the
// same one `disable` looks for; a name that does not appear is left alone.
func renamePhp(text, fn string) string {
	needle := "function " + fn + "("
	return strings.Replace(text, needle, "function __go_anything_original_"+fn+"(", 1)
}

func sortedCopy(names []string) []string {
	out := append([]string(nil), names...)
	sort.Strings(out)
	return out
}

// renderPython rebinds each module-level name to the port's own helper. The helper (`port.py`, written by `bridge`) already
// owns the child process and its lock, so the block stays small and the original function is left where it is.
func renderPython(opts Options, names []string, rel, name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# >>> golang-anything: %s is on. `golang-anything disable` removes this block.\n", name)
	b.WriteString("# The original below is unchanged; every call now goes to the Go port over the stdio bridge.\n")
	b.WriteString("import os as _go_anything_os, sys as _go_anything_sys\n")
	fmt.Fprintf(&b, "_go_anything_sys.path.insert(0, _go_anything_os.path.join(_go_anything_os.path.dirname(__file__), %q))\n", rel)
	b.WriteString("import port as _go_anything_port\n")
	sort.Strings(names)
	for _, fn := range names {
		fmt.Fprintf(&b, "_go_anything_original_%s = %s\n", fn, fn)
		fmt.Fprintf(&b, "def %s(*args, **kwargs):\n    return _go_anything_port.%s(*args)\n", fn, fn)
	}
	fmt.Fprintf(&b, "# <<< golang-anything: %s\n", name)
	return b.String()
}

func renderRuby(opts Options, names []string, rel, name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# >>> golang-anything: %s is on. `golang-anything disable` removes this block.\n", name)
	b.WriteString("# The original below is unchanged; every call now goes to the Go port over the stdio bridge.\n")
	fmt.Fprintf(&b, "require_relative %q\n", rel+"/port")
	owners := map[string][]string{}
	for _, export := range opts.Owners {
		owners[export.Owner] = append(owners[export.Owner], export.Name)
	}
	if len(owners) == 0 {
		owners[""] = names
	}
	for _, owner := range sortedKeys(owners) {
		if owner == "" {
			b.WriteString("class Object\n")
		} else {
			fmt.Fprintf(&b, "module %s\n  class << self\n", owner)
		}
		for _, fn := range owners[owner] {
			if owner == "" {
				fmt.Fprintf(&b, "  def %s(*args)\n    GoPort.call(%q, *args)\n  end\n  private :%s\n", fn, fn, fn)
			} else {
				fmt.Fprintf(&b, "    def %s(*args)\n      GoPort.call(%q, *args)\n    end\n", fn, fn)
			}
		}
		if owner == "" {
			b.WriteString("end\n")
		} else {
			b.WriteString("  end\nend\n")
		}
	}
	fmt.Fprintf(&b, "# <<< golang-anything: %s\n", name)
	return b.String()
}

// sortedKeys answers a map's keys in order, so the block is stable across runs.
func sortedKeys(m map[string][]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// renderBash rebinds shell functions at the end of the file: Bash keeps the last definition, so the
// original functions stay where they are and the block replaces them with calls into port.sh.
func renderBash(opts Options, names []string, rel, name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# >>> golang-anything: %s is on. `golang-anything disable` removes this block.\n", name)
	b.WriteString("# The original below is unchanged; every call now goes to the Go port over the stdio bridge.\n")
	fmt.Fprintf(&b, "source %q\n", filepath.ToSlash(rel)+"/port.sh")
	sort.Strings(names)
	for _, fn := range names {
		fmt.Fprintf(&b, "%s() { _go_port_call %q \"$@\"; }\n", fn, fn)
	}
	fmt.Fprintf(&b, "# <<< golang-anything: %s\n", name)
	return b.String()
}

// renderLua rebinds functions at the end of the chunk: Lua assignments resolve to the local when one is
// in scope and to the global otherwise, so both `local function` and `function` exports are replaced.
func renderLua(opts Options, names []string, rel, name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "-- >>> golang-anything: %s is on. `golang-anything disable` removes this block.\n", name)
	b.WriteString("-- The original above is unchanged; every call now goes to the Go port over the stdio bridge.\n")
	fmt.Fprintf(&b, "dofile(%q)\n", filepath.ToSlash(rel)+"/port.lua")
	sort.Strings(names)
	for _, fn := range names {
		fmt.Fprintf(&b, "local __go_anything_original_%s = %s\n", fn, fn)
		fmt.Fprintf(&b, "function %s(...)\n  return _go_port_call(%q, ...)\nend\n", fn, fn)
	}
	fmt.Fprintf(&b, "-- <<< golang-anything: %s\n", name)
	return b.String()
}

// renderElixir inserts defoverridable + wrappers inside the unit's defmodule; GoPort is loaded at compile time.
func renderElixir(opts Options, names []string, rel, name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# >>> golang-anything: %s is on. `golang-anything disable` removes this block.\n", name)
	fmt.Fprintf(&b, "  Code.require_file(Path.join(__DIR__, %q))\n", filepath.ToSlash(rel)+"/port.exs")
	overrides := make([]string, 0, len(names))
	for _, fn := range sortedCopy(names) {
		arity := len(opts.Params[fn])
		overrides = append(overrides, fmt.Sprintf("%s: %d", fn, arity))
	}
	if len(overrides) > 0 {
		fmt.Fprintf(&b, "  defoverridable %s\n", strings.Join(overrides, ", "))
	}
	for _, fn := range sortedCopy(names) {
		arity := len(opts.Params[fn])
		args := make([]string, 0, arity)
		for i := 1; i <= arity; i++ {
			args = append(args, fmt.Sprintf("a%d", i))
		}
		if arity == 0 {
			fmt.Fprintf(&b, "  def %s() do\n    GoPort.%s()\n  end\n", fn, fn)
		} else {
			fmt.Fprintf(&b, "  def %s(%s) do\n    GoPort.%s(%s)\n  end\n", fn, strings.Join(args, ", "), fn, strings.Join(args, ", "))
		}
	}
	fmt.Fprintf(&b, "# <<< golang-anything: %s\n", name)
	return b.String()
}

// scalaWrappable lists exports whose return type maps to a GoPort text conversion.
func scalaWrappable(opts Options, names []string) []string {
	var out []string
	for _, fn := range names {
		if scalaConvert(opts.Returns[fn]) != "" {
			out = append(out, fn)
		}
	}
	return out
}

func scalaConvert(returns string) string {
	switch strings.TrimSpace(returns) {
	case "Int", "int", "int32", "Integer":
		return ".toInt"
	case "Long", "long", "int64":
		return ".toLong"
	case "Double", "double", "float64":
		return ".toDouble"
	case "Float", "float", "float32":
		return ".toFloat"
	case "Boolean", "bool", "boolean":
		return ".toBoolean"
	case "String", "string", "char":
		return ""
	}
	return ""
}

func scalaParamType(t string) string {
	switch strings.TrimSpace(t) {
	case "Int", "int", "int32", "Integer":
		return "Int"
	case "Long", "long", "int64":
		return "Long"
	case "Double", "double", "float64":
		return "Double"
	case "Float", "float", "float32":
		return "Float"
	case "Boolean", "bool", "boolean":
		return "Boolean"
	case "String", "string", "char":
		return "String"
	}
	return "Any"
}

// renderScala renames object methods/top-level defs and defines forwarding members inside the object.
func renderScala(opts Options, names []string, rel, name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "// >>> golang-anything: %s is on. `golang-anything disable` removes this block.\n", name)
	wrap := scalaWrappable(opts, names)
	fmt.Fprintf(&b, "// golang-anything renamed: %s\n", strings.Join(sortedCopy(wrap), " "))
	for _, fn := range sortedCopy(wrap) {
		params := opts.Params[fn]
		decls := make([]string, 0, len(params))
		args := make([]string, 0, len(params))
		for i, p := range params {
			an := fmt.Sprintf("a%d", i)
			decls = append(decls, an+": "+scalaParamType(p))
			args = append(args, an)
		}
		fmt.Fprintf(&b, "def %s(%s): %s = GoPort.%s(%s)%s\n", fn, strings.Join(decls, ", "), strings.TrimSpace(opts.Returns[fn]), fn, strings.Join(args, ", "), scalaConvert(opts.Returns[fn]))
	}
	fmt.Fprintf(&b, "// <<< golang-anything: %s\n", name)
	return b.String()
}
