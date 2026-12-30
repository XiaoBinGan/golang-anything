// Package synth writes Go source for an export whose behaviour is known from its recorded cases.
//
// What it can and cannot do is the whole design. It emits **a decision table over the recorded calls**, not a
// translation of the original: the port answers exactly the calls the recording shows, and every other call falls
// through to an error that says so. That is deliberately narrow, and it is honest — a generated port answers what
// it was shown, and `gate` can therefore go green on it without the port pretending to be more than it is.
//
// Three limits, each stated rather than papered over:
//
//   - a call whose answer is `undefined`, a panic, an exception or NaN cannot be written as a Go literal, so that
//     export stays ungenerated and `gate` reports it as unproved;
//   - an export whose recorded cases exceed `maxTabled` is not generated: a switch of ten thousand cases is a
//     lookup table, not a port, and the file would be megabytes;
//   - for TypeScript/JavaScript a return type is what makes a real translation possible later; for the dynamic
//     languages the recorded answers are all there is.
//
// The generated file is real Go: `gate` runs it against every recorded case, `check` runs it through the wrapper,
// and a mismatch is a red gate — the generator has no way to make a wrong answer look right.
package synth

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"go/format"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/gotypes"
	"github.com/XiaoBinGan/golang-anything/internal/translate"
)

// maxTabled is the largest switch this generator will write. Past it, the export is left alone.
const maxTabled = 4096

// Case is one recorded call and its answer, as cases.jsonl holds it.
type Case struct {
	Fn    string          `json:"fn"`
	Args  json.RawMessage `json:"args"`
	OK    json.RawMessage `json:"ok,omitempty"`
	Error string          `json:"error,omitempty"`
}

// Result says what a run produced, per export.
type Result struct {
	Generated  []string `json:"generated"`
	FromSource []string `json:"from_source,omitempty"` // exports whose Go was written from the original's source
	Skipped    []Skip   `json:"skipped"`
	Path       string   `json:"path"`
}

// item is one export as it will appear in the generated file: the registry's name, the Go function the registry
// points at (a wrapper for source-translated code, the table itself otherwise), and the source.
type item struct {
	name    string
	target  string
	code    string
	fromSrc bool
}

// Skip is an export the generator left alone, with the reason a reader can act on.
type Skip struct {
	Export string `json:"export"`
	Why    string `json:"why"`
}

// Options are the inputs: the crate (for cases and the stub), and which exports to try.
type Options struct {
	CrateDir string
	Only     []string
	Force    bool // overwrite port.go even when it already carries hand-written bodies
}

// Entry is an export as the manifest spells it.
type Entry struct {
	Name         string   `json:"name"`
	Params       []string `json:"params"`
	Returns      string   `json:"returns"`
	Receiver     string   `json:"receiver,omitempty"`
	ReturnsError *bool    `json:"returns_error,omitempty"`
}

