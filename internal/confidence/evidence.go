package confidence

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/evidence"
	"github.com/XiaoBinGan/golang-anything/internal/recording"
	"github.com/XiaoBinGan/golang-anything/internal/replayjson"
	"github.com/XiaoBinGan/golang-anything/internal/state"
)

// Status is the trust state of one saved evidence receipt.
type Status string

const (
	// Absent means no receipt was saved.
	Absent Status = "absent"
	// Stale means a receipt exists but belongs to other inputs or another build.
	Stale Status = "stale"
	// Invalid means a receipt exists but cannot be a result of the named command.
	Invalid Status = "invalid"
	// Current means the receipt passed its shape and identity checks for this crate.
	Current Status = "current"
)

// Evidence is one saved local observation. A missing command instruction means stop and review
// rather than infer a new result.
type Evidence[T any] struct {
	Status Status `json:"status"`
	Reason string `json:"reason,omitempty"`
	Data   *T     `json:"data,omitempty"`
}

// ReplayEvidence is the validated diff observation. Counts describe recorded cases only.
type ReplayEvidence struct {
	At              string `json:"at"`
	Compared        int    `json:"compared"`
	Matched         int    `json:"matched"`
	Accepted        int    `json:"accepted"`
	Failed          int    `json:"failed"`
	KnownFailing    int    `json:"known_failing"`
	MissingExports  int    `json:"missing_exports"`
	MismatchGroups  int    `json:"mismatch_groups"`
	UncheckedEvents int    `json:"unchecked_effects"`
}

// HeldOutEvidence is the fresh-input evidence attached to a gate receipt.
type HeldOutEvidence struct {
	Requested        int    `json:"requested"`
	Seed             uint64 `json:"seed"`
	Fresh            int    `json:"fresh"`
	Explored         int    `json:"explored"`
	Perturbed        int    `json:"perturbed"`
	Accepted         int    `json:"accepted"`
	Failed           int    `json:"failed"`
	IllTyped         int    `json:"ill_typed"`
	Boundary         int    `json:"boundary"`
	Nondeterministic int    `json:"nondeterministic"`
	Unanswered       int    `json:"unanswered"`
	AskedAgain       int    `json:"asked_again"`
	Changed          int    `json:"changed"`
}

// Compared reports how many fresh inputs received comparable answers on both sides.
func (h HeldOutEvidence) Compared() int { return h.Fresh + h.Explored + h.Perturbed }

// GateEvidence is the validated gate verdict and the fresh-input counts it carries.
type GateEvidence struct {
	At           string           `json:"at"`
	Passed       bool             `json:"passed"`
	Failed       []string         `json:"failed"`
	Cases        int              `json:"cases"`
	Matched      int              `json:"matched"`
	KnownFailing int              `json:"known_failing"`
	Checks       int              `json:"checks"`
	HeldOut      *HeldOutEvidence `json:"held_out,omitempty"`
}

// MutationEvidence separates trials that detected a change from survivors and trials whose
// result cannot establish anything.
type MutationEvidence struct {
	At           string `json:"at"`
	Detected     int    `json:"detected"`
	Surviving    int    `json:"surviving"`
	Invalid      int    `json:"invalid"`
	Inconclusive int    `json:"inconclusive"`
}

type replayReceipt struct {
	Schema       string `json:"schema"`
	At           string `json:"at"`
	Port         string `json:"port"`
	ReplayID     string `json:"replay_id,omitempty"`
	Cases        int    `json:"cases"`
	Matched      int    `json:"matched"`
	Failed       int    `json:"failed"`
	KnownFailing int    `json:"known_failing,omitempty"`
	Accepted     int    `json:"accepted,omitempty"`
	Missing      int    `json:"missing,omitempty"`
	Groups       int    `json:"groups,omitempty"`
}

// The gate receipt is saved flat (schema/at/port beside passed), matching the main package's
// lastGateResult. Only fields needed to validate its evidence are decoded here.
type gateReceipt struct {
	Schema   string   `json:"schema"`
	At       string   `json:"at"`
	Port     string   `json:"port"`
	Passed   bool     `json:"passed"`
	Failed   []string `json:"failed"`
	Behavior *struct {
		Matched int `json:"matched"`
		Total   int `json:"total"`
	} `json:"behavior"`
	Progress *struct {
		Passing      int `json:"passing"`
		KnownFailing int `json:"known_failing"`
		Failing      int `json:"failing"`
		Total        int `json:"total"`
	} `json:"progress"`
	Checks []struct {
		Name   string `json:"name"`
		Passed bool   `json:"passed"`
	} `json:"checks"`
	HeldOut     *HeldOutEvidence `json:"held_out"`
	GateInputID string           `json:"gate_input_id"`
	ReplayID    string           `json:"replay_id"`
}

