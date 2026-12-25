package cases

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/XiaoBinGan/golang-anything/internal/knownfailures"
	"github.com/XiaoBinGan/golang-anything/internal/mismatch"
	"github.com/XiaoBinGan/golang-anything/internal/recording"
	"github.com/XiaoBinGan/golang-anything/internal/replayjson"
	"github.com/XiaoBinGan/golang-anything/internal/restore"
)

// These types and functions are the value-preserving counterpart of the typed Case API above.
// A case file is evidence: unknown fields, class scenarios, object key order and numeric
// spellings all affect how much it checks. The typed API remains for callers that only replay a
// function call; the cases command and the minimizer use the raw representation.

const (
	// RecordedCasesFile is the recording file read by the cases command.
	RecordedCasesFile = "cases.jsonl"
	// RecordedManifestFile names the unit manifest beside the recording.
	RecordedManifestFile = "golang-anything.json"
	// MessageChars is the error-message cut used by summaries, matching upstream.
	MessageChars = 120
	// MinCasesForWarning is the case count from which a high throw rate is reported.
	MinCasesForWarning = 5
	// TopErrorsShown is how many error messages a summary keeps.
	TopErrorsShown = 3
)

// Recorded is one case with every JSON member, class scenario, number spelling and `from`
// preserved. Numbers are json.Number values.
type Recorded map[string]any

// ThrownCount is one recorded error message and how many cases answered it.
type ThrownCount struct {
	Error string `json:"error"`
	Cases int    `json:"cases"`
}

// FunctionSummary is what the cases command reports for one function or class. It is separate
// from Summary so the legacy Summarize API does not lose its established field names.
type FunctionSummary struct {
	Name      string         `json:"name"`
	Cases     int            `json:"cases"`
	Threw     int            `json:"threw"`
	TopErrors []ThrownCount  `json:"top_errors"`
	Sources   map[string]int `json:"sources,omitempty"`
}

// ReadRecorded reads a crate's cases.jsonl and validates the fields a recorder may write. A
// missing cases file names the missing manifest when the folder is not a recorded crate at all.
func ReadRecorded(crateDir string) ([]Recorded, error) {
	path := filepath.Join(crateDir, RecordedCasesFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			if _, manifestErr := os.Stat(filepath.Join(crateDir, RecordedManifestFile)); manifestErr != nil && os.IsNotExist(manifestErr) {
				return nil, fmt.Errorf(
					"no %s in %s (run `golang-anything bridge` first)",
					RecordedManifestFile, crateDir,
				)
			}
			return nil, fmt.Errorf("no %s in %s (run `golang-anything record` first)", RecordedCasesFile, crateDir)
		}
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	if !utf8.Valid(raw) {
		return nil, fmt.Errorf("reading %s: stream did not contain valid UTF-8", path)
	}
	lines := recordedLines(string(raw))
	out := make([]Recorded, 0, len(lines))
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		value, err := replayjson.Parse([]byte(line))
		if err != nil {
			return nil, fmt.Errorf("%s line %d: %w", RecordedCasesFile, i+1, err)
		}
		object, ok := value.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s line %d: a case must be a JSON object", RecordedCasesFile, i+1)
		}
		if field := recording.UnknownCaseField(object); field != "" {
			return nil, fmt.Errorf("%s line %d: %s", RecordedCasesFile, i+1, recording.UnknownFieldMessage(field))
		}
		out = append(out, Recorded(object))
	}
	return out, nil
}

// validateRecordedCase rejects a misspelled field that no recorder writes, even through the
// typed reader, so a case cannot silently check less than it appears to.
func validateRecordedCase(line []byte) error {
	value, err := replayjson.Parse(line)
	if err != nil {
		return err
	}
	object, ok := value.(map[string]any)
	if !ok {
		return fmt.Errorf("a case must be a JSON object")
	}
	if field := recording.UnknownCaseField(object); field != "" {
		return fmt.Errorf("%s", recording.UnknownFieldMessage(field))
	}
	return nil
}

// recordedLines splits text like Rust's str::lines: no extra empty line after a final newline,
// and a CR immediately before the newline is not part of the line.
func recordedLines(text string) []string {
	if text == "" {
		return nil
	}
	var lines []string
	start := 0
	for i := 0; i < len(text); i++ {
		if text[i] != '\n' {
			continue
		}
		line := text[start:i]
		if strings.HasSuffix(line, "\r") {
			line = line[:len(line)-1]
		}
		lines = append(lines, line)
		start = i + 1
	}
	if start < len(text) {
		lines = append(lines, text[start:])
	}
	return lines
}

func caseOwner(value any) string {
	if object, ok := value.(map[string]any); ok {
		if class, ok := object["class"].(string); ok {
			return class
		}
		if fn, ok := object["fn"].(string); ok {
			return fn
		}
	}
	return "?"
}