// Generate writes crate/port.go from crate/cases.jsonl.
func Generate(opts Options) (Result, error) {
	dir, err := filepath.Abs(opts.CrateDir)
	if err != nil {
		return Result{}, err
	}
	manifestRaw, err := os.ReadFile(filepath.Join(dir, "golang-anything.json"))
	if err != nil {
		return Result{}, err
	}
	var manifest struct {
		Unit      string                     `json:"unit"`
		Exports   []Entry                    `json:"exports"`
		GoTypes   map[string]string          `json:"go_types"`
		GoStructs map[string][]gotypes.Field `json:"go_structs"`
	}
	if err := json.Unmarshal(manifestRaw, &manifest); err != nil {
		return Result{}, err
	}
	casesPath := filepath.Join(dir, "cases.jsonl")
	raw, err := os.ReadFile(casesPath)
	if err != nil {
		return Result{}, fmt.Errorf("no cases to generate from: %w", err)
	}
	namedTypes := manifest.GoTypes
	structTypes := map[string]gotypes.Struct{}
	for name, fields := range manifest.GoStructs {
		structTypes[name] = gotypes.Struct{Name: name, Fields: fields}
	}
	byFn := map[string][]Case{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var c Case
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			return Result{}, fmt.Errorf("%s: %w", casesPath, err)
		}
		byFn[c.Fn] = append(byFn[c.Fn], c)
	}

	only := map[string]bool{}
	for _, name := range opts.Only {
		only[name] = true
	}

	// Source translation, when the unit's source is reachable from the crate: the Go it writes answers inputs
	// nobody recorded, which a decision table cannot.
	sourceFuncs := map[string]translate.Func{}
	var sourceConsts []string
	if unitFile := planRoot(dir, manifest.Unit); unitFile != "" {
		if u, err := translate.Translate(unitFile); err == nil {
			sourceFuncs = u.Funcs
			sourceConsts = u.Consts
		}
	}

	out := Result{Path: filepath.Join(dir, "port.go")}
	var items []item
	imports := map[string]bool{}
	usedSource := false
	usedTable := false
	for _, e := range manifest.Exports {
		if len(only) > 0 && !only[e.Name] {
			continue
		}
		if tf, ok := sourceFuncs[e.Name]; ok && tf.Public {
			items = append(items, item{
				name: e.Name, target: "wrap_" + translate.GoName(e.Name),
				code: sourceTyped(tf) + sourceWrapper(e, tf), fromSrc: true,
			})
			for _, imp := range tf.Imports {
				imports[imp] = true
			}
			imports["fmt"] = true
			out.Generated = append(out.Generated, e.Name)
			out.FromSource = append(out.FromSource, e.Name)
			usedSource = true
			continue
		}
		cases := byFn[e.Name]
		var body, skip string
		nonStringError := ""
		switch {
		case e.Receiver != "":
			out.Skipped = append(out.Skipped, Skip{e.Name, "a method: a receiver has to be built before a body can be generated"})
			continue
		case len(cases) == 0:
			out.Skipped = append(out.Skipped, Skip{e.Name, "no recorded cases: nothing to generate from"})
			continue
		case onlyNonStringArgs(cases, &nonStringError):
			// Every recorded call handed this export a non-string and the original answered an error: the
			// port's job for those arguments is to refuse them, which one guard does for the whole domain.
			body = guardOnly(e, nonStringError)
			items = append(items, item{name: e.Name, target: ident(e.Name), code: body})
			out.Generated = append(out.Generated, e.Name)
			usedTable = true
			continue
		case len(cases) > maxTabled:
			out.Skipped = append(out.Skipped, Skip{e.Name, fmt.Sprintf("%d cases is past the %d-case table limit: a lookup of that size is not a port", len(cases), maxTabled)})
			continue
		}
		body, skip, err = table(e, cases, namedTypes, structTypes)
		if err != nil {
			return Result{}, err
		}
		if skip != "" {
			out.Skipped = append(out.Skipped, Skip{e.Name, skip})
			continue
		}
		items = append(items, item{name: e.Name, target: ident(e.Name), code: body})
		out.Generated = append(out.Generated, e.Name)
		usedTable = true
	}
	if len(items) == 0 {
		return out, fmt.Errorf("nothing could be generated: every export was skipped (see the reasons above)")
	}
	// Helper functions the translated bodies call, and the translated typed functions themselves. They are
	// emitted whenever source translation was used, so a call between two functions resolves.
	var helpers []string
	if usedSource {
		helpers = append(helpers, sourceConsts...)
		names := make([]string, 0, len(sourceFuncs))
		for name := range sourceFuncs {
			names = append(names, name)
		}
		sort.Strings(names)
		emitted := map[string]bool{}
		for _, it := range items {
			if it.fromSrc {
				emitted[it.name] = true
			}
		}
		for _, name := range names {
			fn := sourceFuncs[name]
			if !emitted[name] {
				helpers = append(helpers, sourceTyped(fn))
			}
			for _, imp := range fn.Imports {
				imports[imp] = true
			}
		}
	}
	if usedTable {
		for _, imp := range []string{"encoding/json", "fmt", "math", "strconv", "strings"} {
			imports[imp] = true
		}
		for _, it := range items {
			if strings.Contains(it.code, "math.") {
				imports["math"] = true
			}
		}
	}
	if len(structTypes) > 0 {
		names := make([]string, 0, len(structTypes))
		for name := range structTypes {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			helpers = append(helpers, goStructDeclSource(structTypes[name]))
		}
	}
	if len(namedTypes) > 0 {
		names := make([]string, 0, len(namedTypes))
		for name, underlying := range namedTypes {
			if goNamedScalar(underlying) {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		for _, name := range names {
			helpers = append(helpers, fmt.Sprintf("type %s %s\n", name, namedTypes[name]))
		}
	}
	src := render(manifest.Unit, items, helpers, imports, usedTable)
	formatted, err := format.Source([]byte(src))
	if err != nil {
		// A translator bug has to show the code it produced, not a line number in a file the caller never sees.
		return out, fmt.Errorf("the generated Go does not parse: %w\n%s", err, src)
	}
	if err := os.WriteFile(out.Path, formatted, 0o644); err != nil {
		return Result{}, err
	}
	return out, nil
}

// planRoot walks up from the crate until it finds the unit the manifest names, the way record does: the crate
// lives inside the repository, and the unit is relative to the repository root.
func planRoot(crateDir, rel string) string {
	dir, err := filepath.Abs(crateDir)
	if err != nil {
		return ""
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, rel)); err == nil {
			return filepath.Join(dir, rel)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// sourceTyped writes the typed Go function a source translation produced.
func sourceTyped(fn translate.Func) string {
	var b strings.Builder
	name := translate.GoName(fn.Name)
	var params []string
	for _, p := range fn.Params {
		params = append(params, translate.GoName(p.Name)+" "+p.Type)
	}
	ret := ""
	if fn.Returns != "" {
		ret = " " + fn.Returns
	}
	fmt.Fprintf(&b, "// %s is the Go translation of %s, written from its source.\n", name, fn.Name)
	fmt.Fprintf(&b, "func %s(%s)%s {\n", name, strings.Join(params, ", "), ret)
	for _, line := range strings.Split(fn.Body, "\n") {
		b.WriteString("\t" + line + "\n")
	}
	b.WriteString("}\n")
	return b.String()
}

// sourceWrapper writes the registry entry's adapter: []any in, the typed function called, (any, error) out.
func sourceWrapper(e Entry, fn translate.Func) string {
	var b strings.Builder
	fmt.Fprintf(&b, "func wrap_%s(args []any) (any, error) {\n", translate.GoName(fn.Name))
	n := len(fn.Params)
	if n > 0 {
		fmt.Fprintf(&b, "\tif len(args) != %d {\n\t\treturn nil, fmt.Errorf(\"%%s: %%d argument(s), the original takes %d\", %s, len(args))\n\t}\n",
			n, n, strconv.Quote(e.Name))
	}
	var callArgs []string
	for i, p := range fn.Params {
		got := translate.GoName(p.Name)
		switch p.Type {
		case "string":
			// Python raises AttributeError when a string method is called on a non-string; Rust cannot be handed
			// one through its harness. The wrapper's error kind is what gate compares.
			kind := "TypeError"
			if fn.Dialect == "python" {
				kind = "AttributeError"
			}
			fmt.Fprintf(&b, "\t%s, ok%d := args[%d].(string)\n\tif !ok%d {\n\t\treturn nil, fmt.Errorf(\"%s: expected a string, got %%T\", args[%d])\n\t}\n", got, i, i, i, kind, i)
		case "bool":
			fmt.Fprintf(&b, "\t%s, ok%d := args[%d].(bool)\n\tif !ok%d {\n\t\treturn nil, fmt.Errorf(\"TypeError: expected a bool, got %%T\", args[%d])\n\t}\n", got, i, i, i, i)
		case "int":
			fmt.Fprintf(&b, "\tf%d, ok%d := args[%d].(float64)\n\tif !ok%d {\n\t\treturn nil, fmt.Errorf(\"TypeError: expected a number, got %%T\", args[%d])\n\t}\n\t%s := int(f%d)\n", i, i, i, i, i, got, i)
		case "int64":
			fmt.Fprintf(&b, "\tf%d, ok%d := args[%d].(float64)\n\tif !ok%d {\n\t\treturn nil, fmt.Errorf(\"TypeError: expected a number, got %%T\", args[%d])\n\t}\n\t%s := int64(f%d)\n", i, i, i, i, i, got, i)
		case "float64":
			fmt.Fprintf(&b, "\t%s, ok%d := args[%d].(float64)\n\tif !ok%d {\n\t\treturn nil, fmt.Errorf(\"TypeError: expected a number, got %%T\", args[%d])\n\t}\n", got, i, i, i, i)
		case "rune":
			fmt.Fprintf(&b, "\tf%d, ok%d := args[%d].(float64)\n\tif !ok%d {\n\t\treturn nil, fmt.Errorf(\"TypeError: expected a character, got %%T\", args[%d])\n\t}\n\t%s := rune(f%d)\n", i, i, i, i, i, got, i)
		default:
			fmt.Fprintf(&b, "\treturn nil, fmt.Errorf(\"argument type %s has no adapter yet\")\n", p.Type)
		}
		callArgs = append(callArgs, got)
	}
	if fn.Returns == "" {
		fmt.Fprintf(&b, "\t%s(%s)\n\treturn nil, nil\n", translate.GoName(fn.Name), strings.Join(callArgs, ", "))
	} else {
		fmt.Fprintf(&b, "\treturn %s(%s), nil\n", translate.GoName(fn.Name), strings.Join(callArgs, ", "))
	}
	b.WriteString("}\n")
	return b.String()
}

// table writes one export: a switch over the calls, and an error for anything else.
func table(e Entry, cases []Case, namedTypes map[string]string, structTypes map[string]gotypes.Struct) (string, string, error) {
	var b strings.Builder
	nargs := len(e.Params)
	fn := ident(e.Name)
	fmt.Fprintf(&b, "// %s answers the %d recorded call(s) of %s(%s). Anything else is unproved and says so.\n",
		fn, len(cases), e.Name, strings.Join(e.Params, ", "))
	fmt.Fprintf(&b, "func %s(args []any) (any, error) {\n", fn)
	if nargs > 0 {
		// One Fprintf, no nested verbs: the first version left `%q` for a second pass that never came, and the
		// generated file did not compile.
		fmt.Fprintf(&b, "\tif len(args) != %d {\n\t\treturn nil, fmt.Errorf(\"%%s: %%d argument(s), the original takes %d\", %s, len(args))\n\t}\n",
			nargs, nargs, strconv.Quote(e.Name))
		// `key` answers a slice, and the switch compares the joined call: one comparison for all arguments.
		fmt.Fprintf(&b, "\tswitch {\n")
	} else {
		b.WriteString("\tswitch {\n")
	}
	for _, c := range cases {
		answer, reason := literal(c.OK, c.Error, e.Returns, namedTypes, structTypes)
		if answer == "" && c.Error == "" {
			trimmed := strings.TrimSpace(string(c.OK))
			if (trimmed == "" || trimmed == "null") && (e.Returns == "error" || e.ReturnsError != nil) {
				answer = "return nil, nil"
				reason = ""
			}
		}
		if answer == "" {
			return "", fmt.Sprintf("%s", reason), nil
		}
		key, err := caseKey(c.Args, nargs)
		if err != nil {
			return "", "", err
		}
		// The whole call is one comparison: `key()` joins the arguments with a NUL-separated marker, so a
		// six-argument export does not need a six-way `&&` — and the first version, which only handled one and
		// two arguments, silently matched every six-argument call on its first two values.
		if nargs > 0 {
			fmt.Fprintf(&b, "\tcase join(args) == %s:\n\t\t%s\n", key, statement(answer))
		} else {
			fmt.Fprintf(&b, "\tdefault:\n\t\t%s\n", statement(answer))
		}
	}
	fmt.Fprintf(&b, "\t}\n")
	fmt.Fprintf(&b, "\treturn nil, fmt.Errorf(\"%%s: no recorded answer for this call — the port answers what it was shown and nothing more\", %s)\n", strconv.Quote(e.Name))
	b.WriteString("}\n")
	return b.String(), "", nil
}

// statement makes a value into a `return`, leaving an error return alone.
func statement(answer string) string {
	if strings.HasPrefix(answer, "return ") {
		return answer
	}
	// A value answer becomes the two-value return the registry shape wants; an error answer is already a statement.
	return "return " + answer + ", nil"
}

// literal turns a recorded answer into a Go expression, or explains why it cannot be one.
func literal(ok json.RawMessage, recordedErr, returns string, namedTypes map[string]string, structTypes map[string]gotypes.Struct) (string, string) {
	if recordedErr != "" {
		// An error is a behaviour too, and gate compares it. The recorded text is the whole contract here.
		b, _ := json.Marshal(recordedErr)
		return fmt.Sprintf("return nil, fmt.Errorf(\"%%s\", %s)", string(b)), ""
	}
	trimmed := strings.TrimSpace(string(ok))
	if trimmed == "" || trimmed == "null" {
		// A Go map has no undefined: null is its nil map, which still marshals to the recorded null.
		if elem, mapped := mapResultElem(returns); mapped {
			return "map[string]" + elem + "(nil)", ""
		}
		if elem, mapped := sliceResultElem(returns); mapped {
			return "[]" + elem + "(nil)", ""
		}
		if _, _, nested := gotypes.SplitCollection(returns); nested {
			return returns + "(nil)", ""
		}
		// `undefined` and a null answer both arrive as null; a Go port has no undefined, so this export is
		// left to a person who knows which one the original meant.
		return "", "its recorded answer is undefined or null, which a generated Go value cannot stand for"
	}
	var v any
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return "", "its recorded answer is not JSON"
	}
	if underlying := namedTypes[returns]; goNamedScalar(underlying) {
		lit, why := goResultValue(v, underlying)
		if lit == "" {
			return "", why
		}
		return returns + "(" + lit + ")", ""
	}
	if st, declared := structTypes[returns]; declared {
		body, why := goStructResult(v, st)
		if why != "" {
			return "", why
		}
		return returns + "{" + body + "}", ""
	}
	return goResultValue(v, returns)
}

// goNamedScalar reports the defined-type underlying scalars synth can render. These are the same
// JSON-safe scalars analyze and scaffold accept for a bounded named type.
func goNamedScalar(t string) bool {
	switch t {
	case "int", "int64", "uint8", "byte", "string", "bool":
		return true
	}
	return false
}

// mapResultElems are the bounded map result spellings analyze/scaffold carry. A map answer is
// emitted with its concrete Go type instead of map[string]any, so any Go caller that asserts the
// recorded return type gets the value the original returned. A recorded null is a nil map, not
// the ambiguous undefined the generic null rule rejects.
func mapResultElem(returns string) (string, bool) {
	switch returns {
	case "map[string]int":
		return "int", true
	case "map[string]int64":
		return "int64", true
	case "map[string]uint8":
		return "uint8", true
	case "map[string]byte":
		return "byte", true
	case "map[string]string":
		return "string", true
	case "map[string]bool":
		return "bool", true
	}
	return "", false
}

// sliceResultElems are the bounded scalar slice result spellings analyze/scaffold carry. The
// recorder records a nil slice as JSON null; every other answer is a JSON array whose elements are
// validated against the concrete Go element type before a typed composite literal is emitted.
func sliceResultElem(returns string) (string, bool) {
	switch returns {
	case "[]int":
		return "int", true
	case "[]int64":
		return "int64", true
	case "[]uint8":
		return "uint8", true
	case "[]byte":
		return "byte", true
	case "[]string":
		return "string", true
	case "[]bool":
		return "bool", true
	case "[]float32":
		return "float32", true
	case "[]float64":
		return "float64", true
	}
	return "", false
}

func goResultValue(v any, returns string) (string, string) {
	if v == nil {
		if _, ok := sliceResultElem(returns); ok {
			return returns + "(nil)", ""
		}
		if _, ok := mapResultElem(returns); ok {
			return returns + "(nil)", ""
		}
	}
	if elem, ok := sliceResultElem(returns); ok {
		if (returns == "[]uint8" || returns == "[]byte") && v != nil {
			if encoded, ok := v.(string); ok {
				// encoding/json writes a byte slice as base64 inside a struct object. Decode it back
				// into numeric byte literals so the synthesized field marshals to the same string.
				data, err := base64.StdEncoding.DecodeString(encoded)
				if err != nil {
					return "", fmt.Sprintf("its answer is not base64 for %s", returns)
				}
				parts := make([]string, len(data))
				for i, b := range data {
					parts[i] = strconv.FormatUint(uint64(b), 10)
				}
				return returns + "{" + strings.Join(parts, ", ") + "}", ""
			}
		}
		items, ok := v.([]any)
		if !ok {
			return "", fmt.Sprintf("its answer is not a JSON array for %s", returns)
		}
		parts := make([]string, len(items))
		for i, item := range items {
			lit, why := goSliceResultElem(item, elem)
			if lit == "" {
				return "", why
			}
			parts[i] = lit
		}
		return returns + "{" + strings.Join(parts, ", ") + "}", ""
	}
	if n, elem, ok := gotypes.SplitFixedArray(returns); ok {
		items, ok := v.([]any)
		if !ok {
			return "", fmt.Sprintf("its answer is not a JSON array for %s", returns)
		}
		if len(items) != n {
			return "", fmt.Sprintf("its answer has %d element(s) for %s, want %d", len(items), returns, n)
		}
		parts := make([]string, len(items))
		for i, item := range items {
			lit, why := goResultElem(item, elem, returns)
			if lit == "" {
				return "", why
			}
			parts[i] = lit
		}
		return returns + "{" + strings.Join(parts, ", ") + "}", ""
	}
	elem, ok := mapResultElem(returns)
	if !ok {
		if _, _, nested := gotypes.SplitCollection(returns); nested {
			return goNestedCollectionResultValue(v, returns)
		}
		return goValue(v)
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return "", fmt.Sprintf("its answer is not a JSON object for %s", returns)
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		lit, why := goValue(obj[k])
		if lit == "" {
			return "", why
		}
		parts = append(parts, fmt.Sprintf("%q: %s", k, lit))
	}
	return "map[string]" + elem + "{" + strings.Join(parts, ", ") + "}", ""
}

// goNestedCollectionResultValue writes a concrete literal for a nested struct field or other
// bounded two-layer collection. JSON null at any collection position becomes that collection's
// typed nil, while scalar leaves keep the exact-value checks used for direct slices.
func goNestedCollectionResultValue(v any, typ string) (string, string) {
	elem, isMap, ok := gotypes.SplitCollection(typ)
	if !ok {
		return "", fmt.Sprintf("its answer has no collection spelling for %s", typ)
	}
	if v == nil {
		return typ + "(nil)", ""
	}
	if isMap {
		obj, ok := v.(map[string]any)
		if !ok {
			return "", fmt.Sprintf("its answer is not a JSON object for %s", typ)
		}
		keys := make([]string, 0, len(obj))
		for key := range obj {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, key := range keys {
			lit, why := goCollectionElementResult(obj[key], elem)
			if lit == "" {
				return "", why
			}
			parts[i] = fmt.Sprintf("%q: %s", key, lit)
		}
		return typ + "{" + strings.Join(parts, ", ") + "}", ""
	}
	items, ok := v.([]any)
	if !ok {
		return "", fmt.Sprintf("its answer is not a JSON array for %s", typ)
	}
	parts := make([]string, len(items))
	for i, item := range items {
		lit, why := goCollectionElementResult(item, elem)
		if lit == "" {
			return "", why
		}
		parts[i] = lit
	}
	return typ + "{" + strings.Join(parts, ", ") + "}", ""
}

func goCollectionElementResult(v any, typ string) (string, string) {
	if v == nil {
		if _, _, ok := gotypes.SplitCollection(typ); ok {
			return typ + "(nil)", ""
		}
		return "", fmt.Sprintf("its answer has a null scalar element for %s", typ)
	}
	if _, _, collection := gotypes.SplitCollection(typ); collection {
		if _, direct := sliceResultElem(typ); direct {
			return goResultValue(v, typ)
		}
		if _, direct := mapResultElem(typ); direct {
			return goResultValue(v, typ)
		}
		return goNestedCollectionResultValue(v, typ)
	}
	return goSliceResultElem(v, typ)
}

// goStructResult writes the body of a concrete struct literal from a recorded JSON object. Every
// field is required because omitempty is outside the bounded struct shape; unknown keys are refused
// so a renamed tag cannot silently lose a value. Field order follows the original declaration.
func goStructResult(v any, st gotypes.Struct) (string, string) {
	obj, ok := v.(map[string]any)
	if !ok || len(obj) != len(st.Fields) {
		return "", fmt.Sprintf("its answer is not a JSON object with exactly the fields of %s", st.Name)
	}
	parts := make([]string, len(st.Fields))
	for i, field := range st.Fields {
		raw, present := obj[field.JSONName]
		if !present {
			return "", fmt.Sprintf("its answer for %s lacks field %s", st.Name, field.JSONName)
		}
		lit, why := goResultValue(raw, field.Type)
		if lit == "" {
			return "", fmt.Sprintf("its answer for %s field %s: %s", st.Name, field.Name, why)
		}
		parts[i] = field.Name + ": " + lit
	}
	return strings.Join(parts, ", "), ""
}

// goStructDeclSource writes the port's declaration for a supported struct. A renamed JSON key keeps
// its tag so a value synthesized for the table marshals to the object the original returned.
func goStructDeclSource(st gotypes.Struct) string {
	var b strings.Builder
	fmt.Fprintf(&b, "type %s struct {\n", st.Name)
	for _, field := range st.Fields {
		fmt.Fprintf(&b, "\t%s %s", field.Name, field.Type)
		if field.JSONName != field.Name {
			tag := "json:" + strconv.Quote(field.JSONName)
			if !strings.ContainsAny(tag, "`\n\r") {
				b.WriteString(" `" + tag + "`")
			} else {
				b.WriteString(" " + strconv.Quote(tag))
			}
		}
		b.WriteByte('\n')
	}
	b.WriteString("}\n\n")
	return b.String()
}

// goSliceResultElem writes one recorded slice element using only values the concrete element type
// can hold. Integers stay exact decimal strings from json.Number, so a value past float64's exact
// range is not silently rounded; an exponent, fraction, negative unsigned value or wrong JSON kind
// leaves the export to a person.
func goSliceResultElem(value any, elem string) (string, string) {
	return goResultElem(value, elem, "[]"+elem)
}

// goResultElem validates one JSON-decoded scalar element against the concrete Go element type and
// writes its literal. where names the collection in the failure reason, so a fixed array reports
// its own type instead of borrowing the slice wording.
func goResultElem(value any, elem, where string) (string, string) {
	switch elem {
	case "bool":
		v, ok := value.(bool)
		if !ok {
			return "", fmt.Sprintf("its answer has a non-bool element for %s", where)
		}
		return strconv.FormatBool(v), ""
	case "string":
		v, ok := value.(string)
		if !ok {
			return "", fmt.Sprintf("its answer has a non-string element for %s", where)
		}
		b, _ := json.Marshal(v)
		return goString(v, string(b)), ""
	case "int", "int64":
		n, ok := value.(json.Number)
		if !ok {
			return "", fmt.Sprintf("its answer has a non-number element for %s", where)
		}
		bitSize := 64
		if elem == "int" {
			bitSize = 0
		}
		v, err := strconv.ParseInt(string(n), 10, bitSize)
		if err != nil {
			return "", fmt.Sprintf("its answer has an element outside %s: %s", where, string(n))
		}
		return strconv.FormatInt(v, 10), ""
	case "uint8", "byte":
		n, ok := value.(json.Number)
		if !ok {
			return "", fmt.Sprintf("its answer has a non-number element for %s", where)
		}
		v, err := strconv.ParseUint(string(n), 10, 8)
		if err != nil {
			return "", fmt.Sprintf("its answer has an element outside %s: %s", where, string(n))
		}
		return strconv.FormatUint(v, 10), ""
	case "float32", "float64":
		f, ok := goResultFloat(value, elem)
		if !ok {
			return "", fmt.Sprintf("its answer has a non-number element for %s", where)
		}
		return goFloatResultLiteral(f, elem), ""
	}
	return "", "its answer has a collection element this generator cannot write"
}

// goResultFloat reads one recorded float element. Plain JSON numbers stay finite; the wire's
// $number markers carry NaN, the infinities and negative zero that JSON itself cannot spell.
func goResultFloat(value any, elem string) (float64, bool) {
	switch x := value.(type) {
	case json.Number:
		f, err := strconv.ParseFloat(string(x), 64)
		if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
			return 0, false
		}
		if elem == "float32" {
			if f > math.MaxFloat32 || f < -math.MaxFloat32 {
				return 0, false
			}
			f = float64(float32(f))
		}
		return f, true
	case map[string]any:
		if len(x) != 1 {
			return 0, false
		}
		name, ok := x["$number"].(string)
		if !ok {
			return 0, false
		}
		switch name {
		case "NaN":
			return math.NaN(), true
		case "Infinity":
			return math.Inf(1), true
		case "-Infinity":
			return math.Inf(-1), true
		case "-0":
			return math.Copysign(0, -1), true
		}
	}
	return 0, false
}

// goFloatResultLiteral spells a typed float element. Non-finite values and negative zero use the
// math helpers instead of Go constants, which cannot carry them (and would fold -0 to 0).
func goFloatResultLiteral(f float64, elem string) string {
	core := ""
	switch {
	case math.IsNaN(f):
		core = "math.NaN()"
	case math.IsInf(f, 1):
		core = "math.Inf(1)"
	case math.IsInf(f, -1):
		core = "math.Inf(-1)"
	case f == 0 && math.Signbit(f):
		core = "math.Copysign(0, -1)"
	default:
		bits := 64
		if elem == "float32" {
			bits = 32
		}
		core = strconv.FormatFloat(f, 'g', -1, bits)
	}
	if elem == "float32" {
		return "float32(" + core + ")"
	}
	return "float64(" + core + ")"
}

// goValue writes a JSON value as a Go expression.
func goValue(v any) (string, string) {
	switch x := v.(type) {
	case bool:
		if x {
			return "true", ""
		}
		return "false", ""
	case string:
		b, _ := json.Marshal(x) // the same escaping Go's string literal needs, except for the non-ASCII case below
		return goString(x, string(b)), ""
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return "", "its answer is a number Go cannot hold"
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return "", "its answer is NaN or infinite, which has no Go literal"
		}
		if strings.ContainsAny(string(x), ".eE") {
			return string(x), ""
		}
		return string(x), ""
	case []any:
		parts := make([]string, len(x))
		for i, item := range x {
			p, why := goValue(item)
			if p == "" {
				return "", why
			}
			parts[i] = p
		}
		return "[]any{" + strings.Join(parts, ", ") + "}", ""
	case map[string]any:
		// The case file's wire markers: the driver's mark() writes {"$number":"-0"} for what Go would print as a
		// float -0, so the table must answer with math.Copysign(0, -1), not with the map.
		if len(x) == 1 {
			if n, ok := x["$number"].(string); ok {
				switch n {
				case "NaN":
					return "math.NaN()", ""
				case "Infinity":
					return "math.Inf(1)", ""
				case "-Infinity":
					return "math.Inf(-1)", ""
				case "-0":
					return "math.Copysign(0, -1)", ""
				default:
					if f, err := strconv.ParseFloat(n, 64); err == nil {
						return strconv.FormatFloat(f, 'g', -1, 64), ""
					}
				}
			}
			if u, ok := x["$utf16"].([]any); ok {
				nums := make([]string, 0, len(u))
				for _, item := range u {
					f, ok := item.(json.Number)
					if !ok {
						return "", "a $utf16 unit that is not a number"
					}
					nums = append(nums, string(f))
				}
				return "[]uint16{" + strings.Join(nums, ", ") + "}", ""
			}
			if _, ok := x["$undefined"]; ok {
				return "", "its recorded answer is undefined, which a generated Go value cannot stand for"
			}
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			p, why := goValue(x[k])
			if p == "" {
				return "", why
			}
			parts = append(parts, fmt.Sprintf("%q: %s", k, p))
		}
		return "map[string]any{" + strings.Join(parts, ", ") + "}", ""
	}
	return "", "its answer has a shape this generator cannot write"
}

