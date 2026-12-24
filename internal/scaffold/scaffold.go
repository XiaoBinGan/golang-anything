// Package scaffold writes the Go side of a port: a registry, stubs, and a driver that answers the
// recorded cases.
//
// This is where the design differs from rust-anything: there is no napi-rs, PyO3 or JNI for Go, so a
// Go port reaches other runtimes through cgo and `go build -buildmode=c-shared`. The prototype
// keeps to the JSON wire first (one exported C function that takes and returns a string), because a
// correct slow bridge proves the loop before a fast one exists.
package scaffold

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/gotypes"
)

// Options is one scaffold run.
type Options struct {
	CrateDir string
	Unit     analyze.Unit
	Crate    string
	Force    bool
	// SkipPort leaves port.go alone: `refresh` regenerates the binding, never the work.
	SkipPort bool
	// Only narrows the crate to these exports. A real class has dozens of methods and one of them is the
	// one worth carrying; without this the crate scaffolds every sibling and `gate` then asks for cases
	// for all of them. Found by hand-narrowing three crates in a row.
	Only []string
}

// Run writes <crate>/port.go, <crate>/cmd/godriver/main.go and <crate>/golang-anything.json.
func Run(opts Options) ([]string, error) {
	if len(opts.Only) > 0 {
		want := map[string]bool{}
		for _, n := range opts.Only {
			want[n] = true
		}
		// One entry per name: a Java overload shares its name, the manifest and the registry are keyed by
		// name, and only the first can be reached through the wire.
		seen := map[string]bool{}
		kept := make([]analyze.Export, 0, len(opts.Only))
		for _, e := range opts.Unit.Exports {
			if want[e.Name] && !seen[e.Name] {
				seen[e.Name] = true
				kept = append(kept, e)
			}
		}
		if len(kept) == 0 {
			return nil, fmt.Errorf("none of %v is an export of %s", opts.Only, opts.Unit.ID)
		}
		opts.Unit.Exports = kept
	}
	if err := os.MkdirAll(filepath.Join(opts.CrateDir, "cmd", "godriver"), 0o755); err != nil {
		return nil, err
	}
	goUnit := goSourceUnit(opts.Unit.Files)
	var goSigs map[string]goSignature
	if goUnit {
		// analyze deliberately keeps one Export shape for every language. The Go parser is read a
		// second time for the two facts it drops: parameter names and whether the last result is error.
		goSigs = scaffoldGoSignatures(opts.CrateDir, opts.Unit)
	}
	portPath := filepath.Join(opts.CrateDir, "port.go")
	if _, err := os.Stat(portPath); err == nil && !opts.Force && !opts.SkipPort {
		return nil, fmt.Errorf("%s exists: pass --force to overwrite the stubs", portPath)
	}
	writePort := !opts.SkipPort || !fileExists(portPath)
	var buf bytes.Buffer
	fmt.Fprintf(&buf, `// Package port is the Go port of %s, made by golang-anything.
//
// Fill in each function; %q keeps the answer the original gave, so a finished port returns it and
// nothing else. Regenerate the stubs with `+"`golang-anything scaffold --force`"+`.
package port

import "fmt"

// Fn is one callable unit function: arguments in, answer out.
type Fn func(args []any) (any, error)

// Registry is what the driver dispatches on. The name is the original's export name.
var Registry = map[string]Fn{
`, opts.Unit.ID, "cases.jsonl")
	names := goNames(opts.Unit.Exports)
	if goUnit {
		// Go exports are already exported identifiers. The generic []any wrapper gets a lower-case
		// port-prefixed name so the real exported name can carry the native typed signature.
		names = goWrapperNames(opts.Unit.Exports)
	}
	// One key per name: the driver dispatches on the name the recording carries, and Java overloads share it.
	// The later ones get a stub with a unique Go name and a note, rather than a duplicate map key that stops
	// the crate compiling at all (`CharUtils` has three `toChar`).
	seenName := map[string]bool{}
	for i, e := range opts.Unit.Exports {
		if seenName[e.Name] {
			continue
		}
		seenName[e.Name] = true
		fmt.Fprintf(&buf, "\t%q: %s,\n", e.Name, names[i])
	}
	buf.WriteString("}\n\n")
	for _, decl := range goNamedTypeDecls(goSigs) {
		fmt.Fprintf(&buf, "type %s %s\n\n", decl.name, decl.underlying)
	}
	for _, st := range goStructTypeDecls(goSigs) {
		buf.WriteString(goStructDeclSource(st))
	}
	for i, e := range opts.Unit.Exports {
		gname := names[i]
		if e.Blocked != "" {
			fmt.Fprintf(&buf, `// %s stays in the original (%s): this stub is here so the registry names every export.
func %s(args []any) (any, error) {
	return nil, fmt.Errorf("stays in the original: %s")
}

`, gname, e.Blocked, gname, e.Blocked)
			continue
		}
		if seenTwice := !strings.HasSuffix(gname, goName(e.Name)) && gname != goName(e.Name); seenTwice {
			fmt.Fprintf(&buf, "// %s is an overload of %s and is not reachable through the registry: the wire names a call by its bare name (%q), and Go allows one entry per key.\n", gname, e.Name, e.Name)
		}
		typed := typedStub(e, opts.Unit.Files, gname)
		if goUnit {
			sig, known := goSigs[e.Name]
			typed = goTypedStub(e, sig, known, gname)
		}
		fmt.Fprintf(&buf, `// %s ports %s from %s (line %d, %d parameters).
// Signature: %s
func %s(args []any) (any, error) {
	return nil, fmt.Errorf("not implemented: port %s")
}

%s`, gname, e.Name, opts.Unit.ID, e.Line, len(e.Params), signature(e), gname, e.Name, typed)
	}
	formatted, err := format.Source(buf.Bytes())
	if err != nil {
		return nil, fmt.Errorf("the generated port does not parse: %w", err)
	}
	if writePort {
		if err := os.WriteFile(portPath, formatted, 0o644); err != nil {
			return nil, err
		}
	}

	wire := WireSource()
	if err := os.WriteFile(filepath.Join(opts.CrateDir, "wire.go"), []byte(wire), 0o644); err != nil {
		return nil, err
	}

	driver := DriverSource(opts.Crate)
	if err := os.WriteFile(filepath.Join(opts.CrateDir, "cmd", "godriver", "main.go"), []byte(driver), 0o644); err != nil {
		return nil, err
	}

	goTypes := ""
	if decls := goNamedTypeDecls(goSigs); len(decls) > 0 {
		parts := make([]string, len(decls))
		for i, decl := range decls {
			parts[i] = fmt.Sprintf("%q:%q", decl.name, decl.underlying)
		}
		goTypes = fmt.Sprintf(",\n  \"go_types\": {%s}", strings.Join(parts, ","))
	}
	goStructs := ""
	if decls := goStructTypeDecls(goSigs); len(decls) > 0 {
		parts := make([]string, len(decls))
		for i, st := range decls {
			fields := make([]string, len(st.Fields))
			for j, field := range st.Fields {
				fields[j] = fmt.Sprintf(`{"name":%q,"json":%q,"type":%q}`, field.Name, field.JSONName, field.Type)
			}
			parts[i] = fmt.Sprintf("%q:[%s]", st.Name, strings.Join(fields, ","))
		}
		goStructs = fmt.Sprintf(",\n  \"go_structs\": {%s}", strings.Join(parts, ","))
	}
	manifest := fmt.Sprintf(`{
  "schema": "golang-anything/port@1",
  "unit": %q,
  "crate": %q,
  "files": [%s],
  "exports": [%s],
  "wire": "json"%s%s
}
`, opts.Unit.ID, opts.Crate, quoteList(opts.Unit.Files), exportList(opts.Unit.Exports, goSigs), goTypes, goStructs)
	manifestPath := filepath.Join(opts.CrateDir, "golang-anything.json")
	if err := os.WriteFile(manifestPath, []byte(manifest), 0o644); err != nil {
		return nil, err
	}
	files := []string{
		filepath.Join(opts.CrateDir, "wire.go"),
		filepath.Join(opts.CrateDir, "cmd", "godriver", "main.go"),
		manifestPath,
	}
	if writePort {
		files = append([]string{portPath}, files...)
	}
	return files, nil
}

