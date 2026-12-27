package frontdoor

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/diff"
)

// LibraryReplayOptions bounds one library replay. Unit selects one wired unit
// by its wired name, API unit id or generated module name; empty replays every
// wired unit.
type LibraryReplayOptions struct {
	Unit   string
	Shown  int
	Redact bool
}

// LibraryReplaySelection records how much of the library was selected.
type LibraryReplaySelection struct {
	Kind      string `json:"kind"`
	Selected  int    `json:"selected"`
	Available int    `json:"available"`
}

// LibraryReplayProblem is one difference in a replayed library case.
type LibraryReplayProblem struct {
	Field  string `json:"field"`
	Detail string `json:"detail"`
}

// LibraryReplayFailure is one case that did not match, or one unit whose
// bindings could not be run.
type LibraryReplayFailure struct {
	Case     string                 `json:"case"`
	Args     []string               `json:"args"`
	Problems []LibraryReplayProblem `json:"problems"`
}

// LibraryReplayFallback measures the public API still answered by the original.
type LibraryReplayFallback struct {
	Basis string   `json:"basis"`
	Cases int      `json:"cases"`
	Total int      `json:"total"`
	Rate  float64  `json:"rate"`
	Names []string `json:"names"`
}

// LibraryReplayOutcome is the bounded result of replaying wired unit bindings.
// Fallback always covers the whole public API, including a single-unit replay.
type LibraryReplayOutcome struct {
	Build     []string                `json:"build"`
	Passed    int                     `json:"passed"`
	Total     int                     `json:"total"`
	Skipped   int                     `json:"skipped"`
	Failures  []LibraryReplayFailure  `json:"failures"`
	Selection *LibraryReplaySelection `json:"selection,omitempty"`
	Fallback  *LibraryReplayFallback  `json:"fallback"`
	Report    string                  `json:"report"`
}

// ReplayLibrary runs the recorded cases of each wired unit through its Go
// bindings, without building the front door crate. A missing or broken binding
// is one failed replay entry, so the other units and the fallback measurement
// still report.
func ReplayLibrary(frontDoor string, opts LibraryReplayOptions) (LibraryReplayOutcome, error) {
	dir, err := libraryFrontDoorDir(frontDoor)
	if err != nil {
		return LibraryReplayOutcome{}, err
	}
	state, err := loadStateDir(dir)
	if err != nil {
		return LibraryReplayOutcome{}, err
	}
	if state.Kind != AppLibrary {
		return LibraryReplayOutcome{}, fmt.Errorf(
			"replay library: state kind is %q, want %q", state.Kind, AppLibrary)
	}
	api, err := state.APIUnits()
	if err != nil {
		return LibraryReplayOutcome{}, err
	}
	selected, err := selectLibraryReplayUnits(state, api, opts.Unit)
	if err != nil {
		return LibraryReplayOutcome{}, err
	}
	outcome := LibraryReplayOutcome{
		Build:    []string{"the units' bindings"},
		Failures: []LibraryReplayFailure{},
	}
	if opts.Unit != "" {
		outcome.Selection = &LibraryReplaySelection{
			Kind: "units", Selected: len(selected), Available: len(state.Units),
		}
	}
	for _, unit := range selected {
		crateDir := resolveFrontDoorPath(dir, unit.Path)
		d, err := diff.Run(diff.Options{CrateDir: crateDir, Shown: opts.Shown})
		if err != nil {
			outcome.Total++
			outcome.Failures = append(outcome.Failures, LibraryReplayFailure{
				Case: unit.Name,
				Args: []string{},
				Problems: []LibraryReplayProblem{{
					Field: "replay",
					Detail: fmt.Sprintf("%s\n(build it first: golang-anything build %s)\n",
						err.Error(), crateDir),
				}},
			})
			continue
		}
		outcome.Total += d.Cases
		outcome.Passed += d.Matched + d.KnownFailing
		for _, mismatch := range d.Mismatch {
			args := make([]string, 0, len(mismatch.Args))
			for _, arg := range mismatch.Args {
				raw, marshalErr := json.Marshal(arg)
				if marshalErr != nil {
					args = append(args, fmt.Sprint(arg))
				} else {
					args = append(args, string(raw))
				}
			}
			outcome.Failures = append(outcome.Failures, LibraryReplayFailure{
				Case: fmt.Sprintf("%s: %s", unit.Name, mismatch.Fn),
				Args: args,
				Problems: []LibraryReplayProblem{{
					Field:  "result",
					Detail: fmt.Sprintf("- %s\n+ %s\n", mismatch.Expected, mismatch.Got),
				}},
			})
		}
		if len(d.Missing) > 0 {
			outcome.Total++
			outcome.Failures = append(outcome.Failures, LibraryReplayFailure{
				Case: fmt.Sprintf("%s: api", unit.Name),
				Args: []string{},
				Problems: []LibraryReplayProblem{{
					Field:  "exports",
					Detail: fmt.Sprintf("missing: %s\n", strings.Join(d.Missing, ", ")),
				}},
			})
		}
	}

	names, err := PendingLibraryExports(state)
	if err != nil {
		return LibraryReplayOutcome{}, err
	}
	exports := 0
	for _, unit := range api {
		exports += len(unit.Exports)
	}
	denominator := exports
	if denominator == 0 {
		denominator = 1
	}
	outcome.Fallback = &LibraryReplayFallback{
		Basis: "library_exports",
		Cases: len(names),
		Total: exports,
		Rate:  float64(len(names)) / float64(denominator),
		Names: names,
	}
	if opts.Redact {
		outcome = redactLibraryReplay(outcome)
	}
	outcome.Report = filepath.Join(dir, "replay-report.md")
	if err := os.WriteFile(outcome.Report, []byte(outcome.Markdown()), 0o644); err != nil {
		return LibraryReplayOutcome{}, fmt.Errorf("writing %s: %w", outcome.Report, err)
	}
	return outcome, nil
}

