// Package anneal ports the observable core of upstream src/anneal.rs: it counts kept unsafe
// uses, resolves the verification program named by the environment, runs the cargo-anneal
// verify protocol, classifies the receipt and renders the gate check and its notes.
//
// The protocol and the bounded diagnostics are shared with upstream. The Go gate looks at the
// Go port's own uses of package unsafe and keeps its receipts under .golang-anything; the
// external program still speaks cargo-anneal's `anneal verify --request ... --receipt-out ...`
// protocol, so it can be replaced or wrapped through the environment for a local proof.
package anneal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/XiaoBinGan/golang-anything/internal/app"
)

const (
	Name        = "anneal"
	ProgramEnv  = "GOLANG_ANYTHING_ANNEAL"
	UpstreamEnv = "RUST_ANYTHING_ANNEAL"
	Request     = "anneal/request.json"
	Receipt     = ".golang-anything/anneal-receipt.json"
	Settings    = "gate-settings.json"
)

// Platform reports whether cargo-anneal's stock Linux build can run here. Upstream requires
// x86-64 Linux with the GNU environment; Go cannot reliably detect the target environment from
// runtime alone, so a non-amd64 or non-Linux host is the portable, conservative answer and an
// explicit program override covers the rest.
func Platform() bool {
	return runtime.GOOS == "linux" && runtime.GOARCH == "amd64"
}

type Mode string

const (
	ModeOff     Mode = "off"
	ModeReport  Mode = "report"
	ModeRequire Mode = "require"
)

// ParseMode reads the gate-settings anneal value. The empty value is upstream's default,
// report, because Settings.anneal has #[serde(default)] and Mode defaults to Report.
func ParseMode(value string) (Mode, error) {
	switch value {
	case "", "report":
		return ModeReport, nil
	case "off":
		return ModeOff, nil
	case "require":
		return ModeRequire, nil
	default:
		return "", fmt.Errorf("%s: anneal must be off, report or require, not %q", Settings, value)
	}
}

// Program is the verifier to invoke. Explicit means the environment named it; an installed
// cargo-anneal without that name is still limited to the platform upstream ships for.
type Program struct {
	Path     string
	Explicit bool
	// NamedBy is the environment variable that named an explicit program. It is empty for
	// the installed program and defaults to ProgramEnv when a caller supplies only the bool.
	NamedBy string
}

// Resolve chooses the explicit environment program first, then an installed cargo-anneal.
// An empty environment value is unset, matching upstream's filter(|v| !v.is_empty()).
func Resolve(env string, installed bool) *Program {
	if env != "" {
		return &Program{Path: env, Explicit: true, NamedBy: ProgramEnv}
	}
	if installed {
		return &Program{Path: "cargo-anneal"}
	}
	return nil
}

// ResolveFromEnv reads the Go override first and keeps the upstream variable as an alias.
func ResolveFromEnv(lookup func(string) string, lookPath func(string) (string, error)) *Program {
	for _, name := range []string{ProgramEnv, UpstreamEnv} {
		if value := lookup(name); value != "" {
			return &Program{Path: value, Explicit: true, NamedBy: name}
		}
	}
	if _, err := lookPath("cargo-anneal"); err == nil {
		return &Program{Path: "cargo-anneal"}
	}
	return nil
}

// Proof is what a verified Anneal result rests on, mirroring upstream's Proof. Its fields stay
// private so callers read the same tool, scope and assumptions as the gate line.
type Proof struct {
	wholeCrate bool
	replaced   bool
	namedBy    string
}

// NewProof builds the proof description attached to a verified check.
func NewProof(wholeCrate, replaced bool, namedBy string) *Proof {
	if namedBy == "" {
		namedBy = ProgramEnv
	}
	return &Proof{wholeCrate: wholeCrate, replaced: replaced, namedBy: namedBy}
}

func (p *Proof) Tool() string { return "cargo-anneal" }

