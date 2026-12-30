package record

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/fingerprint"
	"github.com/XiaoBinGan/golang-anything/internal/gotypes"
	"github.com/XiaoBinGan/golang-anything/internal/harness"
	"github.com/XiaoBinGan/golang-anything/internal/pool"
)

// goSignature is the part of a Go declaration that analyze cannot carry: whether the result is a
// value, whether the last result is the error convention, and the exact predeclared type spelling.
// analyze's Export is shared by every language, so the Go recorder reads the declaration again.
type goSignature struct {
	Params            []goSignatureParam
	Returns           string
	ReturnsUnderlying string
	ReturnsError      bool
	HasResult         bool
	Valid             bool
	// Structs are the same-file bounded-field structs this function may use. The recorder builds
	// their sample values and qualified composite literals from these fields.
	Structs gotypes.Set
}

// goSignatureParam keeps the source spelling and the scalar it crosses as. They differ only for
// same-file defined scalar types, where the generated driver must cast samples back to the type.
type goSignatureParam struct {
	Name       string
	Type       string
	Underlying string
}

// SourceFingerprint is one original Go source file in recorded-from.json. The combined hash is the
// sha256 field: a multi-file package is stale when any of its files changes.
type SourceFingerprint struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

func isGoUnit(unit analyze.Unit) bool {
	return len(unit.Files) > 0 && strings.EqualFold(filepath.Ext(unit.Files[0]), ".go")
}

// FingerprintSources hashes every file of a Go package and one combined value over their sorted
// paths and bytes. The per-file list is source_files in recorded-from.json; the combined value is
// its sha256 field, which keeps existing readers working.
func FingerprintSources(root string, files []string) ([]SourceFingerprint, string, error) {
	if len(files) == 0 {
		return nil, "", fmt.Errorf("a Go package unit has no source files")
	}
	ordered := append([]string(nil), files...)
	sort.Strings(ordered)
	out := make([]SourceFingerprint, 0, len(ordered))
	var combined bytes.Buffer
	for _, rel := range ordered {
		clean := filepath.ToSlash(filepath.Clean(rel))
		if rel == "" || filepath.IsAbs(rel) || clean == ".." || strings.HasPrefix(clean, "../") {
			return nil, "", fmt.Errorf("Go source file %q is not a relative path inside the plan root", rel)
		}
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(clean)))
		if err != nil {
			return nil, "", fmt.Errorf("reading Go source %s: %w", rel, err)
		}
		out = append(out, SourceFingerprint{Path: clean, SHA256: fingerprint.Of(raw)})
		combined.WriteString(clean)
		combined.WriteByte(0)
		combined.Write(raw)
		combined.WriteByte(0)
	}
	return out, fingerprint.Of(combined.Bytes()), nil
}

// goSignatures reads the package files and returns the declarations by function name. It accepts a
// syntactically imperfect file: the Go driver build will report the real compile error.
func goSignatures(root string, files []string) (map[string]goSignature, error) {
	out := map[string]goSignature{}
	for _, rel := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		src, err := os.ReadFile(full)
		if err != nil {
			return nil, fmt.Errorf("reading Go source %s: %w", rel, err)
		}
		fset := token.NewFileSet()
		file, parseErr := parser.ParseFile(fset, full, src, parser.AllErrors|parser.SkipObjectResolution)
		if file == nil {
			if parseErr == nil {
				parseErr = fmt.Errorf("no Go syntax tree")
			}
			return nil, fmt.Errorf("parsing Go source %s: %w", rel, parseErr)
		}
		named := goSignatureNamedTypes(file)
		structs := gotypes.ParseStructs(file)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Name == nil || !ast.IsExported(fn.Name.Name) {
				continue
			}
			out[fn.Name.Name] = goSignatureOf(fn, named, structs)
		}
	}
	return out, nil
}

func goSignatureForUnit(crateDir string, unit analyze.Unit) (map[string]goSignature, error) {
	if len(unit.Files) == 0 {
		return nil, fmt.Errorf("Go package unit has no files")
	}
	root := planRoot(crateDir, unit.Files[0])
	return goSignatures(root, unit.Files)
}

func goSignatureOf(fn *ast.FuncDecl, named map[string]string, structs gotypes.Set) goSignature {
	sig := goSignature{Valid: true, Structs: structs}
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
		underlying := goSignatureUnderlying(typ, named)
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
		sig.ReturnsUnderlying = goSignatureUnderlying(sig.Returns, named)
	default:
		sig.Valid = false
	}
	return sig
}

// goSignatureUnderlying resolves a same-file defined scalar type to the scalar used for sample
// values. Built-ins and unsupported spellings map to themselves.
func goSignatureUnderlying(typ string, named map[string]string) string {
	if underlying := named[typ]; underlying != "" {
		return underlying
	}
	return typ
}