// signature renders the original's TypeScript signature next to the stub, so filling it in does not
// mean opening the source again.
func signature(e analyze.Export) string {
	params := make([]string, len(e.Params))
	for i, p := range e.Params {
		params[i] = p.Name + ": " + p.Type
	}
	ret := e.Returns
	if ret == "" {
		ret = "any"
	}
	return fmt.Sprintf("%s(%s): %s", e.Name, strings.Join(params, ", "), ret)
}

func quoteList(items []string) string {
	parts := make([]string, len(items))
	for i, s := range items {
		parts[i] = fmt.Sprintf("%q", s)
	}
	return strings.Join(parts, ", ")
}

// exportList is the manifest's export list: what the driver dispatches, the types the generator needs,
// the throw lines the gate insists on, and the reason an export stays in the original.
func exportList(exports []analyze.Export, signatures ...map[string]goSignature) string {
	var goSigs map[string]goSignature
	if len(signatures) > 0 {
		goSigs = signatures[0]
	}
	parts := make([]string, len(exports))
	for i, e := range exports {
		types := make([]string, len(e.Params))
		for j, p := range e.Params {
			types[j] = fmt.Sprintf("%q", p.Type)
		}
		throws := make([]string, len(e.ThrowLines))
		for j, line := range e.ThrowLines {
			throws[j] = fmt.Sprint(line)
		}
		parts[i] = fmt.Sprintf(`{"name":%q,"params":[%s],"returns":%q,"line":%d,"throw_lines":[%s],"blocked":%q,"receiver":%q}`,
			e.Name, strings.Join(types, ","), e.Returns, e.Line, strings.Join(throws, ","), e.Blocked, e.Receiver)
		if e.Extension {
			parts[i] = strings.TrimSuffix(parts[i], "}") + `,"extension":true}`
		}
		if sig, ok := goSigs[e.Name]; ok {
			// Optional Go fields: existing languages omit them, so a reader of older manifests sees
			// exactly the same shape. param_names and returns_error complete the native signature;
			// params and returns already carry the native predeclared types.
			names := make([]string, len(sig.Params))
			for j, p := range sig.Params {
				names[j] = fmt.Sprintf("%q", p.Name)
			}
			parts[i] = strings.TrimSuffix(parts[i], "}") +
				`,"param_names":[` + strings.Join(names, ",") + `],"returns_error":` + strconv.FormatBool(sig.ReturnsError) + `}`
		}
	}
	return strings.Join(parts, ",")
}

