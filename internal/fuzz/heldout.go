package fuzz

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/diff"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// HeldOutOutcome is the part of a held-out run callers print and gate records. The fresh half
// replays with --seed; perturbed inputs are recorded arguments with one value changed.
type HeldOutOutcome struct {
	Seed            int64    `json:"seed"`
	Fresh           int      `json:"fresh"`
	FreshFailed     int      `json:"fresh_failed"`
	Explored        int      `json:"explored"`
	ExploredFailed  int      `json:"explored_failed"`
	Perturbed       int      `json:"perturbed"`
	PerturbedFailed int      `json:"perturbed_failed"`
	Missing         []string `json:"missing,omitempty"`
	Accepted        int      `json:"accepted,omitempty"`
	UsedKnown       []any    `json:"used_known,omitempty"`
	Mismatches      []any    `json:"mismatches,omitempty"`
	IllTyped        int      `json:"ill_typed,omitempty"`
}

// Total counts every fresh, explored and perturbed input that was run.
func (o HeldOutOutcome) Total() int { return o.Fresh + o.Explored + o.Perturbed }

// Failed counts every held-out input whose answers differed.
func (o HeldOutOutcome) Failed() int {
	return o.FreshFailed + o.ExploredFailed + o.PerturbedFailed
}

// heldOutManifest is the signature information TS/JS perturbation needs. The general fuzz
// manifest keeps raw dialect parameters; held-out inputs need parameter names and TS types.
type heldOutManifest struct {
	Root    string `json:"root"`
	Unit    string `json:"unit"`
	Exports []struct {
		Name   string     `json:"name"`
		File   string     `json:"file"`
		Params []ts.Param `json:"params"`
	} `json:"exports"`
}

func readHeldOutManifest(dir string) (heldOutManifest, error) {
	var m heldOutManifest
	raw, err := os.ReadFile(filepath.Join(dir, "golang-anything.json"))
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, err
	}
	if m.Root == "" {
		m.Root = dir
	} else if !filepath.IsAbs(m.Root) {
		m.Root = filepath.Join(dir, m.Root)
	}
	return m, nil
}

type pick uint64

func splitmix(x uint64) uint64 {
	x += 0x9E3779B97F4A7C15
	x = (x ^ (x >> 30)) * 0xBF58476D1CE4E5B9
	x = (x ^ (x >> 27)) * 0x94D049BB133111EB
	return x ^ (x >> 31)
}

func (p *pick) below(n int) int {
	*p = pick(splitmix(uint64(*p)))
	if n < 1 {
		n = 1
	}
	return int(uint64(*p) % uint64(n))
}

// changeChar replaces one rune with a different one, or turns the empty string into "a".
func changeChar(s string, p *pick) (string, bool) {
	runes := []rune(s)
	if len(runes) == 0 {
		return "a", true
	}
	at := p.below(len(runes))
	old := runes[at]
	toggled := unicode.ToLower(old)
	if unicode.IsLower(old) {
		toggled = unicode.ToUpper(old)
	}
	pool := []rune{toggled, 'a', 'Z', '0', ' ', '-', '/', 'é'}
	options := make([]rune, 0, len(pool))
	for _, r := range pool {
		if r != old {
			options = append(options, r)
		}
	}
	runes[at] = options[p.below(len(options))]
	return string(runes), true
}

func numberValue(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

func integerValue(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	case float64:
		if math.Trunc(n) == n && n >= math.MinInt64 && n <= math.MaxInt64 {
			return int64(n), true
		}
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return i, true
		}
	}
	return 0, false
}

// flipSignInt negates an integer; zero becomes 1. Overflow leaves it unchanged.
func flipSignInt(v any) (any, bool) {
	i, ok := integerValue(v)
	if !ok || i == math.MinInt64 {
		return nil, false
	}
	if i == 0 {
		return int64(1), true
	}
	return -i, true
}

