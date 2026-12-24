package batchcheck

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/recording"
)

// This file is the bounded planning half of upstream src/batch_check.rs for Go.
// Upstream parses the Rust port API, finds custom <Fn>Index implementations and
// groups every recorded case by the other parameters. Go ports expose no custom
// index today, so the Go slice uses a deliberately small convention:
//
//   - golang-anything.json may carry upstream's `batches` declarations
//     ({"function": "...", "param": "..."}); older manifests omit them.
//   - A batch declaration is a custom index only when the crate root package
//     defines a type named <Fn>Index with `Run([]any) []any`.
//   - The exported function takes one parameter. That parameter is the batch
//     item, so every supported run has a single group.
//   - Successful cases with one positional argument are checked. Cases that
//     raised, have special recording markers, or use another shape are left out
//     with a reason and count toward the same omission budget upstream uses.
//
// A declaration without a <Fn>Index type is an ordinary Go bridge/sweep batch
// and is skipped, keeping existing crates unchanged.

// BatchDecl is one upstream-shaped batch declaration in golang-anything.json.
type BatchDecl struct {
	Function string `json:"function"`
	Param    string `json:"param"`
}

// IndexedCase is one recorded case this bounded slice can check.
type IndexedCase struct {
	// Arg is the recorded value of the function's one parameter.
	Arg json.RawMessage
	// Expected is the recorded successful result.
	Expected json.RawMessage
}

// IndexPlan is one custom batch index ready to generate a test for.
type IndexPlan struct {
	Function    string
	Param       string
	Index       string
	ReportFile  string
	Recorded    int
	Permissions []int
	Cases       []IndexedCase
	LeftOut     int
	LeftOutWhy  map[string]int
}

// TestPlan converts the generation plan into the report validation plan.
func (p IndexPlan) TestPlan() TestPlan {
	return TestPlan{
		Function:    p.Function,
		Index:       p.Index,
		ReportFile:  p.ReportFile,
		Recorded:    p.Recorded,
		Permissions: append([]int(nil), p.Permissions...),
	}
}

type crateManifest struct {
	Exports []struct {
		Name string `json:"name"`
	} `json:"exports"`
	Batches []BatchDecl `json:"batches"`
}

type rootSource struct {
	pkgName string
	types   map[string]bool
	funcs   map[string]int // parameter count of plain functions
	methods map[string]map[string]*ast.FuncDecl
}

// Prepare reads the manifest, port and recording of a crate and returns one
// plan per custom batch index. No declared batch, or no <Fn>Index type for a
// declaration, yields an empty plan set.
func Prepare(crateDir string) ([]IndexPlan, error) {
	manifestPath := filepath.Join(crateDir, "golang-anything.json")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", manifestPath, err)
	}
	var manifest crateManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return nil, fmt.Errorf("golang-anything.json: %w", err)
	}
	if len(manifest.Batches) == 0 {
		return nil, nil
	}

	exports := make(map[string]bool, len(manifest.Exports))
	for _, export := range manifest.Exports {
		exports[export.Name] = true
	}
	root, err := parseRootSource(crateDir)
	if err != nil {
		return nil, err
	}
	custom := make([]BatchDecl, 0, len(manifest.Batches))
	seen := make(map[string]string, len(manifest.Batches))
	for _, batch := range manifest.Batches {
		function := strings.TrimSpace(batch.Function)
		param := strings.TrimSpace(batch.Param)
		if function == "" || param == "" || !root.types[indexTypeName(function)] {
			continue
		}
		if previous, ok := seen[function]; ok {
			return nil, fmt.Errorf("batch declaration for %s repeats the parameter %s (already %s)", function, param, previous)
		}
		seen[function] = param
		if !exports[function] {
			return nil, fmt.Errorf("batch %s: no export named %s (the manifest lists %s)", function, function, listedNames(manifestExportNames(manifest)))
		}
		count, exists := root.funcs[function]
		if !exists {
			return nil, fmt.Errorf("batch %s: port package has no function %s", function, function)
		}
		if count != 1 {
			return nil, fmt.Errorf("batch %s: function has %d parameters; the Go batch index slice checks one-parameter functions", function, count)
		}
		index := indexTypeName(function)
		if err := checkRunMethod(index, root.methods[index]); err != nil {
			return nil, err
		}
		custom = append(custom, BatchDecl{Function: function, Param: param})
	}
	if len(custom) == 0 {
		return nil, nil
	}

	cases, err := readRecordedCases(crateDir)
	if err != nil {
		return nil, err
	}
	known, err := recording.KnownDiffs(crateDir)
	if err != nil {
		return nil, err
	}
	plans := make([]IndexPlan, 0, len(custom))
	for i, batch := range custom {
		plan := IndexPlan{
			Function:   batch.Function,
			Param:      batch.Param,
			Index:      indexTypeName(batch.Function),
			ReportFile: fmt.Sprintf("%d_%s.json", i, snakeCase(batch.Function)),
			LeftOutWhy: map[string]int{},
		}
		for knownIndex, entry := range known {
			if function, _ := entry["fn"].(string); function == batch.Function {
				plan.Permissions = append(plan.Permissions, knownIndex)
			}
		}
		for _, recorded := range cases {
			if recorded.fn != batch.Function {
				continue
			}
			plan.Recorded++
			if recorded.why != "" {
				plan.LeftOut++
				plan.LeftOutWhy[recorded.why]++
				continue
			}
			plan.Cases = append(plan.Cases, IndexedCase{Arg: recorded.arg, Expected: recorded.expected})
		}
		plans = append(plans, plan)
	}
	return plans, nil
}