func selectLibraryReplayUnits(state State, api []APIUnit, wanted string) ([]WiredUnit, error) {
	if wanted == "" {
		return append([]WiredUnit{}, state.Units...), nil
	}
	wantedID := strings.TrimRight(wanted, "/")
	names := make([]string, 0, len(state.Units))
	selected := make([]WiredUnit, 0, 1)
	for _, unit := range state.Units {
		names = append(names, unit.Name)
		match := unit.Name == wanted
		if unit.Unit != nil && strings.TrimRight(*unit.Unit, "/") == wantedID {
			match = true
		}
		if !match {
			for _, entry := range api {
				if strings.TrimRight(entry.Unit, "/") == wantedID && entry.Module == unit.Name {
					match = true
					break
				}
			}
		}
		if match {
			selected = append(selected, unit)
		}
	}
	if len(selected) == 0 {
		return nil, fmt.Errorf("no case named %s; the units are: %s", wanted, strings.Join(names, ", "))
	}
	return selected, nil
}

// Markdown renders the bounded replay outcome for a person and for the report
// written beside the front door state.
func (o LibraryReplayOutcome) Markdown() string {
	var out strings.Builder
	fmt.Fprintf(&out, "Passed %d of %d cases.\n", o.Passed, o.Total)
	if o.Selection != nil {
		fmt.Fprintf(&out, "Selected %d of %d library units.\n", o.Selection.Selected, o.Selection.Available)
	}
	if o.Fallback != nil {
		fmt.Fprintf(&out, "Fallback rate: %.0f%% (%d/%d library exports still in the original)\n",
			o.Fallback.Rate*100, o.Fallback.Cases, o.Fallback.Total)
	}
	for _, failure := range o.Failures {
		fmt.Fprintf(&out, "- %s", failure.Case)
		if len(failure.Args) > 0 {
			fmt.Fprintf(&out, "(%s)", strings.Join(failure.Args, ", "))
		}
		out.WriteByte('\n')
		for _, problem := range failure.Problems {
			fmt.Fprintf(&out, "  %s: %s", problem.Field, problem.Detail)
		}
	}
	return out.String()
}
