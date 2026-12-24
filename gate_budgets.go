package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/XiaoBinGan/golang-anything/internal/app"
	"github.com/XiaoBinGan/golang-anything/internal/bench"
	"github.com/XiaoBinGan/golang-anything/internal/state"
)

// The Go counterparts of upstream's gate-settings.rs constants. Budgets are read from the last
// bench of this port version; gate never runs a benchmark itself.
const (
	gateSettingsFile = "gate-settings.json"
	lastBenchFile    = ".golang-anything/last-bench.json"
	everyBudget      = "*"
)

// gateSettings is the gate-settings.json surface this chunk enforces: budgets,
// block_stdlib_copies and the anneal mode. Anneal's setting is enforced by checkGateAnneal,
// which runs the external cargo-anneal protocol when the port keeps unsafe uses.
type gateSettings struct {
	Budgets           map[string]gateBudget `json:"budgets"`
	BlockStdlibCopies bool                  `json:"block_stdlib_copies"`
	Anneal            string                `json:"anneal"`
}

// gateBudget is a pair of optional ceilings. A pointer distinguishes an absent ceiling from zero;
// zero is rejected because it would make every measured call fail.
type gateBudget struct {
	MaxTimesOriginal *float64 `json:"max_times_original"`
	MaxMS            *float64 `json:"max_ms"`
}

// gateBudgetReview is one gate check. Passed reports only measured over-budget targets; untimed
// targets are named in Detail and do not fail, matching upstream.
type gateBudgetReview struct {
	Passed bool
	Detail string
	Fix    string
}

func (r *gateBudgetReview) failureLine() string {
	if r == nil {
		return ""
	}
	line := r.Detail
	if r.Fix != "" {
		line += "; " + r.Fix
	}
	return strings.TrimSpace(line)
}

// loadGateSettings reads gate-settings.json without guessing at misspellings. A non-UTF-8 file
// (for example UTF-16 written by PowerShell) is an error, not an absent file. A UTF-8 BOM is
// accepted the way upstream's without_bom accepts it.
func loadGateSettings(crateDir string) (*gateSettings, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, gateSettingsFile))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading %s: %w", gateSettingsFile, err)
	}
	if !utf8.Valid(raw) {
		return nil, fmt.Errorf("%s is not UTF-8 (UTF-16 from PowerShell?): save it as UTF-8", gateSettingsFile)
	}
	raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, fmt.Errorf("reading %s: expected a JSON object", gateSettingsFile)
	}
	if err := validateGateSettingsJSON(trimmed); err != nil {
		return nil, fmt.Errorf("reading %s: %w", gateSettingsFile, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	var settings gateSettings
	if err := decoder.Decode(&settings); err != nil {
		return nil, fmt.Errorf("reading %s: %w", gateSettingsFile, err)
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, fmt.Errorf("reading %s: unexpected data after the JSON object", gateSettingsFile)
		}
		return nil, fmt.Errorf("reading %s: %w", gateSettingsFile, err)
	}
	switch settings.Anneal {
	case "", "off", "report", "require":
	default:
		return nil, fmt.Errorf("%s: anneal must be off, report or require, not %q", gateSettingsFile, settings.Anneal)
	}
	names := make([]string, 0, len(settings.Budgets))
	for name := range settings.Budgets {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		budget := settings.Budgets[name]
		for _, limit := range []struct {
			field string
			value *float64
		}{
			{"max_times_original", budget.MaxTimesOriginal},
			{"max_ms", budget.MaxMS},
		} {
			if limit.value != nil && (!isFinite(*limit.value) || *limit.value <= 0) {
				return nil, fmt.Errorf("%s: `%s` of `%s` must be above 0, not %v",
					gateSettingsFile, limit.field, name, *limit.value)
			}
		}
		if budget.MaxTimesOriginal == nil && budget.MaxMS == nil {
			return nil, fmt.Errorf("%s: the budget of `%s` sets neither `max_times_original` nor `max_ms`",
				gateSettingsFile, name)
		}
	}
	return &settings, nil
}

