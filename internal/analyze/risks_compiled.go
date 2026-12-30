package analyze

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// CompiledFunction is one Python function a decorator compiles to machine code.
type CompiledFunction struct {
	Name string
	Line int
	By   string
}

// CompiledBy ports upstream risks::compiled_by. It names the compiler behind an
// already-compiled Python decorator, and reports false for ordinary decorators.
func CompiledBy(decorator string) (string, bool) {
	d := strings.TrimLeft(strings.TrimSpace(decorator), "@")
	name := d
	if i := strings.IndexByte(name, '('); i >= 0 {
		name = name[:i]
	}
	name = strings.TrimSpace(name)
	if strings.HasPrefix(name, "cython.") {
		return "Cython", true
	}
	module, last := "", name
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		module, last = name[:i], name[i+1:]
	}
	if module == "jax" || strings.HasPrefix(module, "jax.") {
		if last == "jit" {
			return "JAX", true
		}
		return "", false
	}
	numbaModule := module == "" || module == "numba" || module == "nb" || module == "cuda" || module == "numba.cuda"
	switch last {
	case "jit", "njit", "vectorize", "guvectorize", "cfunc", "stencil", "generated_jit":
		if numbaModule {
			return "numba", true
		}
	}
	return "", false
}

// PythonCompiled ports upstream risks::python_compiled: it returns the Python
// functions a decorator compiles, in source order, with the line of each def.
func PythonCompiled(source string) []CompiledFunction {
	var out []CompiledFunction
	pending, hasPending := "", false
	depth := 0
	lines := strings.Split(strings.ReplaceAll(source, "\r\n", "\n"), "\n")
	for i, line := range lines {
		t := strings.TrimLeftFunc(line, unicode.IsSpace)
		if depth > 0 {
			depth += parenBalance(t)
			continue
		}
		if strings.HasPrefix(t, "@") {
			if !hasPending {
				if by, ok := CompiledBy(t[1:]); ok {
					pending, hasPending = by, true
				}
			}
			depth = parenBalance(t)
			if depth < 0 {
				depth = 0
			}
			continue
		}
		switch {
		case strings.HasPrefix(t, "def "):
			if hasPending {
				name := t[len("def "):]
				if end := strings.IndexAny(name, "(:"); end >= 0 {
					name = name[:end]
				}
				out = append(out, CompiledFunction{Name: strings.TrimSpace(name), Line: i + 1, By: pending})
				pending, hasPending = "", false
			}
		case strings.HasPrefix(t, "async def "):
			if hasPending {
				name := t[len("async def "):]
				if end := strings.IndexAny(name, "(:"); end >= 0 {
					name = name[:end]
				}
				out = append(out, CompiledFunction{Name: strings.TrimSpace(name), Line: i + 1, By: pending})
				pending, hasPending = "", false
			}
		case strings.TrimSpace(t) != "" && !strings.HasPrefix(t, "#"):
			pending, hasPending = "", false
		}
	}
	return out
}

func parenBalance(line string) int {
	balance := 0
	for _, r := range line {
		switch r {
		case '(':
			balance++
		case ')':
			balance--
		}
	}
	return balance
}

// addAlreadyCompiledRisks records the Python decorators that turn a function into
// compiled machine code, using the risk catalog's already-compiled weight.
func addAlreadyCompiledRisks(unit *Unit, rel, source string) {
	compiled := PythonCompiled(source)
	if len(compiled) == 0 {
		return
	}
	lines := make([]string, 0, len(compiled))
	for _, fn := range compiled {
		lines = append(lines, fmt.Sprintf("%s:%d %s compiles `%s` to machine code", rel, fn.Line, fn.By, fn.Name))
	}
	weight, ok := riskWeights()["already-compiled"]
	if !ok {
		weight = 3
	}
	unit.Risks = append(unit.Risks, Risk{Kind: "already-compiled", Weight: weight, Lines: lines})
	sort.Slice(unit.Risks, func(i, j int) bool { return unit.Risks[i].Kind < unit.Risks[j].Kind })
}
