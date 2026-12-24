// Package delivery bounds what an agent reads and keeps what was left out retrievable.
//
// A compact JSON result over the delivery budget is represented by a summary view with
// `delivery` facts pointing at the complete result. The complete bytes are retained under their
// SHA-256 and can be selected with a JSON pointer, filtered and paged by the result command and
// tool. Delivery never refuses the underlying work: it only chooses the view the caller reads.
package delivery

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
)

const (
	// DefaultBudgetBytes is the compact JSON size an automatic delivery may take before the
	// summary view is returned instead.
	DefaultBudgetBytes = 32_768
	// BudgetEnv sets the budget for CLI and MCP deliveries. Use 0 to turn the budget off.
	BudgetEnv = "GOLANG_ANYTHING_RESULT_BUDGET_BYTES"
	// bytesPerToken is the estimate used in delivery facts; dense JSON is about 3 bytes/token.
	bytesPerToken = 3

	// CacheCap is the total bytes retained results may occupy.
	CacheCap = 256 << 20
	// Envelope is the minimum room a result page reserves for metadata around its items.
	Envelope = 1024
)

// summaryRows are tried in order until a summary fits the budget.
var summaryRows = [...]int{50, 20, 10, 5, 2, 0}

// Detail selects which delivery the caller reads.
type Detail string

const (
	// DetailAuto returns the complete result when it fits, its summary otherwise.
	DetailAuto Detail = "auto"
	// DetailSummary returns the summary view whatever its size.
	DetailSummary Detail = "summary"
	// DetailComplete returns everything in one answer whatever its size.
	DetailComplete Detail = "complete"
)

// ParseDetail parses the values accepted by CLI flags and the MCP tool schema.
func ParseDetail(value string) (Detail, error) {
	switch Detail(value) {
	case DetailAuto:
		return DetailAuto, nil
	case DetailSummary:
		return DetailSummary, nil
	case DetailComplete:
		return DetailComplete, nil
	default:
		return "", fmt.Errorf("`detail` must be auto, summary or complete, not `%s`", value)
	}
}

// Budget is the delivery budget in bytes and where it came from. A nil Bytes means every result
// is delivered complete unless the caller explicitly asks for a summary.
type Budget struct {
	Bytes  *int
	Source string
}

// BudgetFromEnv reads the budget configured for this process.
func BudgetFromEnv() Budget {
	seed, ok := os.LookupEnv(BudgetEnv)
	if !ok {
		return BudgetFromSeed(nil)
	}
	return BudgetFromSeed(&seed)
}

// BudgetFromSeed builds a budget from an optional environment-style seed. An absent or empty
// seed selects the default, 0 turns the budget off, and any other non-negative whole number is
// the limit. A malformed seed also turns the budget off and records why instead of guessing.
func BudgetFromSeed(seed *string) Budget {
	if seed == nil {
		return Budget{Bytes: intPtr(DefaultBudgetBytes), Source: "default"}
	}
	value := strings.TrimSpace(*seed)
	if value == "" {
		return Budget{Bytes: intPtr(DefaultBudgetBytes), Source: "default"}
	}
	n, err := strconv.Atoi(value)
	if err == nil && n == 0 {
		return Budget{Source: BudgetEnv + "=0: off"}
	}
	if err == nil && n > 0 {
		return Budget{Bytes: intPtr(n), Source: BudgetEnv}
	}
	return Budget{Source: fmt.Sprintf("%s=%q is not a whole number of bytes: off, so results are delivered complete", BudgetEnv, value)}
}

func intPtr(n int) *int { return &n }

func (b Budget) limit() (int, bool) {
	if b.Bytes == nil {
		return 0, false
	}
	return *b.Bytes, true
}

// HasSummary reports whether a tool has a compact summary view.
func HasSummary(tool string) bool {
	switch tool {
	case "analyze", "obligations", "obligations_check":
		return true
	default:
		return false
	}
}

func viewSchema(tool string, complete any) (string, bool) {
	if !HasSummary(tool) {
		return "", false
	}
	schema := "golang-anything/" + tool + "@1"
	if object, ok := complete.(map[string]any); ok {
		if named, ok := object["schema"].(string); ok && named != "" {
			schema = named
		}
	}
	if name, version, found := strings.Cut(schema, "@"); found {
		return name + "-summary@" + version, true
	}
	return schema + "-summary", true
}

// Deliver returns a tool's result as the caller should read it: complete when it fits the budget
// or complete was asked for, otherwise its summary view and delivery facts leading to the rest.
// A tool without a summary view is delivered complete.
func Deliver(tool string, complete any, detail Detail, budget Budget) (any, error) {
	return deliver(tool, complete, detail, budget, ResultsDir)
}