// goSignatureNamedTypes mirrors the analyzer's bounded named-type rule: exported, non-generic
// defined types wrapping one JSON-safe scalar declared in this file. Aliases and chains stay out.
func goSignatureNamedTypes(file *ast.File) map[string]string {
	out := map[string]string{}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.TYPE {
			continue
		}
		for _, item := range gen.Specs {
			spec, ok := item.(*ast.TypeSpec)
			if !ok || spec.Assign.IsValid() || !ast.IsExported(spec.Name.Name) {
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

// goDriverImport describes the module that will import the original package. The driver module path
// shares the original path prefix so a package below internal/ remains importable.
func goDriverModulePath(modPath, importPath, packageDir string) string {
	segments := strings.Split(importPath, "/")
	lastInternal := -1
	for i, segment := range segments {
		if segment == "internal" {
			lastInternal = i
		}
	}
	prefix := modPath
	if lastInternal > 0 {
		prefix = strings.Join(segments[:lastInternal], "/")
	}
	if prefix == "" {
		prefix = "golang-anything.local"
	}
	return prefix + "/garecord-driver-" + fingerprint.Of([]byte(packageDir))
}

func goModuleVersion(modPath string) string {
	return harness.LocalModuleVersion(modPath)
}

type goModuleInfo struct {
	Root      string
	Path      string
	GoVersion string
}

func parseGoMod(raw []byte) (string, string) {
	text := string(raw)
	version, _ := harness.GoModDirective(text, "go")
	path, _ := harness.GoModulePath(text)
	return path, version
}

// errorString keeps errNoGoModule a static value, so record gains no init task.
type errorString string

func (e errorString) Error() string { return string(e) }

var errNoGoModule error = errorString("no go.mod above the package")

// findGoModule reads the nearest go.mod. A go.mod without a usable module line is
// an error, not permission to climb to an enclosing module, as upstream
// harness_go::module_of refuses it. A package with no go.mod at all keeps the
// recorder's standalone-copy path.
func findGoModule(start string) (goModuleInfo, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return goModuleInfo{}, err
	}
	for {
		goMod := filepath.Join(dir, "go.mod")
		raw, readErr := os.ReadFile(goMod)
		if readErr == nil {
			path, version := parseGoMod(raw)
			if path == "" {
				return goModuleInfo{}, fmt.Errorf("no `module` line in %s", goMod)
			}
			return goModuleInfo{Root: dir, Path: path, GoVersion: version}, nil
		}
		if !os.IsNotExist(readErr) {
			return goModuleInfo{}, fmt.Errorf("reading %s: %w", goMod, readErr)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return goModuleInfo{}, errNoGoModule
		}
		dir = parent
	}
}

func goDriverDirective(version string) string {
	if version != "" {
		return version
	}
	v := strings.TrimPrefix(runtime.Version(), "go")
	parts := strings.Split(v, ".")
	if len(parts) >= 2 {
		return parts[0] + "." + parts[1]
	}
	return "1.20"
}

func goPackageImportPath(mod goModuleInfo, packageDir string) (string, error) {
	rel, err := filepath.Rel(mod.Root, packageDir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("package %s is outside module %s", packageDir, mod.Root)
	}
	rel = filepath.ToSlash(rel)
	if rel == "." {
		return mod.Path, nil
	}
	return mod.Path + "/" + rel, nil
}

// prepareGoRecorder writes a standalone module under work/. A unit inside a Go module is imported by
// its real path through a require/replace pair, with the module's go.sum copied beside the driver.
// A package without a go.mod is copied into the driver module so the same direct calls still work.
func prepareGoRecorder(work string, opts Options, packageDir, sourceRoot string, plan map[string]planEntry, sigs map[string]goSignature, extras []inputCall) (string, error) {
	driverDir := filepath.Join(work, "go-recorder")
	if err := os.RemoveAll(driverDir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(driverDir, 0o755); err != nil {
		return "", err
	}

	driverModule := ""
	importPath := ""
	mod, moduleErr := findGoModule(packageDir)
	inModule := moduleErr == nil
	if moduleErr != nil && !errors.Is(moduleErr, errNoGoModule) {
		return "", moduleErr
	}
	if inModule {
		var err error
		importPath, err = goPackageImportPath(mod, packageDir)
		if err != nil {
			return "", err
		}
		driverModule = goDriverModulePath(mod.Path, importPath, packageDir)
		var gomod strings.Builder
		fmt.Fprintf(&gomod, "module %s\n\ngo %s\n\nrequire %s %s\n\nreplace %s => %s\n",
			driverModule, goDriverDirective(mod.GoVersion), mod.Path, goModuleVersion(mod.Path),
			mod.Path, quoteGoModPath(mod.Root))
		if err := os.WriteFile(filepath.Join(driverDir, "go.mod"), []byte(gomod.String()), 0o644); err != nil {
			return "", err
		}
		if sum, err := os.ReadFile(filepath.Join(mod.Root, "go.sum")); err == nil {
			if err := os.WriteFile(filepath.Join(driverDir, "go.sum"), sum, 0o644); err != nil {
				return "", err
			}
		}
	} else {
		suffix := fingerprint.Of([]byte(packageDir))
		driverModule = "golang-anything.local/garecord/driver-" + suffix
		importPath = driverModule + "/unit"
		var gomod strings.Builder
		fmt.Fprintf(&gomod, "module %s\n\ngo %s\n", driverModule, goDriverDirective(""))
		if err := os.WriteFile(filepath.Join(driverDir, "go.mod"), []byte(gomod.String()), 0o644); err != nil {
			return "", err
		}
		unitDir := filepath.Join(driverDir, "unit")
		if err := os.MkdirAll(unitDir, 0o755); err != nil {
			return "", err
		}
		for _, rel := range opts.Unit.Files {
			raw, err := os.ReadFile(filepath.Join(sourceRoot, filepath.FromSlash(rel)))
			if err != nil {
				return "", fmt.Errorf("copying Go source %s: %w", rel, err)
			}
			if err := os.WriteFile(filepath.Join(unitDir, filepath.Base(rel)), raw, 0o644); err != nil {
				return "", err
			}
		}
	}

	src, err := goRecorderSource(importPath, plan, sigs, onlySet(opts.Only), extras)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(driverDir, "main.go"), []byte(src), 0o644); err != nil {
		return "", err
	}
	return driverDir, nil
}

func quoteGoModPath(path string) string {
	if strings.ContainsAny(path, " \t\"'`") {
		return strconv.Quote(filepath.ToSlash(path))
	}
	return filepath.ToSlash(path)
}

func goRecorderSource(importPath string, plan map[string]planEntry, sigs map[string]goSignature, only map[string]bool, extras []inputCall) (string, error) {
	names := make([]string, 0, len(plan))
	for name := range plan {
		if len(only) > 0 && !only[name] {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)

	var b strings.Builder
	b.WriteString(`// Generated by golang-anything. Calls the original Go package and writes one case per line.
package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"reflect"

	unit `)
	fmt.Fprintf(&b, "%q", importPath)
	b.WriteString(`
)

type recordCase struct {
	Fn    string ` + "`json:\"fn\"`" + `
	Args  []any  ` + "`json:\"args\"`" + `
	Ok    any    ` + "`json:\"ok,omitempty\"`" + `
	Error string ` + "`json:\"error,omitempty\"`" + `
	From  map[string]any ` + "`json:\"from,omitempty\"`" + `
}

func nan64() float64        { return math.NaN() }
func posInf64() float64     { return math.Inf(1) }
func negInf64() float64     { return math.Inf(-1) }
func negativeZero64() float64 { return math.Copysign(0, -1) }

func wire(v any) any {
	switch x := v.(type) {
	case float64:
		switch {
		case math.IsNaN(x):
			return map[string]any{"$number": "NaN"}
		case math.IsInf(x, 1):
			return map[string]any{"$number": "Infinity"}
		case math.IsInf(x, -1):
			return map[string]any{"$number": "-Infinity"}
		case x == 0 && math.Signbit(x):
			return map[string]any{"$number": "-0"}
		}
		return x
	case float32:
		f := float64(x)
		switch {
		case math.IsNaN(f):
			return map[string]any{"$number": "NaN"}
		case math.IsInf(f, 1):
			return map[string]any{"$number": "Infinity"}
		case math.IsInf(f, -1):
			return map[string]any{"$number": "-Infinity"}
		case f == 0 && math.Signbit(f):
			return map[string]any{"$number": "-0"}
		}
		return x
	case []uint8:
		// encoding/json spells []uint8 as base64, a string, but a scalar slice argument crosses as
		// a JSON array. Convert it here so recorded uint8 inputs keep the shape the port compares.
		out := make([]any, len(x))
		for i, b := range x {
			out[i] = b
		}
		return out
	}
	rv := reflect.ValueOf(v)
	if rv.IsValid() && (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array) {
		if rv.Kind() == reflect.Slice && rv.IsNil() {
			return v
		}
		out := make([]any, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			out[i] = wire(rv.Index(i).Interface())
		}
		return out
	}
	return v
}

func wireArgs(args []any) []any {
	out := make([]any, len(args))
	for i, arg := range args {
		out[i] = wire(arg)
	}
	return out
}

func writeCase(c recordCase) {
	raw, err := json.Marshal(c)
	if err != nil {
		fmt.Fprintln(os.Stderr, "golang-anything: encoding a recorded case:", err)
		os.Exit(1)
	}
	os.Stdout.Write(append(raw, '\n'))
}

func emit(fn string, args []any, value any, err error, from map[string]any) {
	if !recordWanted {
		return
	}
	if err != nil {
		msg := err.Error()
		if msg == "" {
			msg = "error"
		}
		writeCase(recordCase{Fn: fn, Args: wireArgs(args), Error: msg, From: from})
		return
	}
	writeCase(recordCase{Fn: fn, Args: wireArgs(args), Ok: wire(value), From: from})
}

func runFrom(fn string, args []any, from map[string]any, call func() (any, error)) {
	if !startRecordCase(fn) {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			msg := fmt.Sprint(r)
			if msg == "" {
				msg = "panic"
			}
			emit(fn, args, nil, fmt.Errorf("%s", msg), from)
		}
	}()
	value, err := call()
	emit(fn, args, value, err, from)
}

func run(fn string, args []any, call func() (any, error)) {
	runFrom(fn, args, nil, call)
}

func fromJSON(raw string) map[string]any {
	if raw == "" {
		return nil
	}
	var from map[string]any
	if json.Unmarshal([]byte(raw), &from) != nil {
		return nil
	}
	return from
}

var recordProgress *os.File
var recordProgressIndex int

// The resume flags are written by record between attempts. A fresh recorder
// replays the calls before From without emitting them and skips Omit, the
// inputs that ran past the per-case limit, so the original's state is restored
// without recording the stopped call again.
type recordResumeFlags struct {
	From int   ` + "`json:\"from\"`" + `
	Omit []int ` + "`json:\"omit\"`" + `
}

var recordFlags recordResumeFlags
var recordFlagsLoaded bool
var recordOmit map[int]bool
var recordWanted bool

// startRecordCase reports the call about to run so record can stop it on a per-case limit.
// It reports false for an input left out after an earlier attempt timed out on it.
func startRecordCase(name string) bool {
	if recordProgress == nil {
		path := os.Getenv("GOLANG_ANYTHING_PROGRESS")
		if path == "" {
			path = os.Getenv("RUST_ANYTHING_PROGRESS")
		}
		if path != "" {
			if file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
				recordProgress = file
			}
		}
	}
	if !recordFlagsLoaded {
		recordFlagsLoaded = true
		if path := os.Getenv("GOLANG_ANYTHING_RECORD_FLAGS"); path != "" {
			if raw, err := os.ReadFile(path); err == nil {
				if json.Unmarshal(raw, &recordFlags) == nil {
					recordOmit = map[int]bool{}
					for _, index := range recordFlags.Omit {
						recordOmit[index] = true
					}
				}
			}
		}
	}
	index := recordProgressIndex
	recordProgressIndex++
	if recordOmit[index] {
		return false
	}
	if recordProgress != nil {
		fmt.Fprintf(recordProgress, "%d %s\n", index, name)
	}
	recordWanted = index >= recordFlags.From
	return true
}

func endRecordCases() {
	if recordProgress != nil {
		fmt.Fprintln(recordProgress, "end")
		recordProgress.Close()
		recordProgress = nil
	}
}

func main() {
`)

	wroteCall := false
	for _, name := range names {
		entry := plan[name]
		sig, ok := sigs[name]
		if !ok || !sig.Valid {
			return "", fmt.Errorf("Go function %s has no usable signature", name)
		}
		underlyings := make([]string, len(sig.Params))
		for i, p := range sig.Params {
			underlyings[i] = p.Underlying
			if underlyings[i] == "" {
				underlyings[i] = p.Type
			}
		}
		if len(entry.Raw) > 0 && len(entry.Raw) != len(underlyings) {
			return "", fmt.Errorf("Go function %s signature changed while planning", name)
		}
		if !goAllSignatureTypes(sig) {
			fmt.Fprintf(os.Stderr, "golang-anything: Go function %s uses a type spelling the recorder cannot write; it is skipped\n", name)
			continue
		}
		for _, args := range goPlanCallsFor(underlyings, sig.Structs) {
			lits, ok := goSignatureLiteralsForStructs(args, sig.Params, sig.Structs)
			if !ok {
				continue
			}
			goWriteCall(&b, name, sig, lits)
			wroteCall = true
		}
	}

	for _, input := range extras {
		if len(only) > 0 && !only[input.Fn] {
			continue
		}
		if _, planned := plan[input.Fn]; !planned {
			fmt.Fprintf(os.Stderr, "golang-anything: note: %s is not a bridgeable export of this Go package\n", input.Fn)
			continue
		}
		sig, ok := sigs[input.Fn]
		if !ok {
			fmt.Fprintf(os.Stderr, "golang-anything: note: %s has no Go declaration in this package\n", input.Fn)
			continue
		}
		if len(input.Args) != len(sig.Params) {
			fmt.Fprintf(os.Stderr, "golang-anything: note: %s takes %d argument(s), the input has %d\n", input.Fn, len(sig.Params), len(input.Args))
			continue
		}
		lits := make([]string, len(input.Args))
		valid := sig.Valid && goAllSignatureTypes(sig)
		for i, arg := range input.Args {
			if !valid {
				break
			}
			lit, ok := goSignatureInputLiteralForStructs(arg, sig.Params[i], sig.Structs)
			if !ok {
				fmt.Fprintf(os.Stderr, "golang-anything: note: %s argument %d is not a %s literal\n", input.Fn, i, sig.Params[i].Type)
				valid = false
				break
			}
			lits[i] = lit
		}
		if valid {
			goWriteCallFrom(&b, input.Fn, sig, lits, input.From)
			wroteCall = true
		}
	}
	if !wroteCall {
		return "", fmt.Errorf("no supported Go calls could be generated for this package")
	}
	b.WriteString("\tendRecordCases()\n}\n")
	return b.String(), nil
}

func goWriteCall(b *strings.Builder, name string, sig goSignature, lits []string) {
	goWriteCallFrom(b, name, sig, lits, nil)
}

// goWriteCallFrom carries where an explicit input came from into its recorded case. Generated
// calls pass no source and keep the shorter run call.
func goWriteCallFrom(b *strings.Builder, name string, sig goSignature, lits []string, from map[string]any) {
	argText := strings.Join(lits, ", ")
	if len(from) > 0 {
		raw, err := json.Marshal(from)
		if err == nil {
			fmt.Fprintf(b, "\trunFrom(%q, []any{%s}, fromJSON(%s), func() (any, error) {\n", name, argText, strconv.Quote(string(raw)))
		} else {
			fmt.Fprintf(b, "\trun(%q, []any{%s}, func() (any, error) {\n", name, argText)
		}
	} else {
		fmt.Fprintf(b, "\trun(%q, []any{%s}, func() (any, error) {\n", name, argText)
	}
	switch {
	case sig.HasResult && sig.ReturnsError:
		fmt.Fprintf(b, "\t\tv, err := unit.%s(%s)\n\t\tif err != nil {\n\t\t\treturn nil, err\n\t\t}\n\t\treturn v, nil\n", name, argText)
	case sig.HasResult:
		fmt.Fprintf(b, "\t\tv := unit.%s(%s)\n\t\treturn v, nil\n", name, argText)
	case sig.ReturnsError:
		fmt.Fprintf(b, "\t\terr := unit.%s(%s)\n\t\treturn nil, err\n", name, argText)
	default:
		fmt.Fprintf(b, "\t\tunit.%s(%s)\n\t\treturn nil, nil\n", name, argText)
	}
	b.WriteString("\t})\n")
}

func goAllScalarTypes(params []string, sig goSignature) bool {
	for _, typ := range params {
		if !goRecorderParam(typ) {
			return false
		}
	}
	if sig.HasResult && !goRecorderResult(sig.Returns) {
		return false
	}
	return true
}

// goAllSignatureTypes validates the scalar shape of every parameter and result, using the
// underlying scalar for same-file defined types while leaving their source spelling for casts.
func goAllSignatureTypes(sig goSignature) bool {
	for _, p := range sig.Params {
		underlying := p.Underlying
		if underlying == "" {
			underlying = p.Type
		}
		if !goRecorderParam(underlying) && !sig.Structs.Supports(underlying) {
			return false
		}
		if p.Type != underlying && !goRecorderNamedScalar(underlying) {
			return false
		}
	}
	if sig.HasResult {
		underlying := sig.ReturnsUnderlying
		if underlying == "" {
			underlying = sig.Returns
		}
		if !goRecorderResult(underlying) && !sig.Structs.Supports(underlying) {
			return false
		}
		if sig.Returns != underlying && !goRecorderNamedScalar(underlying) {
			return false
		}
	}
	return true
}

// goRecorderNamedScalar is the bounded underlying set for same-file defined scalar types. It is
// narrower than the full scalar recorder set because named float recordings would need special
// non-finite handling at every boundary.
func goRecorderNamedScalar(t string) bool {
	switch t {
	case "int", "int64", "uint8", "byte", "string", "bool":
		return true
	}
	return false
}

func goRecorderScalar(t string) bool {
	switch t {
	case "bool", "string",
		"int", "int8", "int16", "int32", "int64",
		"uint", "uint8", "uint16", "uint32", "uint64", "uintptr",
		"byte", "rune", "float32", "float64":
		return true
	}
	return false
}

// goRecorderSlice reports the scalar-slice spellings the recorder can build and record, in either
// direction of a call. Only element types whose sample values round-trip through JSON without losing
// their values are included.
func goRecorderSlice(t string) bool {
	switch t {
	case "[]int", "[]int64", "[]uint8", "[]byte", "[]string", "[]bool", "[]float32", "[]float64":
		return true
	}
	return false
}

// goRecorderMap reports the bounded string-keyed scalar-map spellings the recorder can build.
var goRecorderMapTypes = [...]string{
	"map[string]int", "map[string]int64", "map[string]uint8",
	"map[string]byte", "map[string]string", "map[string]bool",
}

func goRecorderMap(t string) bool {
	switch t {
	case "map[string]int", "map[string]int64", "map[string]uint8",
		"map[string]byte", "map[string]string", "map[string]bool":
		return true
	}
	return false
}

// goRecorderArray reports the bounded fixed-array spellings the recorder can build and record. The
// length and element set come from gotypes so analyze, record, scaffold and synth share one grammar.
func goRecorderArray(t string) (int, string, bool) {
	return gotypes.SplitFixedArray(t)
}

// goRecorderFieldScalar is the scalar leaf set gotypes permits in struct fields.
func goRecorderFieldScalar(t string) bool {
	switch t {
	case "int", "int64", "uint8", "byte", "string", "bool":
		return true
	}
	return false
}

// goRecorderFieldType mirrors gotypes' bounded struct field grammar: up to two collection layers
// over those scalars, with string map keys and no nested byte slice. Function parameters and
// results keep the narrower direct-call check.
func goRecorderFieldType(t string) bool {
	return goRecorderFieldTypeDepth(t, 0)
}

func goRecorderFieldTypeDepth(t string, layers int) bool {
	if goRecorderFieldScalar(t) {
		return layers <= 2
	}
	elem, isMap, ok := gotypes.SplitCollection(t)
	if !ok || layers >= 2 {
		return false
	}
	if !isMap && layers > 0 && (elem == "byte" || elem == "uint8") {
		return false
	}
	return goRecorderFieldTypeDepth(elem, layers+1)
}

func goRecorderFieldCollection(t string) bool {
	_, _, ok := gotypes.SplitCollection(t)
	return ok && goRecorderFieldType(t)
}

// goRecorderMapElem returns the scalar value spelling of a supported map type.
func goRecorderMapElem(t string) string { return strings.TrimPrefix(t, "map[string]") }

// goRecorderResult accepts the scalar, bounded scalar-slice, fixed scalar array, bounded map and
// bounded two-layer slice/map collection result spellings.
func goRecorderResult(t string) bool {
	_, _, array := goRecorderArray(t)
	return goRecorderScalar(t) || goRecorderSlice(t) || goRecorderMap(t) || array || gotypes.NestedCollection(t)
}

func goRecorderParam(t string) bool {
	_, _, array := goRecorderArray(t)
	return goRecorderScalar(t) || goRecorderSlice(t) || goRecorderMap(t) || array || gotypes.NestedCollection(t)
}

// goPlanCalls mirrors the other recorders' paired walk and bounded cross product, but its tables are
// per Go predeclared type so uint8 never receives 4294967295 and int8 never receives 1<<20.
func goPlanCalls(types []string) [][]any {
	return goPlanCallsFor(types, gotypes.Set{})
}

// goPlanCallsFor is goPlanCalls with same-file structs available to expand their fields.
func goPlanCallsFor(types []string, structs gotypes.Set) [][]any {
	if len(types) == 0 {
		return [][]any{{}}
	}
	tables := make([][]any, len(types))
	longest := 0
	for i, typ := range types {
		tables[i] = goValuesFor(typ, structs)
		if len(tables[i]) > longest {
			longest = len(tables[i])
		}
	}
	var calls [][]any
	for i := 0; i < longest; i++ {
		args := make([]any, len(tables))
		for j := range tables {
			args[j] = tables[j][i%len(tables[j])]
		}
		calls = append(calls, args)
	}
	const head = 6
	truncated := make([][]any, len(tables))
	for i := range tables {
		if len(tables[i]) > head {
			truncated[i] = tables[i][:head]
		} else {
			truncated[i] = tables[i]
		}
	}
	if len(truncated) <= 3 {
		stack := [][]any{{}}
		for _, column := range truncated {
			var next [][]any
			for _, prefix := range stack {
				for _, v := range column {
					row := append(append([]any{}, prefix...), v)
					next = append(next, row)
				}
			}
			stack = next
		}
		calls = append(calls, stack...)
	} else {
		for j := range truncated {
			for _, v := range tables[j] {
				args := make([]any, len(tables))
				for k := range tables {
					args[k] = tables[k][0]
				}
				args[j] = v
				calls = append(calls, args)
			}
		}
	}
	return calls
}

// goValuesFor expands a supported struct into sample values whose keys are its Go field names. A
// struct parameter needs a typed composite literal, not a map, so these values are only an
// intermediate shape for goStructLiteral.
func goValuesFor(typ string, structs gotypes.Set) []any {
	if gotypes.NestedCollection(typ) {
		return goFieldValues(typ)
	}
	if st, ok := structs.Structs[typ]; ok {
		const samples = 5
		columns := make([][]any, len(st.Fields))
		for i, field := range st.Fields {
			columns[i] = goFieldValues(field.Type)
			if len(columns[i]) == 0 {
				return nil
			}
		}
		out := make([]any, 0, samples)
		for n := 0; n < samples; n++ {
			value := make(map[string]any, len(st.Fields))
			for i, field := range st.Fields {
				value[field.Name] = columns[i][n%len(columns[i])]
			}
			out = append(out, value)
		}
		return out
	}
	return goValues(typ)
}

// goFieldValues adds the nested collection samples a struct field can carry. Direct scalar,
// slice and map fields keep the existing typed pools; a nested field gets JSON-shaped containers
// whose leaves are the same scalar values, so its generated literal still has concrete Go types.
func goFieldValues(typ string) []any {
	if goRecorderScalar(typ) || goRecorderSlice(typ) || goRecorderMap(typ) {
		return goValues(typ)
	}
	if !goRecorderFieldType(typ) {
		return nil
	}
	elem, isMap, ok := gotypes.SplitCollection(typ)
	if !ok {
		return nil
	}
	children := goFieldValues(elem)
	if len(children) == 0 {
		return nil
	}
	pick := func(i int) any { return children[i%len(children)] }
	if isMap {
		return []any{
			map[string]any{},
			map[string]any{"a": pick(0)},
			map[string]any{"a": pick(1), "b": pick(2)},
			map[string]any{"a\nb": pick(0), "中文 字": pick(1)},
		}
	}
	return []any{
		[]any{},
		[]any{pick(0)},
		[]any{pick(1), pick(2)},
		[]any{pick(3), pick(4), pick(0)},
	}
}

func goValues(typ string) []any {
	signed := func(values ...int64) []any {
		out := make([]any, len(values))
		for i, v := range values {
			out[i] = v
		}
		return out
	}
	unsigned := func(values ...uint64) []any {
		out := make([]any, len(values))
		for i, v := range values {
			out[i] = v
		}
		return out
	}
	floats := func(values ...float64) []any {
		out := make([]any, len(values))
		for i, v := range values {
			out[i] = v
		}
		return out
	}
	if n, elem, ok := goRecorderArray(typ); ok {
		pool := goValues(elem)
		if len(pool) == 0 {
			return nil
		}
		var out []any
		seen := map[string]bool{}
		// Rotate through the element pool so a fixed array covers zero, mixed and boundary elements
		// without making the call table grow with the product of the length and the pool.
		for start := 0; start < len(pool) && len(out) < 5; start++ {
			value := make([]any, n)
			for i := range value {
				value[i] = pool[(start+i)%len(pool)]
			}
			key := fmt.Sprintf("%#v", value)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, value)
		}
		return out
	}
	switch typ {
	case "int8":
		return signed(0, 1, -1, 2, 7, -13, 100, -128, 127)
	case "int16":
		return signed(0, 1, -1, 2, 7, -13, 100, 12345, -32768, 32767)
	case "int32", "rune":
		return signed(0, 1, -1, 2, 7, -13, 100, 1<<20, -(1 << 20), math.MaxInt32, math.MinInt32)
	case "int", "int64":
		return signed(0, 1, -1, 2, 7, -13, 100, 1<<20, -(1 << 20), 1<<62, -(1 << 62))
	case "uint8", "byte":
		return unsigned(0, 1, 2, 7, 9, 10, 100, 127, 255)
	case "uint16":
		return unsigned(0, 1, 2, 7, 9, 10, 100, 1000, 65535)
	case "uint", "uint32", "uintptr":
		return unsigned(0, 1, 2, 7, 9, 10, 100, 1<<20, math.MaxUint32)
	case "uint64":
		return unsigned(0, 1, 2, 7, 9, 10, 100, 1<<20, 1<<62, math.MaxUint64)
	case "float32":
		return floats(0, 1, -1, 2, 0.5, -0.5, 1e6, -1e6, 3, math.NaN(), math.Inf(1), math.Inf(-1))
	case "float64":
		return floats(0, 1, -1, 2, 0.5, -0.5, 1e6, -1e6, 3, math.NaN(), math.Inf(1), math.Inf(-1), math.SmallestNonzeroFloat64)
	case "bool":
		return []any{true, false}
	case "string":
		values := pool.Values()
		out := make([]any, len(values))
		for i, v := range values {
			out[i] = v
		}
		return out
	case "[]int":
		return []any{[]int{}, []int{0}, []int{1, -1, 2}, []int{7, -13, 100}, []int{1, 2, 3}}
	case "[]int64":
		return []any{[]int64{}, []int64{0}, []int64{1, -1, 2}, []int64{1 << 20, -(1 << 20)}, []int64{7, -13, 100}}
	case "[]uint8", "[]byte":
		return []any{[]uint8{}, []uint8{0}, []uint8{1, 2, 7}, []uint8{9, 10, 100}, []uint8{0, 127, 255}}
	case "[]string":
		return []any{[]string{}, []string{""}, []string{"a", "abc"}, []string{"a b  c", "  ", "héllo"}, []string{"中文 字", "a\nb", "$(id)"}}
	case "[]bool":
		return []any{[]bool{}, []bool{false}, []bool{true, false}, []bool{true, true, false}}
	case "[]float32":
		return []any{[]float32{}, []float32{0}, []float32{1, -1, 2}, []float32{0.5, -1.25, 3.5}, []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.Copysign(0, -1))}}
	case "[]float64":
		return []any{[]float64{}, []float64{0}, []float64{1, -1, 2}, []float64{0.5, -1.25, 3.5}, []float64{math.NaN(), math.Inf(1), math.Inf(-1), math.Copysign(0, -1), math.SmallestNonzeroFloat64}}
	case "map[string]int":
		return []any{
			map[string]int{},
			map[string]int{"a": 0},
			map[string]int{"a": 1, "b": -1},
			map[string]int{"count": 7, "neg": -13},
			map[string]int{"a\nb": 2, "中文 字": 100},
		}
	case "map[string]int64":
		return []any{
			map[string]int64{},
			map[string]int64{"a": 0},
			map[string]int64{"a": 1, "b": -1},
			map[string]int64{"big": 1 << 20, "neg": -(1 << 20)},
			map[string]int64{"a\nb": 2, "中文 字": 100},
		}
	case "map[string]uint8", "map[string]byte":
		return []any{
			map[string]uint8{},
			map[string]uint8{"a": 0},
			map[string]uint8{"a": 1, "b": 255},
			map[string]uint8{"max": 255, "zero": 0},
			map[string]uint8{"a\nb": 2, "中文 字": 100},
		}
	case "map[string]string":
		return []any{
			map[string]string{},
			map[string]string{"a": ""},
			map[string]string{"a": "abc"},
			map[string]string{"a b  c": "  ", "héllo": "中文 字"},
			map[string]string{"a\nb": "$(id)", "quote": "a\"b"},
		}
	case "map[string]bool":
		return []any{
			map[string]bool{},
			map[string]bool{"a": false},
			map[string]bool{"a": true, "b": false},
			map[string]bool{"yes": true, "no": false},
			map[string]bool{"a\nb": true},
		}
	}
	return nil
}

