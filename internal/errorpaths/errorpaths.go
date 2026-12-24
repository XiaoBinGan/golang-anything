// Package errorpaths is the bounded Go port of upstream src/error_paths.rs.
//
// It answers three questions the gate asks about a port: which recorded calls failed (an error or
// a panic both count), whether a recorded failing case reaches an original error path, and whether
// the port panics in a function the original answers with an error. Raises adds a bounded,
// line-based port of upstream's multi-language throw/raise scanner; callers supply the source
// files and original export lines in memory.
package errorpaths

import (
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

// Infallible is the marker that excuses a panic in a port function: the original treats that
// state as impossible too. A bare marker excuses nothing; it needs a reason after it.
const Infallible = "INFALLIBLE:"

// ERROR_CASES_LISTED is how many raising functions the verdict names before "and N more".
const errorCasesListed = 3

// RaiseSite is one place where an export fails on purpose.
type RaiseSite struct {
	Export string
	File   string
	Line   int
	Text   string
}

// PanicSite is a panic in a port function that a failing export reaches.
type PanicSite struct {
	File     string
	Line     int
	What     string
	Function string
	// From is the export whose original error path reaches this function.
	From string
}

// SourceFile is one Go port file to scan for panics.
type SourceFile struct {
	Name string
	Src  []byte
}

// RecordedErrors names the functions with at least one recorded case that failed. An error case
// and a recorded panic are both failures: upstream's recorded_errors accepts either key.
func RecordedErrors(list []cases.Case) map[string]bool {
	out := map[string]bool{}
	for _, c := range list {
		if c.Err != "" || c.Panic != "" {
			out[c.Fn] = true
		}
	}
	return out
}

// FirstSites keeps the first raise site of each export, in the order the exports were given:
// upstream's raises() reports an export once, while raise_sites() lists every place.
func FirstSites(sites []RaiseSite) []RaiseSite {
	seen := map[string]bool{}
	out := make([]RaiseSite, 0, len(sites))
	for _, s := range sites {
		if seen[s.Export] {
			continue
		}
		seen[s.Export] = true
		out = append(out, s)
	}
	return out
}

// Unreached lists the raising exports for which no recorded failing case exists. raised is the
// one-site-per-export list FirstSites produces.
func Unreached(raised []RaiseSite, failed map[string]bool) []RaiseSite {
	var out []RaiseSite
	for _, r := range raised {
		if !failed[r.Export] {
			out = append(out, r)
		}
	}
	return out
}

// Verdict is upstream's "error cases" check: passed and the sentence a person reads. raised may
// list every site; only the first site of each export is counted, as upstream's raises() does.
func Verdict(raised []RaiseSite, failed map[string]bool) (bool, string) {
	first := FirstSites(raised)
	if len(first) == 0 {
		return true, "the original fails on purpose nowhere"
	}
	unreached := Unreached(first, failed)
	if len(unreached) > 0 {
		var b strings.Builder
		b.WriteString("no recorded case reaches these error paths: add inputs that fail (record --inputs)")
		for _, r := range unreached {
			b.WriteString("\n" + r.Export + " fails at " + r.File + ":" + strconv.Itoa(r.Line))
		}
		return false, b.String()
	}
	names := make([]string, 0, len(first))
	for _, r := range first {
		names = append(names, "`"+r.Export+"`")
	}
	named := listed(names)
	if len(first) == 1 {
		return true, "the 1 function that raises an error on purpose (" + named + ") has a recorded failing case"
	}
	return true, "each of the " + strconv.Itoa(len(first)) + " functions that raise an error on purpose (" + named + ") has a recorded failing case"
}

func listed(names []string) string {
	if len(names) > errorCasesListed {
		more := len(names) - errorCasesListed
		return strings.Join(names[:errorCasesListed], ", ") + " and " + strconv.Itoa(more) + " more"
	}
	if len(names) <= 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// PortPanics finds panic( calls in Go port functions that a failing export reaches directly or
// through calls between the port's own functions. A panic on a line, or under a comment directly
// above it, that carries `INFALLIBLE: <why>` is excused; a bare marker is not.
//
// Call propagation follows upstream's panic_sites: functions are joined by the calls they make,
// by name, which errs towards reporting rather than hiding a reachable panic.
func PortPanics(files []SourceFile, failing map[string]bool) []PanicSite {
	type panicAt struct {
		file string
		line int
	}
	type node struct {
		calls   map[string]bool
		aliases map[string]map[string]bool
		panics  []panicAt
	}
	nodes := map[string]*node{}
	aliases := map[string]string{}
	marked := map[string]map[int]bool{}
	for _, f := range files {
		// ParseComments keeps the INFALLIBLE markers; syntax errors still return the part parsed.
		fset := token.NewFileSet()
		parsed, _ := parser.ParseFile(fset, f.Name, f.Src, parser.ParseComments|parser.SkipObjectResolution)
		if parsed == nil {
			continue
		}
		marks := map[int]bool{}
		for _, group := range parsed.Comments {
			for _, comment := range group.List {
				if !reasoned(comment.Text) {
					continue
				}
				start := fset.Position(comment.Pos()).Line
				end := fset.Position(comment.End()).Line
				// A trailing comment excuses its own line; a standalone comment excuses the next line.
				marks[start] = true
				marks[end+1] = true
			}
		}
		marked[f.Name] = marks
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || fn.Name == nil {
				continue
			}
			name := fn.Name.Name
			n := nodes[name]
			if n == nil {
				n = &node{calls: map[string]bool{}, aliases: map[string]map[string]bool{}}
				nodes[name] = n
			}
			aliases[name] = name
			if fn.Recv != nil {
				if recv := receiverName(fn); recv != "" {
					aliases[recv+"."+name] = name
				}
			}
			ast.Inspect(fn.Body, func(x ast.Node) bool {
				call, ok := x.(*ast.CallExpr)
				if !ok {
					return true
				}
				switch fun := call.Fun.(type) {
				case *ast.Ident:
					n.calls[fun.Name] = true
					if fun.Name == "panic" {
						pos := fset.Position(call.Pos())
						n.panics = append(n.panics, panicAt{file: f.Name, line: pos.Line})
					}
				case *ast.SelectorExpr:
					if fun.Sel != nil {
						n.calls[fun.Sel.Name] = true
					}
				}
				// A function value passed to another call can be invoked there; treating the
				// argument as a call edge errs towards reporting, like the name-based calls.
				for _, arg := range call.Args {
					panicValueRefs(arg, func(name string) { n.calls[name] = true })
				}
				return true
			})
			// A local function value (`f := helper`, `var f = helper`) is followed when `f` is
			// called; the reference alone is not a call.
			addAlias := func(lhs, rhs ast.Expr) {
				local, ok := lhs.(*ast.Ident)
				if !ok || local == nil || local.Name == "_" {
					return
				}
				if target := panicDirectRef(rhs); target != "" {
					if n.aliases[local.Name] == nil {
						n.aliases[local.Name] = map[string]bool{}
					}
					n.aliases[local.Name][target] = true
				}
			}
			ast.Inspect(fn.Body, func(x ast.Node) bool {
				switch stmt := x.(type) {
				case *ast.AssignStmt:
					if len(stmt.Lhs) == len(stmt.Rhs) {
						for i := range stmt.Lhs {
							addAlias(stmt.Lhs[i], stmt.Rhs[i])
						}
					}
				case *ast.ValueSpec:
					if len(stmt.Names) == len(stmt.Values) {
						for i := range stmt.Names {
							addAlias(stmt.Names[i], stmt.Values[i])
						}
					}
				}
				return true
			})
		}
	}

	resolve := func(name string) (string, bool) {
		if canonical, ok := aliases[name]; ok {
			return canonical, true
		}
		return "", false
	}
	reached := map[string]string{}
	queue := make([]string, 0, len(failing))
	entries := make([]string, 0, len(failing))
	for name := range failing {
		entries = append(entries, name)
	}
	sort.Strings(entries)
	for _, entry := range entries {
		canonical, ok := resolve(entry)
		if !ok || reached[canonical] != "" {
			continue
		}
		reached[canonical] = entry
		queue = append(queue, canonical)
	}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		n := nodes[name]
		if n == nil {
			continue
		}
		// Resolve local function values first: a call to `f` where `f := helper` reaches
		// `helper`, while a reference that is never called adds no edge.
		pending := make([]string, 0, len(n.calls))
		for callee := range n.calls {
			pending = append(pending, callee)
		}
		seenCalls := map[string]bool{}
		leaf := map[string]bool{}
		for len(pending) > 0 {
			callee := pending[0]
			pending = pending[1:]
			if seenCalls[callee] {
				continue
			}
			seenCalls[callee] = true
			if targets, ok := n.aliases[callee]; ok {
				for target := range targets {
					pending = append(pending, target)
				}
				continue
			}
			leaf[callee] = true
		}
		resolved := make([]string, 0, len(leaf))
		for callee := range leaf {
			resolved = append(resolved, callee)
		}
		sort.Strings(resolved)
		for _, callee := range resolved {
			canonical, ok := resolve(callee)
			if !ok || reached[canonical] != "" {
				continue
			}
			reached[canonical] = reached[name]
			queue = append(queue, canonical)
		}
	}

	var out []PanicSite
	for name, from := range reached {
		n := nodes[name]
		if n == nil {
			continue
		}
		for _, at := range n.panics {
			if marked[at.file][at.line] {
				continue
			}
			out = append(out, PanicSite{File: at.file, Line: at.line, What: "panic(", Function: name, From: from})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}
		return out[i].Function < out[j].Function
	})
	return out
}