func (p *Proof) Scope() string {
	if p.wholeCrate {
		return "the whole crate, against its own spec"
	}
	return fmt.Sprintf("the functions %s selects, against its own spec", Request)
}

func (p *Proof) RestsOn() []string {
	what := []string{"spec:" + Request}
	if p.replaced {
		name := p.namedBy
		if name == "" {
			name = ProgramEnv
		}
		what = append(what, "program-named-by:"+name)
	}
	return what
}

// Status is a verdict class. Its string values are stable for callers that compare outcomes.
type Status string

const (
	Verified    Status = "verified"
	Unsupported Status = "unsupported"
	Failed      Status = "failed"
	NotRun      Status = "not_run"
)

// Outcome is what running the verifier established. Detail carries the bounded receipt summary
// or the failure to launch; it never includes unbounded diagnostics.
type Outcome struct {
	Status Status
	Detail string
}

// Count renders a count with the upstream singular/plural word.
func Count(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// GateCheck is one gate line for Anneal. A report-mode warning passes the gate unless it is a
// proof failure; in require mode every non-verified outcome fails. Skipped marks not_run in
// report mode, matching upstream's Check outcome.
type GateCheck struct {
	Passed       bool
	Skipped      bool
	Detail       string
	Fix          string
	OwnerOptions string
	Proof        *Proof
	// Reason names why a check did not settle its claim, as upstream's Check::reason does.
	Reason string
	// Outcome is the reporting outcome: passed, failed, unsupported, warning or not_run.
	Outcome ClaimOutcome
	// Claims carries the evidence behind the check. Anneal attaches exactly one claim.
	Claims []Claim
}

// Check resolves the program from the environment and installed PATH, then checks the crate.
func Check(crateDir string, allowedUnsafe int, mode Mode, notes *[]string) *GateCheck {
	program := ResolveFromEnv(os.Getenv, exec.LookPath)
	return CheckWith(crateDir, allowedUnsafe, mode, program, Platform(), notes)
}

// CheckWith is upstream check_with: the injectable core used by tests and by Check.
func CheckWith(crateDir string, allowedUnsafe int, mode Mode, program *Program, platform bool, notes *[]string) *GateCheck {
	if notes == nil {
		notes = &[]string{}
	}
	if mode == ModeOff || (allowedUnsafe == 0 && mode == ModeReport) {
		return nil
	}
	uses := Count(allowedUnsafe, "`unsafe` use")
	skipped := func(why, next string) *GateCheck {
		if mode == ModeRequire {
			return &GateCheck{
				Passed:  false,
				Detail:  fmt.Sprintf("%s requires Anneal, and %s", Settings, why),
				Fix:     next,
				Outcome: ClaimFailed,
			}
		}
		*notes = append(*notes, fmt.Sprintf(
			"%s kept with `// SAFETY:`. Anneal (alpha, https://github.com/google/anneal) can prove such code free of undefined behavior against a spec, but %s: %s",
			uses, why, next))
		return nil
	}
	if program == nil {
		return skipped(
			"it is not installed",
			fmt.Sprintf("on x86-64 Linux, `cargo install --locked cargo-anneal` and `cargo anneal setup`, then add %s with its spec and proof, and gate runs it", Request),
		)
	}
	if !program.Explicit && !platform {
		return skipped(
			"it runs on x86-64 Linux only today",
			fmt.Sprintf("run gate there, or set %s to a program that runs `cargo-anneal` on such a machine", ProgramEnv),
		)
	}
	if info, err := os.Stat(filepath.Join(crateDir, filepath.FromSlash(Request))); err != nil || info.IsDir() {
		return skipped(
			fmt.Sprintf("the crate has no %s", Request),
			"add it with the functions to verify (`cargo anneal skill --example` prints one, `cargo anneal init --proof-dir anneal` writes a starter Spec.lean and Proof.lean)",
		)
	}
	return Report(Run(crateDir, program.Path), mode, crateDir, program.Explicit, program.NamedBy)
}

const (
	maxStderr  = 64 << 10
	maxReceipt = 1 << 20
	runTimeout = 10 * time.Minute
)

type boundedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.buf.Len(); room > 0 {
		if len(p) > room {
			b.buf.Write(p[:room])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

// Run invokes the verifier and classifies this run's receipt. A receipt left by an earlier run
// is removed first: a program that exits 0 without writing must not borrow an old verification.
func Run(crateDir string, program string) Outcome {
	receipt := filepath.Join(crateDir, filepath.FromSlash(Receipt))
	if err := os.Remove(receipt); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Outcome{Status: NotRun, Detail: fmt.Sprintf(
			"the receipt of an earlier run at %s cannot be removed, so its status is not this run's: %v",
			receipt, err)}
	}
	if parent := filepath.Dir(receipt); parent != "." {
		_ = os.MkdirAll(parent, 0o755)
	}
	ctx, cancel := context.WithTimeout(context.Background(), runTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, "anneal", "verify", "--request", Request, "--receipt-out", Receipt)
	cmd.Dir = crateDir
	var stderr boundedBuffer
	stderr.max = maxStderr
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return Outcome{Status: NotRun, Detail: firstLine(ctx.Err().Error())}
	}
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			code = exitErr.ExitCode()
		} else {
			return Outcome{Status: NotRun, Detail: firstLine(err.Error())}
		}
	}
	parsed := readReceipt(receipt)
	return Classify(code, parsed, stderr.buf.String())
}