// goSignatureLiterals renders planned sample values, casting a defined scalar argument back to
// the package-qualified type the original function expects.
func goSignatureLiterals(values []any, params []goSignatureParam) ([]string, bool) {
	return goSignatureLiteralsForStructs(values, params, gotypes.Set{})
}

func goSignatureLiteralsForStructs(values []any, params []goSignatureParam, structs gotypes.Set) ([]string, bool) {
	out := make([]string, len(values))
	for i, value := range values {
		lit, ok := goLiteralForParam(value, params[i], structs)
		if !ok {
			return nil, false
		}
		out[i] = lit
	}
	return out, true
}

func goLiteralForParam(value any, param goSignatureParam, structs gotypes.Set) (string, bool) {
	underlying := param.Underlying
	if underlying == "" {
		underlying = param.Type
	}
	lit, ok := goLiteralWithStructs(value, underlying, structs)
	if !ok {
		return "", false
	}
	if param.Type != underlying {
		return "unit." + param.Type + "(" + lit + ")", true
	}
	return lit, true
}

// goSignatureInputLiteral renders one --inputs argument with the same defined-type cast as the
// generated sample calls.
func goSignatureInputLiteral(value any, param goSignatureParam) (string, bool) {
	return goSignatureInputLiteralForStructs(value, param, gotypes.Set{})
}