// fileExists reports whether a path is an existing regular file.
func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// goName spells a unit's export as a Go identifier: `Get-Thing` cannot be a function name, and a name that
// starts with a digit cannot be one either. The original name stays the registry key and stays in the doc
// comment, so nothing is lost.
// typedStub is the same function without the []any/any round trip: the bridge needs the generic shape, while
// `internal/wasmbridge` and a Go caller take the typed one, and the assertion plus the box are most of a 5 ns
// call.
//
// It returns `(T, error)`, the shape a hand-written typed port has (`func Count(text string) (float64, error)`)
// and the one `wasmbridge` records a result count for. A one-value stub compiles next to it and then breaks
// `wasm_support.go` with "too many return values", which is how this shape was found.
//
// The body delegates to the generic wrapper rather than panicking: `build`, `bench` and `check` prefer a typed
// entry point the moment the port declares one, so a stub that panics turns every driver red.
func typedStub(e analyze.Export, files []string, gname string) string {
	// A C# method is already exported (`Twice`), so the wrapper next to it would be the same identifier.
	// The unique name matters here too: three overloads of `toChar` produced three `IsChar`-style wrappers.
	if exported(gname) == gname {
		return ""
	}
	// A JVM `int` is 32 bits and wraps; the gate found that on a promoted Java method, where the port overflowed.
	javaLike := false
	if len(files) > 0 {
		switch strings.ToLower(filepath.Ext(files[0])) {
		case ".java", ".kt", ".cs":
			javaLike = true
		}
	}
	params := make([]string, len(e.Params))
	args := make([]string, len(e.Params))
	for i, p := range e.Params {
		t := goType(p.Type, javaLike)
		if t == "" {
			return ""
		}
		name := p.Name
		if name == "" || !isGoIdent(name) || goShadowed(name) {
			// `BooleanUtils.negate(final Boolean bool)` produced `func Negate(bool bool)` — the parameter is
			// named after a Go type and the file does not compile.
			name = fmt.Sprintf("arg%d", i)
		}
		params[i] = name + " " + t
		args[i] = name
	}
	ret := goType(e.Returns, javaLike)
	if ret == "" {
		return ""
	}
	return fmt.Sprintf(`// %s is the typed entry point: bench and the wasm wrapper take it without the []any round trip. It
// delegates to %s until you write the body; the generic wrapper stays the contract.
func %s(%s) (%s, error) {
	v, err := %s([]any{%s})
	if err != nil {
		return %s, err
	}
	typed, ok := v.(%s)
	if !ok {
		return %s, fmt.Errorf("port %s: %%T is not %s", v)
	}
	return typed, nil
}

`, exported(gname), gname, exported(gname), strings.Join(params, ", "), ret,
		gname, strings.Join(args, ", "), zeroOf(ret), ret, zeroOf(ret), e.Name, ret)
}