func readReceipt(path string) map[string]any {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxReceipt+1))
	if err != nil || len(raw) > maxReceipt || !utf8.Valid(raw) {
		return nil
	}
	var receipt map[string]any
	if err := json.Unmarshal(raw, &receipt); err != nil {
		return nil
	}
	return receipt
}

// Classify maps the program's exit code, receipt status and stderr to an outcome. A receipt is
// authoritative for the status; an exit code only turns the two verified statuses into a
// verification and otherwise is reported when no receipt status exists.
func Classify(code int, receipt map[string]any, stderr string) Outcome {
	status, _ := receipt["status"].(string)
	switch {
	case (status == "crate_verified" || status == "selected_unit_verified") && code == 0:
		return Outcome{Status: Verified, Detail: fmt.Sprintf("verified (%s); receipt in %s", status, Receipt)}
	case status == "unsupported":
		return Outcome{Status: Unsupported, Detail: Errors(receipt)}
	case status == "proof_failed" || status == "compiler_failed":
		phase, ok := receipt["phase"].(string)
		if !ok {
			phase = "?"
		}
		return Outcome{Status: Failed, Detail: fmt.Sprintf("%s in phase `%s`: %s", status, phase, Errors(receipt))}
	case strings.HasPrefix(status, "tainted_"):
		reasons := []string{}
		if items, ok := receipt["taint_reasons"].([]any); ok {
			for _, item := range items {
				if text, ok := item.(string); ok {
					reasons = append(reasons, text)
				}
			}
		}
		return Outcome{Status: Failed, Detail: fmt.Sprintf("%s: passed only with relaxed checks (%s)", status, strings.Join(reasons, ", "))}
	case status == "tool_failed":
		return Outcome{Status: NotRun, Detail: Errors(receipt)}
	default:
		exit := fmt.Sprintf("%d", code)
		if code < 0 {
			exit = "by signal"
		}
		line := []rune(firstLine(stderr))
		if len(line) > 300 {
			line = line[:300]
		}
		return Outcome{Status: NotRun, Detail: fmt.Sprintf("exit %s, %s", exit, string(line))}
	}
}