type gateCheck struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
}

type mutationReceipt struct {
	Schema  string `json:"schema"`
	At      string `json:"at"`
	Port    string `json:"port"`
	Inputs  string `json:"inputs,omitempty"`
	Cases   int    `json:"cases"`
	Mutants []struct {
		Variant    string `json:"variant"`
		Cases      int    `json:"cases"`
		Matched    int    `json:"matched"`
		Mismatches int    `json:"mismatches"`
		Killed     bool   `json:"killed"`
		Error      string `json:"error,omitempty"`
	} `json:"mutants"`
}

func readEvidence(path string, dst any) (Status, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Absent, nil
		}
		return Invalid, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return Invalid, fmt.Errorf("empty saved result")
	}
	if err := replayjson.Unmarshal(raw, dst); err != nil {
		return Invalid, err
	}
	return Current, nil
}

func inputID(crateDir string) string {
	id, err := evidence.InputID(crateDir)
	if err != nil {
		return ""
	}
	return id
}

func readReplay(crateDir string, currentPort string, currentInput string, cases int) Evidence[ReplayEvidence] {
	var r replayReceipt
	status, err := readEvidence(filepath.Join(crateDir, state.LastDiff), &r)
	if status != Current {
		reason := ""
		if err != nil {
			reason = err.Error()
		}
		return Evidence[ReplayEvidence]{Status: status, Reason: reason}
	}
	if r.Schema != state.Schema("diff") || r.Port == "" {
		return Evidence[ReplayEvidence]{Status: Invalid, Reason: "not a saved diff result"}
	}
	if currentPort == "" || r.Port != currentPort {
		return Evidence[ReplayEvidence]{Status: Stale, Reason: "the port changed after this replay"}
	}
	if r.ReplayID != "" && currentInput != "" && r.ReplayID != currentInput {
		return Evidence[ReplayEvidence]{Status: Stale, Reason: "the recorded inputs changed after this replay"}
	}
	if r.Matched < 0 || r.Failed < 0 || r.KnownFailing < 0 || r.Accepted < 0 ||
		r.Missing < 0 || r.Groups < 0 || r.Matched+r.Failed+r.KnownFailing != r.Cases ||
		r.Matched+r.Accepted > r.Cases || r.Groups > r.Failed {
		return Evidence[ReplayEvidence]{Status: Invalid, Reason: "replay counts are inconsistent"}
	}
	if r.Cases != cases {
		if r.ReplayID == "" {
			return Evidence[ReplayEvidence]{Status: Stale, Reason: "the recorded case count changed after this replay"}
		}
		return Evidence[ReplayEvidence]{Status: Invalid, Reason: "replay id names the current inputs but its case count differs"}
	}
	return Evidence[ReplayEvidence]{Status: Current, Data: &ReplayEvidence{
		At: r.At, Compared: r.Cases, Matched: r.Matched, Accepted: r.Accepted, Failed: r.Failed,
		KnownFailing: r.KnownFailing, MissingExports: r.Missing, MismatchGroups: r.Groups,
	}}
}