// zeroOf is the zero value to return beside an error.
func zeroOf(t string) string {
	switch t {
	case "string":
		return `""`
	case "bool":
		return "false"
	}
	return "0"
}

// exported capitalises the first rune, so the typed entry point is a different identifier from the wrapper.
func exported(name string) string {
	if name == "" {
		return name
	}
	r := []rune(name)
	if r[0] >= 'a' && r[0] <= 'z' {
		r[0] -= 'a' - 'A'
	}
	return string(r)
}

// goType writes a recorded type as Go, or "" when it cannot be written down without guessing.
//
// A JVM `int` is 32 bits and wraps: `int(-2147483648) * 2` in Java is 0, and the same expression on a Go `int` is
// -4294967296. The gate found that on a promoted Java method, so Java and Kotlin map to the fixed widths.
func goType(t string, javaLike bool) string {
	typ := strings.TrimSpace(t)
	if javaLike {
		switch typ {
		case "int":
			return "int32"
		case "long":
			return "int64"
		// The Java/Kotlin/C# analyzers record a 32-bit float as "float32" and a 64-bit double as
		// "float"; "double" is the Scala spelling. A dialect "float" must therefore stay float64:
		// mapping it to float32 made a typed stub reject the recorder's own double answers.
		case "float", "double":
			return "float64"
		}
	}
	switch typ {
	case "number", "float", "float64":
		return "float64"
	case "int", "int32", "int64", "integer", "long":
		return "int"
	case "string", "String", "char":
		return "string"
	case "bool", "boolean":
		return "bool"
	// Go's predeclared scalar spellings are already Go types. Keeping them exact matters for unsigned
	// values and for widths smaller than int.
	case "int8", "int16", "uint", "uint8", "uint16", "uint32", "uint64", "uintptr",
		"byte", "rune", "float32", "complex64", "complex128":
		return typ
	}
	return ""
}

// goSignature is the exact Go declaration analyze's language-neutral Export cannot carry.
type goSignature struct {
	Params            []goSignatureParam
	Returns           string
	ReturnsUnderlying string
	ReturnsError      bool
	HasResult         bool
	Valid             bool
	// Named maps same-file defined scalar types to the scalar they wrap. It is set only for names
	// the generated port can declare without colliding with its fixed helpers.
	Named map[string]string
	// Structs are the same-file bounded-field structs this signature may name. Their declarations
	// are rendered into the scaffold so the native stubs compile.
	Structs gotypes.Set
}

type goSignatureParam struct {
	Name       string
	Type       string
	Underlying string
}

func goSourceUnit(files []string) bool {
	return len(files) > 0 && strings.EqualFold(filepath.Ext(files[0]), ".go")
}

