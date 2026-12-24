package ts

import (
	"reflect"
	"testing"
)

func TestPythonExportNamesListsFunctionsThenClasses(t *testing.T) {
	source := `"""Text helpers."""
from functools import lru_cache

@lru_cache
def cached(n: int) -> int:
    return n

async def fetch(url: str) -> str:
    return url

def helper() -> None:
    pass

def _private() -> None:
    pass

class Reader:
    def read(self):
        return "x"

class _Hidden:
    pass

class Writer:
    pass
`
	want := []string{"cached", "fetch", "helper", "Reader", "Writer"}
	if got := PythonExportNames("m.py", source); !reflect.DeepEqual(got, want) {
		t.Fatalf("PythonExportNames = %v, want %v", got, want)
	}
}

func TestPythonExportNamesHonorsLiteralAll(t *testing.T) {
	source := "__all__: list[str]\n" +
		"__all__: list[str] = [\n    r'a',  # first\n    \"_c\",\n]\n" +
		"def a() -> int:\n    return 1\n\n" +
		"def b() -> int:\n    return 2\n\n" +
		"def _c() -> int:\n    return 3\n\n" +
		"class Reader:\n    pass\n"
	want := []string{"a", "_c"}
	if got := PythonExportNames("m.py", source); !reflect.DeepEqual(got, want) {
		t.Fatalf("PythonExportNames = %v, want %v", got, want)
	}

	appended := "__all__ = ['a']\n__all__ += ['_c']\n" +
		"def a(): pass\ndef b(): pass\ndef _c(): pass\n"
	if got, want := PythonExportNames("m.py", appended), []string{"a", "_c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("appended __all__ = %v, want %v", got, want)
	}

	replaced := "__all__ = ['a']\n__all__ = ['b']\ndef a(): pass\ndef b(): pass\n"
	if got, want := PythonExportNames("m.py", replaced), []string{"b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("replaced __all__ = %v, want %v", got, want)
	}

	joined := "__all__ = ['keep' '_me']\ndef keep(): pass\ndef _me(): pass\n"
	if got, want := PythonExportNames("m.py", joined), []string{"keep", "_me"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("concatenated __all__ = %v, want %v", got, want)
	}
}

func TestPythonExportNamesFallsBackForComputedAll(t *testing.T) {
	defs := "\ndef a(): pass\ndef b(): pass\ndef _c(): pass\n"
	for _, source := range []string{
		"import other\n__all__ = ['a'] + other.__all__\n",
		"__all__ = sorted(['a'])\n",
		"__all__ = ['a']\n__all__.extend(['_c'])\n",
		"__all__ = [f'{1}']\n",
		"import sys\n__all__ = ['a']\nif sys.platform == 'win32':\n    __all__ += ['_c']\n",
		"__all__ = ['\\x61']\n",
		"__all__ = [b'a']\n",
	} {
		if got, want := PythonExportNames("m.py", source+defs), []string{"a", "b"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("source %q: names = %v, want %v", source, got, want)
		}
	}
}

func TestPythonExportNamesKeepsLiteralAllAcrossOtherModuleReads(t *testing.T) {
	source := "import other\n__all__ = ['a']\nnames = other.__all__\n\n" +
		"def __dir__():\n    return __all__\n\ndef a(): pass\ndef b(): pass\n"
	if got, want := PythonExportNames("m.py", source), []string{"a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("PythonExportNames = %v, want %v", got, want)
	}
}