type recordedCase struct {
	fn       string
	arg      json.RawMessage
	expected json.RawMessage
	why      string
}

func readRecordedCases(crateDir string) ([]recordedCase, error) {
	path := filepath.Join(crateDir, "cases.jsonl")
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	var cases []recordedCase
	for i, line := range strings.Split(strings.TrimPrefix(string(raw), "\ufeff"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &fields); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, i+1, err)
		}
		var fn string
		if rawFn, ok := fields["fn"]; ok {
			if err := json.Unmarshal(rawFn, &fn); err != nil {
				return nil, fmt.Errorf("%s:%d: fn: %w", path, i+1, err)
			}
		}
		recorded := recordedCase{fn: fn}
		switch {
		case isPresentJSON(fields["error"]):
			recorded.why = "cases whose recorded call raised"
		case !isPresentJSON(fields["ok"]):
			recorded.why = "cases without a recorded ok result"
		default:
			recorded.expected = fields["ok"]
		}
		if recorded.why == "" {
			var args []json.RawMessage
			if rawArgs, ok := fields["args"]; !ok || json.Unmarshal(rawArgs, &args) != nil || len(args) != 1 {
				recorded.why = "cases whose arguments are not a single positional value"
			} else if isPresentJSON(fields["kwargs"]) {
				recorded.why = "cases whose arguments are not a single positional value"
			} else if hasRecordingMarker(args[0]) || hasRecordingMarker(recorded.expected) {
				recorded.why = "recorded values with special markers"
			} else {
				recorded.arg = args[0]
			}
		}
		cases = append(cases, recorded)
	}
	return cases, nil
}

func isPresentJSON(raw json.RawMessage) bool {
	text := strings.TrimSpace(string(raw))
	return text != "" && text != "null"
}

// hasRecordingMarker reports whether a value contains a Go bridge or upstream
// recording marker (an object key starting with '$'). The bounded slice leaves
// those cases out instead of guessing at their typed Go reconstruction.
func hasRecordingMarker(raw json.RawMessage) bool {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return true
	}
	var visit func(any) bool
	visit = func(v any) bool {
		switch item := v.(type) {
		case []any:
			for _, child := range item {
				if visit(child) {
					return true
				}
			}
		case map[string]any:
			for key, child := range item {
				if strings.HasPrefix(key, "$") || visit(child) {
					return true
				}
			}
		}
		return false
	}
	return visit(value)
}

func parseRootSource(crateDir string) (rootSource, error) {
	root := rootSource{
		types:   map[string]bool{},
		funcs:   map[string]int{},
		methods: map[string]map[string]*ast.FuncDecl{},
	}
	entries, err := os.ReadDir(crateDir)
	if err != nil {
		return root, err
	}
	fset := token.NewFileSet()
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		path := filepath.Join(crateDir, name)
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return root, fmt.Errorf("parsing %s: %w", path, err)
		}
		if root.pkgName == "" {
			root.pkgName = file.Name.Name
		}
		for _, decl := range file.Decls {
			switch decl := decl.(type) {
			case *ast.GenDecl:
				for _, spec := range decl.Specs {
					if typeSpec, ok := spec.(*ast.TypeSpec); ok {
						root.types[typeSpec.Name.Name] = true
					}
				}
			case *ast.FuncDecl:
				if decl.Recv == nil {
					root.funcs[decl.Name.Name] = fieldCount(decl.Type.Params)
					continue
				}
				receiver := receiverName(decl.Recv)
				if receiver == "" {
					continue
				}
				if root.methods[receiver] == nil {
					root.methods[receiver] = map[string]*ast.FuncDecl{}
				}
				root.methods[receiver][decl.Name.Name] = decl
			}
		}
	}
	return root, nil
}