// validateGateSettingsJSON keeps Go's case-insensitive struct decoding from accepting a
// misspelled field (`Budgets`, `Max_MS`) that upstream's serde rejects as unknown. It also
// refuses explicit nulls where upstream expects an object, string or bool instead of silently
// treating valid JSON null as the zero value.
func validateGateSettingsJSON(raw []byte) error {
	var top map[string]json.RawMessage
	if err := json.NewDecoder(bytes.NewReader(raw)).Decode(&top); err != nil {
		return err
	}
	allowed := map[string]bool{"budgets": true, "block_stdlib_copies": true, "anneal": true}
	for name := range top {
		if !allowed[name] {
			return fmt.Errorf("json: unknown field %q", name)
		}
	}
	if value, ok := top["budgets"]; ok {
		trimmed := bytes.TrimSpace(value)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			return fmt.Errorf("`budgets` must be a JSON object")
		}
		var budgets map[string]json.RawMessage
		if err := json.Unmarshal(trimmed, &budgets); err != nil {
			return fmt.Errorf("`budgets` must be a JSON object: %w", err)
		}
		for name, rawBudget := range budgets {
			trimmedBudget := bytes.TrimSpace(rawBudget)
			if len(trimmedBudget) == 0 || trimmedBudget[0] != '{' {
				return fmt.Errorf("the budget of `%s` must be a JSON object", name)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(trimmedBudget, &fields); err != nil {
				return fmt.Errorf("the budget of `%s` must be a JSON object: %w", name, err)
			}
			for field := range fields {
				if field != "max_times_original" && field != "max_ms" {
					return fmt.Errorf("json: unknown field %q", field)
				}
			}
		}
	}
	if value, ok := top["anneal"]; ok {
		trimmed := bytes.TrimSpace(value)
		if len(trimmed) == 0 || trimmed[0] != '"' {
			return fmt.Errorf("`anneal` must be a string")
		}
	}
	if value, ok := top["block_stdlib_copies"]; ok {
		trimmed := string(bytes.TrimSpace(value))
		if trimmed != "true" && trimmed != "false" {
			return fmt.Errorf("`block_stdlib_copies` must be true or false")
		}
	}
	return nil
}

func isFinite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

type budgetTarget struct {
	name      string
	benchName string
}

