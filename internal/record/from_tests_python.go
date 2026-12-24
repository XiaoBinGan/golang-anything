package record

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

// pythonCaptureHookFile is the sitecustomize.py installed under the per-run hook directory. The
// hook wraps the unit's module-level functions when their module loads; the source tree is never
// edited. A project's own sitecustomize.py is left alone because the hook directory comes first on
// PYTHONPATH, and is shadowed only for the duration of the test command.
const pythonCaptureHookFile = "sitecustomize.py"

// pythonCapturePlan is the instrumentation prepared for one Python test run.
type pythonCapturePlan struct {
	hook  string
	want  string
	names map[string]bool
}

// canonicalCapturePath returns the spelling Python puts in __file__: an absolute path with symlinks
// resolved. Falling back to the absolute path keeps a missing file diagnosable rather than fatal.
func canonicalCapturePath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return abs
}

// preparePythonCapture builds the sitecustomize.py that wraps the unit's exported module-level
// functions, and the file->function map it reads from the environment. Only the unit's module is
// mapped, so imports of other project modules and the standard library are untouched.
func preparePythonCapture(unit analyze.Unit, root, hookDir string) (*pythonCapturePlan, error) {
	plan := &pythonCapturePlan{names: map[string]bool{}}
	if len(unit.Files) == 0 {
		return plan, fmt.Errorf("Python capture needs a module with at least one source file")
	}
	modFile := ""
	for _, rel := range unit.Files {
		if filepath.Ext(rel) == ".py" {
			modFile = rel
			break
		}
	}
	if modFile == "" {
		return plan, fmt.Errorf("Python capture needs a .py module, got %s", unit.Files[0])
	}
	if err := os.MkdirAll(hookDir, 0o755); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(unit.Exports))
	seen := map[string]bool{}
	for _, ex := range unit.Exports {
		// Methods and empty names are not module-level attributes the recorder can call.
		if ex.Name == "" || ex.Method || seen[ex.Name] {
			continue
		}
		seen[ex.Name] = true
		names = append(names, ex.Name)
		plan.names[ex.Name] = true
	}
	sort.Strings(names)
	canonical, err := json.Marshal(map[string][]string{
		canonicalCapturePath(filepath.Join(root, modFile)): names,
	})
	if err != nil {
		return nil, err
	}
	hook := filepath.Join(hookDir, pythonCaptureHookFile)
	if err := os.WriteFile(hook, []byte(pythonCaptureHook()), 0o644); err != nil {
		return nil, err
	}
	plan.hook = hook
	plan.want = string(canonical)
	return plan, nil
}

// pythonCaptureHook fills the bounded hook template with the capture limits shared by every
// language, so Python, Go and the sampler agree on what "too much" means.
func pythonCaptureHook() string {
	replacer := strings.NewReplacer(
		"__MAX_SEEN__", fmt.Sprintf("%d", captureMaxSeenPerFunction),
		"__MAX_SEEN_BYTES__", fmt.Sprintf("%d", captureMaxSeenBytes),
		"__DEFAULT_CAP__", fmt.Sprintf("%d", defaultCaptureMaxBytes),
	)
	return replacer.Replace(goCaptureHookTemplatePython)
}