// goString quotes a string for Go source. JSON's escaping is almost Go's; the difference is that Go literals take
// non-ASCII runes as they are, and JSON writes them with `\u` escapes. Both compile; keeping the JSON form would
// make a readable table unreadable.
func goString(s, jsonLiteral string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				// `\x00`, not `\u0000`: the runtime key spells the marker with `\x00`, and two spellings of
				// one string are two different strings in Go's switch.
				fmt.Fprintf(&b, `\x%02x`, r)
				continue
			}
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// caseKey writes the switch key for one call: every argument, as `key()` renders it.
func caseKey(raw json.RawMessage, nargs int) (string, error) {
	var args []any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&args); err != nil {
		return "", fmt.Errorf("case arguments are not JSON: %w", err)
	}
	if len(args) != nargs {
		return "", fmt.Errorf("case carries %d argument(s), the export takes %d", len(args), nargs)
	}

	// The literal is the rendered key, quoted for Go — not each argument's Go source, which is what the first
	// version quoted and why every generated case missed.
	return strconv.Quote(joinRendered(args)), nil
}

// joinRendered is how `join()` combines the per-argument keys: each one preceded by its length, so no argument can
// forge a separator out of its own bytes.
func joinRendered(args []any) string {
	var b strings.Builder
	for _, k := range joinKeys(args) {
		fmt.Fprintf(&b, "%d:", len(k))
		b.WriteString(k)
		b.WriteString("|")
	}
	return b.String()
}

