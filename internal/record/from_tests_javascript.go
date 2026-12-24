package record

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// jsCaptureHookFile and jsCaptureLoaderFile are the preload hook and the asynchronous loader it
// registers. The loader rewrites each target module's source in memory for the duration of the test
// command; the module on disk is never touched.
const (
	jsCaptureHookFile   = "golang_anything_capture.mjs"
	jsCaptureLoaderFile = "golang_anything_capture_loader.mjs"
)

// jsCapturePlan is the instrumentation prepared for one TypeScript/JavaScript test run.
type jsCapturePlan struct {
	hook    string
	loader  string
	want    string
	names   map[string]bool
	skipped []string
}

func isJSFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs":
		return true
	}
	return false
}

// prepareJSCapture maps each exported function declaration to its local binding and writes the two
// Node files that wrap it when the test imports the module. An export whose local is a const arrow
// or a re-export stays in the original; it is reported rather than silently dropped.
func prepareJSCapture(unit analyze.Unit, root, hookDir string) (*jsCapturePlan, error) {
	plan := &jsCapturePlan{names: map[string]bool{}}
	if len(unit.Files) == 0 {
		return plan, fmt.Errorf("TypeScript/JavaScript capture needs at least one module file")
	}
	if err := os.MkdirAll(hookDir, 0o755); err != nil {
		return nil, err
	}
	unitNames := map[string]string{}
	for _, ex := range unit.Exports {
		if ex.Name == "" {
			continue
		}
		if _, exists := unitNames[ex.Name]; !exists {
			unitNames[ex.Name] = unit.Files[0]
		}
	}
	targets := map[string][][2]string{}
	wrapped := map[string]bool{}
	for _, rel := range unit.Files {
		if !isJSFile(rel) {
			continue
		}
		path := filepath.Join(root, filepath.FromSlash(rel))
		src, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("reading TypeScript/JavaScript source %s: %w", rel, err)
		}
		localFns := jsTopLevelFunctionDeclarations(src)
		seen := map[string]bool{}
		var wraps [][2]string
		for _, pair := range ts.ExportLocals(filepath.ToSlash(rel), string(src)) {
			exportName, local := pair[0], pair[1]
			if _, exported := unitNames[exportName]; !exported || !localFns[local] || !isJSBindingName(local) {
				continue
			}
			key := exportName + "\x00" + local
			if seen[key] {
				continue
			}
			seen[key] = true
			wraps = append(wraps, [2]string{exportName, local})
			wrapped[exportName] = true
			plan.names[exportName] = true
		}
		if len(wraps) > 0 {
			sort.Slice(wraps, func(i, j int) bool {
				if wraps[i][0] == wraps[j][0] {
					return wraps[i][1] < wraps[j][1]
				}
				return wraps[i][0] < wraps[j][0]
			})
			targets[canonicalCapturePath(path)] = wraps
		}
	}
	skipSeen := map[string]bool{}
	for _, ex := range unit.Exports {
		if ex.Name == "" || wrapped[ex.Name] || skipSeen[ex.Name] {
			continue
		}
		skipSeen[ex.Name] = true
		plan.skipped = append(plan.skipped, fmt.Sprintf(
			"%s (%s): not a function declaration, so its binding cannot be wrapped", ex.Name, unitNames[ex.Name]))
	}
	rawWant, err := json.Marshal(map[string]any{"files": targets})
	if err != nil {
		return nil, err
	}
	plan.want = string(rawWant)
	replacer := strings.NewReplacer(
		"__MAX_SEEN__", fmt.Sprintf("%d", captureMaxSeenPerFunction),
		"__MAX_SEEN_BYTES__", fmt.Sprintf("%d", captureMaxSeenBytes),
		"__DEFAULT_CAP__", fmt.Sprintf("%d", defaultCaptureMaxBytes),
	)
	plan.hook = filepath.Join(hookDir, jsCaptureHookFile)
	if err := os.WriteFile(plan.hook, []byte(replacer.Replace(jsCaptureHookTemplate)), 0o644); err != nil {
		return nil, err
	}
	plan.loader = filepath.Join(hookDir, jsCaptureLoaderFile)
	if err := os.WriteFile(plan.loader, []byte(jsCaptureLoaderTemplate), 0o644); err != nil {
		return nil, err
	}
	return plan, nil
}

