package audit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Version is the Go port version stamped into entries this package records. It matches the
// version the MCP server reports; upstream stamps its Cargo package version instead.
const Version = "0.5.0"

// manifestFile is the crate manifest bridge writes. Upstream calls it rust-anything.json; the Go
// port's manifest keeps the upstream root/unit/crate_name shape when those fields are present.
const manifestFile = "golang-anything.json"

// crateManifest is the part of a crate manifest the audit writers need. A scaffolded Go crate has
// no root and names its module in "crate"; an upstream-shaped manifest uses root and crate_name.
type crateManifest struct {
	Root      string `json:"root"`
	Unit      string `json:"unit"`
	Crate     string `json:"crate"`
	CrateName string `json:"crate_name"`
}

// SwitchOutcome is what enable, disable or go did to a unit.
type SwitchOutcome struct {
	On        bool
	Files     []string
	Functions []string
	// LastDiff is the recorded-case result of the last diff, when On is true. The Go port does
	// not yet keep upstream's diff history, so the caller supplies it; nil records no cases.
	LastDiff *Count
	// PortVersion is the port's content stamp. The Go port does not yet compute upstream's
	// port_version, so the caller supplies it; empty omits the field.
	PortVersion string
}

// GateCheck is one check of a gate run. A skipped check is passed in upstream and named here in
// NotRun; a failed check is not passed. Detail, Fix and OwnerOptions carry the check's evidence
// and the next command that clears it, matching upstream's Check fields. The audit log records
// only names and counts, while the saved last-gate receipt keeps the full check.
type GateCheck struct {
	Name         string
	Passed       bool
	Skipped      bool
	Detail       string
	Fix          string
	OwnerOptions string
}

// GateOutcome is what a gate run checked and leaned on.
type GateOutcome struct {
	Passed      bool
	Checks      []GateCheck
	Cases       *Count
	Port        string
	GateInputID string
	ReplayID    string
	HeldOut     *HeldOutCounts
	Notes       []string
	// Comparison is the rendered line for a non-exact comparison (a float tolerance, ignored
	// key order, known differences). Empty means exact and adds no note.
	Comparison string
}

// WireOutcome is what app wire routed to a unit. Shadow is the generated drop-in module when the
// unit is a library; its presence records "the public API" rather than commands or routes.
type WireOutcome struct {
	Shadow   string
	Unit     string
	CrateDir string
	Commands []string
	Routes   []string
	Replay   *Count
}

// LiftOutcome is what app lift did. A refused lift is not logged.
type LiftOutcome struct {
	Lifted bool
	Units  []string
	Replay *Count
}

