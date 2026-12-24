package analyze

import (
	"reflect"
	"strings"
	"testing"
)

func TestCompiledByDetectsNumbaCythonAndJax(t *testing.T) {
	cases := []struct {
		decorator string
		want      string
		ok        bool
	}{
		{"@njit", "numba", true},
		{"@numba.jit(nopython=True, cache=True)", "numba", true},
		{"@nb.vectorize(['f8(f8)'])", "numba", true},
		{"@cuda.jit", "numba", true},
		{"@numba.cuda.jit", "numba", true},
		{"@numba.guvectorize", "numba", true},
		{"@numba.cfunc", "numba", true},
		{"@numba.stencil", "numba", true},
		{"@numba.generated_jit", "numba", true},
		{"@cython.cfunc", "Cython", true},
		{"@cython.boundscheck(False)", "Cython", true},
		{"@jax.jit", "JAX", true},
		{"@jax.experimental.jit", "JAX", true},
		{"@functools.lru_cache", "", false},
		{"@app.jit_route", "", false},
		{"@jax.jit_route", "", false},
		{"@cython", "", false},
		{"", "", false},
	}
	for _, c := range cases {
		got, ok := CompiledBy(c.decorator)
		if got != c.want || ok != c.ok {
			t.Errorf("CompiledBy(%q) = %q, %v; want %q, %v", c.decorator, got, ok, c.want, c.ok)
		}
	}
}

func TestPythonCompiledFindsDecoratedDefinitions(t *testing.T) {
	src := "import numba\n\n@numba.njit(\n    cache=True,\n)\ndef step(x, dt):\n    return x + dt\n\n@staticmethod\ndef plain():\n    pass\n\n@property\n@njit\ndef energy(s):\n    return s\n"
	got := PythonCompiled(src)
	want := []CompiledFunction{
		{Name: "step", Line: 6, By: "numba"},
		{Name: "energy", Line: 15, By: "numba"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("PythonCompiled = %+v, want %+v", got, want)
	}

	// Decorators that are not compilers are cleared by the next ordinary line;
	// they must not attach to a later function.
	src = "import numba\n\n@functools.lru_cache\ndef cached():\n    return 1\n\n@numba.njit\ndef compiled():\n    return 2\n"
	got = PythonCompiled(src)
	want = []CompiledFunction{{Name: "compiled", Line: 8, By: "numba"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("non-compiler decorator leaked: %+v", got)
	}
}

func TestPythonCompiledHandlesCRLFAndAsyncDefinitions(t *testing.T) {
	src := "@numba.njit\r\nasync def later(\r\n    x,\r\n):\r\n    return x\r\n"
	got := PythonCompiled(src)
	want := []CompiledFunction{{Name: "later", Line: 2, By: "numba"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("PythonCompiled CRLF = %+v, want %+v", got, want)
	}
}

func TestAlreadyCompiledRiskUsesCatalogWeight(t *testing.T) {
	unit := Unit{}
	addAlreadyCompiledRisks(&unit, "steps.py", "@numba.njit\ndef step(x):\n    return x\n")
	if len(unit.Risks) != 1 || unit.Risks[0].Kind != "already-compiled" || unit.Risks[0].Weight != 3 {
		t.Fatalf("compiled risk = %+v", unit.Risks)
	}
	if len(unit.Risks[0].Lines) != 1 || !strings.Contains(unit.Risks[0].Lines[0], "steps.py:2 numba compiles `step`") {
		t.Fatalf("compiled risk lines = %+v", unit.Risks[0].Lines)
	}
}