func isJSBindingName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if i == 0 {
			if !isJSIdentStart(c) {
				return false
			}
		} else if !isJSIdentPart(c) {
			return false
		}
	}
	return true
}

func isJSIdentStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

func isJSIdentPart(c byte) bool {
	return isJSIdentStart(c) || (c >= '0' && c <= '9')
}

type jsToken struct {
	text string
}

// jsTopLevelFunctionDeclarations returns the names of function declarations at brace depth zero.
// It avoids the obvious false positives — strings, comments, template literals, regular
// expressions, and function expressions after `=` — so only a declaration the loader can reassign
// becomes a capture target. `export function f`, `async function f`, `export default function f`
// and `function* f` are included.
func jsTopLevelFunctionDeclarations(src []byte) map[string]bool {
	tokens := jsTokens(src)
	out := map[string]bool{}
	depth := 0
	for i, tok := range tokens {
		switch tok.text {
		case "{":
			depth++
			continue
		case "}":
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth != 0 || tok.text != "function" {
			continue
		}
		prev := ""
		if i > 0 {
			prev = tokens[i-1].text
		}
		switch prev {
		case "", ";", "}", "export", "default", "async":
		default:
			continue
		}
		j := i + 1
		if j < len(tokens) && tokens[j].text == "*" {
			j++
		}
		if j < len(tokens) && isJSBindingName(tokens[j].text) {
			out[tokens[j].text] = true
		}
	}
	return out
}

func jsTokens(src []byte) []jsToken {
	var tokens []jsToken
	regexAllowed := func() bool {
		if len(tokens) == 0 {
			return true
		}
		switch tokens[len(tokens)-1].text {
		case "", "(", "[", "{", ",", ";", ":", "=", "!", "?", "&", "|", "+", "-", "*", "%", "~", "<", ">",
			"return", "case", "throw", "else", "do", "in", "of", "typeof", "instanceof", "void", "delete", "new", "yield", "await":
			return true
		}
		return false
	}
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\v' || c == '\f':
			i++
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			i += 2
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			i += 2
			for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			if i+1 < len(src) {
				i += 2
			} else {
				i = len(src)
			}
		case c == '\'' || c == '"' || c == '`':
			quote := c
			i++
			for i < len(src) {
				if src[i] == '\\' {
					i += 2
					continue
				}
				if src[i] == quote {
					i++
					break
				}
				if quote != '`' && (src[i] == '\n' || src[i] == '\r') {
					break
				}
				i++
			}
		case c == '/' && regexAllowed():
			i++
			class := false
			for i < len(src) {
				if src[i] == '\\' {
					i += 2
					continue
				}
				if src[i] == '[' {
					class = true
				} else if src[i] == ']' {
					class = false
				} else if src[i] == '/' && !class {
					i++
					break
				}
				if src[i] == '\n' || src[i] == '\r' {
					break
				}
				i++
			}
			for i < len(src) && isJSIdentPart(src[i]) {
				i++
			}
		case isJSIdentStart(c):
			start := i
			i++
			for i < len(src) && isJSIdentPart(src[i]) {
				i++
			}
			tokens = append(tokens, jsToken{text: string(src[start:i])})
		case c >= '0' && c <= '9':
			start := i
			i++
			for i < len(src) && (isJSIdentPart(src[i]) || src[i] == '.') {
				i++
			}
			tokens = append(tokens, jsToken{text: string(src[start:i])})
		default:
			tokens = append(tokens, jsToken{text: string(c)})
			i++
		}
	}
	return tokens
}