func thrownMessage(caseValue any) (string, bool) {
	message, ok := thrownIn(caseValue)
	if ok {
		return message, true
	}
	object, _ := caseValue.(map[string]any)
	results, _ := object["results"].([]any)
	for _, result := range results {
		if message, ok := thrownIn(result); ok {
			return message, true
		}
	}
	return "", false
}

// thrownIn reads one outcome object's error or panic, prefixing its error class when the class
// is not already part of the message.
func thrownIn(value any) (string, bool) {
	object, ok := value.(map[string]any)
	if !ok {
		return "", false
	}
	var raw any
	var present bool
	if raw, present = object["error"]; !present {
		raw, present = object["panic"]
	}
	if !present {
		return "", false
	}
	message := ""
	if text, ok := raw.(string); ok {
		message = text
	} else {
		encoded, err := replayjson.Marshal(raw)
		if err == nil {
			message = string(encoded)
		}
	}
	if class, ok := object["error_type"].(string); ok && !strings.HasPrefix(message, class) {
		return class + ": " + message, true
	}
	return message, true
}

// cutError keeps the first line of an error and at most MessageChars characters, appending an
// ellipsis when anything was cut.
func cutError(text string) string {
	line := text
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = strings.TrimSuffix(line[:i], "\r")
	}
	if utf8.RuneCountInString(line) > MessageChars {
		runes := []rune(line)
		line = string(runes[:MessageChars])
		return line + "..."
	}
	if len(line) < len(text) {
		return line + "..."
	}
	return line
}

// Summaries groups raw cases by function or class, counts throws and keeps the most frequent
// error messages (at most TopErrorsShown).
func Summaries(list []Recorded) []FunctionSummary {
	type acc struct {
		cases  int
		errors map[string]int
	}
	by := map[string]*acc{}
	for _, c := range list {
		name := caseOwner(map[string]any(c))
		entry := by[name]
		if entry == nil {
			entry = &acc{errors: map[string]int{}}
			by[name] = entry
		}
		entry.cases++
		if message, ok := thrownMessage(map[string]any(c)); ok {
			entry.errors[cutError(message)]++
		}
	}
	out := make([]FunctionSummary, 0, len(by))
	for name, entry := range by {
		threw := 0
		top := make([]ThrownCount, 0, len(entry.errors))
		for message, n := range entry.errors {
			threw += n
			top = append(top, ThrownCount{Error: message, Cases: n})
		}
		sort.Slice(top, func(i, j int) bool {
			if top[i].Cases != top[j].Cases {
				return top[i].Cases > top[j].Cases
			}
			return top[i].Error < top[j].Error
		})
		if len(top) > TopErrorsShown {
			top = top[:TopErrorsShown]
		}
		out = append(out, FunctionSummary{Name: name, Cases: entry.cases, Threw: threw, TopErrors: top})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func recordedSourceKind(caseValue any, kept bool) string {
	object, ok := caseValue.(map[string]any)
	if !ok {
		return recording.SourceKind(nil, kept)
	}
	raw, present := object[recording.CaseSourceField]
	if !present {
		return recording.SourceKind(nil, kept)
	}
	if from, ok := raw.(map[string]any); ok {
		return recording.SourceKind(from, kept)
	}
	return recording.SourceKind(map[string]any{}, kept)
}

// CountSources fills each summary's source counts. kept says whether an unmarked case is
// known to be generated (recorded-from.json carries "sources": true).
func CountSources(summaries []FunctionSummary, list []Recorded, kept bool) {
	at := make(map[string]int, len(summaries))
	for i := range summaries {
		at[summaries[i].Name] = i
	}
	for _, c := range list {
		name := caseOwner(map[string]any(c))
		i, ok := at[name]
		if !ok {
			continue
		}
		if summaries[i].Sources == nil {
			summaries[i].Sources = map[string]int{}
		}
		summaries[i].Sources[recordedSourceKind(map[string]any(c), kept)]++
	}
}

func percent(part, whole int) string {
	if whole == 0 {
		return "0%"
	}
	return fmt.Sprintf("%.0f%%", float64(part)*100/float64(whole))
}

func countedKinds(counts map[string]int) string {
	keys := make([]string, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if counts[keys[i]] != counts[keys[j]] {
			return counts[keys[i]] > counts[keys[j]]
		}
		return keys[i] < keys[j]
	})
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s %d", key, counts[key]))
	}
	return strings.Join(parts, ", ")
}

// SummaryLines renders the per-function case summary.
func SummaryLines(summaries []FunctionSummary) []string {
	var lines []string
	for _, s := range summaries {
		noun := "cases"
		if s.Cases == 1 {
			noun = "case"
		}
		if s.Threw == 0 {
			lines = append(lines, fmt.Sprintf("  %s: %d %s, none threw", s.Name, s.Cases, noun))
		} else {
			lines = append(lines, fmt.Sprintf(
				"  %s: %d %s, %d threw (%s)", s.Name, s.Cases, noun, s.Threw, percent(s.Threw, s.Cases),
			))
		}
		for _, e := range s.TopErrors {
			lines = append(lines, fmt.Sprintf("    %d x %s", e.Cases, e.Error))
		}
		if len(s.Sources) > 0 {
			lines = append(lines, "    from: "+countedKinds(s.Sources))
		}
	}
	return lines
}

