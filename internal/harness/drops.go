package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// This file ports the driver-side drop accounting from upstream src/harness.rs.
// A driver may skip an input, mark it inapplicable, or stop before reaching it;
// those inputs are named by function and digest, never by value, so a dropped
// listing cannot carry a secret.

const (
	// WorkDir is the crate's generated work folder.
	WorkDir = "work"
	// DroppedFile records the inputs a driver did not record.
	DroppedFile = "dropped.json"
	// TimedOutFile records the inputs the original ran past the time limit on.
	TimedOutFile = "timed-out.json"

	// NotEncoded is the reason for an input the driver skipped because its
	// result could not be encoded as JSON or its arguments did not decode.
	NotEncoded = "not recorded: the driver skipped it (its result could not be encoded as JSON, or the arguments did not decode)"
	// NotRun is the reason for an input after the point where the original ended
	// the run early.
	NotRun = "not run: the original ended the run early (exit, abort)"
	// Ended is the reason for an input the original ended the process with an
	// error status on.
	Ended = "not recorded: the original ended the process with an error status on it (exit, abort)"
	// Inapplicable is the reason for arguments that do not fit the original's
	// parameter types and therefore cannot be passed to it.
	Inapplicable = "not recorded: the arguments do not fit the original's parameter types, so it cannot be called with them"
	// TooLarge is the reason for an input whose result was not recorded because
	// the line for it was over the per-case size limit.
	TooLarge = "not recorded: its recorded line is over the size limit for one case (RUST_ANYTHING_CASE_MAX_BYTES, 64 MiB by default)"
)

// DroppedCase names an input a driver did not record. The input is a digest,
// not its value.
type DroppedCase struct {
	Kind     string `json:"kind"`
	Function string `json:"function"`
	Input    string `json:"input"`
}

// DroppedCaseFor names value as an omitted input of the given kind. It is the
// Go form of upstream's dropped_case: Function is the case's fn or class and
// Input is the 16-hex-digit FNV-1a digest of its canonical JSON.
func DroppedCaseFor(kind string, value map[string]any) DroppedCase {
	return DroppedCase{
		Kind:     kind,
		Function: caseName(value),
		Input:    caseDigest(value),
	}
}

// caseDigest is the FNV-1a digest of a case's compact JSON. Encoding a map sorts
// its keys, as serde_json's map does, so the same case hashes alike in both
// implementations for ordinary JSON values.
func caseDigest(value any) string {
	raw, err := compactJSON(value)
	if err != nil {
		// Inputs are decoded or generated JSON; an unencodable Go value has no
		// upstream counterpart. Leave the digest empty rather than risk writing
		// any part of the value into a listing meant to be value-free.
		return ""
	}
	var hash uint64 = 0xcbf29ce484222325
	for _, b := range raw {
		hash ^= uint64(b)
		hash *= 0x100000001b3
	}
	return fmt.Sprintf("%016x", hash)
}

// compactJSON encodes value without the Encoder's trailing newline and without
// HTML escaping, matching serde_json for the characters that ordinarily occur.
func compactJSON(value any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return nil, err
	}
	raw := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	// encoding/json escapes U+2028 and U+2029 for JavaScript compatibility,
	// while serde_json writes their UTF-8 bytes. A digest must use the same
	// spelling on both sides, so put the characters back.
	raw = bytes.ReplaceAll(raw, []byte(`\u2028`), []byte("\u2028"))
	raw = bytes.ReplaceAll(raw, []byte(`\u2029`), []byte("\u2029"))
	return raw, nil
}

// caseName is the name a case is listed under: fn, then class, else "?".
func caseName(value map[string]any) string {
	if name, ok := value["fn"].(string); ok {
		return name
	}
	if name, ok := value["class"].(string); ok {
		return name
	}
	return "?"
}

// lineIs reports whether line is the driver's line for the input case: the same
// function or class with the same inputs. A function compares args and kwargs;
// a class compares ctor and calls. The outcome is deliberately not compared.
func lineIs(value, line map[string]any) bool {
	if caseName(value) != caseName(line) {
		return false
	}
	if _, isClass := value["class"]; isClass {
		return jsonValuesEqual(value["ctor"], line["ctor"]) && jsonValuesEqual(value["calls"], line["calls"])
	}
	return jsonValuesEqual(value["args"], line["args"]) && jsonValuesEqual(value["kwargs"], line["kwargs"])
}