const jsCaptureHookTemplate = `// golang-anything record --from-tests: wraps the unit's exported functions when it is loaded.
// The loader rewrites the module in memory; no source file is edited.
import { fileURLToPath } from 'node:url'
import * as nodeModule from 'node:module'
import fs from 'node:fs'
import path from 'node:path'
import { createCaptureHooks } from './golang_anything_capture_loader.mjs'

const OUT = process.env.GOLANG_ANYTHING_CAPTURE || ''
const RAW_WANT = process.env.GOLANG_ANYTHING_CAPTURE_FUNCS || '{}'
let WANT = {}
try { WANT = JSON.parse(RAW_WANT) } catch {}
const FILES = WANT && WANT.files && typeof WANT.files === 'object' ? WANT.files : {}
const MAX_SEEN = __MAX_SEEN__
const MAX_SEEN_BYTES = __MAX_SEEN_BYTES__
let CAP = Number(process.env.GOLANG_ANYTHING_CAPTURE_MAX_BYTES)
if (!Number.isFinite(CAP) || CAP <= 0) CAP = __DEFAULT_CAP__
const SELF = (() => { try { return fs.realpathSync(fileURLToPath(import.meta.url)) } catch { return fileURLToPath(import.meta.url) } })()
const KEY = Symbol.for('golang-anything.capture')
const WRAPPED = Symbol.for('golang-anything.capture.wrapped')

let state = globalThis[KEY]
if (!state || state.out !== OUT) {
  state = { out: OUT, fd: null, cap: CAP, capped: false, seen: new Map(), seenBytes: 0, busy: false, exitHooked: false }
  globalThis[KEY] = state
}
if (state.fd === null && OUT) {
  try { state.fd = fs.openSync(OUT, 'a') } catch {}
}
if (OUT && !state.exitHooked) {
  state.exitHooked = true
  process.once('exit', () => {
    if (state.fd !== null) {
      try { fs.closeSync(state.fd) } catch {}
      state.fd = null
    }
  })
}

// Only values JSON can carry without changing their meaning are recorded. The recorder replays a
// captured line with JSON.parse, so NaN, -0, bigint, undefined, cycles, class instances and
// non-JSON-native objects are left out rather than replayed as different values.
function safe(value, depth = 0) {
  if (depth > 64) throw new Error('value nested too deeply')
  if (value === null || typeof value === 'boolean') return value
  if (typeof value === 'string') {
    if (typeof value.isWellFormed === 'function' && !value.isWellFormed()) throw new Error('ill-formed string')
    return value
  }
  if (typeof value === 'number') {
    if (!Number.isFinite(value) || Object.is(value, -0)) throw new Error('number does not survive JSON')
    return value
  }
  if (Array.isArray(value)) {
    const out = new Array(value.length)
    for (let i = 0; i < value.length; i++) {
      if (!(i in value)) throw new Error('array hole')
      out[i] = safe(value[i], depth + 1)
    }
    return out
  }
  if (typeof value === 'object') {
    const proto = Object.getPrototypeOf(value)
    if (proto !== Object.prototype && proto !== null) throw new Error('not a plain object')
    if (Object.getOwnPropertySymbols(value).length) throw new Error('symbol key')
    const out = {}
    for (const key of Object.keys(value)) out[key] = safe(value[key], depth + 1)
    return out
  }
  throw new Error('value is not JSON-native')
}

function fromInfo() {
  const from = { source: 'tests' }
  try {
    const expectState = globalThis.expect && typeof globalThis.expect.getState === 'function' ? globalThis.expect.getState() : null
    if (expectState && typeof expectState.currentTestName === 'string' && expectState.currentTestName) from.test = expectState.currentTestName
    const cwd = process.cwd()
    let fallback = null
    for (const frame of String(new Error().stack || '').split('\n')) {
      const m = /((?:file:\/\/)?(?:\/|[A-Za-z]:[\\/])[^():]*):(\d+):\d+\)?\s*$/.exec(frame)
      if (!m) continue
      let file = m[1]
      if (file.startsWith('file://')) {
        try { file = fileURLToPath(file) } catch {}
      }
      let full = file
      try { full = fs.realpathSync(file) } catch {}
      if (full === SELF) continue
      if (file.includes('node_modules')) continue
      let rel = path.relative(cwd, full)
      if (rel.startsWith('..') || path.isAbsolute(rel)) rel = full
      rel = rel.split(path.sep).join('/')
      const at = { file: rel, line: Number(m[2]) }
      if (/(^|[\\/._-])(test|spec)s?([\\/._-]|$)|__tests__/.test(rel)) { fallback = at; break }
      if (fallback === null) fallback = at
    }
    if (fallback !== null) { from.file = fallback.file; from.line = fallback.line }
  } catch {}
  return from
}

function record(name, args) {
  if (state.capped) return
  let values
  try { values = Array.from(args, a => safe(a)) } catch { return }
  const call = { fn: name, args: values }
  let key
  try { key = JSON.stringify(call) } catch { return }
  let seen = state.seen.get(name)
  if (!seen) { seen = new Set(); state.seen.set(name, seen) }
  if (seen.has(key)) return
  let line
  try { line = JSON.stringify({ ...call, from: fromInfo() }) } catch { return }
  const bytes = Buffer.byteLength(line) + 1
  if (seen.size < MAX_SEEN && state.seenBytes < MAX_SEEN_BYTES) {
    seen.add(key)
    state.seenBytes += bytes
  }
  if (state.fd === null) { try { state.fd = fs.openSync(OUT, 'a') } catch { return } }
  try {
    if (fs.fstatSync(state.fd).size + bytes > state.cap) {
      state.capped = true
      fs.writeSync(state.fd, '{"__ga_capped":true}\n')
      return
    }
    fs.writeSync(state.fd, line + '\n')
  } catch {}
}

function wrap(name, orig) {
  if (typeof orig !== 'function') return orig
  if (orig[WRAPPED]) return orig
  const wrapped = function (...args) {
    if (!state.capped && !state.busy) {
      state.busy = true
      try { record(name, args) } catch {} finally { state.busy = false }
    }
    if (new.target) return Reflect.construct(orig, args, new.target)
    return orig.apply(this, args)
  }
  try { Object.defineProperty(wrapped, WRAPPED, { value: true }) } catch {}
  try { Object.defineProperty(wrapped, 'name', { value: orig.name, configurable: true }) } catch {}
  return wrapped
}
state.wrap = wrap

if (OUT && Object.keys(FILES).length > 0) {
  try {
    if (typeof nodeModule.registerHooks === 'function') {
      nodeModule.registerHooks(createCaptureHooks(FILES))
    } else if (typeof nodeModule.register === 'function') {
      nodeModule.register(new URL('./golang_anything_capture_loader.mjs', import.meta.url), { data: { targets: FILES } })
    }
  } catch {}
}
`