func deliver(tool string, complete any, detail Detail, budget Budget, dir func() (string, error)) (any, error) {
	if _, err := ParseDetail(string(detail)); err != nil {
		return nil, err
	}
	if detail == DetailComplete {
		return complete, nil
	}
	schema, ok := viewSchema(tool, complete)
	if !ok {
		return complete, nil
	}
	text, err := json.Marshal(complete)
	if err != nil {
		return nil, err
	}
	if limit, bounded := budget.limit(); detail == DetailAuto && (!bounded || len(text) <= limit) {
		return complete, nil
	}

	var kept Retained
	var keptErr error
	cacheDir, err := dir()
	if err == nil {
		kept, keptErr = Retain(cacheDir, text)
	} else {
		keptErr = err
	}

	var omitted []any
	for _, rows := range summaryRows {
		view, left, err := summary(tool, text, schema, rows)
		if err != nil {
			return nil, err
		}
		object, ok := view.(map[string]any)
		if !ok {
			object = map[string]any{"summary": view}
		}
		object["delivery"] = deliveryFacts(text, budget, left, kept, keptErr, detail)
		size, err := json.Marshal(object)
		if err != nil {
			return nil, err
		}
		omitted = left
		if limit, bounded := budget.limit(); !bounded || len(size) <= limit {
			return object, nil
		}
	}
	if omitted == nil {
		omitted = []any{}
	}
	// Even the smallest summary is over the budget: facts alone, with the way to page.
	return map[string]any{
		"schema":   schema,
		"delivery": deliveryFacts(text, budget, omitted, kept, keptErr, detail),
	}, nil
}

func deliveryFacts(text []byte, budget Budget, omitted []any, kept Retained, keptErr error, detail Detail) map[string]any {
	first := ""
	if len(omitted) > 0 {
		if row, ok := omitted[0].(map[string]any); ok {
			first, _ = row["at"].(string)
		}
	}
	why := "the complete result is " + strconv.Itoa(len(text)) + " bytes (about " +
		strconv.Itoa((len(text)+bytesPerToken-1)/bytesPerToken) + " tokens), over the delivery budget of " +
		strconv.Itoa(valueOrZero(budget.Bytes)) + " bytes"
	if detail == DetailSummary {
		why = "the summary was asked for"
	}
	if omitted == nil {
		omitted = []any{}
	}
	facts := map[string]any{
		"complete":                  false,
		"budget_bytes":              budgetValue(budget.Bytes),
		"budget_source":             budget.Source,
		"complete_bytes":            len(text),
		"estimated_complete_tokens": (len(text) + bytesPerToken - 1) / bytesPerToken,
		"omitted":                   omitted,
	}
	if keptErr == nil {
		arguments := map[string]any{"id": kept.ID}
		if first != "" {
			arguments["pointer"] = first
		}
		facts["result_id"] = kept.ID
		facts["retained"] = kept.Path
		facts["next"] = map[string]any{"tool": "result", "arguments": arguments}
		command := "golang-anything result " + kept.ID
		if first != "" {
			command += " --pointer " + first
		}
		facts["cli"] = command
		facts["note"] = "This is the summary: " + why + ". Every list above holds its first items, each with " +
			"`at`, its JSON pointer in the complete result; `omitted` counts what was left out. " +
			"Read any part with the `result` tool (`next` is the call for the first list left out; " +
			"`pointer` selects, `match` filters a list by its fields, `offset` pages it), or call " +
			"again with `detail: \"complete\"` for everything at once. The complete result is kept for 7 days."
	} else {
		facts["retained"] = nil
		facts["retention_failure"] = keptErr.Error()
		facts["rerun"] = map[string]any{"detail": "complete"}
		facts["note"] = "This is the summary: " + why + ", and it could not be kept for `result` " +
			"(`retention_failure`). Call again with `detail: \"complete\"` (CLI `--detail complete`) " +
			"for everything at once."
	}
	return facts
}

func valueOrZero(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}

func budgetValue(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}

// summary decodes a fresh copy of the complete result, applies tool-specific compaction, makes a
// summary schema and trims lists to rows items. Each call gets a new copy because trim edits it.
func summary(tool string, complete []byte, schema string, rows int) (any, []any, error) {
	view, err := decodeJSON(complete)
	if err != nil {
		return nil, nil, err
	}
	if tool == "analyze" {
		if object, ok := view.(map[string]any); ok {
			compactAnalyze(object)
		}
	}
	omitted := []any{}
	object, ok := view.(map[string]any)
	if !ok {
		return view, omitted, nil
	}
	object["schema"] = schema
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		at := "/" + escapePointer(key)
		object[key] = trim(object[key], at, rows, 1, &omitted)
	}
	return object, omitted, nil
}