// reasoned reports whether one comment token carries `INFALLIBLE:` followed by a non-empty
// reason on the same line of that comment. A bare marker, or a reason on a later comment line,
// excuses nothing.
func reasoned(comment string) bool {
	for {
		at := strings.Index(comment, Infallible)
		if at < 0 {
			return false
		}
		rest := comment[at+len(Infallible):]
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			rest = rest[:nl]
		}
		rest = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "*/"))
		if rest != "" {
			return true
		}
		comment = comment[at+len(Infallible):]
	}
}

func receiverName(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return ""
	}
	expr := fn.Recv.List[0].Type
	for {
		switch t := expr.(type) {
		case *ast.StarExpr:
			expr = t.X
		case *ast.IndexExpr:
			expr = t.X
		case *ast.IndexListExpr:
			expr = t.X
		case *ast.Ident:
			return t.Name
		default:
			return ""
		}
	}
}

// panicDirectRef names the function a value expression directly refers to (`helper`,
// `pkg.Helper`, `(helper)`). Calls, literals and arithmetic have no direct reference.
func panicDirectRef(expr ast.Expr) string {
	for {
		paren, ok := expr.(*ast.ParenExpr)
		if !ok {
			break
		}
		expr = paren.X
	}
	switch e := expr.(type) {
	case *ast.Ident:
		if e != nil && e.Name != "_" {
			return e.Name
		}
	case *ast.SelectorExpr:
		if e != nil && e.Sel != nil {
			return e.Sel.Name
		}
	}
	return ""
}

// panicValueRefs collects function-name references inside a value passed to a call or stored
// in a container. Calling the value later may call them, so PortPanics adds them as edges.
func panicValueRefs(expr ast.Expr, add func(string)) {
	if expr == nil {
		return
	}
	switch e := expr.(type) {
	case *ast.Ident:
		if e.Name != "_" {
			add(e.Name)
		}
	case *ast.SelectorExpr:
		if e.Sel != nil {
			add(e.Sel.Name)
		}
	case *ast.ParenExpr:
		panicValueRefs(e.X, add)
	case *ast.UnaryExpr:
		panicValueRefs(e.X, add)
	case *ast.StarExpr:
		panicValueRefs(e.X, add)
	case *ast.CompositeLit:
		for _, elt := range e.Elts {
			panicValueRefs(elt, add)
		}
	case *ast.KeyValueExpr:
		panicValueRefs(e.Value, add)
	case *ast.BinaryExpr:
		panicValueRefs(e.X, add)
		panicValueRefs(e.Y, add)
	}
}