const jsCaptureLoaderTemplate = `// golang-anything record --from-tests loader: appends the wrapper calls to a target module while
// Node loads it. The source on disk is never changed.
import fs from 'node:fs'
import { fileURLToPath } from 'node:url'

function targetMap(files) {
  const targets = new Map()
  const raw = files && typeof files === 'object' ? files : {}
  for (const [file, wraps] of Object.entries(raw)) {
    if (Array.isArray(wraps) && wraps.length) targets.set(file, wraps)
  }
  return targets
}

function appendWraps(loaded, url, targets) {
  if (!loaded || !url.startsWith('file:') || targets.size === 0 || loaded.source == null) return loaded
  let file
  try {
    file = fileURLToPath(url)
    try { file = fs.realpathSync(file) } catch {}
  } catch { return loaded }
  const wraps = targets.get(file)
  if (!wraps || !wraps.length) return loaded
  let text = typeof loaded.source === 'string' ? loaded.source : Buffer.from(loaded.source).toString('utf8')
  let snippet = '\n;try { const __ga = globalThis[Symbol.for("golang-anything.capture")]; if (__ga && typeof __ga.wrap === "function") {\n'
  for (const pair of wraps) {
    if (!Array.isArray(pair) || pair.length < 2) continue
    const name = JSON.stringify(String(pair[0]))
    const local = String(pair[1])
    if (!/^[A-Za-z_$][A-Za-z0-9_$]*$/.test(local)) continue
    snippet += '  try { if (typeof ' + local + ' === "function") ' + local + ' = __ga.wrap(' + name + ', ' + local + '); } catch {}\n'
    snippet += '  try { if (typeof module === "object" && module && typeof module.exports === "function" && ' + name + ' === "default") module.exports = __ga.wrap(' + name + ', module.exports); } catch {}\n'
    snippet += '  try { if (typeof module === "object" && module && module.exports && typeof module.exports[' + name + '] === "function") module.exports[' + name + '] = __ga.wrap(' + name + ', module.exports[' + name + ']); } catch {}\n'
  }
  snippet += '} } catch {}\n'
  return { ...loaded, source: text + snippet }
}

// Node 22.15+/23.5+ runs synchronous hooks in the application thread; older Node versions fall
// back to the asynchronous loader worker registered by the preload hook.
export function createCaptureHooks(files) {
  const targets = targetMap(files)
  return {
    load(url, context, nextLoad) {
      const result = nextLoad(url, context)
      if (result && typeof result.then === 'function') {
        return result.then((loaded) => appendWraps(loaded, url, targets))
      }
      return appendWraps(result, url, targets)
    },
  }
}

let TARGETS = new Map()

export async function initialize(data) {
  TARGETS = targetMap(data && data.targets)
}

export async function load(url, context, nextLoad) {
  const result = await nextLoad(url, context)
  return appendWraps(result, url, TARGETS)
}
`
