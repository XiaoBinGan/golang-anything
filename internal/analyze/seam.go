package analyze

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"

	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// PackageEntries names one published package and the files its entry points resolve to.
// Order is kept: when two entry files in a package define the same name, the first one wins.
type PackageEntries struct {
	Package string
	Entries []string
}

// Input is what the seam walk needs from package discovery: the packages and their entry files,
// plus each file's local import specifiers resolved to repository paths. Bare or unresolved
// specifiers are simply absent, which stops the walk at that edge.
type Input struct {
	Entries []PackageEntries
	Imports map[string]map[string]string
}

// Def is one definition the parser found in a file. A non-nil Reason keeps it behind the bridge;
// the other fields describe effects the port has to preserve.
type Def struct {
	Name     string
	Kind     string
	Line     int
	Reason   *string
	Warnings []string
	Mutates  bool
	Stdout   *int
}

// SeamItem is one public export reachable from a package entry, attributed to the definition that
// actually declares it rather than to the barrel that forwards it. Unit is empty when the defining
// file is not part of the plan's units.
type SeamItem struct {
	Package    string  `json:"package"`
	Name       string  `json:"name"`
	Kind       string  `json:"kind"`
	At         string  `json:"at"`
	Unit       *string `json:"unit,omitempty"`
	Bridgeable bool    `json:"bridgeable"`
	Reason     *string `json:"reason,omitempty"`
}

type resolvedDef struct {
	file string
	def  Def
}

type seamWalk struct {
	root     string
	input    *Input
	defs     func(string) []Def
	memo     map[string]map[string]resolvedDef
	visiting map[string]bool
}

// exported resolves a file's public names through local re-export chains. A cycle contributes no
// further names; the names already collected on the current file stay. Unresolved specifiers are
// skipped, so the walk never guesses outside what package discovery resolved.
func (w *seamWalk) exported(file string) map[string]resolvedDef {
	if found, ok := w.memo[file]; ok {
		return found
	}
	if w.visiting[file] {
		return map[string]resolvedDef{}
	}
	w.visiting[file] = true

	out := map[string]resolvedDef{}
	for _, d := range w.defs(file) {
		if _, ok := out[d.Name]; !ok {
			out[d.Name] = resolvedDef{file: file, def: d}
		}
	}

	data, err := os.ReadFile(filepath.Join(w.root, filepath.FromSlash(file)))
	code := ""
	if err == nil {
		code = ts.ScriptOf(file, string(data))
	}
	for _, r := range ts.Reexports(file, code) {
		spec := r.From
		var names [][2]string
		switch r.Kind {
		case "all":
			names = nil
		case "named":
			names = r.Names
		default:
			continue
		}
		target, ok := w.input.Imports[file][spec]
		if !ok {
			continue
		}
		there := w.exported(target)
		if r.Kind == "all" {
			for name, def := range there {
				if name == "default" {
					continue
				}
				if _, ok := out[name]; !ok {
					out[name] = def
				}
			}
			continue
		}
		for _, pair := range names {
			local, public := pair[0], pair[1]
			if def, ok := there[local]; ok {
				if _, ok := out[public]; !ok {
					out[public] = def
				}
			}
		}
	}

	delete(w.visiting, file)
	w.memo[file] = out
	return out
}

// Items walks every package entry and returns its public seam, sorted by package and name.
// It also counts, per unit, the distinct definitions behind that unit's bridgeable direct
// definitions. Barrel aliases are not definitions: two aliases for one definition count once,
// while two definitions sharing a source line count twice. Definitions without a unit or with a
// blocking reason do not count.
func Items(root string, input Input, unitOf map[string]string, defs func(string) []Def) ([]SeamItem, map[string]int) {
	if defs == nil {
		defs = func(string) []Def { return nil }
	}
	walk := &seamWalk{
		root:     root,
		input:    &input,
		defs:     defs,
		memo:     map[string]map[string]resolvedDef{},
		visiting: map[string]bool{},
	}

	type definitionKey struct {
		file string
		line int
		name string
	}
	definitions := map[string]map[definitionKey]bool{}
	out := map[[2]string]SeamItem{}

	for _, entries := range input.Entries {
		for _, entry := range entries.Entries {
			for name, resolved := range walk.exported(entry) {
				key := [2]string{entries.Package, name}
				if _, ok := out[key]; ok {
					continue
				}
				file, def := resolved.file, resolved.def
				unit, inUnit := unitOf[file]
				item := SeamItem{
					Package:    entries.Package,
					Name:       name,
					Kind:       def.Kind,
					At:         file + ":" + strconv.Itoa(def.Line),
					Bridgeable: def.Reason == nil,
					Reason:     def.Reason,
				}
				if inUnit {
					item.Unit = &unit
					if def.Reason == nil {
						if definitions[unit] == nil {
							definitions[unit] = map[definitionKey]bool{}
						}
						definitions[unit][definitionKey{file: file, line: def.Line, name: def.Name}] = true
					}
				}
				out[key] = item
			}
		}
	}

	items := make([]SeamItem, 0, len(out))
	for _, item := range out {
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Package != items[j].Package {
			return items[i].Package < items[j].Package
		}
		return items[i].Name < items[j].Name
	})

	counts := make(map[string]int, len(definitions))
	for unit, set := range definitions {
		counts[unit] = len(set)
	}
	return items, counts
}

// ApplySeam computes the seam for a report and stores it on the report and its units. The caller
// supplies package entries and resolved local imports because package discovery is separate from
// the file walk that builds the report.
func ApplySeam(report *Report, root string, input Input, defs func(string) []Def) []SeamItem {
	if report == nil {
		return nil
	}
	unitOf := map[string]string{}
	for _, u := range report.Units {
		for _, file := range u.Files {
			if _, ok := unitOf[file]; !ok {
				unitOf[file] = u.ID
			}
		}
	}
	items, counts := Items(root, input, unitOf, defs)
	report.Seam = items
	for i := range report.Units {
		report.Units[i].Seam = counts[report.Units[i].ID]
	}
	return items
}
