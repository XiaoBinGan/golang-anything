package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// This file ports the pure half of upstream src/harness/sweep.rs: the report
// shapes, input validation, size planning, and the check that a requested
// batch size fits the function's own recorded calls. sweep_run.go adds the
// run orchestration over a SweepHost, which supplies the project inspection,
// generated loader and JS timing stages.

// Sample is one timed size: the scalar JS path and the batch path side by side.
type Sample struct {
	OriginalNS float64 `json:"original_ns"`
	BatchNS    float64 `json:"batch_ns"`
}

// Row is one tested batch size in the timing report.
type Row struct {
	Size       int      `json:"size"`
	Tail       int      `json:"tail"`
	OriginalNS float64  `json:"original_ns"`
	BatchNS    float64  `json:"batch_ns"`
	Speedup    float64  `json:"speedup"`
	Wins       int      `json:"wins"`
	Samples    []Sample `json:"samples"`
}

// Timings is the measurement body of a sweep report.
type Timings struct {
	Cases           int   `json:"cases"`
	Trials          int   `json:"trials"`
	RecommendedSize *int  `json:"recommended_size"`
	Rows            []Row `json:"rows"`
}

// Report is a complete batch-sweep report. Schema, function, parameter,
// original file, machine and notes are the header; the timing fields are
// flattened into the same JSON object, as upstream's serde(flatten) does.
type Report struct {
	Schema       string   `json:"schema"`
	Function     string   `json:"function"`
	Parameter    string   `json:"parameter"`
	OriginalFile string   `json:"original_file"`
	Machine      Machine  `json:"machine"`
	Notes        []string `json:"notes"`
	Timings
}

// Input says which command asked for the sweep, so a bad function name gets
// that command's own hint. It mirrors upstream sweep::Input.
type Input int

const (
	// InputCLI is the --batch-sweep command line flag.
	InputCLI Input = iota
	// InputMCP is the batch_sweep tool.
	InputMCP
)

// ValidateFunction accepts a bare, non-empty function name. A function with
// the parameter attached after a colon is rejected with a hint that names the
// right spelling for the caller's input.
func ValidateFunction(function string, input Input) error {
	name := function
	if before, _, ok := strings.Cut(function, ":"); ok {
		name = before
	}
	name = strings.TrimSpace(name)
	if name == "" {
		if input == InputMCP {
			return errors.New("`batch_sweep` must be a non-empty function name")
		}
		return errors.New("--batch-sweep needs a non-empty function name")
	}
	if strings.Contains(function, ":") {
		if input == InputMCP {
			return fmt.Errorf("`batch_sweep` must be the function name alone; use \"batch_sweep\": %s", jsonString(name))
		}
		return fmt.Errorf("batch sweep takes the function name alone; use --batch-sweep %s", quoteArg(name))
	}
	return nil
}

// jsonString renders s the way serde_json::to_string does: valid JSON with
// real UTF-8 characters left readable and only the necessary escapes.
func jsonString(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(buf.String(), "\n")
}

// quoteArg is the POSIX form of upstream's cli_arg for a suggested command:
// plain words stay bare, anything else is single quoted with embedded quotes
// escaped. Native Windows has a PowerShell/cmd spelling; this port uses the
// POSIX one.
func quoteArg(word string) string {
	plain := word != ""
	for _, r := range word {
		// Rust's char::is_alphanumeric covers Unicode numbers and
		// Other_Alphabetic characters, not just letters and decimal digits.
		alphanumeric := unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.Other_Alphabetic, r)
		if !alphanumeric && !strings.ContainsRune("-_./=:,+@%", r) {
			plain = false
			break
		}
	}
	if plain {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

// Sizes parses a comma-separated list of positive, distinct batch sizes. A nil
// list is no request and yields no sizes. At most 16 sizes are allowed; the
// same messages as upstream are kept, including its combined bound message
// for zero and repeated sizes.
func Sizes(list *string) ([]int, error) {
	sizes := []int{}
	if list == nil {
		return sizes, nil
	}
	for _, raw := range strings.Split(*list, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || n < 0 {
			return nil, errors.New("batch sizes must be comma-separated positive integers")
		}
		if !(n > 0 && len(sizes) < 16 && !slices.Contains(sizes, n)) {
			return nil, errors.New("use at most 16 different positive batch sizes")
		}
		sizes = append(sizes, n)
	}
	return sizes, nil
}

// CheckSizes rejects a requested size above the function's own recorded
// calls, counted the way the JS driver counts them: calls to that free
// function only, never a class method. nil recording means there is no
// recording to check. Malformed lines are errors, not silently skipped.
func CheckSizes(recording *string, function string, sizes []int) error {
	if recording == nil {
		return nil
	}
	calls := 0
	for _, line := range strings.Split(*recording, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var row map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			return fmt.Errorf("cases.jsonl:0: %w", err)
		}
		rawFn, hasFn := row["fn"]
		var fn string
		if !hasFn || json.Unmarshal(rawFn, &fn) != nil {
			continue
		}
		_, hasClass := row["class"]
		if fn == function && !hasClass {
			calls++
		}
	}
	for _, size := range sizes {
		if size <= calls {
			continue
		}
		if calls == 0 {
			return fmt.Errorf("`%s` has no recorded calls, so batch size %d cannot run. Record it first", function, size)
		}
		plural := "s"
		if calls == 1 {
			plural = ""
		}
		return fmt.Errorf("batch size %d is more than the %d recorded call%s of `%s`. Use sizes from 1 to %d", size, calls, plural, function, calls)
	}
	return nil
}

// Lines renders the report as the plain-text table upstream prints. It starts
// with the machine lines, quotes any verification notes, then the measured
// rows and the sustained-win rule.
func (r Report) Lines() []string {
	t := r.Timings
	lines := MachineLines(r.Machine)
	lines = append(lines, r.Notes...)
	lines = append(lines, fmt.Sprintf("JavaScript baseline from %s", r.OriginalFile))
	lines = append(lines, fmt.Sprintf(
		"%s over %d recorded calls, batching %s. Includes construction, packing and readback.",
		r.Function, t.Cases, r.Parameter))
	lines = append(lines, "size   tail   JS ns/item   batch ns/item   speedup   wins")
	for _, row := range t.Rows {
		lines = append(lines, fmt.Sprintf(
			"%4d   %4d   %10.2f   %13.2f   %6.2fx   %d/%d",
			row.Size, row.Tail, row.OriginalNS, row.BatchNS, row.Speedup, row.Wins, t.Trials))
	}
	if t.RecommendedSize != nil {
		lines = append(lines, fmt.Sprintf("Smallest sustained win among tested sizes: %d.", *t.RecommendedSize))
	} else {
		lines = append(lines, "No sustained win at the tested sizes. Keep the scalar JS path for this workload.")
	}
	lines = append(lines, "A sustained win needs at least 4/5 faster trials and 1.05x median paired speedup at this size and every larger tested size.")
	return lines
}
