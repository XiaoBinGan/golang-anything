package profile

// pythonProfiler runs a script or module under cProfile and writes both pstats rows and the call
// graph as JSON. The rows carry self and inclusive time plus callers; the graph lets the reader
// prove which hot callers contain a hot function, rather than guessing from a sampled stack.
const pythonProfiler = `import cProfile, importlib.machinery, io, json, os, pstats, runpy, sys, sysconfig

out_path = os.path.abspath(sys.argv[1])
args = sys.argv[2:]
if not args or (args[0] == '-m' and len(args) < 2):
    sys.exit(2)

stdlib = os.path.normcase(os.path.realpath(sysconfig.get_paths()["stdlib"]))
def in_stdlib(file):
    if file[:1] in ("", "<", "~"):
        return False
    if not os.path.isabs(file):
        file = os.path.join(os.getcwd(), file)
    real = os.path.normcase(os.path.realpath(file))
    try:
        if os.path.commonpath([real, stdlib]) != stdlib:
            return False
    except ValueError:
        return False
    rel = os.path.relpath(real, stdlib).split(os.sep)
    return "site-packages" not in rel and "dist-packages" not in rel

def write_profile(prof):
    stats = pstats.Stats(prof).stats
    rows = []
    for (file, line, func), (cc, nc, tt, ct, callers) in stats.items():
        rows.append({
            'file': file, 'line': line, 'function': func, 'calls': nc,
            'self_s': tt, 'total_s': ct, 'stdlib': in_stdlib(file),
            'callers': [
                {'file': f, 'line': l, 'function': n, 'calls': c[1], 'total_s': c[3]}
                for (f, l, n), c in callers.items()
            ],
        })
    ids, nodes, edges = {}, [], []
    def node(code):
        key = code if isinstance(code, str) else id(code)
        if key not in ids:
            ids[key] = len(nodes)
            if isinstance(code, str):
                nodes.append({'file': '~', 'line': 0, 'function': code, 'calls': 0})
            else:
                nodes.append({'file': code.co_filename, 'line': code.co_firstlineno,
                              'function': code.co_name, 'calls': 0})
        return ids[key]
    entries = prof.getstats()
    for entry in entries:
        nodes[node(entry.code)]['calls'] += entry.callcount
    for entry in entries:
        for callee in entry.calls or ():
            edges.append([node(entry.code), node(callee.code), callee.callcount])
    with open(out_path, 'w') as f:
        json.dump({
            'rows': rows,
            'graph': {'nodes': nodes, 'edges': edges, 'greenlet': 'greenlet' in sys.modules},
        }, f)

prof = cProfile.Profile()
code = 0
started = False
try:
    if args[0] == '-m':
        launch_dir = os.getcwd()
        if sys.path:
            sys.path[0] = launch_dir
        else:
            sys.path.insert(0, launch_dir)
        sys.argv = args[1:]
        started = True
        prof.runcall(runpy.run_module, args[1], run_name='__main__', alter_sys=True)
    else:
        script = args[0]
        prog_dir = os.path.dirname(os.path.abspath(script))
        if sys.path:
            sys.path[0] = prog_dir
        else:
            sys.path.insert(0, prog_dir)
        sys.argv = args
        with io.open_code(script) as fp:
            compiled = compile(fp.read(), script, 'exec')
        spec = importlib.machinery.ModuleSpec(name='__main__', loader=None, origin=script)
        globs = {
            '__spec__': spec, '__file__': spec.origin, '__name__': spec.name,
            '__package__': None, '__cached__': None,
        }
        started = True
        prof.runctx(compiled, globs, None)
except SystemExit as e:
    if isinstance(e.code, int):
        code = e.code
    elif e.code is not None:
        print(e.code, file=sys.stderr)
        code = 1
finally:
    if started:
        write_profile(prof)
sys.exit(code)
`