func goSignatureInputLiteralForStructs(value any, param goSignatureParam, structs gotypes.Set) (string, bool) {
	underlying := param.Underlying
	if underlying == "" {
		underlying = param.Type
	}
	lit, ok := goInputLiteralWithStructs(value, underlying, structs)
	if !ok {
		return "", false
	}
	if param.Type != underlying {
		return "unit." + param.Type + "(" + lit + ")", true
	}
	return lit, true
}

func goLiterals(values []any, types []string) ([]string, bool) {
	out := make([]string, len(values))
	for i, value := range values {
		lit, ok := goLiteral(value, types[i])
		if !ok {
			return nil, false
		}
		out[i] = lit
	}
	return out, true
}

// goLiteralWithStructs writes a generated sample as a predeclared literal or, for a supported
// struct, a package-qualified composite literal. Struct values are generated with Go field names.
func goLiteralWithStructs(value any, typ string, structs gotypes.Set) (string, bool) {
	if st, ok := structs.Structs[typ]; ok {
		return goStructLiteral(value, st, false)
	}
	return goLiteral(value, typ)
}

// goInputLiteralWithStructs is the --inputs side: object keys are the JSON names encoding/json
// would read, missing fields become their zero value, and unknown keys are refused rather than
// silently dropped.
func goInputLiteralWithStructs(value any, typ string, structs gotypes.Set) (string, bool) {
	if st, ok := structs.Structs[typ]; ok {
		return goStructLiteral(value, st, true)
	}
	return goInputLiteral(value, typ)
}

