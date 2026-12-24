package record

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

// goCaptureHookFile is a virtual file added to the package for a capture run. It is only ever
// supplied through Go's -overlay, so the source tree keeps no generated file.
const goCaptureHookFile = "golang_anything_capture.go"

// goCapturePoint is the byte after a function body's opening brace and the parameter names in
// declaration order. The inserted call reads those parameters before the body can mutate them.
type goCapturePoint struct {
	offset int
	params []string
}

// goCapturePoints parses one Go source file and reports the package-level exported functions a
// call can be inserted into. Methods are deliberately absent: an overlay can only add a package
// function here, and a method body would need a different rewrite.
//
// A parameter must have a name: a type-only parameter or "_" cannot be read, and a variadic
// parameter needs expansion the call site does not perform. Those declarations are returned in
// reasons so `record --from-tests` can say why a test's call will not appear in the capture.
func goCapturePoints(src []byte) (pkg string, points map[string]goCapturePoint, reasons map[string]string, err error) {
	fset := token.NewFileSet()
	file, parseErr := parser.ParseFile(fset, "capture.go", src, parser.AllErrors|parser.SkipObjectResolution)
	if file == nil {
		if parseErr == nil {
			parseErr = fmt.Errorf("no Go syntax tree")
		}
		return "", nil, nil, parseErr
	}
	if parseErr != nil {
		return "", nil, nil, parseErr
	}
	points = map[string]goCapturePoint{}
	reasons = map[string]string{}
	if file.Name != nil {
		pkg = file.Name.Name
	}
	tf := fset.File(file.Pos())
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name == nil || !ast.IsExported(fn.Name.Name) {
			continue
		}
		name := fn.Name.Name
		if fn.Body == nil {
			reasons[name] = "has no body in Go"
			continue
		}
		var params []string
		bad := ""
		for _, field := range fn.Type.Params.List {
			if _, variadic := field.Type.(*ast.Ellipsis); variadic {
				bad = "is variadic"
				break
			}
			if len(field.Names) == 0 {
				bad = "has an unnamed parameter"
				break
			}
			for _, param := range field.Names {
				if param.Name == "_" {
					bad = "has an unnamed parameter"
					break
				}
				params = append(params, param.Name)
			}
			if bad != "" {
				break
			}
		}
		if bad != "" {
			reasons[name] = bad
			continue
		}
		if tf == nil {
			reasons[name] = "has no readable body offset"
			continue
		}
		at := tf.Offset(fn.Body.Lbrace) + 1
		if at < 1 || at > len(src) {
			reasons[name] = "has a body outside its source file"
			continue
		}
		points[name] = goCapturePoint{offset: at, params: params}
	}
	return pkg, points, reasons, nil
}

// instrumentGoSource inserts the capture call immediately after each selected body's opening
// brace. Insertions are applied from the end so an earlier offset does not move later ones.
func instrumentGoSource(src []byte, points map[string]goCapturePoint) []byte {
	if len(points) == 0 {
		return append([]byte(nil), src...)
	}
	type insert struct {
		at   int
		text string
	}
	inserts := make([]insert, 0, len(points))
	for name, point := range points {
		var call strings.Builder
		fmt.Fprintf(&call, " golangAnythingCaptureCall(%q", name)
		for _, param := range point.params {
			fmt.Fprintf(&call, ", &%s", param)
		}
		call.WriteString(");")
		inserts = append(inserts, insert{at: point.offset, text: call.String()})
	}
	sort.Slice(inserts, func(i, j int) bool {
		if inserts[i].at == inserts[j].at {
			return inserts[i].text < inserts[j].text
		}
		return inserts[i].at < inserts[j].at
	})
	var out bytes.Buffer
	last := 0
	for _, in := range inserts {
		if in.at < last || in.at > len(src) {
			continue
		}
		out.Write(src[last:in.at])
		out.WriteString(in.text)
		last = in.at
	}
	out.Write(src[last:])
	return out.Bytes()
}

// goCapturePlan is the overlay prepared for one test run. A zero overlay means the package had no
// capturable declaration; the test command still runs, it just cannot produce calls.
type goCapturePlan struct {
	overlay string
	names   map[string]bool
	skipped []string
}

type goCaptureFile struct {
	rel    string
	path   string
	src    []byte
	pkg    string
	points map[string]goCapturePoint
}

func pathSpellings(path string) []string {
	out := make([]string, 0, 2)
	add := func(p string) {
		if p == "" {
			return
		}
		p = filepath.Clean(p)
		for _, have := range out {
			if have == p {
				return
			}
		}
		out = append(out, p)
	}
	abs, err := filepath.Abs(path)
	if err == nil {
		add(abs)
		if real, err := filepath.EvalSymlinks(abs); err == nil {
			add(real)
		} else if realDir, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
			add(filepath.Join(realDir, filepath.Base(abs)))
		}
	} else {
		add(path)
	}
	return out
}

