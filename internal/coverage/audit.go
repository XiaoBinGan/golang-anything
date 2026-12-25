package coverage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/replayjson"
)

// The audit below is the Go form of upstream src/coverage.rs: it describes the inputs the
// original actually saw. It never reruns the original, invents valid inputs or treats a
// histogram as proof that every branch ran.

const (
	auditMaxIntervals = 16
	auditMaxKeys      = 1_000_000
	auditLimitations  = "Recorded inputs only. Distinct inputs include positional and keyword arguments in wire order. Numeric intervals use binary64 and strict interiors. Marginal and pair counts cannot establish joint coverage, branch execution or parity."
)

// AuditReport is the recorded-input audit. The existing Report/Line shape stays unchanged for
// callers of the coverage.json summary; this richer report is attached as input_audit.
type AuditReport struct {
	Schema               string          `json:"schema"`
	Scope                string          `json:"scope"`
	Language             string          `json:"language"`
	Limitations          string          `json:"limitations"`
	Cases                int             `json:"cases"`
	UnrecognizedCases    int             `json:"unrecognized_cases"`
	DistinctLimit        int             `json:"distinct_limit"`
	DistinctCountsCapped bool            `json:"distinct_counts_capped"`
	Functions            []AuditFunction `json:"functions"`
	Classes              []AuditClass    `json:"classes"`
	Findings             []Finding       `json:"findings"`
}

// Finding is one input gap. Export is a function or class name, Argument is a positional index
// when the finding belongs to one argument.
type Finding struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Export   string `json:"export"`
	Argument *int   `json:"argument,omitempty"`
	Message  string `json:"message"`
}

// AuditFunction is the observed input domain of one exported function.
type AuditFunction struct {
	Name           string           `json:"name"`
	Cases          int              `json:"cases"`
	Threw          int              `json:"threw"`
	NotRerun       int              `json:"not_rerun"`
	DistinctInputs int              `json:"distinct_inputs"`
	Parameters     []AuditParameter `json:"parameters"`
	Intervals      []AuditRange     `json:"intervals"`
	Pairs          []AuditPair      `json:"pairs"`
}

// AuditParameter is one declared parameter's observed values.
type AuditParameter struct {
	Index    int            `json:"index"`
	Name     string         `json:"name"`
	Omitted  int            `json:"omitted"`
	Distinct int            `json:"distinct"`
	Shapes   map[string]int `json:"shapes"`
}

// AuditRange counts a selected numeric interval. The interval is closed for the boundary
// counters and strict for the interior counters, matching upstream.
type AuditRange struct {
	Argument                       int     `json:"argument"`
	Lower                          float64 `json:"lower"`
	Upper                          float64 `json:"upper"`
	Omitted                        int     `json:"omitted"`
	NonNumeric                     int     `json:"non_numeric"`
	NonFinite                      int     `json:"non_finite"`
	Below                          int     `json:"below"`
	AtLower                        int     `json:"at_lower"`
	Interior                       int     `json:"interior"`
	AtUpper                        int     `json:"at_upper"`
	Above                          int     `json:"above"`
	Quarters                       [4]int  `json:"quarters"`
	DistinctInteriorValues         int     `json:"distinct_interior_values"`
	DistinctInteriorInputs         int     `json:"distinct_interior_inputs"`
	FiniteReturnsInside            int     `json:"finite_returns_inside"`
	ThrewInside                    int     `json:"threw_inside"`
	InteriorWithOthersInRange      int     `json:"interior_with_others_in_range"`
	FiniteReturnsWithOthersInRange int     `json:"finite_returns_with_others_in_range"`
}

// AuditPair counts comparisons between two selected intervals when both values are in range.
type AuditPair struct {
	Left    int `json:"left"`
	Right   int `json:"right"`
	Less    int `json:"less"`
	Equal   int `json:"equal"`
	Greater int `json:"greater"`
}

// AuditClass is the recorded scenarios of one class. Calls after a constructor error are not
// credited, because that scenario never produced a usable instance.
type AuditClass struct {
	Name              string         `json:"name"`
	Cases             int            `json:"cases"`
	ConstructorErrors int            `json:"constructor_errors"`
	Methods           map[string]int `json:"methods"`
	UnrecognizedCalls int            `json:"unrecognized_calls"`
}

