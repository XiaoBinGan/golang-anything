package fuzz

// pythonOriginal answers a calls file on the original Python unit: the same job fuzz-original.mjs does for
// node, so a Python crate can be fuzzed with fresh inputs instead of only replayed.
//
//	python3 fuzz-original.py <unit.py> <calls.jsonl> <out.jsonl>
//
// Cases carry wire markers for what JSON cannot hold; they are decoded before the call, and the answer is
// marked the same way, because diff compares the two sides through those markers.
const pythonOriginal = `import importlib.util, json, math, sys

unit_path, calls_path, out_path = sys.argv[1], sys.argv[2], sys.argv[3]

spec = importlib.util.spec_from_file_location('fuzz_unit', unit_path)
mod = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mod)

def decode(v):
    if isinstance(v, dict):
        if '$number' in v:
            n = v['$number']
            if n == 'NaN':
                return float('nan')
            if n == 'Infinity':
                return float('inf')
            if n == '-Infinity':
                return float('-inf')
            if n == '-0':
                return -0.0
        if '$bigint' in v:
            return int(v['$bigint'])
        if '$undefined' in v:
            return None
        if '$utf16' in v:
            return ''.join(chr(c) for c in v['$utf16'])
        return {k: decode(x) for k, x in v.items()}
    if isinstance(v, list):
        return [decode(x) for x in v]
    return v

def mark(v):
    if v is None:
        return None
    if isinstance(v, bool):
        return v
    if isinstance(v, float):
        if math.isnan(v):
            return {'$number': 'NaN'}
        if math.isinf(v):
            return {'$number': 'Infinity' if v > 0 else '-Infinity'}
        if v == 0 and math.copysign(1, v) < 0:
            return {'$number': '-0'}
        if v == int(v) and abs(v) < 2 ** 53:
            return int(v)
        return v
    if isinstance(v, int):
        if abs(v) >= 2 ** 53:
            return {'$bigint': str(v)}
        return v
    if isinstance(v, (list, tuple)):
        return [mark(x) for x in v]
    if isinstance(v, dict):
        return {k: mark(x) for k, x in v.items()}
    if isinstance(v, (bytes, bytearray)):
        return list(v)
    if isinstance(v, str):
        return v
    return {'$repr': repr(v)}

def resolve(path):
    target = mod
    for part in path.split('.'):
        target = getattr(target, part)
    return target

case_index = 0
with open(calls_path) as src, open(out_path, 'w') as out:
    for line in src:
        line = line.strip()
        if not line:
            continue
        c = json.loads(line)
        name = c.get('fn')
        path = c.get('path') or name
        raw_args = c.get('args') or []
        args = decode(raw_args)
        answer = {'fn': name, 'args': raw_args}
        if PIN_CASE:
            PIN_CASE(case_index)
        case_index += 1
        try:
            answer['ok'] = mark(resolve(path)(*args))
        except Exception as exc:
            answer['error'] = type(exc).__name__ + ': ' + str(exc)
        out.write(json.dumps(answer) + '\n')
`