// canonical resolves symlinks and makes a path absolute, keeping the original when resolution
// fails, as upstream's Canonical trait does.
func canonical(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

// relative renders path relative to the repository with forward slashes, including ../ components
// when the path is outside it.
func relative(repo, path string) string {
	repo = canonical(repo)
	path = canonical(path)
	rel, err := filepath.Rel(repo, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}

// unitEntry loads the crate manifest and returns the repository, unit, crate name and crate folder
// that an audit entry starts from. A manifest without a root names a self-contained Go crate, so
// its crate folder is its repository and its relative folder is ".".
func unitEntry(crateDir string) (string, Entry, bool) {
	crateDir = canonical(crateDir)
	raw, err := os.ReadFile(filepath.Join(crateDir, manifestFile))
	if err != nil {
		return "", Entry{}, false
	}
	raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	var manifest crateManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return "", Entry{}, false
	}
	name := manifest.CrateName
	if name == "" {
		name = manifest.Crate
	}
	if manifest.Unit == "" || name == "" {
		return "", Entry{}, false
	}
	repo := crateDir
	if manifest.Root != "" {
		root := manifest.Root
		if !filepath.IsAbs(root) {
			root = filepath.Join(crateDir, filepath.FromSlash(root))
		}
		repo = canonical(root)
	}
	return repo, Entry{
		Unit:      manifest.Unit,
		CrateName: name,
		CrateDir:  relative(repo, crateDir),
	}, true
}

// dirty reports whether any of paths has tracked changes or untracked files. It is nil when git
// cannot answer, so the entry omits the field instead of claiming the tree is clean.
func dirty(repo string, paths []string) *bool {
	args := []string{"--no-optional-locks", "-C", repo, "status", "--porcelain", "--untracked-files=normal", "--"}
	args = append(args, paths...)
	out, err := exec.Command("git", args...).Output()
	if err != nil {
		return nil
	}
	value := len(out) > 0
	return &value
}

// record stamps time, version and commit, notes whether the crate has uncommitted changes, and
// appends the entry. The change has already happened, so a log that cannot be written is a warning
// and a false result rather than an error.
func record(repo string, entry Entry) bool {
	repo = canonical(repo)
	secs := time.Now().Unix()
	if secs < 0 {
		secs = 0
	}
	entry.Time = UTC(uint64(secs))
	entry.Version = Version
	entry.Commit = Commit(repo)
	if entry.Commit != "" && entry.CrateDir != "" {
		var paths []string
		for _, path := range []string{entry.CrateDir, entry.Unit} {
			if path == "" {
				continue
			}
			full := path
			if !filepath.IsAbs(full) {
				full = filepath.Join(repo, filepath.FromSlash(path))
			}
			if _, err := os.Stat(full); err == nil {
				paths = append(paths, path)
			}
		}
		if len(paths) > 0 {
			entry.Dirty = dirty(repo, paths)
		}
	}
	if err := AppendEntry(repo, entry); err != nil {
		fmt.Fprintf(os.Stderr, "warning: the audit log was not written: %v\n", err)
		return false
	}
	return true
}

func copyCount(c *Count) *Count {
	if c == nil {
		return nil
	}
	copied := *c
	return &copied
}

// Switched records an enable, disable or go switch. selection is "only" or "partial" for a subset;
// forced records --force and notes carry what the verdict leaned on.
func Switched(crateDir, command string, outcome SwitchOutcome, selection string, forced bool, notes []string) {
	repo, base, ok := unitEntry(crateDir)
	if !ok {
		return
	}
	files := make([]string, len(outcome.Files))
	for i, file := range outcome.Files {
		files[i] = relative(repo, file)
	}
	var functions []string
	if outcome.On || len(outcome.Files) != 0 {
		functions = append([]string(nil), outcome.Functions...)
	}
	change := "off"
	if outcome.On {
		change = "on"
	}
	var cases *Count
	if outcome.On {
		cases = copyCount(outcome.LastDiff)
	}
	base.Command = command
	base.Change = change
	base.Functions = functions
	base.Files = files
	base.Forced = forced
	base.Selection = selection
	base.Cases = cases
	base.Port = outcome.PortVersion
	base.Notes = append([]string(nil), notes...)
	record(repo, base)
}

// Gate records a gate run, wherever it ran from (gate, go or app wire).
func Gate(crateDir string, outcome GateOutcome) {
	repo, base, ok := unitEntry(crateDir)
	if !ok {
		return
	}
	notes := append([]string(nil), outcome.Notes...)
	if outcome.Comparison != "" {
		notes = append(notes, outcome.Comparison)
	}
	var failed, notRun []string
	checksPassed := 0
	for _, check := range outcome.Checks {
		if check.Passed {
			checksPassed++
		} else {
			failed = append(failed, check.Name)
		}
		if check.Skipped {
			notRun = append(notRun, check.Name)
		}
	}
	base.Notes = notes
	base.Command = "gate"
	base.Change = "gate"
	base.Cases = copyCount(outcome.Cases)
	base.Gate = &GateResult{
		Passed:       outcome.Passed,
		ChecksPassed: checksPassed,
		Checks:       len(outcome.Checks),
		Failed:       failed,
		NotRun:       notRun,
	}
	base.Port = outcome.Port
	base.Inputs = outcome.GateInputID
	base.Replay = outcome.ReplayID
	base.HeldOut = outcome.HeldOut
	record(repo, base)
}

// Wired records app wire routing commands, routes or a library's public API to a unit.
func Wired(repo string, outcome WireOutcome, skippedGate bool) {
	repo = canonical(repo)
	var base Entry
	if _, entry, ok := unitEntry(outcome.CrateDir); ok {
		base = entry
	}
	var routes []string
	switch {
	case outcome.Shadow != "":
		routes = []string{"the public API"}
	case len(outcome.Routes) == 0:
		routes = append([]string(nil), outcome.Commands...)
	default:
		routes = append([]string(nil), outcome.Routes...)
	}
	unit := base.Unit
	if unit == "" {
		unit = outcome.Unit
	}
	base.Command = "app wire"
	base.Change = "wire"
	base.Unit = unit
	base.CrateDir = relative(repo, outcome.CrateDir)
	base.SkippedGate = skippedGate
	base.Routes = routes
	base.Cases = copyCount(outcome.Replay)
	record(repo, base)
}

// Lifted records app lift making the front door pure Go. A refused lift changed nothing and is
// not logged. It reports whether the lift was logged.
func Lifted(repo string, outcome LiftOutcome) bool {
	if !outcome.Lifted {
		return false
	}
	entry := Entry{
		Command: "app lift",
		Change:  "lift",
		Units:   append([]string(nil), outcome.Units...),
		Cases:   copyCount(outcome.Replay),
	}
	return record(repo, entry)
}

// LastSwitch returns the last entry that switched a port (enable, disable, app wire, app lift or
// go). Gate results stay in the log: a failed gate does not switch anything off.
func LastSwitch(entries []Entry, crateDir, crateName string) *Entry {
	for i := len(entries) - 1; i >= 0; i-- {
		entry := &entries[i]
		if entry.Change == "gate" {
			continue
		}
		if entry.CrateDir == crateDir {
			return entry
		}
		for _, unit := range entry.Units {
			if unit == crateName {
				return entry
			}
		}
	}
	return nil
}