// ThrowWarnings warns when more than a third of a function's recorded cases threw, which usually
// means generated inputs do not fit its parameters.
func ThrowWarnings(summaries []FunctionSummary) []string {
	warnings := make([]string, 0)
	for _, s := range summaries {
		if s.Cases < MinCasesForWarning || s.Threw*3 <= s.Cases {
			continue
		}
		most := ""
		if len(s.TopErrors) > 0 {
			most = fmt.Sprintf(", most often `%s`", s.TopErrors[0].Error)
		}
		warnings = append(warnings, fmt.Sprintf(
			"`%s` threw on %d of its %d recorded cases (%s)%s: the generated inputs probably do "+
				"not fit its parameters, so its cases mostly check error paths. Give real inputs "+
				"with --inputs, narrow the parameter types, or record the original's own tests "+
				"with --from-tests",
			s.Name, s.Threw, s.Cases, percent(s.Threw, s.Cases), most,
		))
	}
	return warnings
}

// Placed counts one codec marker in arguments and in results.
type Placed struct {
	Args    int `json:"args"`
	Results int `json:"results"`
}

// Stats is the detailed per-function shape report printed by cases --stats.
type Stats struct {
	Name      string            `json:"name"`
	Kind      string            `json:"kind"`
	Cases     int               `json:"cases"`
	Threw     int               `json:"threw"`
	Args      []map[string]int  `json:"args"`
	Items     []map[string]int  `json:"items"`
	Results   map[string]int    `json:"results"`
	Errors    map[string]int    `json:"errors"`
	TopErrors []ThrownCount     `json:"top_errors"`
	Markers   map[string]Placed `json:"markers"`
	Methods   map[string]int    `json:"methods,omitempty"`
	Sources   map[string]int    `json:"sources,omitempty"`
}

func valueMarker(value any) (string, bool) {
	object, ok := value.(map[string]any)
	if !ok || len(object) != 1 {
		return "", false
	}
	for key := range object {
		if strings.HasPrefix(key, "$") {
			return key, true
		}
	}
	return "", false
}

func valueKind(value any) string {
	if marker, ok := valueMarker(value); ok {
		return marker
	}
	switch typed := value.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case json.Number:
		if strings.ContainsAny(typed.String(), ".eE") {
			return "float"
		}
		return "integer"
	case float32, float64:
		return "float"
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return "integer"
	case string:
		return "string"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return fmt.Sprintf("%T", value)
	}
}

func countValueMarkers(value any, found map[string]int) {
	if marker, ok := valueMarker(value); ok {
		found[marker]++
		if marker == "$object" {
			if object, ok := value.(map[string]any); ok {
				if fields, ok := object[marker].(map[string]any); ok {
					for _, item := range fields {
						countValueMarkers(item, found)
					}
					return
				}
			}
		}
	}
	switch typed := value.(type) {
	case []any:
		for _, item := range typed {
			countValueMarkers(item, found)
		}
	case map[string]any:
		for _, item := range typed {
			countValueMarkers(item, found)
		}
	}
}

func errorClassIn(value any) (string, bool) {
	object, ok := value.(map[string]any)
	if !ok {
		return "", false
	}
	_, hasError := object["error"]
	_, hasPanic := object["panic"]
	if !hasError && !hasPanic {
		return "", false
	}
	if class, ok := object["error_type"].(string); ok {
		return class, true
	}
	return "error", true
}