func readModulePath(crateDir string) (string, error) {
	path := filepath.Join(crateDir, "go.mod")
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("reading %s (a custom batch index check needs the crate module): %w", path, err)
	}
	for _, line := range strings.Split(strings.TrimPrefix(string(raw), "\ufeff"), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "module" {
			module := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "module"))
			if unquoted, err := strconv.Unquote(module); err == nil {
				module = unquoted
			}
			if module != "" {
				return module, nil
			}
		}
	}
	return "", fmt.Errorf("%s has no module line", path)
}

func fieldCount(fields *ast.FieldList) int {
	if fields == nil {
		return 0
	}
	count := 0
	for _, field := range fields.List {
		if len(field.Names) == 0 {
			count++
			continue
		}
		count += len(field.Names)
	}
	return count
}

func receiverName(fields *ast.FieldList) string {
	if fields == nil || len(fields.List) == 0 {
		return ""
	}
	expr := fields.List[0].Type
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	if ident, ok := expr.(*ast.Ident); ok {
		return ident.Name
	}
	return ""
}

func checkRunMethod(index string, methods map[string]*ast.FuncDecl) error {
	run := methods["Run"]
	if run == nil {
		return fmt.Errorf("custom batch index %s: define Run([]any) []any", index)
	}
	if run.Type.TypeParams != nil && len(run.Type.TypeParams.List) > 0 {
		return fmt.Errorf("custom batch index %s: Run must not be generic", index)
	}
	if fieldCount(run.Type.Params) != 1 {
		return fmt.Errorf("custom batch index %s: Run must take exactly one []any parameter", index)
	}
	param := run.Type.Params.List[0]
	if len(param.Names) > 1 || !isAnySlice(param.Type) {
		return fmt.Errorf("custom batch index %s: Run must take one []any parameter", index)
	}
	if run.Type.Results == nil || fieldCount(run.Type.Results) != 1 {
		return fmt.Errorf("custom batch index %s: Run must return []any", index)
	}
	result := run.Type.Results.List[0]
	if len(result.Names) > 1 || !isAnySlice(result.Type) {
		return fmt.Errorf("custom batch index %s: Run must return []any", index)
	}
	return nil
}

func isAnySlice(expr ast.Expr) bool {
	array, ok := expr.(*ast.ArrayType)
	if !ok || array.Len != nil {
		return false
	}
	switch elem := array.Elt.(type) {
	case *ast.Ident:
		return elem.Name == "any"
	case *ast.InterfaceType:
		return elem.Methods == nil || len(elem.Methods.List) == 0
	}
	return false
}

// indexTypeName is upstream's custom index name: the PascalCase function name
// plus Index.
func indexTypeName(function string) string {
	name := pascal(function)
	return name + "Index"
}

func pascal(function string) string {
	var out strings.Builder
	upper := true
	for _, r := range function {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			if upper {
				r = []rune(strings.ToUpper(string(r)))[0]
				upper = false
			}
			out.WriteRune(r)
		} else {
			upper = true
		}
	}
	name := out.String()
	if name == "" {
		return "Fn"
	}
	if name[0] >= '0' && name[0] <= '9' {
		name = "_" + name
	}
	return name
}

func snakeCase(function string) string {
	var out strings.Builder
	runes := []rune(function)
	for i, r := range runes {
		if r >= 'A' && r <= 'Z' {
			if i > 0 && (runes[i-1] < 'A' || runes[i-1] > 'Z') {
				out.WriteByte('_')
			}
			r += 'a' - 'A'
		}
		out.WriteRune(r)
	}
	name := out.String()
	if name == "" {
		return "fn"
	}
	return name
}

func manifestExportNames(manifest crateManifest) []string {
	names := make([]string, 0, len(manifest.Exports))
	for _, export := range manifest.Exports {
		names = append(names, export.Name)
	}
	sort.Strings(names)
	return names
}

func listedNames(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}
