package profile

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// HotpathSchema is the schema of a `profile --hotpath` report, as upstream writes it.
const HotpathSchema = "rust-anything/profile-hotpath@1"

// HotpathOutcome is what the replay did with one recorded case.
type HotpathOutcome int

const (
	HotpathReplayed HotpathOutcome = iota
	HotpathUndecoded
	HotpathUnknown
	HotpathPanicked
)

// HotpathReplay counts the recorded cases the replay did not simply run. Keys are function or
// class names: one lost argument should not hide which unit it belonged to.
type HotpathReplay struct {
	Replayed  int            `json:"replayed"`
	Undecoded map[string]int `json:"undecoded"`
	Unknown   map[string]int `json:"unknown"`
	Panicked  map[string]int `json:"panicked"`
}

// HotpathRow is one measured function. Total is inclusive (the time of the functions it calls is
// part of it); allocations are the function's own and cannot be recovered from callees.
type HotpathRow struct {
	Name       string  `json:"name"`
	Calls      uint64  `json:"calls"`
	Avg        string  `json:"avg"`
	P95        string  `json:"p95"`
	Total      string  `json:"total"`
	Percent    string  `json:"percent"`
	AllocTotal *string `json:"alloc_total,omitempty"`
	AllocAvg   *string `json:"alloc_avg,omitempty"`
	At         *string `json:"at,omitempty"`
}

// HotpathLeft is a function the replay or the instrumentation did not cover, and why.
type HotpathLeft struct {
	Name string `json:"name"`
	Why  string `json:"why"`
}

// HotpathReport is what a hotpath replay measured. It is separate from Report because the numbers
// come from the port's own process, not from a runtime sampler: they are counts and formatted
// inclusive totals, not nanoseconds this package can re-rank.
type HotpathReport struct {
	Schema      string        `json:"schema"`
	CrateDir    string        `json:"crate_dir"`
	Elapsed     string        `json:"elapsed"`
	Replay      HotpathReplay `json:"replay"`
	NotReplayed []HotpathLeft `json:"not_replayed"`
	Unmeasured  []HotpathLeft `json:"unmeasured"`
	Functions   []HotpathRow  `json:"functions"`
}

// HotpathOptions locates a hotpath report and names the crate whose prefix hotpath put on every
// function. CrateIdent defaults to the directory name with '-' replaced by '_', which is what cargo
// does for a package whose directory has the package's name.
type HotpathOptions struct {
	CrateDir   string
	CrateIdent string
}

// newHotpathReplay starts a summary with empty maps, as upstream serializes them.
func newHotpathReplay() HotpathReplay {
	return HotpathReplay{
		Undecoded: map[string]int{},
		Unknown:   map[string]int{},
		Panicked:  map[string]int{},
	}
}

func validateHotpathReplay(r *HotpathReplay) error {
	if r.Replayed < 0 {
		return fmt.Errorf("hotpath replay: replayed is negative (%d)", r.Replayed)
	}
	for _, group := range []struct {
		name   string
		counts map[string]int
	}{
		{"undecoded", r.Undecoded},
		{"unknown", r.Unknown},
		{"panicked", r.Panicked},
	} {
		for name, n := range group.counts {
			if n < 0 {
				return fmt.Errorf("hotpath replay: %s[%q] is negative (%d)", group.name, name, n)
			}
		}
	}
	if r.Undecoded == nil {
		r.Undecoded = map[string]int{}
	}
	if r.Unknown == nil {
		r.Unknown = map[string]int{}
	}
	if r.Panicked == nil {
		r.Panicked = map[string]int{}
	}
	return nil
}

// ReplayCases walks recorded cases line by line and counts what run did with each, mirroring the
// generated replay harness: a line that is not JSON is skipped, a function or class name comes from
// "fn" and then "class", and a panic is a counted outcome rather than a failed replay. run receives
// the decoded JSON value because a class case carries "ctor" and "calls" rather than "args".
//
// run is called synchronously for every valid case; it must not retain the value after returning.
func ReplayCases(cases []byte, run func(value any) HotpathOutcome) HotpathReplay {
	replay := newHotpathReplay()
	if run == nil {
		return replay
	}
	for _, line := range bytes.Split(cases, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var value any
		if err := json.Unmarshal(line, &value); err != nil {
			continue
		}
		name := hotpathCaseName(value)
		outcome := HotpathUnknown
		func() {
			defer func() {
				if recover() != nil {
					outcome = HotpathPanicked
				}
			}()
			outcome = run(value)
		}()
		switch outcome {
		case HotpathReplayed:
			replay.Replayed++
		case HotpathUndecoded:
			replay.Undecoded[name]++
		case HotpathUnknown:
			replay.Unknown[name]++
		case HotpathPanicked:
			replay.Panicked[name]++
		default:
			// An outcome the harness does not produce cannot claim a case ran.
			replay.Unknown[name]++
		}
	}
	return replay
}