// jsonValuesEqual compares two JSON-shaped values after canonical encoding.
// This lets generated Go numbers (int, float64) compare with the json.Number
// values decoded from a driver's output.
func jsonValuesEqual(a, b any) bool {
	left, leftErr := compactJSON(a)
	right, rightErr := compactJSON(b)
	return leftErr == nil && rightErr == nil && bytes.Equal(left, right)
}

// AccountFor compares what a driver was given (cases, of which it started the
// first reached) with the lines it wrote, and returns every input it neither
// recorded nor was stopped on. Inputs after reached are NotRun. Invalid input
// positions that were reached are Inapplicable. Remaining missing inputs are
// NotEncoded; when the written lines cannot be aligned exactly, the count is
// still exact and unnamed entries fill the remainder. This is the Go form of
// upstream's account_for.
func AccountFor(cases []map[string]any, written string, reached int, invalid []int) []DroppedCase {
	skipped := make(map[int]string, len(invalid))
	for _, index := range invalid {
		skipped[index] = Inapplicable
	}
	return accountForSkipped(cases, written, reached, skipped)
}

// accountForSkipped is AccountFor with the reason each reached input has no
// line. Upstream uses this form so a driver that marks an input invalid and one
// that marks it too large keep distinct reasons in the dropped listing.
func accountForSkipped(cases []map[string]any, written string, reached int, skipped map[int]string) []DroppedCase {
	if reached < 0 {
		reached = 0
	}
	if reached > len(cases) {
		reached = len(cases)
	}
	reachedSkipped := make(map[int]string, len(skipped))
	for index, kind := range skipped {
		if index < 0 || index >= reached {
			continue
		}
		if kind == "" {
			kind = Inapplicable
		}
		reachedSkipped[index] = kind
	}
	sortedInvalid := make([]int, 0, len(reachedSkipped))
	for index := range reachedSkipped {
		sortedInvalid = append(sortedInvalid, index)
	}
	sort.Ints(sortedInvalid)

	dropped := make([]DroppedCase, 0)
	for _, value := range cases[reached:] {
		dropped = append(dropped, DroppedCaseFor(NotRun, value))
	}
	for _, index := range sortedInvalid {
		dropped = append(dropped, DroppedCaseFor(reachedSkipped[index], cases[index]))
	}

	lines := make([]string, 0)
	for _, line := range rustLines(written) {
		if line != "" {
			lines = append(lines, line)
		}
	}
	// A driver writes one line for each input it starts, except those it marked
	// invalid or too large.
	if len(lines)+len(sortedInvalid) >= reached {
		return dropped
	}

	parsed := make([]map[string]any, 0, len(lines))
	for _, line := range lines {
		value, err := parseDeep(line)
		if err != nil {
			continue
		}
		object, _ := value.(map[string]any)
		parsed = append(parsed, object)
	}

	found := make([]DroppedCase, 0)
	at := 0
	for index := 0; index < reached; index++ {
		if _, ok := reachedSkipped[index]; ok {
			continue
		}
		var line map[string]any
		if at < len(parsed) {
			line = parsed[at]
		}
		if at >= len(parsed) {
			found = append(found, DroppedCaseFor(NotEncoded, cases[index]))
			continue
		}
		end := min(index+257, reached)
		later := false
		for next := index + 1; next < end; next++ {
			if _, ok := reachedSkipped[next]; ok {
				continue
			}
			if lineIs(cases[next], line) {
				later = true
				break
			}
		}
		if lineIs(cases[index], line) || (!later && caseName(cases[index]) == caseName(line)) {
			at++
		} else {
			found = append(found, DroppedCaseFor(NotEncoded, cases[index]))
		}
	}

	// The alignment is exact only when the lines echo their inputs; the count is
	// always right. Truncate to the count and pad unnamed entries when parsing
	// could not tie an entry to its input.
	missing := reached - len(sortedInvalid) - len(lines)
	if missing < 0 {
		missing = 0
	}
	if len(found) > missing {
		found = found[:missing]
	}
	for len(found) < missing {
		found = append(found, DroppedCase{Kind: NotEncoded, Function: "?", Input: ""})
	}
	return append(dropped, found...)
}