// BuildStats computes the argument, item, result, error and marker counts for raw cases.
func BuildStats(list []Recorded, summaries []FunctionSummary) []Stats {
	bySummary := make(map[string]FunctionSummary, len(summaries))
	for _, summary := range summaries {
		bySummary[summary.Name] = summary
	}
	byName := map[string]*Stats{}
	for _, raw := range list {
		caseValue := map[string]any(raw)
		name := caseOwner(caseValue)
		s := byName[name]
		if s == nil {
			summary := bySummary[name]
			s = &Stats{
				Name:      name,
				Kind:      "function",
				Cases:     summary.Cases,
				Threw:     summary.Threw,
				Args:      []map[string]int{},
				Items:     []map[string]int{},
				TopErrors: append([]ThrownCount(nil), summary.TopErrors...),
				Results:   map[string]int{},
				Errors:    map[string]int{},
				Markers:   map[string]Placed{},
				Methods:   map[string]int{},
			}
			if len(summary.Sources) > 0 {
				s.Sources = make(map[string]int, len(summary.Sources))
				for key, n := range summary.Sources {
					s.Sources[key] = n
				}
			}
			if _, class := caseValue["class"].(string); class {
				s.Kind = "class"
			}
			byName[name] = s
		}

		args, _ := caseValue["ctor"].([]any)
		if s.Kind != "class" {
			args, _ = caseValue["args"].([]any)
		}
		inArgs := map[string]int{}
		inResults := map[string]int{}
		for i, arg := range args {
			for len(s.Args) <= i {
				s.Args = append(s.Args, map[string]int{})
				s.Items = append(s.Items, map[string]int{})
			}
			s.Args[i][valueKind(arg)]++
			if items, ok := arg.([]any); ok {
				for _, item := range items {
					s.Items[i][valueKind(item)]++
				}
			}
			countValueMarkers(arg, inArgs)
		}
		if kwargs, present := caseValue["kwargs"]; present {
			countValueMarkers(kwargs, inArgs)
		}

		var results []any
		if s.Kind == "class" {
			if calls, ok := caseValue["calls"].([]any); ok {
				for _, rawCall := range calls {
					call, _ := rawCall.(map[string]any)
					if method, ok := call["method"].(string); ok {
						s.Methods[method]++
					}
					if callArgs, ok := call["args"].([]any); ok {
						for _, arg := range callArgs {
							countValueMarkers(arg, inArgs)
						}
					}
				}
			}
			results, _ = caseValue["results"].([]any)
		} else {
			results = []any{caseValue}
		}
		for _, result := range results {
			if class, ok := errorClassIn(result); ok {
				s.Errors[class]++
				continue
			}
			object, _ := result.(map[string]any)
			if okValue, present := object["ok"]; present {
				s.Results[valueKind(okValue)]++
				countValueMarkers(okValue, inResults)
			}
		}
		for marker, n := range inArgs {
			placed := s.Markers[marker]
			placed.Args += n
			s.Markers[marker] = placed
		}
		for marker, n := range inResults {
			placed := s.Markers[marker]
			placed.Results += n
			s.Markers[marker] = placed
		}
	}
	out := make([]Stats, 0, len(byName))
	for _, s := range byName {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// StatsLines renders the detailed stats report.
func StatsLines(stats []Stats) []string {
	var lines []string
	for _, s := range stats {
		threw := "none threw"
		if s.Threw > 0 {
			threw = fmt.Sprintf("%d threw (%s)", s.Threw, percent(s.Threw, s.Cases))
		}
		noun := "cases"
		if s.Cases == 1 {
			noun = "case"
		}
		lines = append(lines, fmt.Sprintf("%s (%s): %d %s, %s", s.Name, s.Kind, s.Cases, noun, threw))
		what := "args"
		if s.Kind == "class" {
			what = "constructor args"
		}
		for i, kinds := range s.Args {
			lines = append(lines, fmt.Sprintf("  %s[%d]: %s", what, i, countedKinds(kinds)))
			if i < len(s.Items) && len(s.Items[i]) > 0 {
				lines = append(lines, fmt.Sprintf("  %s[%d] items: %s", what, i, countedKinds(s.Items[i])))
			}
		}
		if len(s.Methods) > 0 {
			lines = append(lines, "  calls: "+countedKinds(s.Methods))
		}
		if len(s.Results) > 0 {
			lines = append(lines, "  results: "+countedKinds(s.Results))
		}
		if len(s.Errors) > 0 {
			lines = append(lines, "  errors: "+countedKinds(s.Errors))
		}
		for _, e := range s.TopErrors {
			lines = append(lines, fmt.Sprintf("    %d x %s", e.Cases, e.Error))
		}
		if len(s.Markers) > 0 {
			keys := make([]string, 0, len(s.Markers))
			for key := range s.Markers {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			parts := make([]string, 0, len(keys))
			for _, key := range keys {
				placed := s.Markers[key]
				parts = append(parts, fmt.Sprintf("%s %d in args, %d in results", key, placed.Args, placed.Results))
			}
			lines = append(lines, "  markers: "+strings.Join(parts, "; "))
		}
		if len(s.Sources) > 0 {
			lines = append(lines, "  from: "+countedKinds(s.Sources))
		}
	}
	return lines
}

// Dropped names one line `cases --minimize` removes and the line that already covers it.
type Dropped struct {
	Line     int    `json:"line"`
	Function string `json:"fn"`
	Reason   string `json:"reason"`
	SameAs   int    `json:"same_as"`
	Source   string `json:"source"`
}

// Minimized is the report of cases --minimize. Nothing is written unless Written is true.
type Minimized struct {
	Schema       string    `json:"schema"`
	File         string    `json:"file"`
	Cases        int       `json:"cases"`
	Kept         int       `json:"kept"`
	Dropped      []Dropped `json:"dropped"`
	Written      bool      `json:"written"`
	SourcesKnown bool      `json:"sources_known"`
}

type planLine struct {
	line  int
	value any
}

func caseObject(value any) (map[string]any, bool) {
	object, ok := value.(map[string]any)
	return object, ok
}

func normalizeCaseValue(value any, language recording.Language) any {
	return recording.NormalizeForLanguage(value, language)
}

func caseIdentity(value any, language recording.Language) string {
	object, ok := caseObject(value)
	if !ok {
		encoded, _ := replayjson.Marshal(normalizeCaseValue(value, language))
		return string(encoded)
	}
	clone := make(map[string]any, len(object))
	for key, item := range object {
		if key == recording.CaseSourceField || key == "module" {
			continue
		}
		clone[key] = item
	}
	encoded, _ := replayjson.Marshal(normalizeCaseValue(clone, language))
	return string(encoded)
}

func caseSourceKind(value any, kept bool) string {
	return recordedSourceKind(value, kept)
}

func isGeneratedCase(value any, kept bool) bool {
	return caseSourceKind(value, kept) == "generated"
}

func nonEmptyKwargs(value map[string]any) (map[string]any, bool) {
	kwargs, ok := value["kwargs"].(map[string]any)
	if !ok || len(kwargs) == 0 {
		return nil, false
	}
	return kwargs, true
}

func mismatchInput(value any) (any, any, bool) {
	object, ok := caseObject(value)
	if !ok {
		return nil, nil, false
	}
	if class, present := object["class"]; present {
		return class, []any{object["ctor"], object["calls"]}, true
	}
	fn, present := object["fn"]
	if !present {
		return nil, nil, false
	}
	args := object["args"]
	if list, ok := args.([]any); ok {
		if kwargs, ok := nonEmptyKwargs(object); ok {
			shown := append(append([]any(nil), list...), kwargs)
			return fn, shown, true
		}
	}
	return fn, args, true
}

// shapeOfCase is the finer-than-kind shape used for generated-case minimization.
func shapeOfCase(value any) string {
	switch typed := value.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(typed)
	case json.Number:
		return numberShape(typed)
	case float32, float64, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		x := numericValue(typed)
		return numberParts(x, isFloatValue(typed))
	case string:
		length := 0
		switch {
		case len(typed) == 0:
			return `""`
		case utf8.RuneCountInString(typed) == 1:
			length = 1
		case utf8.RuneCountInString(typed) <= 8:
			length = 2
		case utf8.RuneCountInString(typed) <= 64:
			length = 3
		default:
			length = 4
		}
		chars := "ascii"
		switch {
		case !isASCII(typed):
			chars = "unicode"
		case strings.TrimSpace(typed) == "":
			chars = "space"
		case strings.TrimSpace(typed) != typed:
			chars = "padded"
		}
		names := map[int]string{1: "1", 2: "short", 3: "medium", 4: "long"}
		return "str:" + chars + ":" + names[length]
	case []any:
		orderSuffix := listOrder(typed)
		if len(typed) <= 4 {
			inner := make([]string, 0, len(typed))
			for _, item := range typed {
				inner = append(inner, shapeOfCase(item))
			}
			return "[" + strings.Join(inner, ",") + "]" + orderSuffix
		}
		inner := make([]string, 0, len(typed))
		for _, item := range typed {
			inner = append(inner, shapeOfCase(item))
		}
		sort.Strings(inner)
		unique := inner[:0]
		for _, item := range inner {
			if len(unique) == 0 || unique[len(unique)-1] != item {
				unique = append(unique, item)
			}
		}
		return "[" + strings.Join(unique, "|") + "…]" + orderSuffix
	case map[string]any:
		if marker, ok := valueMarker(typed); ok {
			inner := typed[marker]
			if text, ok := inner.(string); ok && len(text) <= 16 {
				return marker + ":" + text
			}
			return marker + ":" + shapeOfCase(inner)
		}
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, key := range keys {
			parts = append(parts, key+":"+shapeOfCase(typed[key]))
		}
		return "{" + strings.Join(parts, ",") + "}"
	default:
		return fmt.Sprintf("%T", value)
	}
}

func isASCII(text string) bool {
	for _, r := range text {
		if r > 127 {
			return false
		}
	}
	return true
}

func isFloatValue(value any) bool {
	switch typed := value.(type) {
	case json.Number:
		return strings.ContainsAny(typed.String(), ".eE")
	case float32, float64:
		return true
	default:
		return false
	}
}

func numericValue(value any) float64 {
	switch typed := value.(type) {
	case json.Number:
		x, _ := strconv.ParseFloat(typed.String(), 64)
		return x
	case float32:
		return float64(typed)
	case float64:
		return typed
	case int:
		return float64(typed)
	case int8:
		return float64(typed)
	case int16:
		return float64(typed)
	case int32:
		return float64(typed)
	case int64:
		return float64(typed)
	case uint:
		return float64(typed)
	case uint8:
		return float64(typed)
	case uint16:
		return float64(typed)
	case uint32:
		return float64(typed)
	case uint64:
		return float64(typed)
	default:
		return 0
	}
}

func numberParts(x float64, isFloat bool) string {
	sign := "0"
	if x < 0 {
		sign = "-"
	} else if x > 0 {
		sign = "+"
	}
	whole := "int"
	if isFloat {
		whole = "float"
		if math.Trunc(x) != x {
			whole = "frac"
		}
	}
	size := ""
	abs := x
	if abs < 0 {
		abs = -abs
	}
	if abs >= 9.007199254740992e15 {
		size = "huge"
	} else if abs >= 2.147483648e9 {
		size = "big"
	}
	return whole + sign + size
}

func numberShape(number json.Number) string {
	x, _ := strconv.ParseFloat(number.String(), 64)
	return numberParts(x, isFloatValue(number))
}

func listOrder(items []any) string {
	if len(items) < 2 {
		return ""
	}
	numbers := make([]float64, 0, len(items))
	allNumbers := true
	texts := make([]string, 0, len(items))
	allTexts := true
	for _, item := range items {
		switch typed := item.(type) {
		case json.Number, float32, float64, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
			texts = nil
			allTexts = false
			numbers = append(numbers, numericValue(typed))
		case string:
			if allNumbers {
				allNumbers = false
				numbers = nil
			}
			texts = append(texts, typed)
		default:
			return ""
		}
	}
	up, down := true, true
	if allNumbers {
		for i := 1; i < len(numbers); i++ {
			if numbers[i-1] > numbers[i] {
				up = false
			}
			if numbers[i-1] < numbers[i] {
				down = false
			}
		}
	} else if allTexts {
		for i := 1; i < len(texts); i++ {
			if texts[i-1] > texts[i] {
				up = false
			}
			if texts[i-1] < texts[i] {
				down = false
			}
		}
	} else {
		return ""
	}
	if up {
		return "<"
	}
	if down {
		return ">"
	}
	return "~"
}

func caseSignature(value any, language recording.Language) (string, bool) {
	object, ok := caseObject(value)
	if !ok {
		return "", false
	}
	name, ok := object["fn"].(string)
	if !ok {
		return "", false
	}
	outcome := make(map[string]any, len(object))
	for key, item := range object {
		switch key {
		case "fn", "args", "kwargs", "module", recording.CaseSourceField:
			continue
		}
		outcome[key] = item
	}
	kwargs, _ := object["kwargs"].(map[string]any)
	kwargsParts := make([]string, 0, len(kwargs))
	keys := make([]string, 0, len(kwargs))
	for key := range kwargs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		kwargsParts = append(kwargsParts, key+"="+shapeOfCase(kwargs[key]))
	}
	args, _ := object["args"].([]any)
	argParts := make([]string, 0, len(args))
	for _, arg := range args {
		argParts = append(argParts, shapeOfCase(arg))
	}
	outcomeJSON, _ := replayjson.Marshal(normalizeCaseValue(outcome, language))
	return name + "\x00" + strings.Join(argParts, ",") + "\x00" +
		strings.Join(kwargsParts, ",") + "\x00" + string(outcomeJSON), true
}

func caseKeyForLanguage(name, args any, language recording.Language) string {
	key, _ := replayjson.Marshal([]any{
		normalizeCaseValue(name, language),
		normalizeCaseValue(args, language),
	})
	return string(key)
}

func caseKeysForLanguage(value any, language recording.Language) []string {
	name, args, ok := mismatchInput(value)
	if !ok {
		return nil
	}
	return []string{caseKeyForLanguage(name, args, language)}
}

func listedCaseIDs(lines []planLine, listed []knownfailures.Entry) []int {
	if len(listed) == 0 {
		out := make([]int, len(lines))
		for i := range out {
			out[i] = -1
		}
		return out
	}
	index := map[string]map[string]int{}
	for i, entry := range listed {
		if index[entry.Name] == nil {
			index[entry.Name] = map[string]int{}
		}
		if _, exists := index[entry.Name][entry.Case]; !exists {
			index[entry.Name][entry.Case] = i
		}
	}
	out := make([]int, len(lines))
	for i, line := range lines {
		out[i] = -1
		name, args, ok := mismatchInput(line.value)
		if !ok {
			continue
		}
		nameText, ok := name.(string)
		if !ok {
			continue
		}
		hashes := index[nameText]
		if hashes == nil {
			continue
		}
		if id, ok := hashes[mismatch.Hash(args)]; ok {
			out[i] = id
		}
	}
	return out
}

func caseDisplayName(value any) string {
	object, _ := caseObject(value)
	if fn, ok := object["fn"].(string); ok {
		return fn
	}
	if class, ok := object["class"].(string); ok {
		return class
	}
	return ""
}

// PlanMinimization computes which recorded lines add nothing new. Exact duplicates of earlier
// lines are dropped for every source. Generated repeats by shape are dropped only when sources
// are known, and cases from tests, inputs, fuzz or journals, named known differences, and listed
// known failures are retained.
func PlanMinimization(
	text string,
	kept bool,
	known []map[string]any,
	language recording.Language,
	listed []knownfailures.Entry,
) ([]Dropped, int, error) {
	all := recordedLines(text)
	lines := make([]planLine, 0, len(all))
	for i, line := range all {
		if strings.TrimSpace(line) == "" {
			continue
		}
		value, err := replayjson.Parse([]byte(line))
		if err != nil {
			if i+1 == len(all) {
				return nil, 0, fmt.Errorf("the last line of %s does not parse: a recording may be running; try again when it is done", RecordedCasesFile)
			}
			return nil, 0, fmt.Errorf("%s line %d: %w", RecordedCasesFile, i+1, err)
		}
		lines = append(lines, planLine{line: i + 1, value: value})
	}

	named := map[string]bool{}
	for _, entry := range known {
		if _, hasArgs := entry["args"]; !hasArgs {
			continue
		}
		named[caseKeyForLanguage(entry["fn"], entry["args"], language)] = true
	}
	listedIDs := listedCaseIDs(lines, listed)
	var dropped []Dropped

	type exactKey struct {
		identity string
		listed   int
	}
	exact := map[exactKey]int{}
	stays := make([]bool, len(lines))
	for i := range stays {
		stays[i] = true
	}
	for n, line := range lines {
		key := exactKey{identity: caseIdentity(line.value, language), listed: listedIDs[n]}
		first, seen := exact[key]
		if !seen {
			exact[key] = n
			continue
		}
		gone, stay := n, first
		if isGeneratedCase(lines[first].value, kept) && !isGeneratedCase(line.value, kept) {
			exact[key] = n
			gone, stay = first, n
		}
		stays[gone] = false
		dropped = append(dropped, Dropped{
			Line:     lines[gone].line,
			Function: caseDisplayName(lines[gone].value),
			Reason:   "exact duplicate",
			SameAs:   lines[stay].line,
			Source:   caseSourceKind(lines[gone].value, kept),
		})
	}

	shapes := map[string]int{}
	for n, line := range lines {
		if !stays[n] || isGeneratedCase(line.value, kept) {
			continue
		}
		if signature, ok := caseSignature(line.value, language); ok {
			if _, exists := shapes[signature]; !exists {
				shapes[signature] = line.line
			}
		}
	}
	for n, line := range lines {
		if !stays[n] || !isGeneratedCase(line.value, kept) {
			continue
		}
		signature, ok := caseSignature(line.value, language)
		if !ok {
			continue
		}
		first, seen := shapes[signature]
		if !seen {
			shapes[signature] = line.line
			continue
		}
		protected := listedIDs[n] >= 0
		if !protected {
			for _, key := range caseKeysForLanguage(line.value, language) {
				if named[key] {
					protected = true
					break
				}
			}
		}
		if !protected {
			dropped = append(dropped, Dropped{
				Line:     line.line,
				Function: caseDisplayName(line.value),
				Reason:   "same shape and outcome",
				SameAs:   first,
				Source:   caseSourceKind(line.value, kept),
			})
		}
	}
	sort.Slice(dropped, func(i, j int) bool { return dropped[i].Line < dropped[j].Line })
	return dropped, len(lines), nil
}

func manifestLanguage(crateDir string) (recording.Language, error) {
	path := filepath.Join(crateDir, RecordedManifestFile)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return recording.LangTS, nil
	}
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", path, err)
	}
	var manifest map[string]any
	if err := json.Unmarshal(data, &manifest); err != nil {
		return "", fmt.Errorf("reading %s: %w", path, err)
	}
	raw, _ := manifest["language"].(string)
	switch strings.ToLower(raw) {
	case "", "ts", "typescript", "javascript", "js":
		return recording.LangTS, nil
	case "python", "py":
		return recording.LangPython, nil
	case "c":
		return recording.LangC, nil
	case "go":
		return recording.LangGo, nil
	case "ruby":
		return recording.LangRuby, nil
	case "java":
		return recording.LangJava, nil
	case "kotlin":
		return recording.LangKotlin, nil
	case "php":
		return recording.LangPhp, nil
	case "csharp", "c#":
		return recording.LangCSharp, nil
	case "powershell":
		return recording.LangPowerShell, nil
	case "swift":
		return recording.LangSwift, nil
	default:
		return "", fmt.Errorf("reading %s: unknown language %q", path, raw)
	}
}