func goStructLiteral(value any, st gotypes.Struct, input bool) (string, bool) {
	entries, ok := value.(map[string]any)
	if !ok {
		return "", false
	}
	known := make(map[string]bool, len(st.Fields))
	parts := make([]string, 0, len(st.Fields))
	for _, field := range st.Fields {
		key := field.Name
		if input {
			key = field.JSONName
		}
		known[key] = true
		raw, present := entries[key]
		var lit string
		if !present {
			if !input {
				return "", false
			}
			lit, ok = goStructZero(field.Type)
			if !ok {
				return "", false
			}
		} else if input {
			if raw == nil && (goRecorderSlice(field.Type) || goRecorderMap(field.Type) || goRecorderFieldCollection(field.Type)) {
				// encoding/json decodes a null object field into a nil slice or map, unlike a
				// top-level null argument which stays outside the direct-input chunk.
				lit, ok = field.Type+"(nil)", true
			} else {
				lit, ok = goInputLiteral(raw, field.Type)
			}
			if !ok {
				return "", false
			}
		} else {
			lit, ok = goLiteral(raw, field.Type)
			if !ok {
				return "", false
			}
		}
		parts = append(parts, field.Name+": "+lit)
	}
	for key := range entries {
		if !known[key] {
			return "", false
		}
	}
	return "unit." + st.Name + "{" + strings.Join(parts, ", ") + "}", true
}