// DroppedMessage lists the generated inputs a recording lost by function and
// digest. It shows the first 20 and summarises the rest, as upstream's
// dropped_message does, so a refusal stays readable and never carries a value.
func DroppedMessage(generated int, dropped []DroppedCase) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d of %d generated inputs are not in the recording, so no port is ever checked against them:", len(dropped), generated)
	for i, item := range dropped {
		if i == 20 {
			fmt.Fprintf(&b, "\n  ... and %d more", len(dropped)-20)
			break
		}
		fmt.Fprintf(&b, "\n  - %s (input %s): %s", item.Function, item.Input, item.Kind)
	}
	return b.String()
}

// DroppedRefusal explains a lost recording and gives the command that accepts
// the loss. profile is the profile suffix, either empty or beginning with a
// space (for example " --profile android"). hadPrevious says whether a clean
// cases.jsonl was there before this run. The command's crate path is quoted
// when needed, so the suggested command remains runnable from a folder with
// spaces.
func DroppedRefusal(generated int, dropped []DroppedCase, crateDir string, hadPrevious bool, profile string) string {
	var b strings.Builder
	b.WriteString(DroppedMessage(generated, dropped))
	fmt.Fprintf(&b, "\nChange the original or the inputs so each one records. To accept the loss, run `golang-anything record %s%s --allow-dropped %d`. ", quoteArg(crateDir), profile, len(dropped))
	if hadPrevious {
		b.WriteString("The previous cases.jsonl was kept.")
	} else {
		b.WriteString("No cases.jsonl was written.")
	}
	return b.String()
}

// MostlyThrew returns an actionable warning when most of a recording's cases
// threw, which usually means generated inputs did not fit the function's
// parameters. Half or fewer, or fewer than five cases, produce no warning.
func MostlyThrew(cases, errors int) string {
	if cases < 5 || errors*2 <= cases {
		return ""
	}
	return fmt.Sprintf(
		"%d of %d recorded cases threw: the generated inputs probably do not fit the "+
			"function's parameters, so the recording mostly checks error paths. Add real inputs "+
			"with --inputs, annotate the parameter types, or record the original's own tests "+
			"with --from-tests",
		errors, cases)
}

// WriteDropped writes the generated count and dropped inputs to
// workDir/dropped.json. An empty list is written as [] rather than null.
func WriteDropped(workDir string, generated int, dropped []DroppedCase) error {
	if generated < 0 {
		return errors.New("dropped.json cannot record a negative generated count")
	}
	if dropped == nil {
		dropped = []DroppedCase{}
	}
	raw, err := compactJSON(map[string]any{"generated": generated, "dropped": dropped})
	if err != nil {
		return err
	}
	path := filepath.Join(workDir, DroppedFile)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// ReadDropped reads workDir/dropped.json. ok is false when the file is absent,
// unreadable, malformed, or lacks a non-negative integer generated count and a
// dropped array whose entries each have string kind, function and input fields.
func ReadDropped(workDir string) (generated int, dropped []DroppedCase, ok bool) {
	raw, err := os.ReadFile(filepath.Join(workDir, DroppedFile))
	if err != nil {
		return 0, nil, false
	}
	value, err := parseDeep(string(raw))
	if err != nil {
		return 0, nil, false
	}
	saved, ok := value.(map[string]any)
	if !ok {
		return 0, nil, false
	}
	generated, ok = jsonUint(valueOrNil(saved, "generated"))
	if !ok {
		return 0, nil, false
	}
	items, ok := saved["dropped"].([]any)
	if !ok {
		return 0, nil, false
	}
	dropped = make([]DroppedCase, 0, len(items))
	for _, item := range items {
		object, ok := item.(map[string]any)
		if !ok {
			return 0, nil, false
		}
		kind, kindOK := object["kind"].(string)
		function, functionOK := object["function"].(string)
		input, inputOK := object["input"].(string)
		if !kindOK || !functionOK || !inputOK {
			return 0, nil, false
		}
		dropped = append(dropped, DroppedCase{Kind: kind, Function: function, Input: input})
	}
	return generated, dropped, true
}

func valueOrNil(object map[string]any, key string) any {
	value, _ := object[key]
	return value
}

func jsonUint(value any) (int, bool) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	parsed, err := strconv.ParseUint(number.String(), 10, 64)
	if err != nil || parsed > uint64(^uint(0)>>1) {
		return 0, false
	}
	return int(parsed), true
}

