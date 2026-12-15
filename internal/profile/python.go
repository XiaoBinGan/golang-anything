package profile

// pythonProfiler runs a script under cProfile and writes its per-function stats as JSON. The V8 profile
// format is not Python's, so the wrapper is the bridge between them.
const pythonProfiler = `import cProfile, pstats, sys, json, runpy, os

out_path = sys.argv[1]
script = sys.argv[2]
sys.argv = sys.argv[2:]
# python script.py puts the script's directory on sys.path; run_path does not.
sys.path.insert(0, os.path.dirname(os.path.abspath(script)))

code = 0
prof = cProfile.Profile()
prof.enable()
try:
    runpy.run_path(script, run_name='__main__')
except SystemExit as e:
    if isinstance(e.code, int):
        code = e.code
    elif e.code is not None:
        print(e.code, file=sys.stderr)
        code = 1
finally:
    prof.disable()
    stats = pstats.Stats(prof)
    rows = []
    for (file, line, func), (cc, nc, tt, ct, callers) in stats.stats.items():
        rows.append({'file': file, 'line': line, 'function': func, 'calls': nc, 'self_s': tt})
    with open(out_path, 'w') as f:
        json.dump(rows, f)
sys.exit(code)
`