// MinimizeCrate computes (and with write, applies) cases --minimize. Kept lines are written byte
// for byte, and recorded-from.json is rehashed so the recording stays trusted.
func MinimizeCrate(crateDir string, write bool) (Minimized, error) {
	path := filepath.Join(crateDir, RecordedCasesFile)
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return Minimized{}, fmt.Errorf("no %s in %s (run `golang-anything record` first)", RecordedCasesFile, crateDir)
	}
	// A write replaces the recording and then rehashes it. Hold the crate's
	// recording lock so a fuzz or record run cannot overlap that, and recover a
	// round that was killed before planning what to drop. A dry run writes
	// nothing and leaves a live recording alone.
	if write {
		unlock, err := restore.TakeRecovered(crateDir)
		if err != nil {
			return Minimized{}, err
		}
		defer unlock()
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Minimized{}, fmt.Errorf("reading %s: %w", path, err)
	}
	if !utf8.Valid(raw) {
		return Minimized{}, fmt.Errorf("reading %s: stream did not contain valid UTF-8", path)
	}
	text := string(raw)
	kept := recording.SourcesKept(crateDir)
	language, err := manifestLanguage(crateDir)
	if err != nil {
		return Minimized{}, err
	}
	// A file that does not parse names no case, so treating it as empty would drop the cases it
	// lists: refuse it before planning or rewriting.
	known, err := recording.KnownDiffs(crateDir)
	if err != nil {
		return Minimized{}, err
	}
	listed, err := knownfailures.Read(crateDir)
	if err != nil {
		return Minimized{}, err
	}
	dropped, cases, err := PlanMinimization(text, kept, known, language, listed)
	if err != nil {
		return Minimized{}, err
	}
	written := false
	if write && len(dropped) > 0 {
		gone := make(map[int]bool, len(dropped))
		for _, item := range dropped {
			gone[item.Line] = true
		}
		var out strings.Builder
		out.Grow(len(text))
		for i, line := range recordedLines(text) {
			if strings.TrimSpace(line) == "" || gone[i+1] {
				continue
			}
			out.WriteString(line)
			out.WriteByte('\n')
		}
		tmp := filepath.Join(crateDir, fmt.Sprintf(".%s.minimize.%d.tmp", RecordedCasesFile, os.Getpid()))
		if err := os.WriteFile(tmp, []byte(out.String()), 0o644); err != nil {
			return Minimized{}, fmt.Errorf("writing %s: %w", tmp, err)
		}
		if err := os.Rename(tmp, path); err != nil {
			_ = os.Remove(tmp)
			return Minimized{}, fmt.Errorf("writing %s: %w", path, err)
		}
		if err := recording.RehashCases(crateDir, text, map[string]any{
			"dropped": len(dropped),
			"from":    cases,
		}); err != nil {
			return Minimized{}, err
		}
		written = true
	}
	if dropped == nil {
		dropped = []Dropped{}
	}
	return Minimized{
		Schema:       "golang-anything/minimize@1",
		File:         path,
		Cases:        cases,
		Kept:         cases - len(dropped),
		Dropped:      dropped,
		Written:      written,
		SourcesKnown: kept,
	}, nil
}