// flipSignFloat negates a float; zero becomes 1.0. Integers are accepted because Python may
// record an integer for a float parameter, and the result stays a float.
func flipSignFloat(v any) (any, bool) {
	f, ok := numberValue(v)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
		return nil, false
	}
	if f == 0 {
		return 1.0, true
	}
	return -f, true
}

type heldOutTypeKind uint8

const (
	typeJSON heldOutTypeKind = iota
	typeStr
	typeFloat
	typeInt
	typeBool
	typeOpt
	typeVec
)

type heldOutType struct {
	kind  heldOutTypeKind
	inner *heldOutType
}

func plainType(ty *heldOutType) bool {
	if ty == nil {
		return false
	}
	switch ty.kind {
	case typeStr, typeFloat, typeInt, typeBool:
		return true
	case typeOpt, typeVec:
		return plainType(ty.inner)
	}
	return false
}

// typeFromTS mirrors the recorder's parameter mapping for the families perturbation can change.
func typeFromTS(text string) *heldOutType {
	text = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "readonly "))
	if inner, ok := trimWrapped(text, '(', ')'); ok && balancedType(inner) {
		return typeFromTS(inner)
	}
	if inner, ok := trimWrapped(text, '<', '>'); ok && strings.TrimSpace(text[:strings.IndexByte(text, '<')]) == "Promise" {
		return typeFromTS(inner)
	}
	if parts := splitTypeTop(text, '|'); len(parts) > 1 {
		var rest, nullish []string
		for _, part := range parts {
			if p := strings.TrimSpace(part); p == "undefined" || p == "null" || p == "void" {
				nullish = append(nullish, p)
			} else {
				rest = append(rest, p)
			}
		}
		allStringLiterals := len(rest) > 0
		for _, part := range rest {
			if !isStringLiteralType(part) {
				allStringLiterals = false
				break
			}
		}
		var ty *heldOutType
		switch {
		case allStringLiterals:
			ty = &heldOutType{kind: typeStr}
		case len(rest) == 1:
			ty = typeFromTS(rest[0])
		default:
			ty = &heldOutType{kind: typeJSON}
		}
		if len(nullish) > 0 && ty.kind != typeOpt {
			return &heldOutType{kind: typeOpt, inner: ty}
		}
		return ty
	}
	if inner, ok := strings.CutSuffix(text, "[]"); ok {
		return &heldOutType{kind: typeVec, inner: typeFromTS(inner)}
	}
	for _, prefix := range []string{"Array<", "ReadonlyArray<"} {
		if strings.HasPrefix(text, prefix) && strings.HasSuffix(text, ">") {
			return &heldOutType{kind: typeVec, inner: typeFromTS(text[len(prefix) : len(text)-1])}
		}
	}
	if strings.HasPrefix(text, "asserts ") {
		return &heldOutType{kind: typeJSON}
	}
	if parts := strings.SplitN(text, " is ", 2); len(parts) == 2 && identifierLike(parts[0]) {
		return &heldOutType{kind: typeBool}
	}
	switch text {
	case "string":
		return &heldOutType{kind: typeStr}
	case "number":
		return &heldOutType{kind: typeFloat}
	case "int":
		return &heldOutType{kind: typeInt}
	case "boolean":
		return &heldOutType{kind: typeBool}
	}
	if len(text) >= 2 && ((text[0] == '"' && text[len(text)-1] == '"') ||
		(text[0] == '\'' && text[len(text)-1] == '\'') ||
		(text[0] == '`' && text[len(text)-1] == '`')) {
		return &heldOutType{kind: typeStr}
	}
	return &heldOutType{kind: typeJSON}
}

func isStringLiteralType(text string) bool {
	text = strings.TrimSpace(text)
	if len(text) < 2 {
		return false
	}
	quote := text[0]
	if quote != '\'' && quote != '"' && quote != '`' {
		return false
	}
	return text[len(text)-1] == quote
}

func trimWrapped(s string, open, close byte) (string, bool) {
	if len(s) < 2 || s[0] != open || s[len(s)-1] != close {
		return "", false
	}
	return s[1 : len(s)-1], true
}