// joinKeys renders each argument the way the generated `join()` does: the value itself, never its Go source.
func joinKeys(args []any) []string {
	out := make([]string, len(args))
	for i, v := range args {
		out[i] = keyValue(v)
	}
	return out
}

// keyValue is one argument's rendering, matching the generated join() case for case.
func keyValue(v any) string {
	switch x := v.(type) {
	case nil:
		return "\x00null"
	case string:
		return x
	case bool:
		if x {
			return "\x00true"
		}
		return "\x00false"
	case json.Number:
		// The number as the case file wrote it, normalised through float64 so `1e6` and `1000000` are one key.
		f, _ := x.Float64()
		return "\x00n:" + strconv.FormatFloat(f, 'g', -1, 64)
	case float64:
		return "\x00n:" + strconv.FormatFloat(x, 'g', -1, 64)
	case map[string]any:
		// The driver decodes the wire markers before the port sees them, so the key has to be rendered from the
		// decoded value: `{"$number":"-0"}` is a float -0 at run time, not a map.
		if len(x) == 1 {
			if n, ok := x["$number"].(string); ok {
				if f, err := strconv.ParseFloat(n, 64); err == nil {
					return "\x00n:" + strconv.FormatFloat(f, 'g', -1, 64)
				}
			}
			if u, ok := x["$utf16"].([]any); ok {
				nums := make([]float64, 0, len(u))
				for _, item := range u {
					if f, ok := item.(json.Number); ok {
						v, _ := f.Float64()
						nums = append(nums, v)
					}
				}
				b, _ := json.Marshal(nums)
				return "\x00j:" + string(b)
			}
			if _, ok := x["$undefined"]; ok {
				return "\x00null"
			}
			if big, ok := x["$bigint"].(string); ok {
				return big
			}
		}
		b, _ := json.Marshal(x)
		return "\x00j:" + string(b)
	default:
		b, _ := json.Marshal(x)
		return "\x00j:" + string(b)
	}
}