// budgetTargets reads the function and class names a budget may name, plus upstream's report
// noun: `function` for a function-only unit and `export` once classes are present. An optional
// classes list is understood for the same `class Name` benchmark rows upstream records.
func budgetTargets(crateDir string) ([]budgetTarget, string, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return nil, "", fmt.Errorf("reading golang-anything.json: %w", err)
	}
	var manifest struct {
		Exports []struct {
			Name string `json:"name"`
		} `json:"exports"`
		Classes []struct {
			Name string `json:"name"`
		} `json:"classes"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return nil, "", fmt.Errorf("reading golang-anything.json: %w", err)
	}
	targets := make([]budgetTarget, 0, len(manifest.Exports)+len(manifest.Classes))
	for _, export := range manifest.Exports {
		targets = append(targets, budgetTarget{name: export.Name, benchName: export.Name})
	}
	for _, class := range manifest.Classes {
		targets = append(targets, budgetTarget{name: class.Name, benchName: "class " + class.Name})
	}
	kind := "function"
	if len(manifest.Classes) > 0 {
		kind = "export"
	}
	return targets, kind, nil
}

// savedGateBench is the benchmark rows and the port version they timed. The fields are flattened
// like upstream's SavedBench so a saved file remains readable from its top level.
type savedGateBench struct {
	Schema string      `json:"schema"`
	At     string      `json:"at"`
	Port   string      `json:"port"`
	Rows   []bench.Row `json:"rows"`
}

func newBenchStamp(crateDir string) state.Stamp {
	return state.NewStamp(portVersion(crateDir), "bench")
}

// saveBenchResults keeps the successful bench rows where gate's budgets check can read them.
func saveBenchResults(crateDir string, stamp state.Stamp, rows []bench.Row) error {
	return state.Write(crateDir, lastBenchFile, savedGateBench{
		Schema: stamp.Schema,
		At:     stamp.At,
		Port:   stamp.Port,
		Rows:   rows,
	})
}

// portVersion stamps the Go port's content before a bench run. It covers hand-written Go source
// plus the module files, and leaves out tests and generated bridge/driver files. Any change makes
// an earlier bench stale, so gate asks for another bench instead of comparing different code.
func portVersion(crateDir string) string {
	type source struct {
		rel  string
		data []byte
	}
	var files []source
	hasPort := false
	_ = filepath.WalkDir(crateDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if entry.IsDir() {
			if path == crateDir {
				return nil
			}
			name := entry.Name()
			if strings.HasPrefix(name, ".") || name == "work" || name == "vendor" || name == "testdata" || name == "cmd" {
				return fs.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(crateDir, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if rel == "go.mod" || rel == "go.sum" {
			if data, err := os.ReadFile(path); err == nil {
				files = append(files, source{rel: rel, data: data})
			}
			return nil
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") ||
			rel == "answer.go" || rel == "wire.go" || rel == "wasm_support.go" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		hasPort = true
		files = append(files, source{rel: rel, data: data})
		return nil
	})
	if !hasPort {
		return ""
	}
	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })
	digest := sha256.New()
	for _, file := range files {
		digest.Write([]byte(file.rel))
		digest.Write([]byte{0})
		digest.Write(file.data)
		digest.Write([]byte{0})
	}
	return hex.EncodeToString(digest.Sum(nil))
}

// loadSavedGateBench reads the last bench for the budgets check. A missing file is no bench; an
// unreadable, non-UTF-8 or malformed file is an error, because treating it as absent would let a
// gate whose budgets should be checked pass as "no bench results yet". A UTF-8 BOM is accepted.
func loadSavedGateBench(crateDir string) (*savedGateBench, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, filepath.FromSlash(lastBenchFile)))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading %s: %w", lastBenchFile, err)
	}
	if !utf8.Valid(raw) {
		return nil, fmt.Errorf("%s is not UTF-8 (UTF-16 from PowerShell?): save it as UTF-8", lastBenchFile)
	}
	raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	var saved savedGateBench
	if err := json.Unmarshal(raw, &saved); err != nil {
		return nil, fmt.Errorf("reading %s: %w", lastBenchFile, err)
	}
	return &saved, nil
}

// checkGateBudgets is the Go form of upstream gate_settings::budgets_check. It never runs a
// benchmark: without a saved bench of this port version it passes and says the budgets were not
// checked. Truthful "not checked" lines are distinct from an over-budget failure.
func checkGateBudgets(crateDir string) *gateBudgetReview {
	settings, err := loadGateSettings(crateDir)
	if err != nil {
		return &gateBudgetReview{
			Detail: err.Error(),
			Fix:    fmt.Sprintf("fix %s in the crate folder", gateSettingsFile),
		}
	}
	if settings == nil || len(settings.Budgets) == 0 {
		return nil
	}
	targets, kind, err := budgetTargets(crateDir)
	if err != nil {
		return &gateBudgetReview{
			Detail: err.Error(),
			Fix:    "fix golang-anything.json in the crate folder",
		}
	}
	if unknown := unknownBudgetReview(settings, targets); unknown != nil {
		return unknown
	}
	benchPath := app.CLIPath(crateDir)
	saved, err := loadSavedGateBench(crateDir)
	if err != nil {
		return &gateBudgetReview{
			Detail: err.Error(),
			Fix:    fmt.Sprintf("run `golang-anything bench %s` again", benchPath),
		}
	}
	if saved == nil {
		return &gateBudgetReview{
			Passed: true,
			Detail: fmt.Sprintf(
				"not checked: no bench results yet; `golang-anything bench %s` times the port and the next gate checks the budgets",
				benchPath,
			),
		}
	}
	current := portVersion(crateDir)
	if current == "" || saved.Port != current {
		return &gateBudgetReview{
			Passed: true,
			Detail: fmt.Sprintf(
				"not checked: the last bench (%s) timed another version of the port; run `golang-anything bench %s` again",
				saved.At, benchPath,
			),
		}
	}
	return evaluateGateBudgets(settings, targets, *saved, benchPath, kind)
}

func unknownBudgetReview(settings *gateSettings, targets []budgetTarget) *gateBudgetReview {
	ported := make(map[string]bool, len(targets))
	names := make([]string, 0, len(targets))
	for _, target := range targets {
		ported[target.name] = true
		names = append(names, target.name)
	}
	var unknown []string
	for name := range settings.Budgets {
		if name != everyBudget && !ported[name] {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	quoted := make([]string, len(unknown))
	for i, name := range unknown {
		quoted[i] = "`" + name + "`"
	}
	return &gateBudgetReview{
		Detail: fmt.Sprintf(
			"%s sets a budget for %s, which this unit does not port (ported: %s)",
			gateSettingsFile, strings.Join(quoted, ", "), strings.Join(names, ", "),
		),
		Fix: fmt.Sprintf("rename or remove those budgets in %s", gateSettingsFile),
	}
}

func evaluateGateBudgets(settings *gateSettings, targets []budgetTarget, saved savedGateBench, benchPath, kind string) *gateBudgetReview {
	var over, untimed []string
	within := 0
	for _, target := range targets {
		budget, ok := settings.Budgets[target.name]
		if !ok {
			budget, ok = settings.Budgets[everyBudget]
		}
		if !ok {
			continue
		}
		row, found := findBenchRow(saved.Rows, target.benchName)
		if !found {
			untimed = append(untimed, fmt.Sprintf("`%s` (bench has no time for it)", target.name))
			continue
		}
		if row.Failing {
			untimed = append(untimed, fmt.Sprintf("`%s` (its cases do not match, so its time is not the port's)", target.name))
			continue
		}
		if !validBenchRow(row) {
			untimed = append(untimed, fmt.Sprintf("`%s` (bench has no valid time for it)", target.name))
			continue
		}
		broken := brokenBudgetLimits(row, budget)
		if len(broken) == 0 {
			within++
			continue
		}
		over = append(over, fmt.Sprintf("`%s`: %s", target.name, strings.Join(broken, " and ")))
	}
	var detail string
	if len(over) == 0 {
		detail = fmt.Sprintf("%s within budget (bench at %s)", countBudgetTargets(within, kind), saved.At)
	} else {
		detail = fmt.Sprintf("%s over budget (bench at %s):\n%s",
			countBudgetTargets(len(over), kind), saved.At, strings.Join(over, "\n"))
	}
	if len(untimed) > 0 {
		detail += "\nnot checked: " + strings.Join(untimed, ", ")
	}
	review := &gateBudgetReview{Passed: len(over) == 0, Detail: detail}
	if !review.Passed {
		review.Fix = fmt.Sprintf(
			"make those %ss faster (`golang-anything profile` shows where the time goes), or raise their budgets in %s, then `golang-anything bench %s` and gate again",
			kind, gateSettingsFile, benchPath,
		)
	}
	return review
}

func findBenchRow(rows []bench.Row, name string) (bench.Row, bool) {
	for _, row := range rows {
		if row.Name == name {
			return row, true
		}
	}
	return bench.Row{}, false
}

func validBenchRow(row bench.Row) bool {
	return row.OriginalNS > 0 && row.PortNS > 0 && isFinite(row.OriginalNS) && isFinite(row.PortNS)
}

func countBudgetTargets(n int, kind string) string {
	if n == 1 {
		return "1 " + kind
	}
	return fmt.Sprintf("%d %ss", n, kind)
}

func budgetLimit(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func brokenBudgetLimits(row bench.Row, budget gateBudget) []string {
	times := row.PortNS / row.OriginalNS
	ms := row.PortNS / 1e6
	var broken []string
	if budget.MaxTimesOriginal != nil && times > *budget.MaxTimesOriginal {
		broken = append(broken, fmt.Sprintf("%.2fx the original's time, over %sx",
			times, budgetLimit(*budget.MaxTimesOriginal)))
	}
	if budget.MaxMS != nil && ms > *budget.MaxMS {
		broken = append(broken, fmt.Sprintf("%.4f ms a call, over %s ms",
			ms, budgetLimit(*budget.MaxMS)))
	}
	return broken
}