func hotpathCaseName(value any) string {
	object, ok := value.(map[string]any)
	if !ok {
		return ""
	}
	if name, ok := object["fn"].(string); ok {
		return name
	}
	if name, ok := object["class"].(string); ok {
		return name
	}
	return ""
}

// hotpathCargoIdent reads the package name Cargo gives the crate, which is the prefix hotpath
// puts on every function. The directory name is only a substitute when the manifest does not
// name the package: a crate folder and its package name need not agree.
func hotpathCargoIdent(crateDir string) string {
	data, err := os.ReadFile(filepath.Join(crateDir, "Cargo.toml"))
	if err != nil {
		return ""
	}
	inPackage := false
	for _, line := range rustLines(string(data)) {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			inPackage = trimmed == "[package]"
			continue
		}
		if !inPackage {
			continue
		}
		key, value, ok := strings.Cut(trimmed, "=")
		if !ok || strings.TrimSpace(key) != "name" {
			continue
		}
		value = strings.TrimSpace(value)
		if !strings.HasPrefix(value, `"`) {
			continue
		}
		if end := strings.IndexByte(value[1:], '"'); end >= 0 {
			if name := value[1 : 1+end]; name != "" {
				return strings.ReplaceAll(name, "-", "_")
			}
		}
	}
	return ""
}

// ReadHotpath reads the report and replay summary hotpath leaves in <crate>/target/hotpath. The
// same layout rust-anything writes is used, so a report can be inspected without rerunning cargo.
// An empty crateIdent names the package in Cargo.toml, falling back to the directory name.
func ReadHotpath(crateDir, crateIdent string) (HotpathReport, error) {
	abs, err := filepath.Abs(crateDir)
	if err != nil {
		return HotpathReport{}, err
	}
	if crateIdent == "" {
		crateIdent = hotpathCargoIdent(abs)
	}
	shadow := filepath.Join(abs, "target", "hotpath")
	hotpathPath := filepath.Join(shadow, "hotpath.json")
	replayPath := filepath.Join(shadow, "replay.json")
	hotpathJSON, err := os.ReadFile(hotpathPath)
	if err != nil {
		return HotpathReport{}, fmt.Errorf("reading hotpath report %s: %w", hotpathPath, err)
	}
	replayJSON, err := os.ReadFile(replayPath)
	if err != nil {
		return HotpathReport{}, fmt.Errorf("reading hotpath replay summary %s: %w", replayPath, err)
	}
	return ParseHotpath(HotpathOptions{CrateDir: abs, CrateIdent: crateIdent}, hotpathJSON, replayJSON)
}

// ParseHotpath turns hotpath's JSON report and the replay summary into rows. hotpathJSON is
// hotpath's own output; replayJSON is the summary its generated harness writes. Missing optional
// fields take the same defaults upstream gives them: counts of zero, empty strings and no
// allocation row. A negative replay count is rejected because it cannot describe a run.
func ParseHotpath(opts HotpathOptions, hotpathJSON, replayJSON []byte) (HotpathReport, error) {
	replay := newHotpathReplay()
	if err := json.Unmarshal(replayJSON, &replay); err != nil {
		return HotpathReport{}, fmt.Errorf("hotpath replay summary: %w", err)
	}
	if err := validateHotpathReplay(&replay); err != nil {
		return HotpathReport{}, err
	}
	doc, err := decodeHotpathValue(hotpathJSON)
	if err != nil {
		return HotpathReport{}, fmt.Errorf("hotpath report: %w", err)
	}

	ident := opts.CrateIdent
	if ident == "" {
		base := filepath.Base(filepath.Clean(opts.CrateDir))
		if base != "." && base != string(filepath.Separator) && base != "" {
			ident = strings.ReplaceAll(base, "-", "_")
		}
	}
	prefix := ident + "::"

	// Allocation data is keyed by the full name hotpath used in the timing table. Each function's
	// own bytes are the exclusive figure; the timing total stays inclusive.
	type alloc struct{ total, avg string }
	allocs := map[string]alloc{}
	for _, item := range hotpathArray(hotpathValue(doc, "functions_alloc", "data")) {
		object, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name, ok := object["name"].(string)
		if !ok {
			continue
		}
		allocs[name] = alloc{
			total: hotpathText(object["total"]),
			avg:   hotpathText(object["avg"]),
		}
	}

	functions := []HotpathRow{}
	for _, item := range hotpathArray(hotpathValue(doc, "functions_timing", "data")) {
		object, ok := item.(map[string]any)
		if !ok {
			continue
		}
		full, ok := object["name"].(string)
		if !ok {
			continue
		}
		if hotpathText(hotpathValue(object, "location", "file")) == "src/main.rs" {
			continue
		}
		row := HotpathRow{
			Name:    full,
			Calls:   hotpathUint(object["calls"]),
			Avg:     hotpathText(object["avg"]),
			P95:     hotpathText(hotpathValue(object, "percentiles", "p95")),
			Total:   hotpathText(object["total"]),
			Percent: hotpathText(object["percent_total"]),
		}
		if ident != "" {
			row.Name = strings.ReplaceAll(full, prefix, "")
		}
		if a, ok := allocs[full]; ok {
			total, avg := a.total, a.avg
			row.AllocTotal = &total
			row.AllocAvg = &avg
		}
		if file, ok := hotpathValue(object, "location", "file").(string); ok {
			at := fmt.Sprintf("%s:%d", file, hotpathUint(hotpathValue(object, "location", "line")))
			row.At = &at
		}
		functions = append(functions, row)
	}

	return HotpathReport{
		Schema:      HotpathSchema,
		CrateDir:    opts.CrateDir,
		Elapsed:     hotpathText(hotpathValue(doc, "functions_timing", "time_elapsed")),
		Replay:      replay,
		NotReplayed: []HotpathLeft{},
		Unmeasured:  []HotpathLeft{},
		Functions:   functions,
	}, nil
}