// compactAnalyze keeps what an agent needs to choose a unit and counts the rest. Units are ordered
// as the plan recommends them: start_here first, then by priority, with `at` still addressing the
// original array.
func compactAnalyze(view map[string]any) {
	start := map[string]int{}
	if values, ok := view["start_here"].([]any); ok {
		position := 0
		for _, value := range values {
			if id, ok := value.(string); ok {
				if _, exists := start[id]; !exists {
					start[id] = position
					position++
				}
			}
		}
	}
	if packages, ok := view["packages"].([]any); ok {
		for i, value := range packages {
			pkg, ok := value.(map[string]any)
			if !ok {
				continue
			}
			count := 0
			if units, present := pkg["units"]; present {
				if list, ok := units.([]any); ok {
					count = len(list)
				}
				delete(pkg, "units")
			}
			if _, present := pkg["unit_count"]; !present {
				pkg["unit_count"] = count
			}
			pkg["at"] = fmt.Sprintf("/packages/%d", i)
		}
	}
	units, ok := view["units"].([]any)
	if !ok {
		return
	}
	type ranked struct {
		index    int
		row      map[string]any
		rank     int
		priority int
	}
	rows := make([]ranked, 0, len(units))
	for i, value := range units {
		unit, _ := value.(map[string]any)
		row := unitRow(unit, i)
		rank := len(start) + 1
		if id, ok := row["id"].(string); ok {
			if position, found := start[id]; found {
				rank = position
			}
		}
		rows = append(rows, ranked{index: i, row: row, rank: rank, priority: jsonInt(row["priority"])})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].rank != rows[j].rank {
			return rows[i].rank < rows[j].rank
		}
		if rows[i].priority != rows[j].priority {
			return rows[i].priority > rows[j].priority
		}
		return rows[i].index < rows[j].index
	})
	compact := make([]any, 0, len(rows))
	for _, row := range rows {
		compact = append(compact, row.row)
	}
	view["units"] = compact
}

func unitRow(unit map[string]any, index int) map[string]any {
	row := map[string]any{
		"id": unit["id"],
		"at": fmt.Sprintf("/units/%d", index),
	}
	for _, key := range []string{
		"package", "wave", "status", "readiness", "priority", "loc", "bridge", "bridgeable",
		"parse_errors", "direct_tests", "fan_in", "seam",
	} {
		if value, ok := unit[key]; ok {
			row[key] = value
		}
	}
	if exports, ok := unit["exports"].([]any); ok {
		row["exports"] = len(exports)
	} else if value, ok := unit["exports"]; ok {
		row["exports"] = value
	}
	if files, ok := unit["files"].([]any); ok {
		row["file_count"] = len(files)
	} else {
		row["file_count"] = 0
	}
	risks := []any{}
	if values, ok := unit["risks"].([]any); ok {
		for _, value := range values {
			risk, ok := value.(map[string]any)
			if !ok {
				continue
			}
			entry := map[string]any{}
			for _, key := range []string{"kind", "weight"} {
				if field, present := risk[key]; present {
					entry[key] = field
				}
			}
			count := 0
			if lines, ok := risk["lines"].([]any); ok {
				count = len(lines)
			} else if lines, ok := risk["samples"].([]any); ok {
				count = len(lines)
			} else if number, ok := risk["count"]; ok {
				count = jsonInt(number)
			}
			entry["count"] = count
			risks = append(risks, entry)
		}
	}
	row["risks"] = risks
	status, _ := unit["status"].(string)
	if status == "blocked" || status == "keep" {
		row["notes"] = unit["notes"]
	} else {
		count := 0
		if notes, ok := unit["notes"].([]any); ok {
			count = len(notes)
		}
		row["note_count"] = count
	}
	return row
}

func jsonInt(value any) int {
	switch number := value.(type) {
	case json.Number:
		if i, err := number.Int64(); err == nil {
			return int(i)
		}
		if f, err := number.Float64(); err == nil {
			return int(f)
		}
	case int:
		return number
	case int64:
		return int(number)
	case float64:
		return int(number)
	}
	return 0
}

// trim keeps the first rows items of lists in the result's first two levels, or the first rows of
// each family when items have one, so every family shows. Each kept object gets `at`, its JSON
// pointer in the complete result; omitted lists are recorded with total and listed counts.
func trim(value any, at string, rows, depth int, omitted *[]any) any {
	switch node := value.(type) {
	case []any:
		total := len(node)
		seen := map[string]int{}
		taken := make([]any, 0, total)
		for i, item := range node {
			family := ""
			if object, ok := item.(map[string]any); ok {
				family, _ = object["family"].(string)
			}
			if seen[family] >= rows {
				continue
			}
			seen[family]++
			if object, ok := item.(map[string]any); ok {
				if _, present := object["at"]; !present {
					object["at"] = fmt.Sprintf("%s/%d", at, i)
				}
			}
			taken = append(taken, item)
		}
		if len(taken) < total {
			*omitted = append(*omitted, map[string]any{"at": at, "total": total, "listed": len(taken)})
		}
		return taken
	case map[string]any:
		if depth >= 2 {
			return node
		}
		keys := make([]string, 0, len(node))
		for key := range node {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			node[key] = trim(node[key], at+"/"+escapePointer(key), rows, depth+1, omitted)
		}
		return node
	default:
		return value
	}
}

// escapePointer escapes one reference token of an RFC 6901 JSON pointer.
func escapePointer(key string) string {
	return strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
}

func decodeJSON(raw []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("trailing data after the JSON value")
		}
		return nil, fmt.Errorf("trailing data after the JSON value: %w", err)
	}
	return value, nil
}