func goStructZero(t string) (string, bool) {
	if goRecorderSlice(t) || goRecorderMap(t) || goRecorderFieldCollection(t) {
		// Missing JSON fields take the nil slice or map, exactly as encoding/json leaves them.
		return "nil", true
	}
	switch t {
	case "int":
		return "int(0)", true
	case "int64":
		return "int64(0)", true
	case "uint8":
		return "uint8(0)", true
	case "byte":
		return "byte(0)", true
	case "string":
		return `""`, true
	case "bool":
		return "false", true
	}
	return "", false
}

func goLiteral(value any, typ string) (string, bool) {
	if _, _, ok := goRecorderArray(typ); ok {
		return goArrayLiteral(value, typ, false)
	}
	if goRecorderSlice(typ) {
		return goSliceLiteral(value, typ)
	}
	if goRecorderMap(typ) {
		return goMapLiteral(value, typ)
	}
	if goRecorderFieldCollection(typ) {
		return goNestedFieldLiteral(value, typ)
	}
	switch typ {
	case "bool":
		v, ok := value.(bool)
		if !ok {
			return "", false
		}
		return strconv.FormatBool(v), true
	case "string":
		v, ok := value.(string)
		if !ok {
			return "", false
		}
		return strconv.Quote(v), true
	case "int", "int8", "int16", "int32", "int64", "rune":
		v, ok := value.(int64)
		if !ok {
			return "", false
		}
		return fmt.Sprintf("%s(%d)", typ, v), true
	case "uint", "uint8", "uint16", "uint32", "uint64", "uintptr", "byte":
		v, ok := value.(uint64)
		if !ok {
			return "", false
		}
		return fmt.Sprintf("%s(%d)", typ, v), true
	case "float32", "float64":
		v, ok := value.(float64)
		if !ok {
			return "", false
		}
		return goFloatLiteral(v, typ), true
	}
	return "", false
}