// scaffoldGoSignatures finds the original package root by walking up from the crate (the same layout
// record uses) and reads the declarations there. When the source is not reachable the optional fields
// and the native typed stub are simply omitted; scaffold still produces a valid generic port.
func scaffoldGoSignatures(crateDir string, unit analyze.Unit) map[string]goSignature {
	root := findGoSourceRoot(crateDir, unit.Files)
	if root == "" {
		return nil
	}
	out := map[string]goSignature{}
	for _, rel := range unit.Files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		fset := token.NewFileSet()
		file, _ := parser.ParseFile(fset, full, nil, parser.AllErrors|parser.SkipObjectResolution)
		if file == nil {
			continue
		}
		named := scaffoldNamedTypes(file)
		structs := gotypes.ParseStructs(file)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Name == nil || !ast.IsExported(fn.Name.Name) {
				continue
			}
			out[fn.Name.Name] = scaffoldGoSignatureOf(fn, named, structs)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func scaffoldGoSignatureOf(fn *ast.FuncDecl, named map[string]string, structs gotypes.Set) goSignature {
	sig := goSignature{Valid: true}
	if fn.Type.TypeParams != nil && len(fn.Type.TypeParams.List) > 0 {
		sig.Valid = false
	}
	for _, field := range fn.Type.Params.List {
		typ := types.ExprString(field.Type)
		if array, ok := gotypes.FixedArrayType(field.Type); ok {
			typ = array
		}
		if _, variadic := field.Type.(*ast.Ellipsis); variadic {
			sig.Valid = false
		}
		underlying := typ
		if scalar := named[typ]; scalar != "" {
			underlying = scalar
		}
		if len(field.Names) == 0 {
			sig.Params = append(sig.Params, goSignatureParam{Type: typ, Underlying: underlying})
			continue
		}
		for _, name := range field.Names {
			sig.Params = append(sig.Params, goSignatureParam{Name: name.Name, Type: typ, Underlying: underlying})
		}
	}
	var results []ast.Expr
	if fn.Type.Results != nil {
		for _, field := range fn.Type.Results.List {
			n := len(field.Names)
			if n == 0 {
				n = 1
			}
			for i := 0; i < n; i++ {
				results = append(results, field.Type)
			}
		}
	}
	if len(results) > 0 && types.ExprString(results[len(results)-1]) == "error" {
		sig.ReturnsError = true
		results = results[:len(results)-1]
	}
	switch len(results) {
	case 0:
	case 1:
		sig.HasResult = true
		sig.Returns = types.ExprString(results[0])
		if array, ok := gotypes.FixedArrayType(results[0]); ok {
			sig.Returns = array
		}
		sig.ReturnsUnderlying = sig.Returns
		if scalar := named[sig.Returns]; scalar != "" {
			sig.ReturnsUnderlying = scalar
		}
	default:
		sig.Valid = false
	}
	sig.Named = named
	sig.Structs = structs
	return sig
}

// scaffoldNamedTypes mirrors the analyzer for the bounded defined scalar type chunk: exported,
// non-generic type declarations in this file wrapping one JSON-safe scalar. It also drops names
// that collide with identifiers the generated port always defines; those exports stay generic.
func scaffoldNamedTypes(file *ast.File) map[string]string {
	out := map[string]string{}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.TYPE {
			continue
		}
		for _, item := range gen.Specs {
			spec, ok := item.(*ast.TypeSpec)
			if !ok || spec.Assign.IsValid() || !ast.IsExported(spec.Name.Name) || goPortReserved[spec.Name.Name] {
				continue
			}
			if spec.TypeParams != nil && len(spec.TypeParams.List) > 0 {
				continue
			}
			underlying, ok := spec.Type.(*ast.Ident)
			if !ok {
				continue
			}
			switch underlying.Name {
			case "int", "int64", "uint8", "byte", "string", "bool":
				out[spec.Name.Name] = underlying.Name
			}
		}
	}
	return out
}

// goPortReserved are identifiers the scaffolded port always defines or imports. A source type with
// one of these names cannot be declared beside them, so its typed stub stays out.
var goPortReserved = map[string]bool{
	"Fn": true, "Registry": true, "DecodeArgs": true, "UTF16": true, "AbortSignal": true, "Text": true,
}