// Errors flattens a receipt's detail into at most three lines, counts the rest and appends the
// receipt's hint. It avoids a silent cut: the omitted count and the receipt that holds them are
// always named.
func Errors(receipt map[string]any) string {
	detail, _ := receipt["detail"].(string)
	var lines []string
	var parsed any
	if json.Unmarshal([]byte(detail), &parsed) == nil {
		object, _ := parsed.(map[string]any)
		if items, ok := object["unsupported"].([]any); ok {
			for _, item := range items {
				entry, _ := item.(map[string]any)
				path, _ := entry["path"].(string)
				if path == "" {
					path = "?"
				}
				reason, _ := entry["reason"].(string)
				if reason == "" {
					reason = "unsupported"
				}
				lines = append(lines, path+": "+reason)
			}
		} else if items, ok := object["diagnostics"].([]any); ok {
			for _, item := range items {
				if text, ok := item.(string); ok {
					lines = append(lines, text)
				}
			}
		}
	} else {
		for _, line := range strings.Split(detail, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				lines = append(lines, line)
			}
		}
	}
	total := len(lines)
	if total > 3 {
		lines = lines[:3]
		lines = append(lines, fmt.Sprintf("%s, listed in %s", Count(total-3, "more error"), Receipt))
	}
	if hint, ok := receipt["hint"].(string); ok {
		lines = append(lines, "hint: "+firstLine(hint))
	}
	if len(lines) == 0 {
		return "no detail in the receipt"
	}
	return strings.Join(lines, "\n")
}

func firstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// Report renders the outcome as a gate check and the fix or owner choice that clears it.
// namedBy is optional; an empty value names the Go override variable in the proof assumptions.
func Report(outcome Outcome, mode Mode, crateDir string, replaced bool, namedBy ...string) *GateCheck {
	const scope = "what Anneal checks of the `unsafe` code"
	rerun := fmt.Sprintf("run `cargo anneal verify --request %s` in %s to see the whole result", Request, app.CLIPath(crateDir))
	env := ProgramEnv
	if len(namedBy) > 0 && namedBy[0] != "" {
		env = namedBy[0]
	}
	var check *GateCheck
	var fix, owner, reason string
	var claim Claim
	switch outcome.Status {
	case Verified:
		proof := NewProof(strings.Contains(outcome.Detail, "(crate_verified)"), replaced, env)
		claim = ProvenClaim(Name, proof)
		return &GateCheck{
			Passed:  true,
			Detail:  outcome.Detail,
			Proof:   proof,
			Outcome: ClaimPassed,
			Claims:  []Claim{claim},
		}
	case Unsupported:
		reason = "Anneal does not support this code"
		check = &GateCheck{Passed: true, Detail: "warning: not supported for this code: " + outcome.Detail}
		claim = UnsupportedClaim(Name, AgainstSpec, scope, reason)
		fix = fmt.Sprintf("Anneal refuses this code today: verify only the functions it supports in %s", Request)
		owner = fmt.Sprintf("drop `\"anneal\": \"require\"` from %s", Settings)
	case Failed:
		reason = "Anneal did not accept it"
		check = &GateCheck{Passed: true, Detail: "warning: failed: " + outcome.Detail}
		claim = WarningClaim(Name, AgainstSpec, scope, reason)
		fix = rerun + "; fix the code, the spec or the proof"
	case NotRun:
		reason = "Anneal could not run"
		check = &GateCheck{Passed: true, Skipped: true, Detail: "warning: could not run: " + outcome.Detail}
		claim = NotRunClaim(Name, AgainstSpec, scope, reason)
		fix = "run `cargo anneal setup`, then " + rerun
	default:
		reason = "Anneal could not run"
		check = &GateCheck{Passed: true, Skipped: true, Detail: "warning: could not run: unknown anneal outcome"}
		claim = NotRunClaim(Name, AgainstSpec, scope, reason)
		fix = "run `cargo anneal setup`, then " + rerun
	}
	check.Reason = reason
	check.Claims = []Claim{claim}
	if mode == ModeRequire {
		check.Passed = false
		check.Skipped = false
		check.Detail = strings.TrimPrefix(check.Detail, "warning: ")
		check.Fix = fix
		check.OwnerOptions = owner
		check.Outcome = ClaimFailed
	} else {
		check.Fix = ""
		check.Outcome = claim.Outcome()
	}
	return check
}