// goMapLiteral writes one generated map argument as a typed composite literal. Keys are sorted so
// generated source is deterministic; each value goes through the scalar literal writer.
func goMapLiteral(value any, typ string) (string, bool) {
	if !goRecorderMap(typ) {
		return "", false
	}
	rv := reflect.ValueOf(value)
	wantType := typ
	if typ == "map[string]byte" {
		// byte is an alias for uint8, so reflection spells both map types map[string]uint8.
		wantType = "map[string]uint8"
	}
	if !rv.IsValid() || rv.Kind() != reflect.Map || rv.Type().String() != wantType {
		return "", false
	}
	keys := make([]string, 0, rv.Len())
	for _, key := range rv.MapKeys() {
		k, ok := key.Interface().(string)
		if !ok {
			return "", false
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	elem := goRecorderMapElem(typ)
	parts := make([]string, len(keys))
	for i, key := range keys {
		lit, ok := goMapElemLiteral(rv.MapIndex(reflect.ValueOf(key)).Interface(), elem)
		if !ok {
			return "", false
		}
		parts[i] = strconv.Quote(key) + ": " + lit
	}
	return typ + "{" + strings.Join(parts, ", ") + "}", true
}

// goMapElemLiteral renders a concrete scalar map element. The generated scalar writers use the
// recorder's wider sample types (int64/uint64), so the element is widened before that writer runs.
func goMapElemLiteral(value any, elem string) (string, bool) {
	switch elem {
	case "int":
		v, ok := value.(int)
		if !ok {
			return "", false
		}
		return goLiteral(int64(v), elem)
	case "uint8", "byte":
		v, ok := value.(uint8)
		if !ok {
			return "", false
		}
		return goLiteral(uint64(v), elem)
	}
	return goLiteral(value, elem)
}

// goInputMapLiteral turns one JSON-decoded --inputs object into a typed Go map literal. Every key
// is a JSON string and each value is range-checked by the scalar input writer.
func goInputMapLiteral(value any, typ string) (string, bool) {
	if !goRecorderMap(typ) {
		return "", false
	}
	entries, ok := value.(map[string]any)
	if !ok {
		return "", false
	}
	keys := make([]string, 0, len(entries))
	for key := range entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	elem := goRecorderMapElem(typ)
	parts := make([]string, len(keys))
	for i, key := range keys {
		lit, ok := goInputLiteral(entries[key], elem)
		if !ok {
			return "", false
		}
		parts[i] = strconv.Quote(key) + ": " + lit
	}
	return typ + "{" + strings.Join(parts, ", ") + "}", true
}

// goSliceLiteral writes one generated slice argument as a composite literal. The elements come from
// goValues and have already been chosen to fit the element type; an empty slice is a non-nil literal
// so JSON records it as [] rather than null.
func goSliceLiteral(value any, typ string) (string, bool) {
	var parts []string
	switch typ {
	case "[]int":
		values, ok := value.([]int)
		if !ok {
			return "", false
		}
		for _, v := range values {
			parts = append(parts, strconv.Itoa(v))
		}
	case "[]int64":
		values, ok := value.([]int64)
		if !ok {
			return "", false
		}
		for _, v := range values {
			parts = append(parts, strconv.FormatInt(v, 10))
		}
	case "[]uint8", "[]byte":
		values, ok := value.([]uint8)
		if !ok {
			return "", false
		}
		for _, v := range values {
			parts = append(parts, strconv.FormatUint(uint64(v), 10))
		}
	case "[]string":
		values, ok := value.([]string)
		if !ok {
			return "", false
		}
		for _, v := range values {
			parts = append(parts, strconv.Quote(v))
		}
	case "[]bool":
		values, ok := value.([]bool)
		if !ok {
			return "", false
		}
		for _, v := range values {
			parts = append(parts, strconv.FormatBool(v))
		}
	case "[]float32":
		values, ok := value.([]float32)
		if !ok {
			return "", false
		}
		for _, v := range values {
			parts = append(parts, goFloatLiteral(float64(v), "float32"))
		}
	case "[]float64":
		values, ok := value.([]float64)
		if !ok {
			return "", false
		}
		for _, v := range values {
			parts = append(parts, goFloatLiteral(v, "float64"))
		}
	default:
		return "", false
	}
	return typ + "{" + strings.Join(parts, ", ") + "}", true
}

// goArrayLiteral writes one fixed-array argument as a typed composite literal. Generated samples
// arrive as []any from goValues and --inputs values arrive as []any from JSON; the length must
// match the declared array exactly, because Go pads or rejects any other length. Each element goes
// through the scalar writer that matches its type, with the input side range-checking every value.
func goArrayLiteral(value any, typ string, input bool) (string, bool) {
	n, elem, ok := goRecorderArray(typ)
	if !ok {
		return "", false
	}
	elems, ok := goSliceElements(value)
	if !ok || len(elems) != n {
		return "", false
	}
	parts := make([]string, len(elems))
	for i, element := range elems {
		lit, ok := goArrayElemLiteral(element, elem, input)
		if !ok {
			return "", false
		}
		parts[i] = lit
	}
	return typ + "{" + strings.Join(parts, ", ") + "}", true
}

// goArrayElemLiteral renders one element of a fixed-array composite literal. The array type already
// carries the concrete element type, so scalars are written bare, exactly as the slice literal
// writer does. The generated samples arrive as the recorder's widened int64/uint64 values; JSON
// inputs arrive as float64 and are range-checked for the element type before being written.
func goArrayElemLiteral(value any, elem string, input bool) (string, bool) {
	switch elem {
	case "int", "int64":
		if input {
			n, ok := goInputSigned(value)
			if !ok || !goSignedFits(elem, n) {
				return "", false
			}
			return strconv.FormatInt(n, 10), true
		}
		n, ok := value.(int64)
		if !ok || !goSignedFits(elem, n) {
			return "", false
		}
		return strconv.FormatInt(n, 10), true
	case "uint8", "byte":
		if input {
			n, ok := goInputUnsigned(value)
			if !ok || !goUnsignedFits(elem, n) {
				return "", false
			}
			return strconv.FormatUint(n, 10), true
		}
		n, ok := value.(uint64)
		if !ok || !goUnsignedFits(elem, n) {
			return "", false
		}
		return strconv.FormatUint(n, 10), true
	case "string":
		v, ok := value.(string)
		if !ok {
			return "", false
		}
		return strconv.Quote(v), true
	case "bool":
		v, ok := value.(bool)
		if !ok {
			return "", false
		}
		return strconv.FormatBool(v), true
	case "float32", "float64":
		if input {
			f, ok := goInputFloat(value)
			if !ok || (elem == "float32" && (math.IsInf(f, 0) || f > math.MaxFloat32 || f < -math.MaxFloat32)) {
				return "", false
			}
			return goFloatLiteral(f, elem), true
		}
		f, ok := value.(float64)
		if !ok {
			return "", false
		}
		return goFloatLiteral(f, elem), true
	}
	return "", false
}

// goNestedFieldLiteral writes a generated sample for a field with two collection layers. The
// containers are reflection-walked, but their leaves keep the concrete typed-literal writers, so
// the result is a fully typed Go composite literal such as [][]int{[]int{1, 2}}.
func goNestedFieldLiteral(value any, typ string) (string, bool) {
	elem, isMap, ok := gotypes.SplitCollection(typ)
	if !ok || !goRecorderFieldType(typ) {
		return "", false
	}
	if value == nil {
		return typ + "(nil)", true
	}
	rv := reflect.ValueOf(value)
	if isMap {
		if rv.Kind() != reflect.Map {
			return "", false
		}
		keys := make([]string, 0, rv.Len())
		for _, key := range rv.MapKeys() {
			if key.Kind() != reflect.String {
				return "", false
			}
			keys = append(keys, key.String())
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, key := range keys {
			lit, ok := goFieldElementLiteral(rv.MapIndex(reflect.ValueOf(key)).Interface(), elem)
			if !ok {
				return "", false
			}
			parts[i] = strconv.Quote(key) + ": " + lit
		}
		return typ + "{" + strings.Join(parts, ", ") + "}", true
	}
	if rv.Kind() != reflect.Slice {
		return "", false
	}
	parts := make([]string, rv.Len())
	for i := 0; i < rv.Len(); i++ {
		lit, ok := goFieldElementLiteral(rv.Index(i).Interface(), elem)
		if !ok {
			return "", false
		}
		parts[i] = lit
	}
	return typ + "{" + strings.Join(parts, ", ") + "}", true
}

// goInputNestedFieldLiteral is the --inputs side of a nested field literal. JSON arrays and
// objects arrive as []any and map[string]any; null inner collections become typed nil values,
// which is how encoding/json carries them into a [][]T or map[string][]T field.
func goInputNestedFieldLiteral(value any, typ string) (string, bool) {
	elem, isMap, ok := gotypes.SplitCollection(typ)
	if !ok || !goRecorderFieldType(typ) {
		return "", false
	}
	if value == nil {
		return typ + "(nil)", true
	}
	if isMap {
		entries, ok := value.(map[string]any)
		if !ok {
			return "", false
		}
		keys := make([]string, 0, len(entries))
		for key := range entries {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, key := range keys {
			lit, ok := goFieldElementInputLiteral(entries[key], elem)
			if !ok {
				return "", false
			}
			parts[i] = strconv.Quote(key) + ": " + lit
		}
		return typ + "{" + strings.Join(parts, ", ") + "}", true
	}
	elems, ok := value.([]any)
	if !ok {
		return "", false
	}
	parts := make([]string, len(elems))
	for i, elemValue := range elems {
		lit, ok := goFieldElementInputLiteral(elemValue, elem)
		if !ok {
			return "", false
		}
		parts[i] = lit
	}
	return typ + "{" + strings.Join(parts, ", ") + "}", true
}

func goFieldElementLiteral(value any, typ string) (string, bool) {
	if goRecorderSlice(typ) || goRecorderMap(typ) || goRecorderFieldScalar(typ) {
		return goLiteral(value, typ)
	}
	if goRecorderFieldCollection(typ) {
		return goNestedFieldLiteral(value, typ)
	}
	return "", false
}

func goFieldElementInputLiteral(value any, typ string) (string, bool) {
	if value == nil {
		if _, _, ok := gotypes.SplitCollection(typ); ok {
			return typ + "(nil)", true
		}
		return "", false
	}
	if goRecorderSlice(typ) || goRecorderMap(typ) || goRecorderFieldScalar(typ) {
		return goInputLiteral(value, typ)
	}
	if goRecorderFieldCollection(typ) {
		return goInputNestedFieldLiteral(value, typ)
	}
	return "", false
}

// goSliceElements accepts the []any JSON decoding produces and the typed slices a caller can
// construct directly, so goInputLiteral has one element walk for both.
func goSliceElements(value any) ([]any, bool) {
	switch x := value.(type) {
	case []any:
		return x, true
	case []int:
		out := make([]any, len(x))
		for i, v := range x {
			out[i] = v
		}
		return out, true
	case []int64:
		out := make([]any, len(x))
		for i, v := range x {
			out[i] = v
		}
		return out, true
	case []uint8:
		out := make([]any, len(x))
		for i, v := range x {
			out[i] = v
		}
		return out, true
	case []string:
		out := make([]any, len(x))
		for i, v := range x {
			out[i] = v
		}
		return out, true
	case []bool:
		out := make([]any, len(x))
		for i, v := range x {
			out[i] = v
		}
		return out, true
	case []float32:
		out := make([]any, len(x))
		for i, v := range x {
			out[i] = float64(v)
		}
		return out, true
	case []float64:
		out := make([]any, len(x))
		for i, v := range x {
			out[i] = v
		}
		return out, true
	}
	return nil, false
}

// goInputSliceLiteral turns one JSON-decoded --inputs argument into a typed Go slice literal. Every
// element is range-checked for its element type; one bad element rejects the whole argument rather
// than silently truncating or dropping it. A byte slice also accepts the base64 string encoding/json
// writes inside a struct object, while the array form stays available for direct arguments.
func goInputSliceLiteral(value any, typ string) (string, bool) {
	if typ == "[]uint8" || typ == "[]byte" {
		if encoded, ok := value.(string); ok {
			data, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				return "", false
			}
			parts := make([]string, len(data))
			for i, b := range data {
				parts[i] = strconv.FormatUint(uint64(b), 10)
			}
			return typ + "{" + strings.Join(parts, ", ") + "}", true
		}
	}
	elems, ok := goSliceElements(value)
	if !ok {
		return "", false
	}
	parts := make([]string, len(elems))
	for i, elem := range elems {
		switch typ {
		case "[]int":
			n, ok := goInputSigned(elem)
			if !ok || !goSignedFits("int", n) {
				return "", false
			}
			parts[i] = strconv.FormatInt(n, 10)
		case "[]int64":
			n, ok := goInputSigned(elem)
			if !ok || !goSignedFits("int64", n) {
				return "", false
			}
			parts[i] = strconv.FormatInt(n, 10)
		case "[]uint8", "[]byte":
			n, ok := goInputUnsigned(elem)
			if !ok || !goUnsignedFits("uint8", n) {
				return "", false
			}
			parts[i] = strconv.FormatUint(n, 10)
		case "[]string":
			v, ok := elem.(string)
			if !ok {
				return "", false
			}
			parts[i] = strconv.Quote(v)
		case "[]bool":
			v, ok := elem.(bool)
			if !ok {
				return "", false
			}
			parts[i] = strconv.FormatBool(v)
		case "[]float32", "[]float64":
			f, ok := goInputFloat(elem)
			if !ok || (typ == "[]float32" && (math.IsInf(f, 0) || f > math.MaxFloat32 || f < -math.MaxFloat32)) {
				return "", false
			}
			parts[i] = goFloatLiteral(f, strings.TrimPrefix(typ, "[]"))
		default:
			return "", false
		}
	}
	return typ + "{" + strings.Join(parts, ", ") + "}", true
}

func goFloatLiteral(v float64, typ string) string {
	core := ""
	switch {
	case math.IsNaN(v):
		core = "nan64()"
	case math.IsInf(v, 1):
		core = "posInf64()"
	case math.IsInf(v, -1):
		core = "negInf64()"
	case v == 0 && math.Signbit(v):
		core = "negativeZero64()"
	default:
		core = strconv.FormatFloat(v, 'g', -1, 64)
	}
	return typ + "(" + core + ")"
}

func goInputLiteral(value any, typ string) (string, bool) {
	if _, _, ok := goRecorderArray(typ); ok {
		return goArrayLiteral(value, typ, true)
	}
	if goRecorderSlice(typ) {
		return goInputSliceLiteral(value, typ)
	}
	if goRecorderMap(typ) {
		return goInputMapLiteral(value, typ)
	}
	if goRecorderFieldCollection(typ) {
		return goInputNestedFieldLiteral(value, typ)
	}
	switch typ {
	case "bool":
		v, ok := value.(bool)
		if !ok {
			return "", false
		}
		return strconv.FormatBool(v), true
	case "string":
		v, ok := value.(string)
		if !ok {
			return "", false
		}
		return strconv.Quote(v), true
	case "int", "int8", "int16", "int32", "int64", "rune":
		n, ok := goInputSigned(value)
		if !ok || !goSignedFits(typ, n) {
			return "", false
		}
		return fmt.Sprintf("%s(%d)", typ, n), true
	case "uint", "uint8", "uint16", "uint32", "uint64", "uintptr", "byte":
		n, ok := goInputUnsigned(value)
		if !ok || !goUnsignedFits(typ, n) {
			return "", false
		}
		return fmt.Sprintf("%s(%d)", typ, n), true
	case "float32", "float64":
		f, ok := goInputFloat(value)
		if !ok {
			return "", false
		}
		if typ == "float32" && (f > math.MaxFloat32 || f < -math.MaxFloat32) {
			return "", false
		}
		return goFloatLiteral(f, typ), true
	}
	return "", false
}

func goInputSigned(value any) (int64, bool) {
	switch x := value.(type) {
	case int:
		return int64(x), true
	case int8:
		return int64(x), true
	case int16:
		return int64(x), true
	case int32:
		return int64(x), true
	case int64:
		return x, true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x || x < -9223372036854775808.0 || x >= 9223372036854775808.0 {
			return 0, false
		}
		return int64(x), true
	}
	return 0, false
}

func goInputUnsigned(value any) (uint64, bool) {
	switch x := value.(type) {
	case uint:
		return uint64(x), true
	case uint8:
		return uint64(x), true
	case uint16:
		return uint64(x), true
	case uint32:
		return uint64(x), true
	case uint64:
		return x, true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x || x < 0 || x >= 18446744073709551616.0 {
			return 0, false
		}
		return uint64(x), true
	}
	return 0, false
}

func goInputFloat(value any) (float64, bool) {
	switch x := value.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint64:
		return float64(x), true
	case map[string]any:
		// A call captured from tests carries NaN, infinities and negative zero in the same
		// $number form the recorder writes for answers. --inputs has already decoded JSON into
		// maps, so recognizing it here is what lets those captured calls replay.
		marker, _ := x["$number"].(string)
		switch marker {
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

func goSignedFits(typ string, n int64) bool {
	switch typ {
	case "int8", "rune":
		return n >= math.MinInt8 && n <= math.MaxInt8
	case "int16":
		return n >= math.MinInt16 && n <= math.MaxInt16
	case "int32":
		return n >= math.MinInt32 && n <= math.MaxInt32
	case "int":
		return n >= math.MinInt32 && n <= math.MaxInt32
	}
	return true
}

func goUnsignedFits(typ string, n uint64) bool {
	switch typ {
	case "uint8", "byte":
		return n <= math.MaxUint8
	case "uint16":
		return n <= math.MaxUint16
	case "uint", "uint32", "uintptr":
		return n <= math.MaxUint32
	}
	return true
}

// Check that the expected Go toolchain is present with a useful error before generating a module.
func goToolchainAvailable() error {
	if _, err := exec.LookPath("go"); err != nil {
		return fmt.Errorf("go toolchain not found: %w", err)
	}
	return nil
}