// render assembles port.go: the registry every bridge dispatches on, `key`, and one function per generated export.
func render(unit string, items []item, helpers []string, imports map[string]bool, usedTable bool) string {
	var b strings.Builder
	fromSrc := false
	for _, it := range items {
		if it.fromSrc {
			fromSrc = true
		}
	}
	if fromSrc {
		fmt.Fprintf(&b, `// Code generated by golang-anything from %s. DO NOT EDIT by hand.
//
// Functions written from the original's source answer inputs nobody recorded; they are checked against every
// recorded case by `+"`gate`"+`. Any that are decision tables over the recorded calls refuse the rest and say so.

package port

`, filepath.Base(unit))
	} else {
		fmt.Fprintf(&b, `// Code generated by golang-anything from the recorded cases of %s. DO NOT EDIT by hand.
//
// Each function below is a decision table over the calls that were recorded: it answers those calls with the
// original's answers and refuses the rest. `+"`gate`"+` checks every one; a call the recording never made is
// unproved, and the error says so instead of guessing.

package port

`, filepath.Base(unit))
	}
	if len(imports) > 0 {
		names := make([]string, 0, len(imports))
		for imp := range imports {
			names = append(names, imp)
		}
		sort.Strings(names)
		b.WriteString("import (\n")
		for _, imp := range names {
			fmt.Fprintf(&b, "\t%q\n", imp)
		}
		b.WriteString(")\n\n")
	}
	b.WriteString(`// Fn is one callable unit function: arguments in, answer out.
type Fn func(args []any) (any, error)

// Registry is what the driver dispatches on. The name is the original's export name.
var Registry = map[string]Fn{
`)
	for _, it := range items {
		fmt.Fprintf(&b, "\t%q: %s,\n", it.name, it.target)
	}
	b.WriteString("}\n\n")
	if usedTable {
		b.WriteString(`// join renders a whole call as one string: each argument's own rendering, preceded by its length so no
// argument can forge a separator out of its bytes. Two calls are equal iff the strings are.
func join(args []any) string {
	var b strings.Builder
	for _, a := range args {
		var one string
		switch x := a.(type) {
		case nil:
			one = "\x00null"
		case string:
			one = x
		case bool:
			if x {
				one = "\x00true"
			} else {
				one = "\x00false"
			}
		case json.Number:
			f, _ := x.Float64()
			one = "\x00n:" + strconv.FormatFloat(f, 'g', -1, 64)
		case float64:
			one = "\x00n:" + strconv.FormatFloat(x, 'g', -1, 64)
		default:
			raw, _ := json.Marshal(joinValue(x))
			one = "\x00j:" + string(raw)
		}
		b.WriteString(strconv.Itoa(len(one)))
		b.WriteString(":")
		b.WriteString(one)
		b.WriteString("|")
	}
	return b.String()
}

// joinValue turns the decoded special floats back into the wire markers the case keys use, so a
// nested float slice with NaN, an infinity or -0 compares equal to the recorded argument.
func joinValue(v any) any {
	switch x := v.(type) {
	case float64:
		marker := ""
		switch {
		case math.IsNaN(x):
			marker = "NaN"
		case math.IsInf(x, 1):
			marker = "Infinity"
		case math.IsInf(x, -1):
			marker = "-Infinity"
		case x == 0 && math.Signbit(x):
			marker = "-0"
		}
		if marker != "" {
			out := map[string]any{"$number": marker}
			return out
		}
		return x
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = joinValue(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			out[k] = joinValue(item)
		}
		return out
	}
	return v
}

`)
	}
	for _, h := range helpers {
		b.WriteString(h)
		b.WriteString("\n")
	}
	for _, it := range items {
		b.WriteString(it.code)
		b.WriteString("\n")
	}
	return b.String()
}