// findGoSourceRoot climbs from the crate until every unit file exists at the same level. The crate
// normally lives under the analyzed repository, which is why this finds the package without a new
// CLI flag.
func findGoSourceRoot(crateDir string, files []string) string {
	if len(files) == 0 {
		return ""
	}
	dir, err := filepath.Abs(crateDir)
	if err != nil {
		return ""
	}
	for {
		all := true
		for _, rel := range files {
			if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
				all = false
				break
			}
		}
		if all {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// goWrapperNames gives the generic []any wrappers lower-case names that do not collide with the
// exported native typed functions (or with each other when the Go package exports similar names).
func goWrapperNames(exports []analyze.Export) []string {
	used := map[string]bool{"Fn": true, "Registry": true, "DecodeArgs": true, "UTF16": true, "AbortSignal": true}
	for _, e := range exports {
		if isGoIdent(e.Name) {
			used[e.Name] = true
		}
	}
	names := make([]string, len(exports))
	for i, e := range exports {
		base := "port" + goName(e.Name)
		if !isGoIdent(base) || goKeywords[base] {
			base = "portFn"
		}
		name := base
		for n := 2; used[name]; n++ {
			name = fmt.Sprintf("%s%d", base, n)
		}
		used[name] = true
		names[i] = name
	}
	return names
}

// goTypedStub emits the typed entry point under the original exported Go name. The generic wrapper is
// separate (portX), so both shapes coexist: Registry keeps the wire contract and Go callers get the
// native signature, including a bare error result and an optional trailing error.
func goTypedStub(e analyze.Export, sig goSignature, known bool, generic string) string {
	if e.Blocked != "" || !known || !sig.Valid || !isGoIdent(e.Name) {
		return ""
	}
	switch e.Name {
	case "Fn", "Registry", "DecodeArgs", "UTF16", "AbortSignal", "Text":
		return ""
	}
	for _, p := range sig.Params {
		if !goSignatureNativeParam(sig, p.Type) {
			return ""
		}
	}
	if sig.HasResult && !goSignatureNativeResult(sig, sig.Returns) {
		return ""
	}
	params := make([]string, len(sig.Params))
	args := make([]string, len(sig.Params))
	for i, p := range sig.Params {
		name := p.Name
		if name == "" || name == "_" || !isGoIdent(name) || goShadowed(name) {
			name = fmt.Sprintf("arg%d", i)
		}
		params[i] = name + " " + p.Type
		args[i] = name
	}
	call := fmt.Sprintf("%s([]any{%s})", generic, strings.Join(args, ", "))
	returnType := ""
	switch {
	case sig.HasResult && sig.ReturnsError:
		returnType = "(" + sig.Returns + ", error)"
	case sig.HasResult:
		returnType = sig.Returns
	case sig.ReturnsError:
		returnType = "error"
	}
	zero := "0"
	if sig.HasResult {
		zero = goSignatureZero(sig, sig.Returns)
	}
	var body string
	switch {
	case sig.HasResult && sig.ReturnsError:
		body = fmt.Sprintf("\tv, err := %s\n\tif err != nil {\n\t\treturn %s, err\n\t}\n\ttyped, ok := v.(%s)\n\tif !ok {\n\t\treturn %s, fmt.Errorf(\"port %s: %%T is not %s\", v)\n\t}\n\treturn typed, nil\n", call, zero, sig.Returns, zero, e.Name, sig.Returns)
	case sig.HasResult:
		body = fmt.Sprintf("\tv, err := %s\n\tif err != nil {\n\t\treturn %s\n\t}\n\ttyped, ok := v.(%s)\n\tif !ok {\n\t\treturn %s\n\t}\n\treturn typed\n", call, zero, sig.Returns, zero)
	case sig.ReturnsError:
		body = fmt.Sprintf("\t_, err := %s\n\treturn err\n", call)
	default:
		body = fmt.Sprintf("\t_, _ = %s\n", call)
	}
	return fmt.Sprintf(`// %s is the native typed entry point for %s. It delegates to %s until you write the body.
func %s(%s)%s {
%s}

`, e.Name, e.Name, generic, e.Name, strings.Join(params, ", "), func() string {
		if returnType == "" {
			return ""
		}
		return " " + returnType
	}(), body)
}

// goSignatureNativeParam and goSignatureNativeResult accept the builtin Go shapes plus defined
// scalar types recorded in this signature's Named table.
func goSignatureNativeParam(sig goSignature, t string) bool {
	if underlying := sig.Named[t]; underlying != "" {
		return goNativeScalar(underlying)
	}
	if sig.Structs.Supports(t) {
		return true
	}
	return goNativeParam(t)
}

func goSignatureNativeResult(sig goSignature, t string) bool {
	if underlying := sig.Named[t]; underlying != "" {
		return goNativeScalar(underlying)
	}
	if sig.Structs.Supports(t) {
		return true
	}
	return goNativeResult(t)
}

// goSignatureZero writes an error zero for a defined scalar type using a conversion from the
// underlying scalar's empty value, so string and bool definitions stay valid.
func goSignatureZero(sig goSignature, t string) string {
	if underlying := sig.Named[t]; underlying != "" {
		return t + "(" + goNativeZero(underlying) + ")"
	}
	if sig.Structs.Supports(t) {
		return t + "{}"
	}
	return goNativeZero(t)
}

// goStructTypeDecls gathers the bounded structs referenced by this unit, ordered by name so the
// scaffold and manifest are byte-stable. Struct declarations that collide with generated helpers
// were already refused by gotypes.
func goStructTypeDecls(goSigs map[string]goSignature) []gotypes.Struct {
	seen := map[string]gotypes.Struct{}
	for _, sig := range goSigs {
		for name, st := range sig.Structs.Structs {
			if goPortReserved[name] {
				continue
			}
			seen[name] = st
		}
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]gotypes.Struct, 0, len(names))
	for _, name := range names {
		out = append(out, seen[name])
	}
	return out
}

// goStructDeclSource writes the native type the typed stub needs. Renamed JSON keys keep their
// tags, because the same declaration is what a generated table returns to the driver.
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

type goNamedTypeDecl struct {
	name       string
	underlying string
}

// goNamedTypeDecls returns deterministic local type declarations for the generated port. They let
// scaffolded typed entry points name the original defined types before synth replaces the file
// with the generic table.
func goNamedTypeDecls(goSigs map[string]goSignature) []goNamedTypeDecl {
	seen := map[string]string{}
	for _, sig := range goSigs {
		for name, underlying := range sig.Named {
			seen[name] = underlying
		}
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]goNamedTypeDecl, 0, len(names))
	for _, name := range names {
		out = append(out, goNamedTypeDecl{name: name, underlying: seen[name]})
	}
	return out
}