type auditParam struct {
	Name        string
	Type        string
	Rest        bool
	KeywordOnly bool
}

func (p *auditParam) UnmarshalJSON(raw []byte) error {
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "\"") {
		var typ string
		if err := json.Unmarshal(raw, &typ); err != nil {
			return err
		}
		p.Type = typ
		return nil
	}
	var obj struct {
		Name        string `json:"name"`
		Type        string `json:"type"`
		Rest        bool   `json:"rest"`
		KeywordOnly bool   `json:"keyword_only"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return err
	}
	p.Name, p.Type, p.Rest, p.KeywordOnly = obj.Name, obj.Type, obj.Rest, obj.KeywordOnly
	return nil
}

type auditManifest struct {
	Unit     string `json:"unit"`
	Language string `json:"language"`
	Kind     string `json:"kind"`
	Exports  []struct {
		Name       string       `json:"name"`
		Params     []auditParam `json:"params"`
		ParamNames []string     `json:"param_names"`
		Blocked    string       `json:"blocked"`
	} `json:"exports"`
	Classes []struct {
		Name    string `json:"name"`
		Methods []struct {
			Name string `json:"name"`
		} `json:"methods"`
	} `json:"classes"`
}

func readAuditManifest(crateDir string) (auditManifest, bool, error) {
	var m auditManifest
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return m, false, nil
		}
		return m, false, err
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, true, fmt.Errorf("golang-anything.json: %w", err)
	}
	for i := range m.Exports {
		for j := range m.Exports[i].Params {
			if m.Exports[i].Params[j].Name == "" && j < len(m.Exports[i].ParamNames) {
				m.Exports[i].Params[j].Name = m.Exports[i].ParamNames[j]
			}
			if m.Exports[i].Params[j].Name == "" {
				m.Exports[i].Params[j].Name = fmt.Sprintf("arg%d", j)
			}
		}
	}
	return m, true, nil
}

// AuditIfRecorded audits a crate when its manifest declares at least one export or class. A
// crate without a bridge manifest keeps the older coverage.json summary only.
func AuditIfRecorded(crateDir string, intervals []Interval) (AuditReport, bool, error) {
	m, present, err := readAuditManifest(crateDir)
	if err != nil || !present {
		return AuditReport{}, false, err
	}
	if len(m.Exports) == 0 && len(m.Classes) == 0 {
		return AuditReport{}, false, nil
	}
	r, err := auditCrate(crateDir, m, intervals)
	return r, true, err
}

// Audit inspects the manifest and recorded cases. Malformed or unknown case fields stop the
// audit instead of silently shrinking the denominator.
func Audit(crateDir string, intervals []Interval) (AuditReport, error) {
	m, present, err := readAuditManifest(crateDir)
	if err != nil {
		return AuditReport{}, err
	}
	if !present {
		return AuditReport{}, fmt.Errorf("golang-anything.json: %w", os.ErrNotExist)
	}
	return auditCrate(crateDir, m, intervals)
}

type auditMetric struct {
	function int
	kind     byte
	index    int
	key      string
}

func auditDigest(v any) (string, error) {
	raw, err := replayjson.Marshal(v)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func auditCrate(crateDir string, m auditManifest, intervals []Interval) (AuditReport, error) {
	report := AuditReport{
		Schema:      "golang-anything/coverage@1",
		Scope:       "recorded_inputs",
		Language:    m.Language,
		Limitations: auditLimitations,
		Functions:   make([]AuditFunction, 0, len(m.Exports)),
		Classes:     make([]AuditClass, 0, len(m.Classes)),
		Findings:    []Finding{},
	}
	byName := map[string]int{}
	metricsPerFunction := 0
	for _, e := range m.Exports {
		if _, duplicate := byName[e.Name]; duplicate {
			return AuditReport{}, fmt.Errorf("duplicate function %q in golang-anything.json", e.Name)
		}
		byName[e.Name] = len(report.Functions)
		params := make([]AuditParameter, 0, len(e.Params))
		for i, p := range e.Params {
			params = append(params, AuditParameter{Index: i, Name: p.Name, Shapes: map[string]int{}})
		}
		metricsPerFunction += 1 + len(params)
		report.Functions = append(report.Functions, AuditFunction{Name: e.Name, Parameters: params})
	}
	if metricsPerFunction > auditMaxKeys {
		return AuditReport{}, fmt.Errorf("too many declared parameters for the coverage audit")
	}
	limit := auditMaxKeys / maxInt(metricsPerFunction, 1)
	if limit > 65536 {
		limit = 65536
	}
	report.DistinctLimit = limit
	seen := map[auditMetric]bool{}
	capped := false
	add := func(fn int, kind byte, index int, key string, count *int) {
		entry := auditMetric{function: fn, kind: kind, index: index, key: key}
		if *count == limit {
			if !seen[entry] {
				capped = true
			}
		} else if !seen[entry] {
			seen[entry] = true
			*count++
		}
	}

	// Attach the selected intervals before reading cases so each row updates every selected
	// range in one pass.
	for _, iv := range intervals {
		id, ok := byName[iv.Function]
		if !ok {
			return AuditReport{}, fmt.Errorf("coverage --interval must name a function in golang-anything.json, got %q", iv.Function)
		}
		f := &report.Functions[id]
		var param *auditParam
		if iv.Index >= 0 && iv.Index < len(m.Exports[id].Params) {
			param = &m.Exports[id].Params[iv.Index]
		}
		if param == nil {
			return AuditReport{}, fmt.Errorf("coverage --interval index %d is outside %s's recorded parameters", iv.Index, iv.Function)
		}
		if param.Rest {
			return AuditReport{}, fmt.Errorf("coverage --interval needs a scalar position, not a rest parameter")
		}
		if len(f.Intervals) >= auditMaxIntervals {
			return AuditReport{}, fmt.Errorf("select at most %d intervals per function", auditMaxIntervals)
		}
		for _, existing := range f.Intervals {
			if existing.Argument == iv.Index {
				return AuditReport{}, fmt.Errorf("select one interval per parameter: %s:%d is repeated", iv.Function, iv.Index)
			}
		}
		if math.IsNaN(iv.Lower) || math.IsNaN(iv.Upper) || math.IsInf(iv.Lower, 0) || math.IsInf(iv.Upper, 0) {
			return AuditReport{}, fmt.Errorf("coverage --interval bounds must be finite")
		}
		if iv.Lower > iv.Upper {
			return AuditReport{}, fmt.Errorf("coverage --interval lower %g is greater than upper %g", iv.Lower, iv.Upper)
		}
		f.Intervals = append(f.Intervals, AuditRange{Argument: iv.Index, Lower: iv.Lower, Upper: iv.Upper})
	}
	for i := range report.Functions {
		f := &report.Functions[i]
		sort.Slice(f.Intervals, func(a, b int) bool { return f.Intervals[a].Argument < f.Intervals[b].Argument })
		for a := 0; a < len(f.Intervals); a++ {
			for b := a + 1; b < len(f.Intervals); b++ {
				f.Pairs = append(f.Pairs, AuditPair{Left: f.Intervals[a].Argument, Right: f.Intervals[b].Argument})
			}
		}
	}

	classIDs := map[string]int{}
	for _, c := range m.Classes {
		if _, duplicate := classIDs[c.Name]; duplicate {
			return AuditReport{}, fmt.Errorf("duplicate class %q in golang-anything.json", c.Name)
		}
		classIDs[c.Name] = len(report.Classes)
		methods := map[string]int{}
		for _, method := range c.Methods {
			methods[method.Name] = 0
		}
		report.Classes = append(report.Classes, AuditClass{Name: c.Name, Methods: methods})
	}

	list, err := cases.ReadRecorded(crateDir)
	if err != nil {
		return AuditReport{}, err
	}
	for _, raw := range list {
		row := map[string]any(raw)
		report.Cases++
		if fn, ok := row["fn"].(string); ok {
			id, recognized := byName[fn]
			if !recognized {
				report.UnrecognizedCases++
				continue
			}
			if err := observeAuditFunction(row, id, m, &report.Functions[id], &report.Classes, add, &seen, limit, &capped); err != nil {
				return AuditReport{}, err
			}
			continue
		}
		if className, ok := row["class"].(string); ok {
			id, recognized := classIDs[className]
			if !recognized {
				report.UnrecognizedCases++
				continue
			}
			observeAuditClass(row, &report.Classes[id])
			continue
		}
		report.UnrecognizedCases++
	}
	report.DistinctCountsCapped = capped
	report.findAuditGaps()
	return report, nil
}

func observeAuditFunction(
	row map[string]any,
	id int,
	m auditManifest,
	f *AuditFunction,
	classes *[]AuditClass,
	add func(int, byte, int, string, *int),
	seen *map[auditMetric]bool,
	limit int,
	capped *bool,
) error {
	f.Cases++
	if _, hasOK := row["ok"]; !hasOK {
		f.Threw++
	}
	if m.Kind == "c-abi" {
		if message, ok := row["error"].(string); ok && (strings.HasPrefix(message, "crash:") || message == "returns a pointer outside its arguments" || message == "writes a pointer outside its arguments") {
			f.NotRerun++
		}
	}
	args, _ := row["args"].([]any)
	var kwargs map[string]any
	if raw, ok := row["kwargs"].(map[string]any); ok && len(raw) > 0 {
		kwargs = raw
	}
	input, err := auditDigest([]any{args, kwargs})
	if err != nil {
		return err
	}
	add(id, 'I', 0, input, &f.DistinctInputs)
	for i := range f.Parameters {
		p := &f.Parameters[i]
		param := m.Exports[id].Params[i]
		var value any
		present := false
		if param.Rest {
			if i < len(args) {
				value = append([]any(nil), args[i:]...)
				present = true
			}
		} else if param.KeywordOnly {
			value, present = kwargs[param.Name]
		} else if i < len(args) {
			value, present = args[i], true
		} else if kwargs != nil {
			value, present = kwargs[param.Name]
		}
		if !present {
			p.Omitted++
			continue
		}
		key := func() (string, error) {
			if param.Rest {
				return auditDigest(value)
			}
			return auditDigest(value)
		}
		k, err := key()
		if err != nil {
			return err
		}
		add(id, 'A', p.Index, k, &p.Distinct)
		if param.Rest {
			items, _ := value.([]any)
			p.Shapes[arrayShape(items)]++
		} else {
			p.Shapes[auditShape(value, m.Language)]++
		}
	}
	if len(f.Intervals) == 0 {
		return nil
	}
	values := make([]*float64, len(f.Intervals))
	all := true
	for i := range f.Intervals {
		r := &f.Intervals[i]
		param := m.Exports[id].Params[r.Argument]
		var value any
		present := false
		if param.KeywordOnly {
			value, present = kwargs[param.Name]
		} else if r.Argument < len(args) {
			value, present = args[r.Argument], true
		} else if kwargs != nil {
			value, present = kwargs[param.Name]
		}
		n, ok := r.observe(value, present, m.Language)
		if ok {
			values[i] = &n
		}
		all = all && ok
	}
	threw := false
	if _, hasOK := row["ok"]; !hasOK {
		threw = true
	}
	finite := false
	if okValue, hasOK := row["ok"]; hasOK {
		if n, ok := auditNumber(okValue, m.Language); ok && !math.IsNaN(n) && !math.IsInf(n, 0) {
			finite = true
		}
	}
	for i := range f.Intervals {
		r := &f.Intervals[i]
		n := values[i]
		if n == nil || !(r.Lower < *n && *n < r.Upper) {
			continue
		}
		bits := strconv.FormatUint(math.Float64bits(0), 10)
		if *n != 0 {
			bits = strconv.FormatUint(math.Float64bits(*n), 10)
		}
		key, err := auditDigest(bits)
		if err != nil {
			return err
		}
		entryInput := auditMetric{function: id, kind: 'i', index: i, key: input}
		entryValue := auditMetric{function: id, kind: 'v', index: i, key: key}
		if r.DistinctInteriorValues == limit {
			if !(*seen)[entryValue] {
				*capped = true
			}
		} else if !(*seen)[entryValue] {
			(*seen)[entryValue] = true
			r.DistinctInteriorValues++
		}
		if r.DistinctInteriorInputs == limit {
			if !(*seen)[entryInput] {
				*capped = true
			}
		} else if !(*seen)[entryInput] {
			(*seen)[entryInput] = true
			r.DistinctInteriorInputs++
		}
		if threw {
			r.ThrewInside++
		}
		if finite {
			r.FiniteReturnsInside++
		}
		if all {
			r.InteriorWithOthersInRange++
			if finite {
				r.FiniteReturnsWithOthersInRange++
			}
		}
	}
	for pi := range f.Pairs {
		pair := &f.Pairs[pi]
		a, b := -1, -1
		for i := range f.Intervals {
			if f.Intervals[i].Argument == pair.Left {
				a = i
			}
			if f.Intervals[i].Argument == pair.Right {
				b = i
			}
		}
		if a < 0 || b < 0 || values[a] == nil || values[b] == nil {
			continue
		}
		x, y := *values[a], *values[b]
		switch {
		case x < y:
			pair.Less++
		case x > y:
			pair.Greater++
		default:
			pair.Equal++
		}
	}
	return nil
}

func observeAuditClass(row map[string]any, c *AuditClass) {
	c.Cases++
	results, _ := row["results"].([]any)
	if len(results) > 0 {
		if first, ok := results[0].(map[string]any); ok {
			if _, failed := first["error"]; failed {
				c.ConstructorErrors++
				return
			}
			if _, failed := first["panic"]; failed {
				c.ConstructorErrors++
				return
			}
		}
	}
	calls, _ := row["calls"].([]any)
	for _, rawCall := range calls {
		call, _ := rawCall.(map[string]any)
		method, _ := call["method"].(string)
		if _, known := c.Methods[method]; known {
			c.Methods[method]++
		} else {
			c.UnrecognizedCalls++
		}
	}
}

func (r *AuditRange) edges() [5]float64 {
	mid := auditMidpoint(r.Lower, r.Upper)
	return [5]float64{
		r.Lower,
		auditMidpoint(r.Lower, mid),
		mid,
		auditMidpoint(mid, r.Upper),
		r.Upper,
	}
}

func auditMidpoint(a, b float64) float64 {
	if math.IsInf(a, 0) || math.IsInf(b, 0) || math.Signbit(a) != math.Signbit(b) {
		return a/2 + b/2
	}
	return a + (b-a)/2
}

func (r *AuditRange) thinInterior() (string, bool) {
	edges := r.edges()
	for i, count := range r.Quarters {
		lo, hi := edges[i], edges[i+1]
		cut := math.Nextafter(r.Lower, math.Inf(1))
		if lo > cut {
			cut = lo
		}
		if count == 0 && cut < hi {
			start := "["
			if lo == r.Lower {
				start = "("
			}
			return fmt.Sprintf("No interior samples in %s%g, %g). Probe that part of the range if valid.", start, lo, hi), true
		}
	}
	finite := r.Interior + r.Below + r.Above + r.AtLower + r.AtUpper
	if r.Interior*10 < finite {
		return fmt.Sprintf("Only %d of %d finite inputs are interior. Check the units and add more interior examples.", r.Interior, finite), true
	}
	return "", false
}

func (r *AuditRange) observe(value any, present bool, language string) (float64, bool) {
	if !present {
		r.Omitted++
		return 0, false
	}
	n, ok := auditNumber(value, language)
	if !ok {
		r.NonNumeric++
		return 0, false
	}
	if math.IsNaN(n) || math.IsInf(n, 0) {
		r.NonFinite++
	} else if n < r.Lower {
		r.Below++
	} else if n > r.Upper {
		r.Above++
	} else {
		if n == r.Lower {
			r.AtLower++
		} else if n == r.Upper {
			r.AtUpper++
		} else {
			r.Interior++
			edges := r.edges()
			quarter := 0
			for _, cut := range edges[1:4] {
				if n >= cut {
					quarter++
				}
			}
			r.Quarters[quarter]++
		}
		return n, true
	}
	return 0, false
}

func auditNumber(v any, language string) (float64, bool) {
	switch n := v.(type) {
	case json.Number:
		f, err := strconv.ParseFloat(n.String(), 64)
		return f, err == nil
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case interface{ Float64() (float64, error) }:
		f, err := n.Float64()
		return f, err == nil
	}
	obj, ok := v.(map[string]any)
	if !ok || len(obj) != 1 {
		return 0, false
	}
	if language == "python" {
		if text, ok := obj["$float"].(string); ok {
			f, err := strconv.ParseFloat(text, 64)
			if err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f {
				return f, true
			}
		}
		if text, ok := obj["$int"].(string); ok {
			if f, ok := exactAuditInteger(text); ok {
				return f, true
			}
		}
	}
	text, ok := obj["$num"].(string)
	if !ok {
		return 0, false
	}
	switch text {
	case "-0":
		return math.Copysign(0, -1), true
	case "NaN":
		return math.NaN(), true
	case "Infinity":
		return math.Inf(1), true
	case "-Infinity":
		return math.Inf(-1), true
	}
	return 0, false
}

func exactAuditInteger(text string) (float64, bool) {
	digits := strings.TrimPrefix(text, "-")
	if text == "-0" || digits == "" || strings.Contains(text, "+") {
		return 0, false
	}
	for _, b := range digits {
		if b < '0' || b > '9' {
			return 0, false
		}
	}
	f, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	if strconv.FormatFloat(f, 'f', 0, 64) != text {
		return 0, false
	}
	return f, true
}

func auditShape(v any, language string) string {
	if n, ok := auditNumber(v, language); ok {
		switch {
		case math.IsNaN(n) || math.IsInf(n, 0):
			return "non_finite"
		case n == 0 && math.Signbit(n):
			return "negative_zero"
		case n == 0:
			return "zero"
		case n < 0 && math.Trunc(n) == n:
			return "negative_integer"
		case n < 0:
			return "negative_fractional"
		case math.Trunc(n) == n:
			return "positive_integer"
		default:
			return "positive_fractional"
		}
	}
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case string:
		if x == "" {
			return "empty_string"
		}
		return "string"
	case []any:
		return arrayShape(x)
	case map[string]any:
		if len(x) == 0 {
			return "empty_object"
		}
		if len(x) == 1 {
			if raw, ok := x["$undefined"]; ok && raw == true {
				return "undefined"
			}
			for key := range x {
				if strings.HasPrefix(key, "$") {
					return "marker"
				}
			}
		}
		return "object"
	}
	return "number"
}

func arrayShape(items []any) string {
	switch len(items) {
	case 0:
		return "empty_array"
	case 1:
		return "singleton_array"
	default:
		return "multi_array"
	}
}

func (r *AuditReport) findAuditGaps() {
	add := func(export string, argument *int, severity, code, message string) {
		r.Findings = append(r.Findings, Finding{Code: code, Severity: severity, Export: export, Argument: argument, Message: message})
	}
	if r.UnrecognizedCases > 0 {
		add("", nil, "warning", "unrecognized_cases", fmt.Sprintf("%d cases name exports outside this manifest. Check that the recording belongs to this bridge.", r.UnrecognizedCases))
	}
	for i := range r.Functions {
		f := &r.Functions[i]
		flag := func(arg *int, severity, code, message string) { add(f.Name, arg, severity, code, message) }
		if f.Cases == 0 {
			flag(nil, "warning", "missing_export", "No recorded calls. Record an ordinary input for this function.")
			continue
		}
		if f.NotRerun == f.Cases {
			flag(nil, "warning", "no_replayable_cases", "The C driver skips all recorded calls. Add a replayable input.")
			continue
		}
		if f.Threw == f.Cases {
			flag(nil, "warning", "errors_only", "Every call threw or panicked. Include a successful call if possible.")
		}
		if len(f.Parameters) > 0 && f.DistinctInputs == 1 && r.DistinctLimit > 1 {
			flag(nil, "info", "thin_inputs", "Only one argument list. Try another valid input and a boundary.")
		} else if len(f.Parameters) > 0 && f.Cases >= 5 && r.DistinctLimit > 1 {
			if f.DistinctInputs < r.DistinctLimit && f.DistinctInputs*10 <= f.Cases {
				flag(nil, "info", "thin_inputs", "At least 90% of calls repeat an argument list. Review whether more varied inputs are useful.")
			}
			for pi := range f.Parameters {
				p := &f.Parameters[pi]
				arg := p.Index
				if p.Omitted == f.Cases {
					flag(&arg, "info", "omitted_argument", "This parameter is always omitted. Try supplying a value.")
				} else if p.Distinct <= 1 && p.Omitted == 0 {
					flag(&arg, "info", "constant_argument", "Only one supplied value. Vary it while holding other arguments fixed.")
				} else if len(p.Shapes) == 1 && p.Omitted == 0 {
					for shape := range p.Shapes {
						if shape == "string" || shape == "multi_array" || shape == "singleton_array" || shape == "object" {
							flag(&arg, "info", "uniform_shape", "Only one nonempty shape. Include empty or different-sized inputs if supported.")
						}
					}
				}
			}
		}
		for ri := range f.Intervals {
			rng := &f.Intervals[ri]
			arg := rng.Argument
			gap := func(severity, code, message string) { flag(&arg, severity, code, message) }
			if rng.Interior == 0 {
				gap("warning", "no_interior", "No values strictly inside the selected interval. Check the units and add interior inputs if valid.")
			} else {
				if rng.ThrewInside == rng.Interior && f.Threw != f.Cases {
					gap("warning", "interior_errors_only", "Every interior call threw or panicked. Try a valid combination of arguments.")
				}
				if reason, ok := rng.thinInterior(); ok {
					gap("info", "thin_interior", reason)
				}
				if rng.InteriorWithOthersInRange*2 < rng.Interior {
					gap("info", "thin_joint", fmt.Sprintf("Only %d of %d interior calls meet all selected ranges. Add examples satisfying the ranges together.", rng.InteriorWithOthersInRange, rng.Interior))
				}
			}
			if rng.AtLower == 0 || rng.AtUpper == 0 {
				gap("info", "missing_boundary", "At least one endpoint is absent. Probe the boundary and its neighbors if valid.")
			}
		}
		for pi := range f.Pairs {
			pair := &f.Pairs[pi]
			var left, right *AuditRange
			for i := range f.Intervals {
				if f.Intervals[i].Argument == pair.Left {
					left = &f.Intervals[i]
				}
				if f.Intervals[i].Argument == pair.Right {
					right = &f.Intervals[i]
				}
			}
			if left == nil || right == nil {
				continue
			}
			if pair.Equal == 0 && pair.Less+pair.Greater >= 5 {
				if left.Lower <= right.Upper && right.Lower <= left.Upper {
					arg := pair.Left
					flag(&arg, "info", "missing_equality", fmt.Sprintf("No in-range equality with argument %d. Add a tie if the inputs share units and equality is valid.", pair.Right))
				}
			}
		}
	}
	for i := range r.Classes {
		c := &r.Classes[i]
		if c.Cases == 0 {
			add(c.Name, nil, "warning", "missing_export", "No recorded scenarios. Exercise the constructor and a method.")
		} else if c.ConstructorErrors == c.Cases {
			add(c.Name, nil, "warning", "errors_only", "Every constructor threw. Include a successful scenario if possible.")
		} else {
			names := make([]string, 0, len(c.Methods))
			for name := range c.Methods {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, method := range names {
				if c.Methods[method] == 0 {
					add(c.Name, nil, "info", "missing_method", fmt.Sprintf("No scenario reached %s. Include it in a valid sequence.", method))
				}
			}
		}
	}
}

// RenderAudit is the human summary of recorded input gaps.
func RenderAudit(r AuditReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d cases, %d functions, %d classes\n%s\n", r.Cases, len(r.Functions), len(r.Classes), r.Limitations)
	if r.DistinctCountsCapped {
		fmt.Fprintf(&b, "Distinct counts at %d are lower bounds.\n", r.DistinctLimit)
	}
	for _, f := range r.Functions {
		fmt.Fprintf(&b, "%s: %d calls, %d distinct inputs, %d threw\n", f.Name, f.Cases, f.DistinctInputs, f.Threw)
		for _, rng := range f.Intervals {
			fmt.Fprintf(&b, "  args[%d] (%g, %g): %d interior, %d distinct values, %d distinct inputs, %d finite returns\n", rng.Argument, rng.Lower, rng.Upper, rng.Interior, rng.DistinctInteriorValues, rng.DistinctInteriorInputs, rng.FiniteReturnsInside)
		}
	}
	for _, c := range r.Classes {
		reached := 0
		for _, n := range c.Methods {
			if n > 0 {
				reached++
			}
		}
		fmt.Fprintf(&b, "%s: %d scenarios, %d constructor errors, %d of %d methods reached\n", c.Name, c.Cases, c.ConstructorErrors, reached, len(c.Methods))
	}
	for _, note := range r.Findings {
		arg := ""
		if note.Argument != nil {
			arg = fmt.Sprintf(" args[%d]", *note.Argument)
		}
		fmt.Fprintf(&b, "%s %s%s [%s] %s\n", note.Severity, note.Export, arg, note.Code, note.Message)
	}
	return b.String()
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