func balancedType(s string) bool {
	depth := 0
	for _, r := range s {
		switch r {
		case '(', '[', '{', '<':
			depth++
		case ')', ']', '}', '>':
			depth--
			if depth < 0 {
				return false
			}
		}
	}
	return depth == 0
}

func identifierLike(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '$' {
			return false
		}
	}
	return true
}

func splitTypeTop(s string, sep rune) []string {
	var out []string
	start, depth := 0, 0
	for i, r := range s {
		switch r {
		case '(', '[', '{', '<':
			depth++
		case ')', ']', '}', '>':
			depth--
		}
		if r == sep && depth == 0 {
			out = append(out, s[start:i])
			start = i + len(string(r))
		}
	}
	return append(out, s[start:])
}

func paramType(p ts.Param) *heldOutType {
	base := typeFromTS(p.Type)
	if p.Rest && base.kind != typeVec {
		base = &heldOutType{kind: typeVec, inner: base}
	}
	if p.Optional && base.kind != typeOpt {
		base = &heldOutType{kind: typeOpt, inner: base}
	}
	return base
}

// changeList makes one list-shaped change: swap unequal items, remove an item, duplicate an
// item, or perturb one item. Removals are the shrinking half of held-out inputs.
func changeList(items []any, inner *heldOutType, p *pick) ([]any, bool) {
	for attempt := 0; attempt < 8; attempt++ {
		out := append([]any(nil), items...)
		switch p.below(4) {
		case 0:
			if len(items) < 2 {
				continue
			}
			i, j := p.below(len(items)), p.below(len(items))
			if i == j || normalizedJSON(items[i]) == normalizedJSON(items[j]) {
				continue
			}
			out[i], out[j] = out[j], out[i]
			return out, true
		case 1:
			if len(items) == 0 {
				continue
			}
			i := p.below(len(items))
			return append(out[:i], out[i+1:]...), true
		case 2:
			if len(items) == 0 {
				continue
			}
			copyAt := p.below(len(items))
			insertAt := p.below(len(items) + 1)
			out = append(out, nil)
			copy(out[insertAt+1:], out[insertAt:])
			out[insertAt] = items[copyAt]
			return out, true
		case 3:
			if len(items) == 0 {
				continue
			}
			i := p.below(len(items))
			changed, ok := perturbValue(items[i], inner, p)
			if !ok {
				continue
			}
			out[i] = changed
			return out, true
		}
	}
	return nil, false
}