// LastDropped is how many inputs the last driver run could not record, not
// counting arguments that do not fit the parameter types.
func LastDropped(crateDir string) int {
	_, dropped, ok := ReadDropped(filepath.Join(crateDir, WorkDir))
	if !ok {
		return 0
	}
	count := 0
	for _, item := range dropped {
		if item.Kind != Inapplicable {
			count++
		}
	}
	return count
}

// Drops returns what the drivers left out of the recording: the counts written
// to dropped.json when they exist, or, when no path counted anything, the
// inputs missing from recorded without a timeout. The fallback names only the
// kind and an unknown function because it has no record of the specific input.
func Drops(crateDir, recorded string, asked int) (int, []DroppedCase) {
	if asked < 0 {
		asked = 0
	}
	work := filepath.Join(crateDir, WorkDir)
	if generated, dropped, ok := ReadDropped(work); ok {
		return generated, dropped
	}

	lines := 0
	if raw, err := os.ReadFile(recorded); err == nil && utf8.Valid(raw) {
		for _, line := range rustLines(string(raw)) {
			if strings.TrimSpace(line) != "" {
				lines++
			}
		}
	}
	timedOut := 0
	if raw, err := os.ReadFile(filepath.Join(work, TimedOutFile)); err == nil {
		if value, err := parseDeep(string(raw)); err == nil {
			if items, ok := value.([]any); ok {
				timedOut = len(items)
			}
		}
	}
	missing := asked - lines - timedOut
	if missing < 0 {
		missing = 0
	}
	dropped := make([]DroppedCase, missing)
	unknown := DroppedCase{Kind: NotEncoded, Function: "?", Input: ""}
	for i := range dropped {
		dropped[i] = unknown
	}
	return asked, dropped
}

// ClearTimedOut removes the timeout list an earlier record left before this one
// writes its own. A missing list is not an error. A list that exists but cannot
// be removed is reported, so stale timeouts cannot be mistaken for this run's.
func ClearTimedOut(workDir string) error {
	path := filepath.Join(workDir, TimedOutFile)
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil && info.IsDir() {
		err = errors.New("is a directory")
	}
	if err == nil {
		err = os.Remove(path)
	}
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return fmt.Errorf(
		"the timeouts of the last record (%s) could not be cleared, so this recording "+
			"could not tell its own timeouts from them: delete that file by hand and record "+
			"again: %w",
		path, err)
}

// ClearDropped removes the drop listing an earlier record left before this one
// runs. A missing listing is not an error; one that cannot be removed is
// reported so a stale listing cannot be read as this run's.
func ClearDropped(workDir string) error {
	path := filepath.Join(workDir, DroppedFile)
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil && info.IsDir() {
		err = errors.New("is a directory")
	}
	if err == nil {
		err = os.Remove(path)
	}
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return fmt.Errorf("the drop listing of the last record (%s) could not be cleared: %w", path, err)
}

// rustLines splits text the way Rust's str::lines does: on \n, dropping the
// terminator and an optional \r before it, and with no trailing empty line.
func rustLines(text string) []string {
	if text == "" {
		return nil
	}
	lines := make([]string, 0, strings.Count(text, "\n")+1)
	for {
		end := strings.IndexByte(text, '\n')
		if end < 0 {
			if text != "" {
				lines = append(lines, text)
			}
			return lines
		}
		line := text[:end]
		line = strings.TrimSuffix(line, "\r")
		lines = append(lines, line)
		text = text[end+1:]
	}
}