// prepareGoCapture reads the unit's package, builds instrumented copies under hookDir and writes a
// Go overlay that substitutes them and adds the recorder file. It never changes a source file.
func prepareGoCapture(unit analyze.Unit, root, hookDir string) (*goCapturePlan, error) {
	plan := &goCapturePlan{names: map[string]bool{}}
	if len(unit.Files) == 0 {
		return plan, fmt.Errorf("Go capture needs a package with at least one source file")
	}
	if err := os.MkdirAll(hookDir, 0o755); err != nil {
		return nil, err
	}
	files := make([]goCaptureFile, 0, len(unit.Files))
	pkgName := ""
	packageDir := ""
	pointsByName := map[string]string{}
	declaredByName := map[string]string{}
	for _, rel := range unit.Files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		src, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("reading Go source %s: %w", rel, err)
		}
		pkg, points, reasons, err := goCapturePoints(src)
		if err != nil {
			return nil, fmt.Errorf("parsing Go source %s: %w", rel, err)
		}
		if pkg == "" {
			return nil, fmt.Errorf("Go source %s has no package clause", rel)
		}
		if pkgName == "" {
			pkgName = pkg
		} else if pkg != pkgName {
			return nil, fmt.Errorf("Go capture covers one package; %s declares %s, not %s", rel, pkg, pkgName)
		}
		dir := filepath.Dir(path)
		if packageDir == "" {
			packageDir = dir
		} else if filepath.Clean(dir) != filepath.Clean(packageDir) {
			return nil, fmt.Errorf("Go capture covers one package directory; %s is outside %s", rel, packageDir)
		}
		for name, reason := range reasons {
			declaredByName[name] = rel
			plan.skipped = append(plan.skipped, fmt.Sprintf("%s (%s): %s", name, rel, reason))
		}
		for name := range points {
			declaredByName[name] = rel
			if previous, exists := pointsByName[name]; exists {
				return nil, fmt.Errorf("Go function %s is declared in both %s and %s", name, previous, rel)
			}
			pointsByName[name] = rel
			plan.names[name] = true
		}
		files = append(files, goCaptureFile{rel: rel, path: path, src: src, pkg: pkg, points: points})
	}
	// Methods and names the analyzer knows but the parser could not instrument get an explicit
	// reason too. A silent omission would make an empty capture look complete.
	seenSkip := map[string]bool{}
	for _, line := range plan.skipped {
		seenSkip[line] = true
	}
	for _, ex := range unit.Exports {
		if _, declared := declaredByName[ex.Name]; declared {
			continue
		}
		reason := "is not a package-level function declaration"
		if ex.Method {
			reason = "is a method, not a package-level function declaration"
		}
		where := unit.ID
		if len(unit.Files) > 0 {
			where = unit.Files[0]
		}
		line := fmt.Sprintf("%s (%s): %s", ex.Name, where, reason)
		if ex.Method && ex.Receiver != "" {
			line = fmt.Sprintf("%s.%s (%s): %s", ex.Receiver, ex.Name, where, reason)
		}
		if !seenSkip[line] {
			plan.skipped = append(plan.skipped, line)
			seenSkip[line] = true
		}
	}
	sort.Strings(plan.skipped)
	if len(pointsByName) == 0 {
		return plan, nil
	}

	packageDir, err := filepath.Abs(packageDir)
	if err != nil {
		return nil, err
	}
	hookTarget := filepath.Join(packageDir, goCaptureHookFile)
	if _, err := os.Stat(hookTarget); err == nil {
		return nil, fmt.Errorf("%s already exists; Go capture adds a file of that name for the run", hookTarget)
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	replace := map[string]string{}
	skippedFiles := map[string]bool{}
	// Every unit source file is part of the unit when deciding where a call came from, even files
	// with no instrumented function: a helper there must not become the caller's call site.
	for _, file := range files {
		for _, spelling := range pathSpellings(file.path) {
			skippedFiles[spelling] = true
		}
	}
	n := 0
	for _, file := range files {
		if len(file.points) == 0 {
			continue
		}
		copyPath := filepath.Join(hookDir, fmt.Sprintf("unit-%d.go", n))
		n++
		if err := os.WriteFile(copyPath, instrumentGoSource(file.src, file.points), 0o644); err != nil {
			return nil, err
		}
		for _, spelling := range pathSpellings(file.path) {
			replace[spelling] = copyPath
		}
		for _, spelling := range pathSpellings(copyPath) {
			skippedFiles[spelling] = true
		}
	}
	recorderPath := filepath.Join(hookDir, "recorder.go")
	if err := os.WriteFile(recorderPath, []byte(goCaptureHook(pkgName, skippedFiles)), 0o644); err != nil {
		return nil, err
	}
	for _, spelling := range pathSpellings(hookTarget) {
		replace[spelling] = recorderPath
	}
	overlay := filepath.Join(hookDir, "overlay.json")
	raw, err := json.Marshal(map[string]any{"Replace": replace})
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(overlay, raw, 0o644); err != nil {
		return nil, err
	}
	plan.overlay = overlay
	return plan, nil
}