// ident turns an export name into a Go identifier.
func ident(name string) string {
	var b strings.Builder
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '_':
			b.WriteRune(r)
		case r >= '0' && r <= '9':
			if i == 0 {
				b.WriteByte('_')
			}
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return "fn"
	}
	// A name that shadows the package's own helpers is renamed: the table calls it, so it must not collide.
	switch out {
	case "key", "Registry", "Fn":
		return out + "_"
	}
	return out
}

// onlyNonStringArgs reports an export whose every recorded call failed before the function body ran, because the
// argument was not the kind the original expected (`'float' object has no attribute 'strip'`). A port for that is a
// guard, not a table.
func onlyNonStringArgs(cases []Case, message *string) bool {
	// A string argument anywhere means the export does run on strings, so a table is the right shape and this
	// guard would refuse the calls the table exists for. The first version returned true on the first string
	// it saw, so `count` was generated as a guard and failed every string case.
	errs := 0
	for _, c := range cases {
		if c.Error == "" {
			continue
		}
		var args []any
		if err := json.Unmarshal(c.Args, &args); err != nil || len(args) != 1 {
			return false
		}
		if _, ok := args[0].(string); ok {
			return false
		}
		if *message == "" {
			*message = c.Error
		}
		errs++
	}
	return errs > 0 && errs == len(cases)
}

// guardOnly writes the body for that case: the original refuses a non-string, and so does the port, with the same
// error the recording holds.
func guardOnly(e Entry, message string) string {
	var b strings.Builder
	fn := ident(e.Name)
	fmt.Fprintf(&b, "// %s refuses what the original refused: every recorded call handed it a non-string and the original\n", fn)
	fmt.Fprintf(&b, "// answered an error before its body ran. A string argument is unproved and says so.\n")
	fmt.Fprintf(&b, "func %s(args []any) (any, error) {\n", fn)
	fmt.Fprintf(&b, "\tif len(args) != 1 {\n\t\treturn nil, fmt.Errorf(\"%s: %%d argument(s), the original takes 1\", len(args))\n\t}\n", e.Name)
	b.WriteString("\tif _, ok := args[0].(string); !ok {\n")
	fmt.Fprintf(&b, "\t\treturn nil, fmt.Errorf(\"%%s\", %s)\n", strconv.Quote(message))
	b.WriteString("\t}\n")
	fmt.Fprintf(&b, "\treturn nil, fmt.Errorf(\"%s: no recorded answer for a string argument\")\n", e.Name)
	b.WriteString("}\n")
	return b.String()
}