func readGate(crateDir string, currentPort string, currentInput string, cases int) Evidence[GateEvidence] {
	var raw map[string]json.RawMessage
	status, err := readEvidence(filepath.Join(crateDir, state.LastGate), &raw)
	if status != Current {
		reason := ""
		if err != nil {
			reason = err.Error()
		}
		return Evidence[GateEvidence]{Status: status, Reason: reason}
	}
	var g gateReceipt
	if err := json.Unmarshal(mustJSON(raw), &g); err != nil {
		return Evidence[GateEvidence]{Status: Invalid, Reason: err.Error()}
	}
	if g.Schema != state.Schema("gate") || g.Port == "" {
		return Evidence[GateEvidence]{Status: Invalid, Reason: "not a saved gate result"}
	}
	if currentPort == "" || g.Port != currentPort {
		return Evidence[GateEvidence]{Status: Stale, Reason: "the port changed after this gate"}
	}
	if g.GateInputID != "" && currentInput != "" && g.GateInputID != currentInput {
		return Evidence[GateEvidence]{Status: Stale, Reason: "the recorded inputs changed after this gate"}
	}
	if g.ReplayID != "" && currentInput != "" && g.ReplayID != currentInput {
		return Evidence[GateEvidence]{Status: Stale, Reason: "the replay inputs changed after this gate"}
	}
	if g.Behavior == nil || g.Behavior.Total != cases || g.Behavior.Total < 0 || g.Behavior.Matched < 0 || g.Behavior.Matched > g.Behavior.Total {
		return Evidence[GateEvidence]{Status: Stale, Reason: "the recorded case set changed after this gate"}
	}
	checks := make([]gateCheck, 0, len(g.Checks))
	failures := make([]string, 0)
	for _, c := range g.Checks {
		if c.Name == "" || len(c.Name) > 64 || strings.IndexFunc(c.Name, func(r rune) bool { return r < 0x20 }) >= 0 {
			return Evidence[GateEvidence]{Status: Invalid, Reason: "gate check name is malformed"}
		}
		checks = append(checks, gateCheck{Name: c.Name, Passed: c.Passed})
		if !c.Passed {
			failures = append(failures, c.Name)
		}
	}
	if len(checks) == 0 || !reflect.DeepEqual(failures, g.Failed) || g.Passed != (len(failures) == 0) {
		return Evidence[GateEvidence]{Status: Invalid, Reason: "gate verdict disagrees with its checks"}
	}
	wantPassed := 0
	for _, c := range checks {
		if c.Name == "held-out" {
			wantPassed++
		}
	}
	if g.HeldOut != nil {
		h := g.HeldOut
		total := h.Compared()
		if h.Requested <= 0 || total < 0 || h.Failed < 0 || h.Accepted < 0 || h.Failed+h.Accepted > total ||
			(g.Passed && h.Failed != 0) || wantPassed == 0 {
			return Evidence[GateEvidence]{Status: Invalid, Reason: "gate held-out counts are inconsistent"}
		}
		if h.Failed > 0 && !containsString(failures, "held-out") {
			return Evidence[GateEvidence]{Status: Invalid, Reason: "held-out failures are absent from the failed checks"}
		}
	}
	p := g.Progress
	matched := g.Behavior.Matched
	knownFailing := 0
	if p != nil {
		if p.Passing < 0 || p.KnownFailing < 0 || p.Failing < 0 ||
			p.Passing+p.KnownFailing+p.Failing != p.Total || p.Total != cases ||
			p.Passing != g.Behavior.Matched ||
			(g.Passed && p.Failing > 0) || g.Behavior.Matched+knownFailing > cases {
			return Evidence[GateEvidence]{Status: Invalid, Reason: "gate progress disagrees with the recorded cases"}
		}
		matched = p.Passing
		knownFailing = p.KnownFailing
	}
	if g.Passed && (g.Behavior.Total != cases || g.Behavior.Matched+knownFailing != cases) {
		return Evidence[GateEvidence]{Status: Invalid, Reason: "passing gate did not account for every recorded case"}
	}
	data := &GateEvidence{At: g.At, Passed: g.Passed, Failed: append([]string(nil), g.Failed...),
		Cases: cases, Matched: matched, KnownFailing: knownFailing, Checks: len(checks), HeldOut: g.HeldOut}
	return Evidence[GateEvidence]{Status: Current, Data: data}
}

func readMutation(crateDir string, currentPort string, currentInput string, cases int) Evidence[MutationEvidence] {
	var m mutationReceipt
	status, err := readEvidence(filepath.Join(crateDir, state.LastMutation), &m)
	if status != Current {
		reason := ""
		if err != nil {
			reason = err.Error()
		}
		return Evidence[MutationEvidence]{Status: status, Reason: reason}
	}
	if m.Schema != state.Schema("mutate") || m.Port == "" {
		return Evidence[MutationEvidence]{Status: Invalid, Reason: "not a saved mutation result"}
	}
	if currentPort == "" || m.Port != currentPort {
		return Evidence[MutationEvidence]{Status: Stale, Reason: "the port changed after this mutation run"}
	}
	if m.Inputs != "" && currentInput != "" && m.Inputs != currentInput {
		return Evidence[MutationEvidence]{Status: Stale, Reason: "the recorded inputs changed after this mutation run"}
	}
	if m.Cases != cases {
		return Evidence[MutationEvidence]{Status: Stale, Reason: "the recorded case count changed after this mutation run"}
	}
	if len(m.Mutants) == 0 {
		return Evidence[MutationEvidence]{Status: Invalid, Reason: "mutation result contains no trials"}
	}
	d := &MutationEvidence{At: m.At}
	for _, trial := range m.Mutants {
		if trial.Cases < 0 || trial.Cases > cases || trial.Matched < 0 || trial.Matched > trial.Cases || trial.Mismatches < 0 || trial.Mismatches > trial.Cases {
			return Evidence[MutationEvidence]{Status: Invalid, Reason: "mutation trial counts are inconsistent"}
		}
		switch {
		case trial.Error != "":
			d.Invalid++
		case trial.Killed && trial.Mismatches > 0:
			d.Detected++
		case !trial.Killed && trial.Mismatches == 0:
			d.Surviving++
		default:
			d.Inconclusive++
		}
	}
	return Evidence[MutationEvidence]{Status: Current, Data: d}
}