// MinimizeText renders a minimization report: largest function groups first, at most twenty
// dropped lines per function, and a warning that stateful calls can make dropping unsafe.
func MinimizeText(report Minimized) string {
	var out strings.Builder
	noun := "cases"
	if report.Cases == 1 {
		noun = "case"
	}
	fmt.Fprintf(&out, "%s: %d of %d %s add nothing new\n", report.File, len(report.Dropped), report.Cases, noun)
	if !report.SourcesKnown {
		out.WriteString(
			"This recording does not say where its cases came from (recorded before sources were " +
				"kept): only exact duplicates are dropped. Record again to drop generated cases that " +
				"repeat a shape and outcome.\n",
		)
	}
	byFn := map[string][]Dropped{}
	for _, item := range report.Dropped {
		byFn[item.Function] = append(byFn[item.Function], item)
	}
	names := make([]string, 0, len(byFn))
	for name := range byFn {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if len(byFn[names[i]]) != len(byFn[names[j]]) {
			return len(byFn[names[i]]) > len(byFn[names[j]])
		}
		return names[i] < names[j]
	})
	for _, name := range names {
		items := byFn[name]
		fmt.Fprintf(&out, "\n%s: %d dropped\n", name, len(items))
		for i, item := range items {
			if i >= 20 {
				fmt.Fprintf(&out, "  ... and %d more\n", len(items)-20)
				break
			}
			fmt.Fprintf(&out, "  line %d: %s, %s (same as line %d)\n",
				item.Line, item.Source, item.Reason, item.SameAs)
		}
	}
	if report.Written {
		left := "cases"
		if report.Kept == 1 {
			left = "case"
		}
		fmt.Fprintf(&out,
			"\nWrote %s: %d %s left. If the original keeps state between calls, record again "+
				"instead: the cases left were recorded after the dropped ones ran.\n",
			RecordedCasesFile, report.Kept, left,
		)
	} else if len(report.Dropped) > 0 {
		out.WriteString("\nNothing written: run again with --write to drop them.\n")
	}
	return out.String()
}