func goNativeScalar(t string) bool {
	switch t {
	case "bool", "string",
		"int", "int8", "int16", "int32", "int64",
		"uint", "uint8", "uint16", "uint32", "uint64", "uintptr",
		"byte", "rune", "float32", "float64", "complex64", "complex128":
		return true
	}
	return false
}

// goNativeSlice reports the scalar-slice spellings the Go recorder and synth can carry, as
// parameters and as results.
func goNativeSlice(t string) bool {
	switch t {
	case "[]int", "[]int64", "[]uint8", "[]byte", "[]string", "[]bool", "[]float32", "[]float64":
		return true
	}
	return false
}

// goNativeArray reports the bounded fixed-array spellings the recorder and synth carry, as
// parameters and as results.
func goNativeArray(t string) bool {
	_, _, ok := gotypes.SplitFixedArray(t)
	return ok
}

// goNativeMap reports the bounded string-keyed scalar-map spellings the recorder and synth carry.
func goNativeMap(t string) bool {
	switch t {
	case "map[string]int", "map[string]int64", "map[string]uint8", "map[string]byte",
		"map[string]string", "map[string]bool":
		return true
	}
	return false
}

// goNativeResult accepts scalar, bounded scalar-slice, fixed scalar array, bounded map and bounded
// two-layer slice/map collection results.
func goNativeResult(t string) bool {
	return goNativeScalar(t) || goNativeSlice(t) || goNativeArray(t) || goNativeMap(t) || gotypes.NestedCollection(t)
}