func mustJSON(v any) []byte {
	raw, _ := json.Marshal(v)
	return raw
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// recordingStatus verifies the recorded-from evidence. Modern recordings get the full check;
// older Go metadata is reported as legacy rather than as a verified current recording.
func recordingStatus(crateDir string, m confidenceManifest) (string, string) {
	_, casesErr := os.Stat(filepath.Join(crateDir, "cases.jsonl"))
	fromPath := filepath.Join(crateDir, recording.RecordedFromFile)
	raw, fromErr := os.ReadFile(fromPath)
	if os.IsNotExist(casesErr) && os.IsNotExist(fromErr) {
		return "missing", ""
	}
	if fromErr != nil || casesErr != nil {
		return "unverified", "recorded-from.json or cases.jsonl is missing"
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return "unverified", "recorded-from.json is malformed"
	}
	modern := false
	for _, field := range []string{"fingerprint", "files", "file_sha256", "coverage", "cases_hash", "closure", "loosened", "time_zone", "locale", "runtime", "generated", "dropped", "minimized", "ran"} {
		if _, present := fields[field]; present {
			modern = true
			break
		}
	}
	if !modern {
		return "legacy", ""
	}
	root, err := originalRoot(crateDir, m)
	if err != nil {
		return "unverified", err.Error()
	}
	verify := recording.Verify(crateDir, recording.VerifyManifest{
		InspectionManifest: recording.InspectionManifest{Language: recordingLanguage(m.Language, m.Unit),
			Kind: m.Kind, Exports: m.ExportedNames(), Classes: m.ClassNames()},
		Root: root, Unit: m.Unit, FloatTolerance: m.FloatTolerance, IgnoreKeyOrder: m.IgnoreKeyOrder,
		Messages: m.Messages, NoMessages: m.NoMessages, Files: m.Files,
	}, recording.VerifyOptions{PerExport: true, Runtime: true})
	if !verify.OK() {
		return "unverified", strings.Join(verify.Problems, "; ")
	}
	if verify.Legacy {
		return "legacy", ""
	}
	return "verified", ""
}

func originalRoot(crateDir string, m confidenceManifest) (string, error) {
	if m.Root != "" {
		root := filepath.FromSlash(m.Root)
		if !filepath.IsAbs(root) {
			root = filepath.Join(crateDir, root)
		}
		return filepath.Abs(root)
	}
	if m.Unit == "" {
		return "", fmt.Errorf("cannot locate the original unit from golang-anything.json")
	}
	start, err := filepath.Abs(crateDir)
	if err != nil {
		return "", err
	}
	var byFile string
	for dir := start; ; {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(m.Unit))); err == nil {
			return dir, nil
		}
		if byFile == "" && len(m.Files) > 0 {
			if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(m.Files[0]))); err == nil {
				byFile = dir
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	if byFile != "" {
		return byFile, nil
	}
	return "", fmt.Errorf("cannot locate the original unit %s", m.Unit)
}

func recordingLanguage(declared, unit string) recording.Language {
	value := strings.ToLower(strings.TrimSpace(declared))
	if value == "" {
		value = strings.TrimPrefix(strings.ToLower(filepath.Ext(unit)), ".")
	}
	switch value {
	case "ts", "typescript", "js", "javascript", "tsx", "jsx", "mts", "cts", "mjs", "cjs":
		return recording.LangTS
	case "py", "python":
		return recording.LangPython
	case "c", "h", "cc", "cpp", "cxx", "hpp", "hh", "c++":
		return recording.LangC
	case "go", "golang":
		return recording.LangGo
	case "rb", "ruby":
		return recording.LangRuby
	case "java":
		return recording.LangJava
	case "kt", "kts", "kotlin":
		return recording.LangKotlin
	case "php":
		return recording.LangPhp
	case "cs", "csharp", "c#":
		return recording.LangCSharp
	case "ps1", "psm1", "powershell", "pwsh":
		return recording.LangPowerShell
	case "swift":
		return recording.LangSwift
	default:
		return recording.Language(value)
	}
}