func normalizedJSON(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

// marker names a record codec marker ({"$undefined":true}, {"$num":"NaN"}) when v carries one.
func marker(v any) (string, bool) {
	obj, ok := v.(map[string]any)
	if !ok || len(obj) != 1 {
		return "", false
	}
	for key := range obj {
		if strings.HasPrefix(key, "$") {
			return strings.TrimPrefix(key, "$"), true
		}
	}
	return "", false
}

// conforms reports whether v fits the TS type shape. Types the shape parser does not model
// accept anything: only values the signature rules out are filtered.
func conforms(v any, shape ts.Shape, types []ts.LocalType, depth int) bool {
	if depth > 8 {
		return true
	}
	next := depth + 1
	mark, hasMarker := marker(v)
	undefined := hasMarker && mark == "undefined"
	switch shape.Kind {
	case "any", "bigint", "bytes", "path":
		return true
	case "union":
		if len(shape.Items) == 0 {
			return true
		}
		for _, item := range shape.Items {
			if conforms(v, item, types, next) {
				return true
			}
		}
		return false
	case "ref":
		resolved := ts.ResolveShape(shape.Ref, shape.Args, types)
		if resolved.Kind == "any" {
			return true
		}
		return conforms(v, resolved, types, next)
	case "undefined":
		return undefined
	case "null":
		return v == nil
	}
	if undefined {
		return false
	}
	switch shape.Kind {
	case "str":
		_, isString := v.(string)
		return isString || (hasMarker && mark == "utf16")
	case "num", "int":
		_, isNumber := numberValue(v)
		return isNumber || (hasMarker && mark == "num")
	case "bool":
		_, ok := v.(bool)
		return ok
	case "litstr":
		s, ok := v.(string)
		return ok && s == shape.Text
	case "litnum":
		n, ok := numberValue(v)
		return ok && n == shape.Number
	case "litbool":
		b, ok := v.(bool)
		return ok && b == shape.Bool
	case "date":
		return hasMarker && mark == "date"
	case "regexp":
		return hasMarker && mark == "regexp"
	case "array":
		items, ok := v.([]any)
		if !ok || shape.Item == nil {
			return ok
		}
		for _, item := range items {
			if !conforms(item, *shape.Item, types, next) {
				return false
			}
		}
		return true
	case "set":
		obj, _ := v.(map[string]any)
		items, ok := obj["$set"].([]any)
		if obj == nil || mark != "set" || !ok || shape.Item == nil {
			return ok
		}
		for _, item := range items {
			if !conforms(item, *shape.Item, types, next) {
				return false
			}
		}
		return true
	case "map":
		obj, _ := v.(map[string]any)
		entries, ok := obj["$map"].([]any)
		if obj == nil || mark != "map" || !ok || shape.Key == nil || shape.Item == nil {
			return ok
		}
		for _, raw := range entries {
			entry, ok := raw.([]any)
			if !ok || len(entry) != 2 ||
				!conforms(entry[0], *shape.Key, types, next) ||
				!conforms(entry[1], *shape.Item, types, next) {
				return false
			}
		}
		return true
	case "tuple":
		items, ok := v.([]any)
		if !ok || len(items) != len(shape.Items) {
			return false
		}
		for i, item := range items {
			if !conforms(item, shape.Items[i], types, next) {
				return false
			}
		}
		return true
	case "object":
		obj, ok := v.(map[string]any)
		if !ok || hasMarker {
			return false
		}
		for _, prop := range shape.Props {
			value, present := obj[prop.Name]
			if !present {
				if prop.Optional {
					continue
				}
				value = map[string]any{"$undefined": true}
			}
			if !conforms(value, prop.Shape, types, next) {
				return false
			}
		}
		if shape.Index != nil {
			for key, value := range obj {
				known := false
				for _, prop := range shape.Props {
					if prop.Name == key {
						known = true
						break
					}
				}
				if !known && !conforms(value, *shape.Index, types, next) {
					return false
				}
			}
		}
		return true
	}
	return true
}

func callConforms(args []any, params []ts.Param, types []ts.LocalType) bool {
	for i, arg := range args {
		if i >= len(params) {
			break
		}
		p := params[i]
		if p.Rest {
			continue
		}
		if p.Optional {
			if arg == nil {
				continue
			}
			if mark, ok := marker(arg); ok && mark == "undefined" {
				continue
			}
		}
		if !conforms(arg, ts.ParseShape(p.Type), types, 0) {
			return false
		}
	}
	return true
}

type heldOutSignature struct {
	params []ts.Param
	types  []ts.LocalType
}

type heldOutSignatures map[string]heldOutSignature

func signaturesOf(m heldOutManifest) heldOutSignatures {
	out := heldOutSignatures{}
	for _, f := range m.Exports {
		file := f.File
		if file == "" {
			file = m.Unit
		}
		raw, _ := os.ReadFile(filepath.Join(m.Root, filepath.FromSlash(file)))
		out[f.Name] = heldOutSignature{params: f.Params, types: ts.LocalTypes(file, string(raw))}
	}
	return out
}

func (s heldOutSignatures) allows(name string, args []any) bool {
	sig, ok := s[name]
	return !ok || callConforms(args, sig.params, sig.types)
}

func (s heldOutSignatures) allowsKwargs(name string, kwargs map[string]any) bool {
	sig, ok := s[name]
	if !ok {
		return true
	}
	for key, value := range kwargs {
		for _, p := range sig.params {
			if p.Name == key && !callConforms([]any{value}, []ts.Param{p}, sig.types) {
				return false
			}
		}
	}
	return true
}

func (s heldOutSignatures) allowsCase(c cases.Case) bool {
	if len(c.Kwargs) > 0 && !s.allowsKwargs(c.Fn, c.Kwargs) {
		return false
	}
	return s.allows(c.Fn, c.Args)
}

// perturbValue makes one type-preserving change, or reports that the value cannot be changed
// without leaving its type (structured values, encoded NaN and undefined).
func perturbValue(v any, ty *heldOutType, p *pick) (any, bool) {
	if ty == nil {
		return nil, false
	}
	switch ty.kind {
	case typeOpt:
		if v == nil {
			return nil, false
		}
		return perturbValue(v, ty.inner, p)
	case typeStr:
		s, ok := v.(string)
		if !ok {
			return nil, false
		}
		return changeChar(s, p)
	case typeInt:
		return flipSignInt(v)
	case typeFloat:
		return flipSignFloat(v)
	case typeBool:
		b, ok := v.(bool)
		if !ok {
			return nil, false
		}
		return !b, true
	case typeVec:
		items, ok := v.([]any)
		if !ok || !plainType(ty.inner) {
			return nil, false
		}
		return changeList(items, ty.inner, p)
	}
	return nil, false
}

// perturbArgs changes one argument, trying each from a random starting position.
func perturbArgs(args []any, params []ts.Param, fixed map[string]bool, p *pick) ([]any, bool) {
	if len(args) == 0 {
		return nil, false
	}
	start := p.below(len(args))
	for k := 0; k < len(args); k++ {
		i := (start + k) % len(args)
		if i >= len(params) {
			continue
		}
		param := params[i]
		if param.Rest || strings.ContainsAny(param.Type, "'\"`") || fixed[param.Name] {
			continue
		}
		changed, ok := perturbValue(args[i], paramType(param), p)
		if !ok {
			continue
		}
		out := append([]any(nil), args...)
		out[i] = changed
		return out, true
	}
	return nil, false
}

// heldOutCaseID identifies a call the way upstream's case id does: function, arguments and
// non-empty keyword arguments, with JSON object keys sorted by encoding/json.
func heldOutCaseID(c cases.Case) string {
	var kwargs map[string]any
	if len(c.Kwargs) > 0 {
		kwargs = c.Kwargs
	}
	raw, _ := json.Marshal([]any{"fn", c.Fn, c.Args, kwargs})
	return string(raw)
}

// PerturbedRecorded returns up to perFunction new inputs per export, each a recorded call with
// one positional or keyword value changed inside its declared type. Recorded calls and repeated
// perturbed calls are left out, so a returned input is always fresh.
func PerturbedRecorded(crateDir string, perFunction int, seed uint64) ([]cases.Case, error) {
	dir, err := filepath.Abs(crateDir)
	if err != nil {
		return nil, err
	}
	if perFunction < 1 {
		return nil, fmt.Errorf("held-out cases must be at least 1")
	}
	m, err := readHeldOutManifest(dir)
	if err != nil {
		return nil, err
	}
	recorded, err := cases.Read(filepath.Join(dir, "cases.jsonl"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	seen := make(map[string]bool, len(recorded))
	for _, c := range recorded {
		seen[heldOutCaseID(c)] = true
	}
	return perturbedCases(recorded, m, signaturesOf(m), perFunction, seed, seen), nil
}

// perturbedCases takes up to perFunction recorded calls per export and changes one positional
// or keyword argument, keeping all other bindings. Seen calls are neither produced nor added.
func perturbedCases(
	recorded []cases.Case,
	m heldOutManifest,
	signatures heldOutSignatures,
	perFunction int,
	seed uint64,
	seen map[string]bool,
) []cases.Case {
	if perFunction <= 0 {
		return nil
	}
	if seen == nil {
		seen = map[string]bool{}
	}
	p := pick(splitmix(seed ^ 0x005EED0FC0DE))
	var out []cases.Case
	for _, f := range m.Exports {
		var calls []cases.Case
		for _, c := range recorded {
			if c.Fn != f.Name {
				continue
			}
			if len(c.Args) == 0 && len(c.Kwargs) == 0 {
				continue
			}
			if signatures.allows(f.Name, c.Args) && signatures.allowsKwargs(f.Name, c.Kwargs) {
				calls = append(calls, c)
			}
		}
		if len(calls) == 0 {
			continue
		}
		made := 0
		for attempt := 0; attempt < perFunction*8 && made < perFunction; attempt++ {
			base := calls[p.below(len(calls))]
			args := append([]any(nil), base.Args...)
			var kwargs map[string]any
			if len(base.Kwargs) > 0 {
				kwargs = make(map[string]any, len(base.Kwargs))
				for k, v := range base.Kwargs {
					kwargs[k] = v
				}
			}
			changed, ok := perturbArgs(args, f.Params, nil, &p)
			if !ok && len(kwargs) > 0 {
				var vals []any
				var params []ts.Param
				for _, param := range f.Params {
					if _, present := kwargs[param.Name]; present {
						params = append(params, param)
						vals = append(vals, kwargs[param.Name])
					}
				}
				if changedVals, yes := perturbArgs(vals, params, nil, &p); yes {
					for i, param := range params {
						kwargs[param.Name] = changedVals[i]
					}
					changed, ok = args, true
				}
			}
			if !ok {
				continue
			}
			c := cases.Case{Fn: f.Name, Args: changed, Kwargs: kwargs, Path: base.Path}
			id := heldOutCaseID(c)
			if seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, c)
			made++
		}
	}
	return out
}

// The names gate uses to account for each held-out class.
const (
	HeldOutFresh     = "fresh"
	HeldOutExplored  = "explored"
	HeldOutPerturbed = "perturbed"
)

// HeldOutBounds is upstream explore::Bounds: the state and call-depth limits a held-out draw
// passes to the class explorer. They are kept with the plan even while the Go manifest has no
// classes; creating explored scenarios without the same boundaries would not be the same check.
type HeldOutBounds struct {
	States int
	Depth  int
}

// DefaultHeldOutBounds is upstream explore::Bounds::default().
func DefaultHeldOutBounds() HeldOutBounds { return HeldOutBounds{States: 100, Depth: 8} }

// HeldOutPlan is one prepared held-out draw. Calls combines fresh inputs from the seeded
// generator with recorded arguments changed by one type-preserving perturbation. Kinds names
// each call's class and IllTyped counts generated inputs left out because they do not fit a
// declared signature. Explored inputs require the class-state explorer; the Go manifest has no
// classes yet, so that class contributes zero and the accounting still supports it.
type HeldOutPlan struct {
	Seed      int64
	Requested int
	Bounds    HeldOutBounds
	Calls     []cases.Case
	Kinds     map[string]string
	IllTyped  int
}

// PlanHeldOut builds the calls an upstream held-out gate runs: fresh generated calls followed by
// recorded calls with one value perturbed. It neither runs a driver nor changes the recording.
// A zero seed is chosen from the clock and returned, so a gate can print and replay the exact
// draw. Calls already in the recording, or repeated within this draw, are left out.
func PlanHeldOut(crateDir string, perFunction int, seed int64) (HeldOutPlan, error) {
	if perFunction < 1 {
		return HeldOutPlan{}, fmt.Errorf("held-out cases must be at least 1")
	}
	dir, err := filepath.Abs(crateDir)
	if err != nil {
		return HeldOutPlan{}, err
	}
	if seed == 0 {
		seed = rand.Int63()
		if seed == 0 {
			seed = 1
		}
	}
	m, err := readManifest(dir)
	if err != nil {
		return HeldOutPlan{}, err
	}
	recorded, err := cases.Read(filepath.Join(dir, "cases.jsonl"))
	if err != nil && !os.IsNotExist(err) {
		return HeldOutPlan{}, err
	}
	seen := make(map[string]bool, len(recorded))
	for _, c := range recorded {
		seen[heldOutCaseID(c)] = true
	}
	plan := HeldOutPlan{Seed: seed, Requested: perFunction, Bounds: DefaultHeldOutBounds(), Kinds: map[string]string{}}
	add := func(c cases.Case, kind string) {
		id := heldOutCaseID(c)
		if seen[id] {
			return
		}
		seen[id] = true
		plan.Calls = append(plan.Calls, c)
		plan.Kinds[diff.CallKey(c.Fn, c.Args, c.Kwargs)] = kind
	}
	for _, c := range generateBuiltInCalls(m, perFunction, seed) {
		add(c, HeldOutFresh)
	}
	// The perturbation helper records its own produced identities in seen, so these calls
	// must be appended directly rather than passed back through add's seen check.
	for _, c := range perturbedRecordedByTypes(recorded, m, perFunction, uint64(seed), seen) {
		plan.Calls = append(plan.Calls, c)
		plan.Kinds[diff.CallKey(c.Fn, c.Args, c.Kwargs)] = HeldOutPerturbed
	}
	return plan, nil
}

// plainHeldOutValue reports whether v contains only ordinary JSON values. Recorded wire markers
// (maps with a $-prefixed key) need language-specific decoding; perturbed calls keep every
// unperturbed binding, so a marker in any position would compare two different decodings rather
// than the port's arithmetic.
func plainHeldOutValue(v any) bool {
	switch value := v.(type) {
	case []any:
		for _, item := range value {
			if !plainHeldOutValue(item) {
				return false
			}
		}
	case map[string]any:
		for key, item := range value {
			if strings.HasPrefix(key, "$") || !plainHeldOutValue(item) {
				return false
			}
		}
	}
	return true
}

// perturbedRecordedByTypes is the manifest-ready form of perturbedCases. The Go recorder keeps
// parameter spellings rather than TypeScript parameter objects, so positional arguments are
// perturbed by their declared type; keyword-only calls are left to the typed manifest path.
// Other bindings stay as recorded, and every produced call is new to seen.
func perturbedRecordedByTypes(recorded []cases.Case, m manifest, perFunction int, seed uint64, seen map[string]bool) []cases.Case {
	if perFunction <= 0 {
		return nil
	}
	if seen == nil {
		seen = map[string]bool{}
	}
	p := pick(splitmix(seed ^ 0x005EED0FC0DE))
	var out []cases.Case
	for _, e := range m.Exports {
		if e.Blocked != "" || len(e.Params) == 0 {
			continue
		}
		var calls []cases.Case
		for _, c := range recorded {
			if c.Fn != e.Name || len(c.Args) == 0 || len(c.Kwargs) > 0 || len(c.Args) > len(e.Params) {
				continue
			}
			plain := true
			for _, arg := range c.Args {
				if !plainHeldOutValue(arg) {
					plain = false
					break
				}
			}
			if !plain {
				// The JS and Go runners decode wire markers differently, so a call holding an
				// unperturbed {"$number":"-0"} or {"$undefined":true} is not a portable probe.
				continue
			}
			calls = append(calls, c)
		}
		if len(calls) == 0 {
			continue
		}
		path := e.Name
		if e.Receiver != "" {
			path = e.Receiver + "." + e.Name
		}
		made := 0
		for attempt := 0; attempt < perFunction*8 && made < perFunction; attempt++ {
			base := calls[p.below(len(calls))]
			args := append([]any(nil), base.Args...)
			changed := false
			start := p.below(len(args))
			for k := 0; k < len(args); k++ {
				i := (start + k) % len(args)
				ty := typeFromTS(e.Params[i])
				value, ok := perturbValue(args[i], ty, &p)
				if !ok {
					continue
				}
				args[i] = value
				changed = true
				break
			}
			if !changed {
				continue
			}
			c := cases.Case{Fn: e.Name, Args: args, Path: path}
			id := heldOutCaseID(c)
			if seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, c)
			made++
		}
	}
	return out
}