func goNativeParam(t string) bool {
	return goNativeScalar(t) || goNativeSlice(t) || goNativeArray(t) || goNativeMap(t) || gotypes.NestedCollection(t)
}

// goNativeZero returns a valid zero value for a supported native return type. Maps and slices are
// nilable; numeric scalars keep 0 and string/bool keep their familiar empty values.
func goNativeZero(t string) string {
	switch t {
	case "string":
		return `""`
	case "bool":
		return "false"
	}
	if goNativeArray(t) {
		return t + "{}"
	}
	if goNativeMap(t) || goNativeSlice(t) || gotypes.NestedCollection(t) {
		return "nil"
	}
	return "0"
}

// goKeywords are the words a Go function cannot be called. `symfony/console`'s `TreeStyle::default()` produced
// `func default(args []any)` and the generated port did not parse at all.
var goKeywords = map[string]bool{
	"break": true, "case": true, "chan": true, "const": true, "continue": true, "default": true,
	"defer": true, "else": true, "fallthrough": true, "for": true, "func": true, "go": true, "goto": true,
	"if": true, "import": true, "interface": true, "map": true, "package": true, "range": true,
	"return": true, "select": true, "struct": true, "switch": true, "type": true, "var": true,
}

func goName(name string) string {
	if goKeywords[name] {
		return name + "_"
	}
	// A name that is already a Go identifier stays as it is: `count` is called by that name from every
	// generated wrapper, and capitalising it produced `Count` in the stub and `count` at the call site.
	if isGoIdent(name) {
		return name
	}
	var b strings.Builder
	upper := true
	for _, r := range name {
		switch {
		case r == '-' || r == '.' || r == ' ' || r == ':' || r == '/':
			upper = true
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_':
			if upper && r >= 'a' && r <= 'z' {
				b.WriteRune(r - 32)
			} else {
				b.WriteRune(r)
			}
			upper = false
		default:
			// Anything else is a rune Go does not allow in an identifier: drop it and let the next
			// character start a new word.
			upper = true
		}
	}
	out := b.String()
	if out == "" {
		return "portFn"
	}
	if out[0] >= '0' && out[0] <= '9' {
		return "port" + out
	}
	return out
}

// isGoIdent reports whether a name is already a legal Go identifier.
func isGoIdent(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		switch {
		case r == '_':
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// goNames gives every export a Go identifier that is unique within the crate. Java overloads (`toChar(char)`,
// `toChar(char, char)`, `toChar(String)`) used to become three Go functions with one name, and the scaffolded
// crate did not compile at all — found on `commons-lang`'s `CharUtils`. The plain name is kept unless it is
// taken; after that the parameter types are appended, and a number after that if even those collide.
func goNames(exports []analyze.Export) []string {
	base := make([]string, len(exports))
	count := map[string]int{}
	for i, e := range exports {
		base[i] = goName(e.Name)
		count[base[i]]++
	}
	names := make([]string, len(exports))
	used := map[string]bool{}
	for i, e := range exports {
		name := base[i]
		if count[name] > 1 {
			parts := make([]string, 0, len(e.Params))
			for _, p := range e.Params {
				parts = append(parts, goName(strings.TrimSuffix(p.Type, "[]")))
			}
			if len(parts) > 0 {
				name = base[i] + "_" + strings.Join(parts, "_")
			}
		}
		for n := 2; used[name]; n++ {
			name = fmt.Sprintf("%s_%d", base[i], n)
		}
		used[name] = true
		names[i] = name
	}
	return names
}

// goShadowed reports a name that Go will not accept as a parameter: the predeclared identifiers, which shadow
// a type in the same position.
func goShadowed(name string) bool {
	switch name {
	case "bool", "string", "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32",
		"uint64", "uintptr", "byte", "rune", "float32", "float64", "complex64", "complex128", "error",
		"any", "make", "new", "len", "cap", "append", "copy", "delete", "panic", "recover", "print",
		"println", "close", "nil", "true", "false", "iota":
		return true
	}
	return false
}