const goCaptureHookTemplatePython = `# golang-anything record --from-tests: wraps the unit's functions when their module loads.
# Only JSON-native values are captured: the recorder replays a captured line by calling the
# original with those values, so a value it cannot rebuild is left out rather than mis-recorded.
import atexit
import functools
import importlib.abc
import importlib.machinery
import inspect
import json
import math
import os
import sys
import threading

_OUT = os.environ.get("GOLANG_ANYTHING_CAPTURE")
_WANT = json.loads(os.environ.get("GOLANG_ANYTHING_CAPTURE_FUNCS") or "{}")
_MAX_SEEN = __MAX_SEEN__
_MAX_SEEN_BYTES = __MAX_SEEN_BYTES__
try:
    _CAP = int(os.environ.get("GOLANG_ANYTHING_CAPTURE_MAX_BYTES") or __DEFAULT_CAP__)
    if _CAP <= 0:
        _CAP = __DEFAULT_CAP__
except ValueError:
    _CAP = __DEFAULT_CAP__
_LOCK = threading.Lock()
_SEEN = {}
_FH = None
_PID = None
_SEEN_BYTES = 0
_CAPPED = False
_BUSY = threading.local()
_realpath = os.path.realpath


def _close():
    global _FH
    with _LOCK:
        if _FH is not None:
            try:
                _FH.flush()
                _FH.close()
            except Exception:
                pass
            _FH = None


atexit.register(_close)


_SELF = {_realpath(__file__)} | {_realpath(p) for p in _WANT}


def _from():
    frm = {"source": "tests"}
    try:
        current = os.environ.get("PYTEST_CURRENT_TEST")
        if current:
            frm["test"] = current.rsplit(" (", 1)[0]
        cwd = os.getcwd()
        fallback = None
        f = sys._getframe(1)
        while f is not None:
            path = f.f_code.co_filename
            if path.startswith("<") or "site-packages" in path or _realpath(path) in _SELF:
                f = f.f_back
                continue
            rel = os.path.relpath(path, cwd) if os.path.isabs(path) else path
            base = os.path.basename(path)
            if base.startswith("test") or base.endswith("_test.py") or "tests" in rel.split(os.sep)[:-1]:
                frm["file"], frm["line"] = rel, f.f_lineno
                if "test" not in frm and f.f_code.co_name.startswith("test"):
                    frm["test"] = getattr(f.f_code, "co_qualname", f.f_code.co_name)
                return frm
            if fallback is None:
                fallback = (rel, f.f_lineno)
            f = f.f_back
        if fallback is not None:
            frm["file"], frm["line"] = fallback
    except Exception:
        pass
    return frm


def _record_line(name, key, case):
    global _FH, _PID, _SEEN_BYTES, _CAPPED
    with _LOCK:
        if _CAPPED or not _OUT:
            return
        pid = os.getpid()
        if _PID != pid:
            if _FH is not None:
                try:
                    _FH.close()
                except Exception:
                    pass
                _FH = None
            _PID = pid
        seen = _SEEN.get(name)
        if seen is None:
            seen = set()
            _SEEN[name] = seen
        if key in seen:
            return
        line = json.dumps({**case, "from": _from()}, ensure_ascii=False, allow_nan=False)
        nbytes = len(line.encode("utf-8")) + 1
        if len(seen) < _MAX_SEEN and _SEEN_BYTES < _MAX_SEEN_BYTES:
            seen.add(key)
            _SEEN_BYTES += nbytes
        if _FH is None:
            _FH = open(_OUT, "a", encoding="utf-8", newline="\n", buffering=1)
        if os.fstat(_FH.fileno()).st_size + nbytes > _CAP:
            _CAPPED = True
            _FH.write('{"__ga_capped":true}\n')
            return
        _FH.write(line + "\n")


def _enc(value, depth=0):
    if depth > 64:
        raise ValueError("value nested too deeply")
    if value is None or isinstance(value, (bool, str)):
        return value
    if isinstance(value, int):
        return value
    if isinstance(value, float):
        if not math.isfinite(value):
            raise ValueError("non-finite float")
        return value
    if isinstance(value, (list, tuple)):
        return [_enc(v, depth + 1) for v in value]
    if isinstance(value, dict):
        out = {}
        for k, v in value.items():
            if not isinstance(k, str):
                raise ValueError("non-string dict key")
            out[k] = _enc(v, depth + 1)
        return out
    raise ValueError("value is not JSON-native")


def _wrap(name, orig):
    if getattr(orig, "_ga_capture_wrapped", False):
        return orig
    try:
        sig = inspect.signature(orig)
    except (TypeError, ValueError):
        return orig

    @functools.wraps(orig)
    def wrapped(*args, **kwargs):
        if not _CAPPED and not getattr(_BUSY, "on", False):
            _BUSY.on = True
            try:
                bound = sig.bind(*args, **kwargs)
                # The recorder replays args as positional values. bind() fills bound.args for a
                # leading run of positional arguments, whether they were spelled positionally or as
                # keywords. Any remaining keyword arguments (a gap such as f(b=1), keyword-only
                # arguments, or **kwargs) stay in bound.kwargs, and the call is left out rather than
                # replayed as a different case.
                if not bound.kwargs:
                    case = {"fn": name, "args": _enc(list(bound.args))}
                    key = json.dumps(case, ensure_ascii=False, allow_nan=False)
                    _record_line(name, key, case)
            except Exception:
                pass
            finally:
                _BUSY.on = False
        return orig(*args, **kwargs)

    wrapped._ga_capture_wrapped = True
    return wrapped


class _Loader(importlib.abc.Loader):
    def __init__(self, inner, names):
        self.inner = inner
        self.names = names

    def create_module(self, spec):
        return self.inner.create_module(spec)

    def exec_module(self, module):
        self.inner.exec_module(module)
        _wrap_module(module, self.names)


def _wrap_module(module, names):
    for name in names:
        try:
            orig = getattr(module, name, None)
            if callable(orig):
                setattr(module, name, _wrap(name, orig))
        except Exception:
            pass


class _Finder(importlib.abc.MetaPathFinder):
    def find_spec(self, fullname, path, target=None):
        spec = importlib.machinery.PathFinder.find_spec(fullname, path)
        if spec is None or spec.origin is None or spec.loader is None:
            return None
        names = _WANT.get(_realpath(spec.origin))
        if not names:
            return None
        spec.loader = _Loader(spec.loader, names)
        return spec


if _OUT and _WANT:
    sys.meta_path.insert(0, _Finder())
    # The finder sees only imports from now on: a unit already loaded, by the hook's own imports
    # or before the hook ran, is wrapped where it is.
    _loaded = []
    for _module in list(sys.modules.values()):
        try:
            _origin = object.__getattribute__(_module, "__dict__").get("__file__")
            _names = _WANT.get(_realpath(_origin)) if isinstance(_origin, str) else None
        except Exception:
            continue
        if _names:
            _loaded.append((_module, _names))
    for _module, _names in _loaded:
        _wrap_module(_module, _names)
`