// goCaptureHook returns the package file compiled in place of the virtual capture file. All helper
// names carry one long prefix so they cannot collide with a package's own identifiers.
func goCaptureHook(packageName string, unitFiles map[string]bool) string {
	paths := make([]string, 0, len(unitFiles))
	for path := range unitFiles {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	var files strings.Builder
	for _, path := range paths {
		fmt.Fprintf(&files, "\t%q: true,\n", path)
	}
	replacer := strings.NewReplacer(
		"__PACKAGE__", packageName,
		"__UNIT_FILES__", files.String(),
		"__MAX_SEEN__", fmt.Sprintf("%d", captureMaxSeenPerFunction),
		"__MAX_SEEN_BYTES__", fmt.Sprintf("%d", captureMaxSeenBytes),
		"__DEFAULT_CAP__", fmt.Sprintf("%d", defaultCaptureMaxBytes),
	)
	return replacer.Replace(goCaptureHookTemplate)
}

const goCaptureHookTemplate = `// Code generated by golang-anything for a capture run. DO NOT EDIT.

package __PACKAGE__

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

var (
	gaCaptureMu        sync.Mutex
	gaCaptureOut       = os.Getenv("GOLANG_ANYTHING_CAPTURE")
	gaCaptureUnit      = map[string]bool{
__UNIT_FILES__
	}
	gaCaptureLimit     = gaCaptureMaxBytes()
	gaCaptureSeen      = map[string]map[string]bool{}
	gaCaptureSeenBytes int
	gaCaptureCapped    bool
)

func gaCaptureMaxBytes() int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(os.Getenv("GOLANG_ANYTHING_CAPTURE_MAX_BYTES")), 10, 64)
	if err != nil || n <= 0 {
		return __DEFAULT_CAP__
	}
	return n
}

func gaCaptureFrom() map[string]any {
	from := map[string]any{"source": "tests"}
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(3, pcs)])
	cwd, _ := os.Getwd()
	for {
		f, more := frames.Next()
		file := filepath.Clean(f.File)
		outside := file != "" && file != "." && !gaCaptureUnit[file] &&
			!strings.HasPrefix(f.Function, "runtime.") && !strings.HasPrefix(f.Function, "testing.")
		if _, found := from["file"]; outside && !found {
			if rel, err := filepath.Rel(cwd, file); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				file = filepath.ToSlash(rel)
			}
			from["file"] = file
			from["line"] = f.Line
		}
		name := f.Function
		if i := strings.LastIndex(name, "/"); i >= 0 {
			name = name[i+1:]
		}
		if i := strings.Index(name, "."); i >= 0 {
			name = name[i+1:]
		}
		if i := strings.Index(name, "."); i >= 0 {
			name = name[:i]
		}
		for _, prefix := range []string{"Test", "Benchmark", "Fuzz", "Example"} {
			if strings.HasPrefix(name, prefix) {
				from["test"] = name
				return from
			}
		}
		if !more {
			return from
		}
	}
}

func golangAnythingCaptureCall(name string, ptrs ...any) {
	if gaCaptureOut == "" {
		return
	}
	defer func() { _ = recover() }()
	args := make([]any, len(ptrs))
	for i, p := range ptrs {
		if p == nil {
			args[i] = nil
			continue
		}
		rv := reflect.ValueOf(p)
		if rv.Kind() != reflect.Pointer || rv.IsNil() {
			return
		}
		budget := 100000
		v, ok := gaCaptureValue(rv.Elem(), 0, &budget)
		if !ok {
			return
		}
		args[i] = v
	}
	text, err := json.Marshal(args)
	if err != nil {
		return
	}
	key := string(text)
	gaCaptureMu.Lock()
	defer gaCaptureMu.Unlock()
	if gaCaptureCapped {
		return
	}
	seen := gaCaptureSeen[name]
	if seen == nil {
		seen = map[string]bool{}
		gaCaptureSeen[name] = seen
	}
	if seen[key] {
		return
	}
	if len(seen) < __MAX_SEEN__ && gaCaptureSeenBytes < __MAX_SEEN_BYTES__ {
		seen[key] = true
		gaCaptureSeenBytes += len(key)
	}
	line, err := json.Marshal(map[string]any{
		"fn": name, "args": json.RawMessage(text), "from": gaCaptureFrom(),
	})
	if err != nil {
		return
	}
	f, err := os.OpenFile(gaCaptureOut, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	var size int64
	if info, err := f.Stat(); err == nil {
		size = info.Size()
	}
	if size+int64(len(line))+1 > gaCaptureLimit {
		gaCaptureCapped = true
		_, _ = f.WriteString("{\"__ga_capped\":true}\n")
		return
	}
	_, _ = f.Write(append(line, '\n'))
}

func gaCaptureValue(v reflect.Value, depth int, budget *int) (any, bool) {
	if !v.IsValid() {
		return nil, true
	}
	if depth > 64 || *budget <= 0 {
		return nil, false
	}
	*budget--
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer:
		if v.IsNil() {
			return nil, true
		}
		return gaCaptureValue(v.Elem(), depth+1, budget)
	case reflect.Bool:
		return v.Bool(), true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int(), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return v.Uint(), true
	case reflect.Float32, reflect.Float64:
		f := v.Float()
		switch {
		case math.IsNaN(f):
			return map[string]string{"$number": "NaN"}, true
		case math.IsInf(f, 1):
			return map[string]string{"$number": "Infinity"}, true
		case math.IsInf(f, -1):
			return map[string]string{"$number": "-Infinity"}, true
		case f == 0 && math.Signbit(f):
			return map[string]string{"$number": "-0"}, true
		}
		return f, true
	case reflect.String:
		s := v.String()
		if !utf8.ValidString(s) {
			return nil, false
		}
		return s, true
	case reflect.Slice:
		if v.IsNil() {
			return nil, true
		}
		return gaCaptureSequence(v, depth, budget)
	case reflect.Array:
		return gaCaptureSequence(v, depth, budget)
	case reflect.Map:
		if v.IsNil() {
			return nil, true
		}
		if v.Type().Key().Kind() != reflect.String {
			return nil, false
		}
		out := make(map[string]any, v.Len())
		iter := v.MapRange()
		for iter.Next() {
			value, ok := gaCaptureValue(iter.Value(), depth+1, budget)
			if !ok {
				return nil, false
			}
			out[iter.Key().String()] = value
		}
		return out, true
	case reflect.Struct:
		return gaCaptureStruct(v, depth, budget)
	default:
		return nil, false
	}
}

func gaCaptureSequence(v reflect.Value, depth int, budget *int) (any, bool) {
	out := make([]any, v.Len())
	for i := 0; i < v.Len(); i++ {
		value, ok := gaCaptureValue(v.Index(i), depth+1, budget)
		if !ok {
			return nil, false
		}
		out[i] = value
	}
	return out, true
}

func gaCaptureStruct(v reflect.Value, depth int, budget *int) (any, bool) {
	out := map[string]any{}
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		value := v.Field(i)
		if field.Anonymous {
			// encoding/json flattens an embedded struct; a Go composite literal does not. That
			// shape cannot be represented by the recorder, so leave it uncaptured.
			return nil, false
		}
		if !field.IsExported() {
			if !value.IsZero() {
				return nil, false
			}
			continue
		}
		tag := field.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, options, _ := strings.Cut(tag, ",")
		if !gaCaptureValidJSONTag(name) {
			name = field.Name
		}
		if gaCaptureHasOption(options, "string") {
			return nil, false
		}
		if gaCaptureHasOption(options, "omitempty") && gaCaptureJSONEmpty(value) {
			continue
		}
		encoded, ok := gaCaptureValue(value, depth+1, budget)
		if !ok {
			return nil, false
		}
		out[name] = encoded
	}
	return out, true
}

func gaCaptureValidJSONTag(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		if strings.ContainsRune("!#$%&()*+-./:;<=>?@[]^_{|}~ ", r) {
			continue
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

func gaCaptureHasOption(options, want string) bool {
	for _, option := range strings.Split(options, ",") {
		if option == want {
			return true
		}
	}
	return false
}

func gaCaptureJSONEmpty(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Array, reflect.Map, reflect.Slice, reflect.String:
		return v.Len() == 0
	case reflect.Bool:
		return !v.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int() == 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return v.Uint() == 0
	case reflect.Float32, reflect.Float64:
		return v.Float() == 0
	case reflect.Interface, reflect.Pointer:
		return v.IsNil()
	}
	return false
}
`