func decodeHotpathValue(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, err
	}
	return value, nil
}

func hotpathValue(value any, keys ...string) any {
	for _, key := range keys {
		object, ok := value.(map[string]any)
		if !ok {
			return nil
		}
		value = object[key]
	}
	return value
}

func hotpathArray(value any) []any {
	array, _ := value.([]any)
	return array
}

func hotpathText(value any) string {
	text, _ := value.(string)
	return text
}

// hotpathUint reads a JSON unsigned integer, giving 0 for a missing, negative or non-integer field
// as serde_json's as_u64 does.
func hotpathUint(value any) uint64 {
	number, ok := value.(json.Number)
	if !ok {
		return 0
	}
	n, err := strconv.ParseUint(number.String(), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// Markdown renders the hotpath report. Times are inclusive and allocations are exclusive; the
// wording keeps the two from being read as the same measurement.
func (r HotpathReport) Markdown() string {
	var b strings.Builder
	cases := "recorded cases"
	if r.Replay.Replayed == 1 {
		cases = "recorded case"
	}
	fmt.Fprintf(&b, "# hotpath profile: `%s`\n\n%d %s replayed in Rust, without the bridge (%s).\n\n",
		r.CrateDir, r.Replay.Replayed, cases, r.Elapsed)
	if len(r.Functions) == 0 {
		b.WriteString("No measured function of the port ran.\n")
	} else {
		b.WriteString("| Function | Calls | Avg | P95 | Total | % | Allocated | Avg alloc |\n" +
			"| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |\n")
		for _, f := range r.Functions {
			allocTotal, allocAvg := "-", "-"
			if f.AllocTotal != nil {
				allocTotal = *f.AllocTotal
			}
			if f.AllocAvg != nil {
				allocAvg = *f.AllocAvg
			}
			fmt.Fprintf(&b, "| `%s` | %d | %s | %s | %s | %s | %s | %s |\n",
				f.Name, f.Calls, f.Avg, f.P95, f.Total, f.Percent, allocTotal, allocAvg)
		}
		b.WriteString("\nTimes are inclusive (a function's total holds the functions it calls) and include " +
			"hotpath's cost per call and its allocation counting; allocations are each function's own.\n")
	}
	var left []string
	for _, group := range []struct {
		what   string
		counts map[string]int
	}{
		{"arguments the replay could not decode", r.Replay.Undecoded},
		{"no function the replay calls", r.Replay.Unknown},
		{"a panic", r.Replay.Panicked},
	} {
		if len(group.counts) == 0 {
			continue
		}
		total := 0
		names := make([]string, 0, len(group.counts))
		for name := range group.counts {
			names = append(names, name)
		}
		sort.Strings(names)
		parts := make([]string, 0, len(names))
		for _, name := range names {
			n := group.counts[name]
			total += n
			parts = append(parts, fmt.Sprintf("`%s` %d", name, n))
		}
		left = append(left, fmt.Sprintf("%d with %s (%s)", total, group.what, strings.Join(parts, ", ")))
	}
	if len(left) > 0 || len(r.NotReplayed) > 0 || len(r.Unmeasured) > 0 {
		b.WriteString("\n## Not covered\n\n")
	}
	for _, line := range left {
		fmt.Fprintf(&b, "- Cases left out: %s.\n", line)
	}
	for _, n := range r.NotReplayed {
		fmt.Fprintf(&b, "- `%s` is not replayed: %s\n", n.Name, n.Why)
	}
	for _, n := range r.Unmeasured {
		fmt.Fprintf(&b, "- `%s` is not measured: %s\n", n.Name, n.Why)
	}
	return b.String()
}
