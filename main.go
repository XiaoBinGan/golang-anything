// Command golang-anything is the Go counterpart of rust-anything: it plans, records, scaffolds and
// proves a port into Go, one unit at a time.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"

	"github.com/XiaoBinGan/golang-anything/internal/usage"
	"github.com/XiaoBinGan/golang-anything/internal/version"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/analyzecli"
	"github.com/XiaoBinGan/golang-anything/internal/androiddevice"
	"github.com/XiaoBinGan/golang-anything/internal/app"
	"github.com/XiaoBinGan/golang-anything/internal/audit"
	"github.com/XiaoBinGan/golang-anything/internal/bench"
	"github.com/XiaoBinGan/golang-anything/internal/bridge"
	"github.com/XiaoBinGan/golang-anything/internal/buildinfo"
	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/confidence"
	"github.com/XiaoBinGan/golang-anything/internal/contract"
	"github.com/XiaoBinGan/golang-anything/internal/coverage"
	"github.com/XiaoBinGan/golang-anything/internal/delivery"
	"github.com/XiaoBinGan/golang-anything/internal/diff"
	"github.com/XiaoBinGan/golang-anything/internal/effects"
	"github.com/XiaoBinGan/golang-anything/internal/equiv"
	"github.com/XiaoBinGan/golang-anything/internal/evidence"
	"github.com/XiaoBinGan/golang-anything/internal/explain"
	"github.com/XiaoBinGan/golang-anything/internal/explore"
	"github.com/XiaoBinGan/golang-anything/internal/fastbridge"
	"github.com/XiaoBinGan/golang-anything/internal/frontdoor"
	"github.com/XiaoBinGan/golang-anything/internal/fuzz"
	"github.com/XiaoBinGan/golang-anything/internal/harness"
	"github.com/XiaoBinGan/golang-anything/internal/jswire"
	"github.com/XiaoBinGan/golang-anything/internal/knownfailures"
	"github.com/XiaoBinGan/golang-anything/internal/mapdoc"
	"github.com/XiaoBinGan/golang-anything/internal/mcp"
	"github.com/XiaoBinGan/golang-anything/internal/mutate"
	"github.com/XiaoBinGan/golang-anything/internal/newapp"
	"github.com/XiaoBinGan/golang-anything/internal/next"
	"github.com/XiaoBinGan/golang-anything/internal/obligations"
	"github.com/XiaoBinGan/golang-anything/internal/parsehelper"
	"github.com/XiaoBinGan/golang-anything/internal/personaldata"
	"github.com/XiaoBinGan/golang-anything/internal/pin"
	"github.com/XiaoBinGan/golang-anything/internal/pkg"
	"github.com/XiaoBinGan/golang-anything/internal/profile"
	"github.com/XiaoBinGan/golang-anything/internal/projects"
	"github.com/XiaoBinGan/golang-anything/internal/promote"
	"github.com/XiaoBinGan/golang-anything/internal/record"
	"github.com/XiaoBinGan/golang-anything/internal/recording"
	"github.com/XiaoBinGan/golang-anything/internal/report"
	"github.com/XiaoBinGan/golang-anything/internal/restore"
	"github.com/XiaoBinGan/golang-anything/internal/result"
	"github.com/XiaoBinGan/golang-anything/internal/rules"
	"github.com/XiaoBinGan/golang-anything/internal/rustguide"
	"github.com/XiaoBinGan/golang-anything/internal/scaffold"
	"github.com/XiaoBinGan/golang-anything/internal/selftest"
	"github.com/XiaoBinGan/golang-anything/internal/setup"
	"github.com/XiaoBinGan/golang-anything/internal/shadow"
	"github.com/XiaoBinGan/golang-anything/internal/spec"
	"github.com/XiaoBinGan/golang-anything/internal/state"
	"github.com/XiaoBinGan/golang-anything/internal/switched"
	"github.com/XiaoBinGan/golang-anything/internal/synth"
	tolpkg "github.com/XiaoBinGan/golang-anything/internal/tolerance"
	"github.com/XiaoBinGan/golang-anything/internal/toolchain"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
	"github.com/XiaoBinGan/golang-anything/internal/wasmbridge"
	"github.com/XiaoBinGan/golang-anything/internal/worthit"
)

// version is what the tool says about itself: the module version when the binary carries one, and the
// shape of the build otherwise.

// sizeText prints a file size in the unit that keeps two significant digits: a 52 KB addon was reported as "0.0 MB", which reads like a failed build.
func sizeText(n int64) string {
	if n < 1<<20 {
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

func main() { realMain() }

// errVerdictFailed is a command that ran to completion and reported a failing verdict, such as
// `diff` when a case differs or `mutate` when a change survives. Upstream prints the report and
// exits 1 without an extra error line; `gate` keeps its error return so callers can read why.
var errVerdictFailed = errors.New("verdict failed")

// usageError is a bad combination or value of flags. clap reports those on stderr with exit 2;
// ordinary runtime errors keep their existing exit status so command verdicts stay chained.
type usageError struct{ error }

func usageErrorf(format string, args ...any) error {
	return usageError{fmt.Errorf(format, args...)}
}

// verdictError is a command verdict that has already been printed. main exits 1 without
// printing another error line or JSON envelope, as upstream returns ExitCode::FAILURE after
// emitting the report for a failing diff, gate or fuzz run.
type verdictError struct{ error }

func (e verdictError) Unwrap() error { return e.error }

func verdictErrorf(format string, args ...any) error {
	return verdictError{fmt.Errorf(format, args...)}
}

// wantsJSON mirrors upstream's wants_json: under --json or --json-events, and for result
// (which always prints JSON), a failure is also a JSON envelope on stdout. Everything after
// a standalone -- belongs to a workload.
func wantsJSON(args []string) bool {
	first := ""
	for i, arg := range args {
		if arg == "--" {
			args = args[:i]
			break
		}
		if i == 0 {
			first = arg
		}
	}
	if first == "result" {
		return true
	}
	for _, arg := range args {
		if arg == "--json" || arg == "--json-events" {
			return true
		}
	}
	return false
}

type errorEnvelope struct {
	Schema string `json:"schema"`
	Error  struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// writeErrorJSON encodes the error envelope in the schema rust-anything/error@1 shape under the Go
// tool's schema name: {"schema":"golang-anything/error@1","error":{"code":...,"message":...}}.
// The caller decides what a failed write means: reportFailure still writes the error: line to
// stderr when stdout is a closed pipe.
func writeErrorJSON(w io.Writer, code, message string) error {
	env := errorEnvelope{Schema: state.Schema("error")}
	env.Error.Code = code
	env.Error.Message = message
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(env); err != nil {
		return err
	}
	_, err := w.Write(buf.Bytes())
	return err
}

// emitErrorJSON writes the envelope to stdout and leaves reporting a failed write to the process's
// pipe semantics; main() has already established stdout as the JSON stream.
func emitErrorJSON(code, message string) {
	_ = writeErrorJSON(os.Stdout, code, message)
}

// errorCode classifies a runtime failure with the same codes upstream reports. The text
// patterns cover the Go tool's wording; when nothing matches, "failed" is the stable code.
func errorCode(err error) string {
	text := err.Error()
	switch {
	case strings.Contains(text, "recorded cases match") && strings.Contains(text, "switch it on once they all do"):
		return "cases_mismatch"
	case strings.Contains(text, "bridge the crate first") ||
		(strings.Contains(text, "golang-anything bridge") && strings.Contains(text, " first")):
		return "not_bridged"
	case strings.Contains(text, "run `golang-anything record` first") ||
		(strings.HasPrefix(text, "not switching ") && strings.Contains(text, "no cases.jsonl: nothing was recorded")):
		return "not_recorded"
	case strings.Contains(text, "is older than the crate's sources"):
		return "stale_build"
	case strings.HasPrefix(text, "no kept result") || strings.HasPrefix(text, "the kept result"):
		return "result_not_kept"
	case strings.HasPrefix(text, "no folder") || strings.Contains(text, "no such file or directory") || errors.Is(err, os.ErrNotExist):
		return "not_found"
	default:
		return "failed"
	}
}

// reportFailure prints the error the way upstream does: error JSON on stdout when JSON was
// requested, one error: line on stderr, and a build hint when there is one.
func reportFailure(err error, code string) {
	message := err.Error()
	if code == "" {
		code = errorCode(err)
	}
	if wantsJSON(os.Args[1:]) {
		emitErrorJSON(code, message)
	}
	fmt.Fprintln(os.Stderr, "error:", message)
	if hint, ok := rustguide.BuildHint(message); ok {
		fmt.Fprintln(os.Stderr, hint)
	}
}

// versionJSON is what `--version --json` prints: the tool name, the build version and the schema
// of every result this CLI can name. It is compact like upstream's version_json(), unlike the
// pretty-printed result documents.
func versionJSON() ([]byte, error) {
	schemas := make(map[string]string, len(state.SchemaNames()))
	for _, command := range state.SchemaNames() {
		schemas[command] = state.Schema(command)
	}
	return json.Marshal(struct {
		Name    string            `json:"name"`
		Version string            `json:"version"`
		Schemas map[string]string `json:"schemas"`
	}{"golang-anything", version.Package(), schemas})
}

// versionJSONRequested recognizes exactly the two-argument forms upstream answers before clap:
// --version --json, --json --version and the -V spellings. The plain version command keeps its
// existing output.
func versionJSONRequested(args []string) bool {
	if len(args) != 2 {
		return false
	}
	versionArg, jsonArg := false, false
	for _, arg := range args {
		switch arg {
		case "--version", "-V", "-version":
			versionArg = true
		case "--json":
			jsonArg = true
		}
	}
	return versionArg && jsonArg
}

// commandUsage lists the flags of the commands aligned with rust-anything v6.3.0. Top-level help
// keeps one line per command; these fuller pages answer `golang-anything <cmd> --help`.
var commandUsage = sync.OnceValue(func() map[string]string {
	return map[string]string{
		"analyze": analyzecli.Usage,
		"bridge": `Usage:
  golang-anything bridge <crate>
  golang-anything bridge <root> <unit> [--kind napi|wasm] [--out DIR|-o DIR] [--name NAME]
                              [--force] [--keep NAME[: REASON]]... [--batch FUNC:PARAM]...
                              [--as-json TYPE]... [--allocator mimalloc|rusty_alloc]
                              [--end-state replace|bindings|scaffold]
`,
		"build": `Usage:
  golang-anything build [crate] [--profile host|android]
      [--abi ABI]... [--api API] [--ndk DIR] [--jni-libs DIR]
  golang-anything build --fast [crate] [--node-include DIR]
`,
		"profile": `Usage:
  golang-anything profile <repo> [--command CMD] [--node-arg ARG] [--json]
      [--lang LANG] [--hotpath] [--pprof FILE] [--strip-prefix DIR]
      [--top N] [--timeout D] [-- <COMMAND>...]
`,
		"enable": `Usage:
  golang-anything enable [crate] [--only NAME]... [--partial | --force] [--async] [--json]
`,
		"disable": `Usage:
  golang-anything disable [crate] [--json]
`,
		"record": `Usage:
  golang-anything record [crate] [--unit ID] [--only NAMES]
      [--count N] [--inputs FILE] [--module FILE] [--resolve-from DIR] [--node-arg ARG]...
      [--float-tolerance N] [--allow-large-tolerance]
      [--ignore-key-order | --no-ignore-key-order] [--messages | --no-messages]
      [--from-tests -- TEST_COMMAND...] [--test-coverage CMD] [--timeout D]
      [--profile host|android] [--device SERIAL]
      [--pin-clock | --no-pin-clock] [--sandbox] [--allow-dropped N]
      [--explore-states N] [--explore-depth N] [--again]
`,
		"diff": `Usage:
  golang-anything diff [crate] [--json] [--all] [--redact]
      [--tolerance N] [--float-tolerance N] [--allow-large-tolerance]
      [--ignore-key-order] [--messages] [--module FILE] [--node-arg ARG]...
      [--fn NAME]... [--group ID] [--show N]
      [--write-known-failures | --prune-known-failures]
      [--profile host|android] [--device SERIAL] [--jni-libs DIR]
      [--android-driver JAR] [--android-targets FILE]
`,
		"gate": `Usage:
  golang-anything gate [crate] [--json | --json-events]
      [--heldout N] [--heldout-seed S] [--held-out-cases N] [--held-out-seed S]
      [--node-arg ARG]... [--accept-known-diffs N] [--accept-known-failures N]
      [--accept-dropped N] [--accept-smaller-recording]
      [--accept-missing-baseline REASON] [--junit-out FILE]
  golang-anything gate --junit-from FILE
  golang-anything gate --history [--json]
`,
		"fuzz": `Usage:
  golang-anything fuzz [crate] [--cases N] [--count N] [--seed S] [--time SECS]
      [--keep | --keep=all] [--resolve-from DIR] [--sandbox] [--generator COMMAND]
      [--explore-states N] [--explore-depth N] [--journal FILE] [--json]
      [--node-arg ARG]... [--tolerance N]
`,
		"bench": `Usage:
  golang-anything bench [crate] [--min-ms N] [--repeat N] [--json]
      [--resolve-from DIR] [--node-arg ARG]... [--explain] [--counts] [--instructions]
      [--baseline] [--batch-sweep FUNCTION] [--batch-sizes 1,2,5]
  golang-anything bench --compare BEFORE AFTER [--json]
`,
		"package": `Usage:
  golang-anything package [crate] [--name NAME] [--version VERSION]
      [--out DIR|-o DIR] [--fallback MODULE] [--bin COMMAND]... [--original NAME@VERSION]
      [--dry-run] [--json] [--shape library|cli|service]
`,
		"explore": `Usage:
  golang-anything explore [crate] [--class CLASS] [--states N] [--depth N]
      [--classes] [--dot FILE] [--json] [--resolve-from DIR] [--sandbox]
      [--node-arg ARG]...
`,
		"shadow": `Usage:
  golang-anything shadow [crate] [--out FILE|-o FILE] [--sample SHARE]
      [--until YYYY-MM-DD] [--side-effects NAME]...
`,
		"app replay": `Usage:
  golang-anything app replay [repo] [--build CMD] [--command CMD] [--args LIST]
      [--timeout SECS] [--port PORT] [--case CASE] [--redact] [--json]
`,
		"app record": `Usage:
  golang-anything app record [repo] -- COMMAND...
      [--inputs FILE] [--normalize NAME]... [--stderr exact|status-only]
      [--error-bodies exact|status-only] [--name NAME] [--no-traps] [--timeout SECS]
      [--http | --no-http] [--port PORT] [--arg ARG]... [--no-args] [--fresh PATH]...
      [--no-fresh] [--pace MS] [--ready-timeout SECS] [--ready "METHOD PATH"]
      [--float-tolerance N] [--allow-large-tolerance] [--float-file PATH=FMT]...
      [--effects KINDS]... [--effect-env VAR=KIND]... [--effect-response SPEC]...
      [--db-reset COMMAND] [--db-dump COMMAND] [--sandbox] [--json]
      [--command CMD] [--args LIST] [--runs N] [--dumped PATH]... [--no-dumped]
`,
	}
})

// commandHelp extracts the usage lines for one command from the single help constant. The CLI has
// one help text, not a second set of per-command strings that could drift from it.
func commandHelp(command string) string {
	if text, ok := commandUsage()[command]; ok {
		return text
	}
	prefix := "  golang-anything " + command
	var lines []string
	for _, line := range strings.Split(usage.Text, "\n") {
		if line == prefix || strings.HasPrefix(line, prefix+" ") {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return usage.Text
	}
	// Upstream clap prints a command's usage on stdout and exits 0. The global list remains the
	// source of truth, so this is the same text a person sees in `--help`.
	return "Usage:\n" + strings.Join(lines, "\n") + "\n\nRun `golang-anything --help` for every command and `golang-anything <command> --help` for its flags.\n"
}

// knownCommands are the entries the dispatcher below serves. Only these answer command help;
// `nonsense --help` is still an unknown subcommand, as it is in clap.
var knownCommands = sync.OnceValue(func() map[string]bool {
	return map[string]bool{
		"analyze": true, "record": true, "scaffold": true, "synth": true, "diff": true, "gate": true,
		"build": true, "bridge": true, "bench": true, "cases": true, "projects": true, "coverage": true,
		"log": true, "rules": true, "contract": true, "docs": true, "next": true, "confidence": true,
		"new": true, "worth-it": true, "obligations": true, "spec": true, "selftest": true, "result": true,
		"explore": true, "equiv": true, "mutate": true, "map": true, "clean": true, "doctor": true,
		"fast": true, "wasm": true, "check": true, "promote": true, "enable": true, "disable": true,
		"shadow": true, "shadow-report": true, "fuzz": true, "refresh": true, "report": true,
		"package": true, "app": true, "front-door": true, "profile": true, "go": true, "mcp": true,
		"setup": true,
	}
})

var knownAppCommands = sync.OnceValue(func() map[string]bool {
	return map[string]bool{
		"record": true, "replay": true, "capture": true, "inspect": true, "shadow-replay": true,
		"client-check": true, "shadow": true, "front-door": true, "wire": true, "lift": true, "drift": true,
	}
})

// requestedCommandHelp recognizes `cmd --help`, `cmd -h`, `help cmd`, and `app sub --help`.
// A --help after the standalone -- separator belongs to a workload, not to this tool.
func requestedCommandHelp(args []string) (string, bool) {
	if len(args) == 0 {
		return "", false
	}
	if args[0] == "help" {
		if len(args) == 1 {
			return usage.Text, true
		}
		name := args[1]
		if !knownCommands()[name] {
			return "", false
		}
		if name == "app" && len(args) > 2 && knownAppCommands()[args[2]] {
			name += " " + args[2]
		}
		return commandHelp(name), true
	}
	name := args[0]
	if !knownCommands()[name] {
		return "", false
	}
	// These commands print their own, richer help (topic list, agent list, per-subcommand flags)
	// on stdout. Leave that path alone; the global usage is still their fallback for `help <cmd>`.
	if name == "docs" || name == "setup" || name == "front-door" {
		return "", false
	}
	start := 1
	if name == "app" && len(args) > 1 && !strings.HasPrefix(args[1], "-") {
		if !knownAppCommands()[args[1]] {
			return "", false
		}
		name += " " + args[1]
		start = 2
	}
	for _, arg := range args[start:] {
		if arg == "--" {
			break
		}
		if arg == "-h" || arg == "--help" {
			return commandHelp(name), true
		}
	}
	return "", false
}

// realMain is the dispatch, split out so a test can call it with arguments of its own.
func realMain() {
	// A cgo build of this tool answers parse requests itself: that is what makes the fast build's
	// sidecar free — it is the same program, started for one thing.
	if len(os.Args) > 1 && os.Args[1] == "__parse" {
		parsehelper.Serve()
		return
	}
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage.Text)
		os.Exit(2)
	}
	if versionJSONRequested(os.Args[1:]) {
		raw, err := versionJSON()
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(2)
		}
		_, _ = os.Stdout.Write(append(raw, '\n'))
		return
	}
	// A tool that cannot say what version it is makes every bug report a guess. `--version` and
	// `version` both answer, and neither needs the parser.
	switch os.Args[1] {
	case "--version", "-V", "-version", "version":
		fmt.Println(version.String())
		return
	case "--help", "-h":
		// WriteString, not Fprint: the fmt printer lazily builds its own state on first use, and that
		// one-time cost (tens of microseconds) is most of what --help spends inside main.
		os.Stdout.WriteString(usage.Text)
		return
	}
	if text, ok := requestedCommandHelp(os.Args[1:]); ok {
		os.Stdout.WriteString(text)
		return
	}
	var err error
	switch os.Args[1] {
	case "analyze":
		err = runAnalyze(os.Args[2:])
	case "record":
		err = runRecord(os.Args[2:])
	case "scaffold":
		err = runScaffold(os.Args[2:])
	case "synth":
		err = runSynth(os.Args[2:])
	case "diff":
		err = runDiff(os.Args[2:], false)
	case "gate":
		err = runDiff(os.Args[2:], true)
	case "build":
		err = runBuild(os.Args[2:])
	case "bridge":
		err = runBridge(os.Args[2:])
	case "bench":
		err = runBench(os.Args[2:])
	case "cases":
		err = runCases(os.Args[2:])
	case "projects":
		err = runProjects(os.Args[2:])
	case "coverage":
		err = runCoverage(os.Args[2:])
	case "log":
		err = runLog(os.Args[2:])
	case "rules":
		err = runRules(os.Args[2:])
	case "contract":
		err = runContract(os.Args[2:])
	case "docs":
		err = runDocs(os.Args[2:])
	case "next":
		err = runNext(os.Args[2:])
	case "confidence":
		err = runConfidence(os.Args[2:])
	case "new":
		err = runNew(os.Args[2:])
	case "worth-it":
		err = runWorthIt(os.Args[2:])
	case "obligations":
		err = runObligations(os.Args[2:])
	case "spec":
		err = runSpec(os.Args[2:])
	case "selftest":
		err = runSelftest(os.Args[2:])
	case "result":
		err = runResult(os.Args[2:])
	case "explore":
		err = runExplore(os.Args[2:])
	case "equiv":
		err = runEquiv(os.Args[2:])
	case "mutate":
		err = runMutate(os.Args[2:])
	case "map":
		err = runMap(os.Args[2:])
	case "clean":
		err = runClean(os.Args[2:])
	case "doctor":
		err = runDoctor(os.Args[2:])
	case "fast":
		err = runFast(os.Args[2:])
	case "wasm":
		err = runWasm(os.Args[2:])
	case "check":
		err = runCheck(os.Args[2:])
	case "promote":
		err = runPromote(os.Args[2:])
	case "enable":
		err = runEnable(os.Args[2:])
	case "disable":
		err = runDisable(os.Args[2:])
	case "shadow":
		err = runShadow(os.Args[2:], false)
	case "shadow-report":
		err = runShadow(os.Args[2:], true)
	case "fuzz":
		err = runFuzz(os.Args[2:])
	case "refresh":
		err = runRefresh(os.Args[2:])
	case "report":
		err = runReport(os.Args[2:])
	case "package":
		err = runPackage(os.Args[2:])
	case "app":
		err = runApp(os.Args[2:])
	case "front-door":
		err = runFrontDoor(os.Args[2:])
	case "profile":
		err = runProfile(os.Args[2:])
	case "go":
		err = runGo(os.Args[2:])
	case "mcp":
		err = runMCP()
	case "setup":
		err = runSetup(os.Args[2:])
	case "-h", "--help", "help":
		os.Stdout.WriteString(usage.Text)
		return
	default:
		// clap reports an unknown subcommand as a usage error, on stderr, with exit status 2.
		message := fmt.Sprintf("unrecognized subcommand %q", os.Args[1])
		if wantsJSON(os.Args[1:]) {
			emitErrorJSON("usage", message)
		}
		fmt.Fprintf(os.Stderr, "error: %s\n\n%s", message, usage.Text)
		os.Exit(2)
	}
	if err != nil {
		// A command that already printed its failing verdict exits 1 silently: diff, gate and
		// fuzz all report the failure in stdout and upstream adds no second error line.
		if errors.Is(err, errIncompleteCapture) || errors.Is(err, errVerdictFailed) {
			os.Exit(1)
		}
		var verdict verdictError
		if errors.As(err, &verdict) {
			os.Exit(1)
		}
		// Go's flag package stops at the first non-flag, so `cmd <path> --flag` arrives as extra arguments and every command's "takes one …" message sends the reader to the wrong place.
		// One note here covers all of them; where a command already says it, the note is redundant but harmless.
		if bad := misplacedFlag(os.Args[2:]); bad != "" && looksLikeArityError(err) {
			// No invented command line here: `record --only <crate>` would look like advice and be wrong (it also needs --unit). The flag, the command and where to read the rest is enough.
			message := fmt.Sprintf("%v\nthe flag %s came after an argument; flags go before the paths — see `golang-anything %s --help`", err, bad, os.Args[1])
			if wantsJSON(os.Args[1:]) {
				emitErrorJSON("usage", message)
			}
			fmt.Fprintln(os.Stderr, "error:", message)
			os.Exit(2)
		}
		var usage usageError
		if errors.As(err, &usage) {
			reportFailure(err, "usage")
			os.Exit(2)
		}
		// A command that rejected its arguments without wrapping a usageError is still a usage
		// failure: clap gives missing and surplus arguments code "usage" in the JSON envelope.
		if looksLikeArityError(err) {
			reportFailure(err, "usage")
			os.Exit(2)
		}
		reportFailure(err, "")
		// Upstream reports every runtime error through anyhow and exits 2. A failing command
		// verdict above is the only non-zero status that stays 1.
		os.Exit(2)
	}
}

// looksLikeArityError narrows the misplaced-flag note to commands whose argument count failed.
// A real runtime failure with a valid flag written after the path must keep its own error code.
func looksLikeArityError(err error) bool {
	text := err.Error()
	return strings.Contains(text, "takes at most one") || strings.Contains(text, "takes one ") ||
		strings.Contains(text, "takes exactly one") || strings.Contains(text, "takes no ") ||
		strings.Contains(text, "takes a ") || strings.Contains(text, "needs --") ||
		strings.Contains(text, "needs exactly one") || strings.Contains(text, "argument(s)")
}

// newFlagSet parses a command's flags without exiting the process. Parse failures return to
// main so --json can emit the error envelope and every failure can share the exit-code rules.
func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// flagValueFlags are the flags in this file that take a value, so misplacedFlag can tell a flag's argument
// from a path. Without this table `--unit src/a.ts --only f` looked misordered: src/a.ts is not a path.
var flagValueFlags = sync.OnceValue(func() map[string]bool {
	return map[string]bool{
		"tolerance": true, "count": true, "heldout": true, "heldout-seed": true, "held-out-cases": true, "held-out-seed": true, "accept-dropped": true, "min-ms": true, "repeat": true,
		"runs": true, "shown": true, "top": true, "seed": true, "agent": true, "args": true, "call": true,
		"command": true, "crate": true, "inputs": true, "name": true, "node-arg": true, "node-include": true,
		"only": true, "original": true, "out": true, "port": true, "shape": true, "test-coverage": true,
		"unit": true, "version": true, "float-tolerance": true, "root": true, "o": true,
		"profile": true, "api": true, "ndk": true, "jni-libs": true,
	}
})

// misplacedFlag answers the first flag-shaped argument that appears after a non-flag one, or "" when the order is fine.
// A value-taking flag's value is skipped: it is the flag's argument, not a path.
func misplacedFlag(args []string) string {
	seenPath := false
	expectValue := false
	for _, a := range args {
		if expectValue {
			expectValue = false
			continue
		}
		if a == "--" {
			break
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			if seenPath {
				return a
			}
			name := strings.TrimLeft(a, "-")
			if !strings.Contains(name, "=") && flagValueFlags()[name] {
				expectValue = true
			}
			continue
		}
		seenPath = true
	}
	return ""
}

// parseInterspersedFlags parses a command's known flags wherever they appear before "--", including
// after positional arguments. The FlagSet is the source of truth: a value flag is found with Lookup and
// a boolean flag through IsBoolFlag, so a new flag does not need a second table. An unknown flag before
// the first positional stays in the flag group for fs.Parse to report; one after a positional stays with
// the positionals, so it is not swallowed and the dispatcher's misplacedFlag note can still name it.
// After "--", every token is positional, which keeps a workload or a file literally named "--json" out of
// the flag parser.
func parseInterspersedFlags(fs *flag.FlagSet, args []string) error {
	flags := make([]string, 0, len(args))
	positional := make([]string, 0, len(args))
	seenPositional := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if len(arg) < 2 || arg[0] != '-' {
			positional = append(positional, arg)
			seenPositional = true
			continue
		}
		name := strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-")
		if strings.Contains(arg, "=") {
			if i := strings.IndexByte(name, '='); i >= 0 {
				name = name[:i]
			}
		}
		f := fs.Lookup(name)
		if f == nil {
			if seenPositional {
				positional = append(positional, arg)
			} else {
				flags = append(flags, arg)
			}
			continue
		}
		flags = append(flags, arg)
		if strings.Contains(arg, "=") {
			continue
		}
		if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
			continue
		}
		if i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	if err := fs.Parse(append(flags, positional...)); err != nil {
		return usageError{err}
	}
	return nil
}

func runAnalyze(args []string) error {
	if err := analyzecli.Run(args); err != nil {
		var ue analyzecli.UsageError
		if errors.As(err, &ue) {
			return usageError{ue}
		}
		return err
	}
	return nil
}

// unitFrom finds the unit the manifest or the plan names.
//
// The plan root is the repository the crate was made from: the crate is a folder inside it, so the
// search starts at the nearest parent that still contains the unit's path.
func unitFrom(crateDir, id string) (analyze.Unit, error) {
	root, err := planRoot(crateDir, id)
	if err != nil {
		return analyze.Unit{}, err
	}
	rep, err := analyze.Run(root)
	if err != nil {
		return analyze.Unit{}, err
	}
	for _, u := range rep.Units {
		if u.ID == id {
			return u, nil
		}
	}
	var ids []string
	for _, u := range rep.Units {
		ids = append(ids, u.ID)
	}
	if len(ids) == 0 {
		return analyze.Unit{}, fmt.Errorf("no unit %q, and %s has no unit to port", id, root)
	}
	return analyze.Unit{}, fmt.Errorf("no unit %q in %s; the plan lists %s", id, root, strings.Join(ids, ", "))
}

// planRoot walks up from the crate until the unit's file exists under a parent.
func planRoot(crateDir, id string) (string, error) {
	dir, err := filepath.Abs(crateDir)
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "golang-anything.json")); err != nil {
			if _, err := os.Stat(filepath.Join(dir, id)); err == nil {
				return dir, nil
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no folder above %s holds %s", crateDir, id)
		}
		dir = parent
	}
}

func runRecord(args []string) error {
	fs := newFlagSet("record")
	unit := fs.String("unit", "", "unit id from analyze")
	only := fs.String("only", "", "comma-separated export names; cases.jsonl is rewritten, so cases for the other exports go")
	inputs := fs.String("inputs", "", "JSONL of real calls to replay: {\"fn\": name, \"args\": [...]}; every wired recorder reads it (drivers at run time, generated-source languages inline the calls)")
	fromTests := fs.Bool("from-tests", false, "capture calls from the original's own tests: record --from-tests -- go test ./... (TypeScript/JavaScript, Python, Ruby or Go)")
	tests := fs.String("test-coverage", "", "run this test command to learn which exports no test touches")
	timeout := fs.Duration("timeout", 0, "overall recording timeout")
	pinClock := fs.Bool("pin-clock", false, "pin the recorder clock and random seed")
	noPinClock := fs.Bool("no-pin-clock", false, "stop pinning the clock and random numbers")
	sandbox := fs.Bool("sandbox", false, "run the original with no network and a read-only repository")
	profile := fs.String("profile", "host", "record profile: host or android")
	device := fs.String("device", "", "Android device serial (--profile android; default ANDROID_SERIAL or the only device)")
	allowDropped := fs.Int("allow-dropped", 0, "accept this many generated inputs without a recorded outcome (default 0)")
	count := fs.Int("count", 200, "generated cases per function")
	module := fs.String("module", "", "import the original from this JS module instead of the TS source")
	resolveFrom := fs.String("resolve-from", "", "resolve npm packages from this folder's node_modules")
	var nodeArgs multiValue
	fs.Var(&nodeArgs, "node-arg", "extra argument for node; repeatable")
	floatTolerance := fs.Float64("float-tolerance", 0, "floats match within this relative tolerance; 0 removes it")
	allowLargeTolerance := fs.Bool("allow-large-tolerance", false, "allow a float tolerance above 1e-6")
	// The override pairs are resolved by lastFlagIs so the last spelling wins, as clap's
	// overrides_with does. Registration still happens before parsing so fs.Visit can see them.
	fs.Bool("ignore-key-order", false, "compare objects regardless of key order")
	fs.Bool("no-ignore-key-order", false, "keep the original's key order")
	fs.Bool("messages", false, "compare full error messages")
	fs.Bool("no-messages", false, "compare only the error class, not its text")
	exploreStates := fs.Int("explore-states", 100, "states to explore per class")
	exploreDepth := fs.Int("explore-depth", 8, "longest call sequence state exploration follows")
	again := fs.Bool("again", false, "run record again with the flags saved by the last run; takes no other flag")
	rawArgs := args
	var testCommand []string
	for i, arg := range args {
		if arg == "--" {
			rawArgs = args[:i]
			testCommand = append(testCommand, args[i+1:]...)
			break
		}
	}
	if err := parseInterspersedFlags(fs, rawArgs); err != nil {
		return err
	}
	visited := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
	if len(testCommand) > 0 && !*fromTests {
		return fmt.Errorf("a command after `--` is the test suite for `--from-tests`; add the flag")
	}
	if *fromTests && len(testCommand) == 0 {
		return fmt.Errorf("--from-tests needs the test command after `--`, e.g. `-- go test ./...`")
	}
	if fs.NArg() > 1 {
		return usageErrorf("record takes at most one crate folder")
	}
	if *again {
		for _, name := range []string{"count", "inputs", "module", "resolve-from", "node-arg", "float-tolerance", "allow-large-tolerance", "ignore-key-order", "no-ignore-key-order", "messages", "no-messages", "from-tests", "profile", "device", "pin-clock", "no-pin-clock", "sandbox", "allow-dropped", "explore-states", "explore-depth", "unit", "only", "test-coverage", "timeout"} {
			if visited[name] {
				return fmt.Errorf("record --again runs the saved flags and takes no other flag (--%s given)", name)
			}
		}
		if len(testCommand) > 0 {
			return fmt.Errorf("record --again runs the saved flags and takes no command after `--`")
		}
		return runRecordAgain(fs.Arg(0))
	}
	if len(visited) > 0 && visited["pin-clock"] && visited["no-pin-clock"] {
		return usageErrorf("record: --pin-clock and --no-pin-clock cannot be combined")
	}
	if *profile != "host" && *profile != "android" {
		return usageErrorf("record: unknown --profile %q (host or android)", *profile)
	}
	if *count < 0 {
		return usageErrorf("record: --count must be 0 or more")
	}
	if *allowDropped < 0 {
		return usageErrorf("record: --allow-dropped must be 0 or more")
	}
	if *exploreStates < 0 {
		return usageErrorf("record: --explore-states must be 0 or more")
	}
	if *exploreDepth < 0 {
		return usageErrorf("record: --explore-depth must be 0 or more")
	}
	if visited["float-tolerance"] {
		t, err := tolpkg.CheckBounded(*floatTolerance, *allowLargeTolerance)
		if err != nil {
			return err
		}
		*floatTolerance = t
	}
	if *sandbox && *fromTests {
		return fmt.Errorf("record: --sandbox cannot be used with --from-tests")
	}
	if *count == 0 && *inputs == "" && !*fromTests {
		return fmt.Errorf("`--count 0` records nothing: pass --count 1 or more, or give cases with --inputs or --from-tests")
	}
	if *profile == "host" && *device != "" {
		return fmt.Errorf("record: --device needs --profile android")
	}
	if *profile == "android" && *sandbox {
		return fmt.Errorf("record: --sandbox runs the original on this host and does not apply to --profile android")
	}
	if *profile == "android" && *tests != "" {
		return fmt.Errorf("record: --test-coverage is not wired for --profile android; record on the device and use the host suite separately")
	}
	crate := "."
	if fs.NArg() == 1 {
		crate = fs.Arg(0)
	}
	unitID := *unit
	if unitID == "" {
		m, err := readManifest(crate)
		if err != nil {
			return fmt.Errorf("record needs --unit <id> or a crate with golang-anything.json: %w", err)
		}
		unitID = m.Unit
	}
	u, err := unitFrom(crate, unitID)
	if err != nil {
		return err
	}
	if *module != "" || *resolveFrom != "" || len(nodeArgs) > 0 {
		isNode := false
		for _, file := range u.Files {
			lower := strings.ToLower(file)
			if strings.HasSuffix(lower, ".ts") || strings.HasSuffix(lower, ".tsx") || strings.HasSuffix(lower, ".js") ||
				strings.HasSuffix(lower, ".jsx") || strings.HasSuffix(lower, ".mjs") || strings.HasSuffix(lower, ".cjs") ||
				strings.HasSuffix(lower, ".mts") || strings.HasSuffix(lower, ".cts") {
				isNode = true
				break
			}
		}
		if !isNode {
			flagName := "--node-arg"
			if *module != "" {
				flagName = "--module"
			} else if *resolveFrom != "" {
				flagName = "--resolve-from"
			}
			return fmt.Errorf("record: %s applies only to a TS/JS unit, not %s", flagName, u.ID)
		}
	}
	var names []string
	if *only != "" {
		names = strings.Split(*only, ",")
	}
	var command []string
	if *tests != "" {
		command = strings.Fields(*tests)
	}
	inputsPath := *inputs
	if *fromTests {
		cap, err := record.CaptureFromTests(record.CaptureOptions{
			CrateDir: crate, Unit: u, Command: testCommand, Output: os.Stderr,
		})
		if err != nil {
			return err
		}
		defer os.Remove(cap.Inputs)
		total := 0
		names := make([]string, 0, len(cap.PerFunction))
		for name := range cap.PerFunction {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			total += cap.PerFunction[name]
		}
		noun := "calls"
		if total == 1 {
			noun = "call"
		}
		suffix := ""
		if !cap.TestsPassed {
			suffix = " (the test command failed; calls made before that are kept)"
		}
		fmt.Printf("Captured %d %s from the tests%s:\n", total, noun, suffix)
		for _, name := range names {
			fmt.Printf("  %s: %d\n", name, cap.PerFunction[name])
		}
		for _, skipped := range cap.Skipped {
			fmt.Printf("  not captured: %s\n", skipped)
		}
		if notice := cap.CappedNotice(); notice != "" {
			fmt.Printf("  %s\n", notice)
		}
		if err := record.PublishTestInputs(crate, cap.Inputs); err != nil {
			return err
		}
		combined, err := record.WithOwnInputs(crate, *inputs, cap.Inputs)
		if err != nil {
			return err
		}
		if combined != cap.Inputs {
			defer os.Remove(combined)
		}
		inputsPath = combined
	}
	// Recording replaces the recording and may change its settings. Hold the
	// crate's recording lock from the first read to the last write, and recover
	// a fuzz round that was killed before reading what the crate has today.
	unlockRecording, err := restore.TakeRecovered(crate)
	if err != nil {
		return err
	}
	defer unlockRecording()
	// Before the run: which functions the crate's recording has today. `--only` rewrites the file, and a function that disappears is worth one line rather than a surprise in `diff`.
	// The parsing is `cases.Read`, the same reader `diff` uses — one place that knows the format.
	file := filepath.Join(crate, "cases.jsonl")
	fnsBefore := map[string]bool{}
	if list, err := cases.Read(file); err == nil {
		for _, c := range list {
			fnsBefore[c.Fn] = true
		}
	}
	// Recording may change golang-anything.json, pinned.json and the pinned helper before it
	// fails. Keep the old copies so a failed record leaves the previous recording's settings
	// intact instead of blessing a half-applied configuration.
	settings, err := recording.SaveSettings(crate)
	if err != nil {
		return fmt.Errorf("record: %w", err)
	}
	if visited["float-tolerance"] || visited["ignore-key-order"] || visited["no-ignore-key-order"] || visited["messages"] || visited["no-messages"] {
		updates := map[string]any{}
		if visited["float-tolerance"] {
			if *floatTolerance > 0 {
				updates["float_tolerance"] = *floatTolerance
			} else {
				updates["float_tolerance"] = nil
			}
		}
		if visited["ignore-key-order"] || visited["no-ignore-key-order"] {
			updates["ignore_key_order"] = lastFlagIs(args, "--ignore-key-order", "--no-ignore-key-order")
		}
		if visited["messages"] || visited["no-messages"] {
			useMessages := lastFlagIs(args, "--messages", "--no-messages")
			updates["messages"] = useMessages
			updates["no_messages"] = !useMessages
		}
		if err := applyManifestUpdates(crate, updates); err != nil {
			return settings.PutBackAfter(err)
		}
	}
	if *noPinClock {
		if err := pin.Disable(crate); err != nil {
			return settings.PutBackAfter(err)
		}
	}
	var sum record.Summary
	if *profile == "android" {
		sum, err = record.RunAndroid(record.AndroidOptions{
			Options: record.Options{CrateDir: crate, Unit: u, Only: names, Inputs: inputsPath, Timeout: *timeout, PinClock: *pinClock && !*noPinClock, Count: *count, Module: *module, ResolveFrom: *resolveFrom, NodeArgs: []string(nodeArgs), Sandbox: *sandbox},
			Device:  *device,
			Allowed: *allowDropped,
		})
	} else {
		sum, err = record.Run(record.Options{
			CrateDir: crate, Unit: u, Only: names, Inputs: inputsPath, TestCommand: command, Timeout: *timeout, PinClock: *pinClock && !*noPinClock,
			Count: *count, Module: *module, ResolveFrom: *resolveFrom, NodeArgs: []string(nodeArgs), Sandbox: *sandbox,
			AllowDropped: *allowDropped,
		})
	}
	if err != nil {
		return settings.PutBackAfter(err)
	}
	if *inputs != "" {
		if raw, err := os.ReadFile(*inputs); err == nil {
			var supplied []map[string]any
			for _, line := range strings.Split(string(raw), "\n") {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}
				var c map[string]any
				if json.Unmarshal([]byte(line), &c) != nil {
					continue
				}
				c["from"] = map[string]any{"source": "inputs"}
				supplied = append(supplied, c)
			}
			if found := personaldata.InCases(supplied); found != nil {
				fmt.Fprintln(os.Stderr, "warning: "+found.Warning)
			}
		}
	}
	if len(fnsBefore) > 0 {
		fnsAfter := map[string]bool{}
		if list, err := cases.Read(file); err == nil {
			for _, c := range list {
				fnsAfter[c.Fn] = true
			}
		}
		var gone []string
		for fn := range fnsBefore {
			if !fnsAfter[fn] {
				gone = append(gone, fn)
			}
		}
		if len(gone) > 0 {
			sort.Strings(gone)
			fmt.Printf("Recordings dropped for: %s (they had cases before this run; `record` without --only brings them back)\n", strings.Join(gone, ", "))
		}
	}
	if err := saveRecordInvocation(crate, append([]string{"record"}, args...)); err != nil {
		fmt.Fprintf(os.Stderr, "warning: the flags of this recording could not be saved, so `record --again` will not find them: %v\n", err)
	}
	fmt.Printf("Recorded %d cases for %d functions (%s) from %s; %d throw paths need a failing case each.\n",
		sum.Cases, sum.Functions, sum.Fingerprint, u.ID, sum.Throws)
	if sum.TimedOut > 0 {
		noun := "inputs"
		if sum.TimedOut == 1 {
			noun = "input"
		}
		fmt.Printf("Left out %d %s the original ran too long on (over the per-case limit, "+
			"GOLANG_ANYTHING_CASE_TIMEOUT seconds, 10 by default). The original does this itself, "+
			"so the port need not match it there.\n", sum.TimedOut, noun)
	}
	if sum.Dropped > 0 {
		fmt.Printf("Left out %d of %d generated inputs the original could not be recorded on "+
			"(allowed with --allow-dropped; `gate` needs --accept-dropped %d):\n",
			sum.Dropped, sum.Generated, sum.Dropped)
		for _, dropped := range sum.DroppedCases {
			fmt.Printf("  %s: %s (input %s)\n", dropped.Function, dropped.Kind, dropped.Input)
		}
	}
	if sum.Inapplicable > 0 {
		noun, was := "inputs", "were"
		if sum.Inapplicable == 1 {
			noun, was = "input", "was"
		}
		fmt.Printf("%d generated %s did not fit the original's parameter types and %s not recorded; the original cannot be called with them.\n",
			sum.Inapplicable, noun, was)
	}
	if len(sum.Untested) > 0 {
		fmt.Printf("No test touches: %s\n", strings.Join(sum.Untested, ", "))
	}
	return nil
}

// lastFlagIs returns whether the last of two aliases on the command line is first. Upstream uses
// clap's overrides_with for --ignore-key-order/--no-ignore-key-order and messages/no-messages.
func lastFlagIs(args []string, first, second string) bool {
	last := ""
	for _, arg := range args {
		if arg == "--" {
			break
		}
		name := strings.TrimLeft(arg, "-")
		if i := strings.IndexByte(name, '='); i >= 0 {
			name = name[:i]
		}
		if name == strings.TrimLeft(first, "-") || name == strings.TrimLeft(second, "-") {
			last = name
		}
	}
	return last == strings.TrimLeft(first, "-")
}

// applyManifestUpdates changes comparison settings in golang-anything.json without disturbing
// the manifest's other fields. A nil value removes the key, as `--float-tolerance 0` does.
func applyManifestUpdates(crate string, updates map[string]any) error {
	path := filepath.Join(crate, "golang-anything.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	fields := map[string]any{}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	for key, value := range updates {
		if value == nil {
			delete(fields, key)
		} else {
			fields[key] = value
		}
	}
	body, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(body, '\n'), 0o644)
}

// saveRecordInvocation writes the CLI invocation into recorded-from.json. --again reads it back,
// changes to the recorded folder, and runs the same arguments. The folder is relative to the
// crate, as upstream's Invocation stores it.
func saveRecordInvocation(crate string, args []string) error {
	path := filepath.Join(crate, recording.RecordedFromFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	fields := map[string]any{}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	crateAbs, err := filepath.Abs(crate)
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	folder, err := filepath.Rel(crateAbs, cwd)
	if err != nil {
		folder = cwd
	}
	fields["invocation"] = map[string]any{"args": append([]string(nil), args...), "cwd": filepath.ToSlash(folder)}
	body, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(body, '\n'), 0o644)
}

// runRecordAgain reloads the saved flags, restores their working folder and runs record again.
func runRecordAgain(crateArg string) error {
	crate := "."
	if crateArg != "" {
		crate = crateArg
	}
	path := filepath.Join(crate, recording.RecordedFromFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("%s is missing or unreadable, so there is no `record` to run again: run `golang-anything record %s` with the flags you mean", path, app.CLIPath(crate))
	}
	var saved struct {
		Invocation *struct {
			Args []string `json:"args"`
			Cwd  string   `json:"cwd"`
		} `json:"invocation"`
	}
	if err := json.Unmarshal(raw, &saved); err != nil || saved.Invocation == nil || len(saved.Invocation.Args) == 0 || saved.Invocation.Cwd == "" {
		return fmt.Errorf("%s does not say how the recording was made (it was made by an older golang-anything, through MCP or `go`): run `golang-anything record %s` with the flags you mean, and `--again` repeats them from then on", path, app.CLIPath(crate))
	}
	args := append([]string(nil), saved.Invocation.Args...)
	if len(args) == 0 || args[0] != "record" {
		return fmt.Errorf("%s saved an invocation that is not `record`", path)
	}
	crateAbs, err := filepath.Abs(crate)
	if err != nil {
		return err
	}
	cwd := saved.Invocation.Cwd
	if !filepath.IsAbs(cwd) {
		cwd = filepath.Join(crateAbs, filepath.FromSlash(cwd))
	}
	oldCwd, _ := os.Getwd()
	if err := os.Chdir(cwd); err != nil {
		return fmt.Errorf("the folder the last `golang-anything %s` ran from, %s, is not there any more: run `golang-anything record %s` with the flags you mean", strings.Join(args, " "), cwd, app.CLIPath(crate))
	}
	defer func() { _ = os.Chdir(oldCwd) }()
	fmt.Fprintf(os.Stderr, "Recording again: golang-anything %s (in %s)\n", strings.Join(args, " "), cwd)
	return runRecord(args[1:])
}

// runSynth writes a port from the recorded cases: a decision table that answers what the original answered.
//
// It is a generator with a narrow promise on purpose. It does not read the original's source; it reads what the
// original did, and it refuses to generate anything whose answer is undefined, a panic or NaN, or whose cases
// exceed a few thousand — those need a person. What it writes is real Go that `gate` then checks case by case.
func runSynth(args []string) error {
	fs := newFlagSet("synth")
	only := fs.String("only", "", "comma-separated export names to generate")
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: golang-anything synth [--only a,b] <crate>\n\n"+
			"Writes <crate>/port.go. An export whose source can be translated gets Go written from the source; the\n"+
			"rest get a decision table over <crate>/cases.jsonl that answers the recorded calls and refuses the rest.\n"+
			"Run `record` first; run `gate` after.\n")
	}
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return fmt.Errorf("synth needs exactly one crate directory")
	}
	var names []string
	if *only != "" {
		for _, name := range strings.Split(*only, ",") {
			if name = strings.TrimSpace(name); name != "" {
				names = append(names, name)
			}
		}
	}
	res, err := synth.Generate(synth.Options{CrateDir: fs.Arg(0), Only: names})
	for _, skip := range res.Skipped {
		fmt.Fprintf(os.Stderr, "  skipped %s: %s\n", skip.Export, skip.Why)
	}
	if err != nil {
		return err
	}
	fmt.Printf("wrote %s: %d export(s) generated (%s)\n", res.Path, len(res.Generated), strings.Join(res.Generated, ", "))
	if len(res.FromSource) > 0 {
		fmt.Printf("%d export(s) from the original's source (%s), %d from recorded calls.\n",
			len(res.FromSource), strings.Join(res.FromSource, ", "), len(res.Generated)-len(res.FromSource))
	}
	if len(res.Skipped) > 0 {
		fmt.Printf("%d export(s) left for a person; each reason is above.\n", len(res.Skipped))
	}
	fmt.Println("Next: golang-anything gate <crate> — every recorded case has to match.")
	return nil
}

func runScaffold(args []string) error {
	fs := newFlagSet("scaffold")
	unit := fs.String("unit", "", "unit id from analyze")
	crate := fs.String("crate", "", "Go import path of the crate")
	only := fs.String("only", "", "comma-separated export names to scaffold; the rest stay in the original")
	force := fs.Bool("force", false, "overwrite the stubs")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 || *unit == "" {
		return fmt.Errorf("scaffold needs --unit <id> and a crate folder")
	}
	dir := fs.Arg(0)
	u, err := unitFrom(dir, *unit)
	if err != nil {
		return err
	}
	path := *crate
	if path == "" {
		path = "example.com/" + filepath.Base(dir)
		if modulePath, ok := record.CratePathFromModule(dir); ok {
			path = modulePath
		}
	}
	var onlyList []string
	if *only != "" {
		for _, n := range strings.Split(*only, ",") {
			if n = strings.TrimSpace(n); n != "" {
				onlyList = append(onlyList, n)
			}
		}
	}
	files, err := scaffold.Run(scaffold.Options{CrateDir: dir, Unit: u, Crate: path, Force: *force, Only: onlyList})
	if err != nil {
		return err
	}
	fmt.Printf("Wrote %d files for %s (%d exports):\n", len(files), u.ID, len(u.Exports))
	for _, f := range files {
		fmt.Printf("  %s\n", f)
	}
	// cmd/godriver names port.Undefined, which answer.go declares, and answer.go is written by `bridge`. A
	// `go build ./...` between the two steps answers `undefined: port.Undefined` with nothing pointing at the
	// missing step.
	fmt.Println("\nNext: `golang-anything bridge " + filepath.ToSlash(dir) + "` writes answer.go, which " +
		"cmd/godriver needs; build after that.")
	return nil
}

func runDiff(args []string, gate bool) error {
	name := "diff"
	if gate {
		name = "gate"
	}
	fs := newFlagSet(name)
	tolerance := fs.Float64("tolerance", 1e-9, "numbers match within this relative tolerance")
	floatTolerance := fs.Float64("float-tolerance", 0, "upstream alias for --tolerance")
	shown := fs.Int("shown", 20, "mismatches to print")
	all := fs.Bool("all", false, "list every mismatch, not only the first 20")
	asJSON := fs.Bool("json", false, "print the outcome as JSON")
	messages := fs.Bool("messages", false, "compare full error messages, not just the error class")
	writeKnown := fs.Bool("write-known-failures", false, "replace known-failures.txt with every case that fails now")
	pruneKnown := fs.Bool("prune-known-failures", false, "delete known-failure entries that no longer fail")
	historyOut := fs.Bool("history", false, "print gate run history")
	profile := fs.String("profile", "host", "diff profile: host or android")
	device := fs.String("device", "", "Android device serial (--profile android; default ANDROID_SERIAL or the only device)")
	androidDriver := fs.String("android-driver", "", "override the generated Android JNI diff driver JAR (default: generate and dex work/android-device/diff/driver.jar)")
	androidTargets := fs.String("android-targets", "", "targets JSON for the Android diff driver (default work/android-device/diff/targets.json or {})")
	jniLibs := fs.String("jni-libs", "", "Android libraries folder to diff; defaults to <crate>/jniLibs (with --profile android)")
	module := fs.String("module", "", "test this JS module instead of the crate's index.cjs")
	ignoreKeyOrder := fs.Bool("ignore-key-order", false, "compare objects regardless of key order")
	allowLargeTolerance := fs.Bool("allow-large-tolerance", false, "allow a float tolerance above 1e-6")
	redact := fs.Bool("redact", false, "print mismatches as shapes only, never values or arguments")
	var functions, nodeArgs commaValue
	fs.Var(&nodeArgs, "node-arg", "extra argument for node; repeatable")
	var group *string
	var show *int
	_ = module
	_ = ignoreKeyOrder
	if !gate {
		fs.Var(&functions, "fn", "compare only this function or class; repeatable or comma-separated")
		group = fs.String("group", "", "print the mismatches of one distinct difference by its id")
		show = fs.Int("show", 5, "how many mismatches of --group to print")
	}
	// These four flags belong to gate. diff has no held-out runner and no gate report to write;
	// accepting them there made a misspelled or copied command look successful while doing nothing.
	if !gate {
		for _, arg := range args {
			if arg == "--" {
				break
			}
			if !strings.HasPrefix(arg, "-") || arg == "-" {
				continue
			}
			flagName := strings.TrimLeft(arg, "-")
			if i := strings.IndexByte(flagName, '='); i >= 0 {
				flagName = flagName[:i]
			}
			switch flagName {
			case "heldout", "heldout-seed", "held-out-cases", "held-out-seed", "junit-from", "junit-out", "accept-known-diffs", "accept-known-failures", "accept-dropped", "accept-smaller-recording", "accept-missing-baseline", "json-events":
				return fmt.Errorf("diff does not support --%s; held-out checks, known-difference and known-failure review, recording-shrink and missing-baseline acceptance and JUnit reports belong to gate", flagName)
			}
		}
	}
	var (
		heldout                *int
		heldoutSeed            *int64
		heldoutCasesAlias      *int
		heldoutSeedAlias       *int64
		junitFrom              *string
		junitOut               *string
		acceptKnownDiffs       *int
		acceptKnownFailures    *int
		acceptDropped          *int64
		acceptSmallerRecording *bool
		acceptMissingBaseline  *string
		jsonEvents             *bool
	)
	if gate {
		heldout = fs.Int("heldout", heldOutCasesDefault, "fresh calls per export, generated from a new seed and answered on both sides after the recorded cases match")
		heldoutSeed = fs.Int64("heldout-seed", 0, "seed for the held-out calls; 0 picks a fresh one")
		heldoutCasesAlias = fs.Int("held-out-cases", heldOutCasesDefault, "upstream spelling of --heldout; 0 turns the held-out check off")
		heldoutSeedAlias = fs.Int64("held-out-seed", -1, "upstream spelling of --heldout-seed")
		jsonEvents = fs.Bool("json-events", false, "print each check as one JSON line as soon as it is known, then a result line")
		junitFrom = fs.String("junit-from", "", "read a saved diff/gate JSON file and write its JUnit XML to stdout")
		junitOut = fs.String("junit-out", "", "write a JUnit XML report with this run's gate checks")
		acceptKnownDiffs = fs.Int("accept-known-diffs", 0, "number of known-diffs.json entries reviewed as intended; more than a tenth of the recorded cases needs this")
		acceptKnownFailures = fs.Int("accept-known-failures", 0, "number of entries added to known-failures.txt since the last passing gate; every added case needs this")
		acceptDropped = fs.Int64("accept-dropped", 0, "number of generated inputs `record` left out that the owner has reviewed")
		acceptSmallerRecording = fs.Bool("accept-smaller-recording", false, "accept a recording with fewer cases than at the last passing gate")
		acceptMissingBaseline = fs.String("accept-missing-baseline", "", "reason the tests baseline is gone although the last gate here passed")
	}
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	visited := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
	if visited["float-tolerance"] {
		t, err := tolpkg.CheckBounded(*floatTolerance, *allowLargeTolerance)
		if err != nil {
			return err
		}
		*floatTolerance = t
	}
	if !gate && visited["show"] && (group == nil || *group == "") {
		return usageErrorf("diff: --show requires --group")
	}
	if !gate && *show < 0 {
		return usageErrorf("diff: --show must be 0 or more")
	}
	if gate && visited["heldout"] && visited["held-out-cases"] {
		return fmt.Errorf("gate: --heldout and --held-out-cases name the same option; use one")
	}
	if gate && visited["heldout-seed"] && visited["held-out-seed"] {
		return fmt.Errorf("gate: --heldout-seed and --held-out-seed name the same option; use one")
	}
	heldoutExplicit := gate && (visited["heldout"] || visited["held-out-cases"])
	if gate && visited["held-out-cases"] {
		*heldout = *heldoutCasesAlias
	}
	if gate && visited["held-out-seed"] {
		*heldoutSeed = *heldoutSeedAlias
	}
	if *profile != "host" && *profile != "android" {
		return fmt.Errorf("%s: unknown --profile %q (host or android)", name, *profile)
	}
	if gate && (*profile == "android" || *device != "" || *androidDriver != "" || *androidTargets != "") {
		return fmt.Errorf("gate: Android diff flags belong to diff; gate runs the host driver")
	}
	if *profile == "host" && (*device != "" || *androidDriver != "" || *androidTargets != "" || *jniLibs != "") {
		return usageErrorf("%s: --device, --jni-libs, --android-driver and --android-targets need --profile android", name)
	}
	if !gate && *profile == "android" && (len(functions) > 0 || (group != nil && *group != "")) {
		return usageErrorf("diff: --fn and --group need --profile host")
	}
	if !gate && *profile == "android" && (*writeKnown || *pruneKnown) {
		return usageErrorf("diff: --write-known-failures and --prune-known-failures need --profile host")
	}
	if *floatTolerance > 0 {
		*tolerance = *floatTolerance
	}
	if *writeKnown && *pruneKnown {
		return usageErrorf("%s: --write-known-failures and --prune-known-failures cannot be combined", name)
	}
	if *historyOut && !gate {
		return usageErrorf("diff does not support --history; gate run history belongs to gate")
	}
	if (*writeKnown || *pruneKnown) && gate {
		return usageErrorf("%s: known-failure updates belong to diff, not gate", name)
	}
	if gate && *acceptKnownDiffs < 0 {
		return usageErrorf("gate: --accept-known-diffs needs a count of 0 or more")
	}
	if gate && *acceptKnownFailures < 0 {
		return usageErrorf("gate: --accept-known-failures needs a count of 0 or more")
	}
	if gate && *acceptDropped < 0 {
		return usageErrorf("gate: --accept-dropped needs a count of 0 or more")
	}
	if gate && *heldout < 0 {
		return usageErrorf("gate: --heldout needs a count of 0 or more")
	}
	if gate && *heldoutSeed < 0 {
		return usageErrorf("gate: --heldout-seed needs a seed of 0 or more")
	}
	if gate && *jsonEvents && *asJSON {
		return usageErrorf("gate: --json and --json-events cannot be combined")
	}
	if gate && *jsonEvents && *historyOut {
		return usageErrorf("gate: --history and --json-events cannot be combined")
	}
	if gate && *heldout == 0 && (visited["heldout-seed"] || visited["held-out-seed"]) {
		return fmt.Errorf("gate: --held-out-seed replays held-out inputs, and a zero held-out count (--held-out-cases 0) turns them off: drop one")
	}
	missingBaselineSet := false
	if gate {
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "accept-missing-baseline" {
				missingBaselineSet = true
			}
		})
	}
	if gate && missingBaselineSet && strings.TrimSpace(*acceptMissingBaseline) == "" {
		return fmt.Errorf("gate: --accept-missing-baseline needs a reason: why the tests baseline is gone")
	}
	if gate && *junitFrom != "" {
		if fs.NArg() != 0 {
			return usageErrorf("gate --junit-from reads a saved JSON file and takes no crate argument")
		}
		if *junitOut != "" {
			return usageErrorf("gate: --junit-from and --junit-out cannot be combined")
		}
		for _, name := range []string{"json", "json-events", "history", "heldout", "heldout-seed", "held-out-cases", "held-out-seed", "node-arg", "accept-known-diffs", "accept-known-failures", "accept-dropped", "accept-smaller-recording", "accept-missing-baseline"} {
			if visited[name] {
				return usageErrorf("gate: --junit-from reads a saved result and cannot be combined with --%s", name)
			}
		}
		raw, err := readGateJUnitJSON(*junitFrom)
		if err != nil {
			return fmt.Errorf("gate: read --junit-from: %w", err)
		}
		xmlReport, _, err := gateJUnitFromJSON(raw)
		if err != nil {
			return fmt.Errorf("gate: --junit-from %s: %w", *junitFrom, err)
		}
		_, err = os.Stdout.Write(xmlReport)
		return err
	}
	if fs.NArg() > 1 {
		return usageErrorf("%s takes at most one crate folder", name)
	}
	crate := "."
	if fs.NArg() == 1 {
		crate = fs.Arg(0)
	}
	if _, statErr := os.Stat(filepath.Join(crate, "golang-anything.json")); statErr != nil {
		return fmt.Errorf("%s has no golang-anything.json: run `golang-anything bridge %s` first", crate, crate)
	}
	if *historyOut {
		rep := knownfailures.GetHistoryReport(crate)
		if *asJSON {
			raw, err := json.MarshalIndent(rep, "", "  ")
			if err != nil {
				return err
			}
			fmt.Println(string(raw))
			return nil
		}
		fmt.Print(knownfailures.HistoryText(rep))
		return nil
	}
	// The gate and diff checks read the recording several times. Hold its lock
	// across all of them so a fuzz, held-out or record run cannot put temporary
	// cases before a check, and recover a round that was killed first.
	unlockRecording, lockErr := restore.TakeRecovered(crate)
	if lockErr != nil {
		return lockErr
	}
	defer unlockRecording()
	jsonEventsMode := gate && *jsonEvents
	if jsonEventsMode {
		// JSON events are a machine stream too: silence every human progress line, then emit
		// each check and the complete result as JSON lines.
		*asJSON = true
	}
	// Gate collects every pre-replay problem so one failed verdict can name all of them.
	// Diff keeps its previous fail-fast behavior.
	var preflightProblems []error
	preflight := func(err error) error {
		if err == nil {
			return nil
		}
		if !gate {
			return err
		}
		preflightProblems = append(preflightProblems, err)
		return nil
	}
	var known map[string]string
	var knownIDs []string
	var err error
	if gate {
		known, knownIDs, err = loadKnownDiffState(crate)
		if err != nil {
			if preflightErr := preflight(err); preflightErr != nil {
				return preflightErr
			}
			known, knownIDs = nil, nil
		}
	}
	runShown := *shown
	if len(known) > 0 || *asJSON || *writeKnown || *pruneKnown || *all ||
		(!gate && (len(functions) > 0 || (group != nil && *group != "") || *redact)) {
		runShown = 1 << 20 // every mismatch must be seen to match known-diffs, or to save a complete JUnit source
	}
	if *profile == "host" {
		if _, err := os.Stat(filepath.Join(crate, "cases.jsonl")); err == nil {
			if _, metaErr := os.Stat(filepath.Join(crate, "recorded-from.json")); metaErr != nil {
				if err := preflight(fmt.Errorf("missing recorded-from.json — run record before gate")); err != nil {
					return err
				}
			}
		} else if gate {
			if err := preflight(fmt.Errorf("no recorded cases: run `golang-anything record` first")); err != nil {
				return err
			}
		}
	}
	if err := preflight(checkRecordingFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkCasesFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkManifestFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkDriverFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkAnswerFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkWireFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkControlFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkWasmSupportFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkWasmMainFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkWasmWrapperFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkIndexFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkPythonFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkRubyFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkBashFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkLuaFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkPHPFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkCSharpFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkJavaFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkKotlinFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkPowerShellFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkSwiftFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkElixirBridgeFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkScalaBridgeFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkGobenchFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkPortlibFresh(crate)); err != nil {
		return err
	}
	if err := preflight(checkAddonFresh(crate)); err != nil {
		return err
	}
	// A modern recording (fingerprint, file digests and case hash) is checked by the same
	// recording.Verify the library exposes before any recorded case is run. The older Go
	// metadata keeps the freshness checks above, so existing crates and their diagnostics stay
	// unchanged. Diff itself keeps its previous behavior; gate owns the recording policy.
	var modernVerification *recording.Verification
	hasModernRecording := false
	var acceptDroppedCount *uint64
	if gate && *acceptDropped > 0 {
		value := uint64(*acceptDropped)
		acceptDroppedCount = &value
	}
	if gate {
		var modernErr error
		modernVerification, hasModernRecording, modernErr = verifyModernRecordingWith(crate, true, acceptDroppedCount)
		if modernErr != nil {
			if err := preflight(fmt.Errorf("recording: %w", modernErr)); err != nil {
				return err
			}
		}
		if hasModernRecording && modernVerification != nil && !modernVerification.OK() {
			if err := preflight(fmt.Errorf("recording: %s", modernVerification.Refusal())); err != nil {
				return err
			}
		}
	}
	if gate && len(preflightProblems) > 0 {
		return gatePreflightFailure(crate, preflightProblems, *junitOut, *asJSON, jsonEventsMode)
	}
	var out diff.Outcome
	if *profile == "android" {
		out, err = androiddevice.Diff(context.Background(), androiddevice.DiffOptions{
			CrateDir: crate, Serial: *device, DriverJar: *androidDriver, TargetsPath: *androidTargets,
			Tolerance: *tolerance, Shown: runShown, Messages: *messages, IgnoreKnown: *writeKnown,
		})
	} else {
		out, err = diff.Run(diff.Options{CrateDir: crate, Tolerance: *tolerance, Shown: runShown, Messages: *messages, IgnoreKnown: *writeKnown, Functions: []string(functions)})
	}
	if err != nil {
		if gate {
			return gateReplayFailure(crate, err, *junitOut, *asJSON, jsonEventsMode)
		}
		return err
	}
	if !gate && group != nil && *group != "" {
		selected, ok := diff.MismatchesInGroup(out, *group, *show)
		if !ok {
			return usageErrorf("diff: no difference group %q in this run", *group)
		}
		out.Mismatch = selected
	}
	if !gate && *redact {
		diff.Redact(&out)
	}
	if *writeKnown {
		list := make([]knownfailures.Mismatch, 0, len(out.Mismatch))
		for _, m := range out.Mismatch {
			list = append(list, knownfailures.Mismatch{Fn: m.Fn, Args: m.Args})
		}
		n, err := knownfailures.Write(crate, list)
		if err != nil {
			return err
		}
		if n == 0 {
			fmt.Println("no case fails: known-failures.txt removed")
		} else {
			fmt.Printf("wrote %d failing case(s) to %s\n", n, knownfailures.File)
		}
		return nil
	}
	if *pruneKnown && len(out.Fixed) > 0 {
		n, err := knownfailures.Prune(crate, out.Fixed)
		if err != nil {
			return err
		}
		out.Fixed = nil
		fmt.Printf("deleted %d entry(s) that no longer fail from %s\n", n, knownfailures.File)
	}
	var staleKnown []string
	var staleJSONL []string
	acceptedKnown := out.Accepted
	for _, entry := range out.StaleKnown {
		staleJSONL = append(staleJSONL, recording.EntryLabel(entry))
	}
	if gate && len(known) > 0 {
		kept := out.Mismatch[:0]
		used := map[string]bool{}
		accepted := 0
		for _, m := range out.Mismatch {
			key := diff.CallKey(m.Fn, m.Args)
			if _, ok := known[key]; ok && !diff.IsPanicMismatch(m) {
				used[key] = true
				accepted++
				continue
			}
			kept = append(kept, m)
		}
		out.Mismatch = kept
		out.Matched += accepted
		acceptedKnown += accepted
		for key := range known {
			if !used[key] {
				staleKnown = append(staleKnown, key)
			}
		}
		sort.Strings(staleKnown)
		if accepted > 0 && !*asJSON {
			if *acceptKnownDiffs > 0 {
				fmt.Printf("known differences accepted: %d (see known-diffs.json); %d named with --accept-known-diffs\n", accepted, *acceptKnownDiffs)
			} else {
				fmt.Printf("known differences accepted: %d (see known-diffs.json)\n", accepted)
			}
		}
	}
	if !*asJSON {
		switch {
		case out.Accepted > 0 && out.KnownFailing > 0:
			fmt.Printf("%s; %d known-failing.\n", recording.AcceptedLine(out.Matched, out.Cases, out.Accepted), out.KnownFailing)
		case out.Accepted > 0:
			fmt.Printf("%s.\n", recording.AcceptedLine(out.Matched, out.Cases, out.Accepted))
		case out.KnownFailing > 0:
			fmt.Printf("%d/%d recorded cases match; %d known-failing.\n", out.Matched, out.Cases, out.KnownFailing)
		default:
			fmt.Printf("%d/%d recorded cases match.\n", out.Matched, out.Cases)
		}
		if text := out.Markdown(); text != "" {
			fmt.Println()
			fmt.Print(text)
		}
	}
	// The audit entry records the gate's outcome, not only its successes: upstream logs every
	// gate that produced an outcome, and a failed one is evidence too.
	auditChecks := gateBaseChecks(out, len(staleKnown)+len(staleJSONL))
	auditNotes := gateAuditNotes(*tolerance, acceptedKnown)
	if gate {
		if note := escapeHatchNote(crate); note != "" {
			auditNotes = append(auditNotes, note)
			if !*asJSON {
				fmt.Printf("note: %s\n", note)
			}
		}
	}
	var auditHeldOut *audit.HeldOutCounts
	var gateFailure error
	failGate := func(err error) {
		if gateFailure == nil && err != nil {
			gateFailure = err
		}
	}
	sentEvents := 0
	emitChecks := func() {
		if !jsonEventsMode {
			return
		}
		for ; sentEvents < len(auditChecks); sentEvents++ {
			_ = printGateCheckEvent(auditChecks[sentEvents])
		}
	}
	// A later phase may settle a check an earlier phase only provisionally reported (notably the
	// recording and shrink checks). Replace it in place so the verdict never names one check twice.
	setGateCheck := func(check audit.GateCheck) {
		for i := range auditChecks {
			if auditChecks[i].Name == check.Name {
				auditChecks[i] = check
				return
			}
		}
		auditChecks = append(auditChecks, check)
	}
	finalizeGate := func(passed bool) {
		if !gate {
			return
		}
		emitChecks()
		outcome := gateAuditOutcome(out, auditChecks, auditHeldOut, auditNotes, passed)
		progress := gateProgressFor(crate, out)
		result := saveLastGateOutcome(crate, outcome, progress)
		if err := knownfailures.Append(crate, knownfailures.Run{
			At:      time.Now().UTC().Format("2006-01-02T15:04:05Z"),
			Passing: progress.Passing, KnownFailing: progress.KnownFailing,
			Failing: progress.Failing, Total: progress.Total, Passed: passed,
		}); err != nil {
			fmt.Fprintf(os.Stderr, "warning: %s was not written: %v\n", knownfailures.History, err)
		}
		switch {
		case jsonEventsMode:
			_ = printGateEventResult(result)
		case *asJSON:
			_ = printGateResultJSON(result)
		default:
			fmt.Println(result.Comparison.Line())
			if messages, ok := result.Comparison.MessagesLine(); ok {
				fmt.Println(messages)
			}
			if result.Progress != nil {
				fmt.Printf("progress: %s\n", result.Progress.Line())
			}
			fmt.Print(gateChecksText(auditChecks, passed))
		}
		audit.Gate(crate, outcome)
	}
	if len(staleJSONL) > 0 {
		failGate(fmt.Errorf("gate: stale known-diff: %s — it matches now or is not a recorded call; remove it from known-diffs.jsonl",
			strings.Join(staleJSONL, "; ")))
	}
	if !gate {
		evidence.SaveReplay(crate, out)
		if *asJSON {
			if err := printDiffJSON(out); err != nil {
				return err
			}
		}
		// Upstream prints the diff and exits 1 when a case differs; it does not add an error
		// line for a verdict a person already sees in the report.
		if !out.Passed() {
			return errVerdictFailed
		}
		return nil
	}
	if len(out.Fixed) > 0 {
		warn := (knownfailures.Progress{Fixed: out.Fixed}).FixedLines()
		failGate(fmt.Errorf("gate: %s", strings.Join(warn, "; ")))
	}
	throws, blocked, err := manifestChecks(crate)
	if err != nil {
		return err
	}
	checks := diff.Check(out, throws, blocked)
	// Custom <Fn>Index implementations are not exercised by per-item diff. When the
	// crate declares a batch and defines one, check it against the recording. A crate
	// with neither keeps the exact gate output it had before.
	batchOK := true
	if batchChecks := runGateBatchIndex(crate, *tolerance, *asJSON); len(batchChecks) > 0 {
		auditChecks = append(auditChecks, batchChecks...)
		if !batchChecks[0].Passed {
			batchOK = false
			failGate(fmt.Errorf("gate: batch index: %s", batchChecks[0].Detail))
		}
	}
	apiCheck := audit.GateCheck{Name: "api", Passed: len(checks.Missing) == 0, Detail: "every export is in the port"}
	if len(checks.Missing) > 0 {
		apiCheck.Detail = "no port for " + strings.Join(checks.Missing, ", ")
		apiCheck.Fix = "add the missing exports to the Go port"
	}
	coverageCheck := audit.GateCheck{
		Name: "coverage", Passed: len(checks.Untested) == 0,
		Detail: gateCoverageDetail(crate, "every export has a recorded case"),
	}
	if len(checks.Untested) > 0 {
		coverageCheck.Detail = gateCoverageDetail(crate,
			"no recorded case for "+strings.Join(checks.Untested, ", ")+": nothing proved it")
		coverageCheck.Fix = "record a case for each export listed"
	}
	errorCheck := audit.GateCheck{Name: "error cases", Passed: len(checks.Uncovered) == 0, Detail: "every function with a throw path has a recorded failing case"}
	if len(checks.Uncovered) > 0 {
		errorCheck.Detail = "no recorded failing case for " + strings.Join(checks.Uncovered, ", ")
		errorCheck.Fix = "record a failing case for each error path"
	}
	panicCheck := audit.GateCheck{Name: "panics", Passed: checks.Panicked == 0, Detail: "no recorded call made the port panic"}
	if checks.Panicked > 0 {
		panicCheck.Detail = fmt.Sprintf("%d recorded case(s) made the port panic", checks.Panicked)
		panicCheck.Fix = "fix the panicking code paths, then gate again"
	}
	staticPanics := staticPanicCheck(crate, throws, out)
	auditChecks = append(auditChecks, apiCheck, coverageCheck, errorCheck, panicCheck, staticPanics)
	// More than a tenth of the cases accepted as known differences is a different port, not an
	// intended change. Entries added since the last passing gate need review even when their
	// share stays small: replacing an accepted call must not inherit the earlier decision.
	acceptedReview := checkAcceptedDiffs(crate, knownIDs, acceptedKnown, out.Cases, *acceptKnownDiffs)
	bankedAcceptedKnown := 0
	if acceptedReview != nil && (*acceptKnownDiffs > 0 || acceptedKnown > out.Cases/10) {
		bankedAcceptedKnown = acceptedKnown
	}
	if acceptedReview != nil {
		acceptedCheck := audit.GateCheck{
			Name:         "accepted diffs",
			Passed:       acceptedReview.Passed,
			Detail:       acceptedReview.Detail,
			OwnerOptions: acceptedReview.OwnerOptions,
		}
		if !acceptedReview.Passed {
			acceptedCheck.Fix = "fix the port so these cases match the original, and remove their entries from known-diffs.json"
		}
		auditChecks = append(auditChecks, acceptedCheck)
		if acceptedReview.Passed && *acceptKnownDiffs > 0 {
			word := "differences"
			if *acceptKnownDiffs == 1 {
				word = "difference"
			}
			auditNotes = append(auditNotes, fmt.Sprintf("%d known %s accepted with --accept-known-diffs", *acceptKnownDiffs, word))
		}
	}
	// A newly listed known failure is a regression unless the owner explicitly counts it. The
	// baseline records identities, so swapping one listed case for another is still an addition.
	failureIDs, err := knownFailureIDs(crate)
	var knownFailuresReview *knownFailureReview
	if err != nil {
		for i := range auditChecks {
			if auditChecks[i].Name == "known failures" {
				auditChecks[i].Passed = false
				auditChecks[i].Detail = err.Error()
				auditChecks[i].Fix = "restore known-failures.txt as `record` or `diff --write-known-failures` wrote it"
				auditChecks[i].OwnerOptions = ""
			}
		}
		failGate(fmt.Errorf("gate: known failures: %w", err))
	} else {
		knownFailuresReview = checkKnownFailures(crate, failureIDs, out.KnownFailing, out.Cases, *acceptKnownFailures)
	}
	if knownFailuresReview != nil {
		for i := range auditChecks {
			if auditChecks[i].Name == "known failures" {
				auditChecks[i].Passed = knownFailuresReview.Passed
				auditChecks[i].Detail = knownFailuresReview.Detail
				auditChecks[i].Fix = knownFailuresReview.Fix
				auditChecks[i].OwnerOptions = knownFailuresReview.OwnerOptions
			}
		}
		if knownFailuresReview.Passed && knownFailuresReview.Note != "" {
			auditNotes = append(auditNotes, knownFailuresReview.Note)
			if !*asJSON {
				fmt.Printf("note: %s\n", knownFailuresReview.Note)
			}
		}
	}
	// Known diffs is held back until held-out settles which entries it used, so a check
	// streamed as failed cannot later become passed in the final result.
	// Only an export that really stays behind gets that line: the map now names every export, portable
	// ones with an empty reason.
	if !*asJSON {
		for name, why := range blocked {
			if why != "" {
				fmt.Printf("stays in the original: %s (%s)\n", name, why)
			}
		}
	}
	reasons := checks.Failed(out.Matched+out.KnownFailing, out.Cases)
	if acceptedReview != nil && !acceptedReview.Passed {
		reasons = append(reasons, "accepted diffs: "+acceptedReview.failureLine())
	}
	if knownFailuresReview != nil && !knownFailuresReview.Passed {
		reasons = append(reasons, "known failures: "+knownFailuresReview.failureLine())
	}
	if !staticPanics.Passed {
		reasons = append(reasons, "static panics: "+staticPanics.Detail)
	}
	if len(reasons) > 0 {
		failGate(fmt.Errorf("gate: %s", strings.Join(reasons, "; ")))
	}
	// Cheat guard: a port that runs the original or reads cases.jsonl at run time answers without computing,
	// so the recorded cases prove nothing. Reads of the recording inside the generated driver are fine.
	problems := diff.CheatGuard(crate)
	spawnCheck := audit.GateCheck{Name: "spawns", Passed: len(problems) == 0, Detail: "the port does not spawn the original or read the recording"}
	if len(problems) > 0 {
		spawnCheck.Detail = strings.Join(problems, "; ")
		spawnCheck.Fix = "compute the results in Go: a port that starts the original, loads its code or reads the recording only repeats what it was shown"
	}
	auditChecks = append(auditChecks, spawnCheck)
	if len(problems) > 0 {
		failGate(fmt.Errorf("gate: cheat guard: %s", strings.Join(problems, "; ")))
	}
	// Cheat guard, second half: hard-coded recorded results are a lookup table even when no
	// recording file is opened. Values the original never spells out, and three or more values
	// hidden behind // recorded-literal: markers, fail the gate.
	literals := diff.RecordedLiterals(crate)
	literalCheck := audit.GateCheck{Name: "literals", Passed: literals.Passed, Detail: literals.Detail}
	if !literals.Passed {
		literalCheck.Fix = "compute these values the way the original does"
	}
	auditChecks = append(auditChecks, literalCheck)
	if !literals.Passed {
		failGate(fmt.Errorf("gate: literals: %s", literals.Detail))
	}
	if literals.Checked && !*asJSON {
		fmt.Printf("literals: %s\n", literals.Detail)
	}
	// Port size is reported against the original source the recording names. The comparison is a
	// review note in the Go gate, not a failure: generated bridge helpers and language-semantics
	// files are part of Go ports and would otherwise make the upstream threshold unusable.
	if sizeNote := checkGateSize(crate); sizeNote != "" {
		auditNotes = append(auditNotes, sizeNote)
		if !*asJSON {
			fmt.Printf("note: %s\n", sizeNote)
		}
	}
	// Budgets use the last successful bench of this exact port version. An over-budget function
	// fails gate; no bench, a stale bench, or an untimed function is reported as not checked.
	budgetReview := checkGateBudgets(crate)
	if budgetReview != nil {
		budgetCheck := audit.GateCheck{
			Name:   "budgets",
			Passed: budgetReview.Passed,
			Detail: budgetReview.Detail,
			Fix:    budgetReview.Fix,
		}
		auditChecks = append(auditChecks, budgetCheck)
		if !budgetReview.Passed {
			failGate(fmt.Errorf("gate: budgets: %s", budgetReview.failureLine()))
		}
		if !*asJSON {
			fmt.Printf("budgets: %s\n", budgetReview.Detail)
		}
	}
	// Hand-written copies of standard-library routines are notes unless gate-settings.json asks
	// for them to fail; the finding carries the original's call and the inputs where copies differ.
	stdlibReview := checkStdlibCopies(crate)
	if stdlibReview != nil && stdlibReview.Blocked {
		auditChecks = append(auditChecks, audit.GateCheck{
			Name: "stdlib copies", Passed: false, Detail: stdlibReview.Detail, Fix: stdlibReview.Fix,
		})
		failGate(fmt.Errorf("gate: stdlib copies: %s", stdlibReview.failureLine()))
	}
	if stdlibReview != nil {
		for _, finding := range stdlibReview.Findings {
			auditNotes = append(auditNotes, finding.line())
			if !*asJSON {
				fmt.Printf("note: %s\n", finding.line())
			}
		}
	}
	// gate-settings.json's `anneal` mode must not disappear silently. Upstream's default is
	// report; a skipped proof is a note, while require mode turns any unverified result into a
	// failed check.
	annealNote, annealReview := checkGateAnneal(crate)
	if annealReview != nil {
		annealCheck := audit.GateCheck{
			Name: "anneal", Passed: annealReview.Passed, Skipped: annealReview.Skipped,
			Detail: annealReview.Detail, Fix: annealReview.Fix, OwnerOptions: annealReview.OwnerOptions,
		}
		auditChecks = append(auditChecks, annealCheck)
		if !annealReview.Passed {
			failGate(fmt.Errorf("gate: anneal: %s", annealReview.failureLine()))
		}
		if !*asJSON {
			fmt.Printf("anneal: %s\n", annealReview.Detail)
		}
	}
	if annealNote != "" {
		auditNotes = append(auditNotes, annealNote)
		if !*asJSON {
			fmt.Printf("note: %s\n", annealNote)
		}
	}
	// The mirror of the throw-path rule: a function whose every recorded case raised gives a gate that only proves the port can repeat a message. Not a failure — a real unit can be all errors — but the
	// reader should know what was proven. Found on a real Pester script, whose one export appends to `$env:GITHUB_STEP_SUMMARY` and therefore raised on all 14 recorded calls.
	var allError []string
	for fn, total := range out.PerFn {
		if total > 0 && out.ErrorCases[fn] == total {
			allError = append(allError, fmt.Sprintf("%s (%d/%d)", fn, total, total))
		}
	}
	if len(allError) > 0 && !*asJSON {
		sort.Strings(allError)
		fmt.Printf("note: every recorded case for %s raised, so the port only has to repeat that answer — see `cases.jsonl`\n", strings.Join(allError, ", "))
	}
	// Held-out check: recorded cases prove what was recorded; this asks the original and the port fresh calls
	// from a new seed. A port that memorised the table fails here — and a language with no fresh-input runner
	// says it was skipped rather than claiming it ran.
	behaviorClean := out.Cases > 0 && out.Matched+out.KnownFailing == out.Cases &&
		len(checks.Missing) == 0 && batchOK
	if behaviorClean {
		// A listed failure would be found again by fresh inputs, so held-out inputs wait until
		// the list is empty. An explicit-seed replay is still a request to compare those inputs:
		// skipping it would claim evidence the run never gathered.
		if skip := checkHeldOutKnownFailures(out.KnownFailing, *heldoutSeed); skip != nil {
			auditChecks = append(auditChecks, audit.GateCheck{
				Name: "held-out", Passed: skip.Passed, Skipped: skip.Skipped, Detail: skip.Detail, Fix: skip.Fix,
			})
			if !skip.Passed {
				failGate(fmt.Errorf("gate: held-out: %s", skip.Detail))
			}
			if !*asJSON {
				fmt.Printf("held-out: %s\n", skip.Detail)
			}
		} else if *heldout == 0 {
			// Upstream still reports the check when held-out inputs are explicitly turned off:
			// an absent check would make the JSON and JUnit verdict silent about what was skipped.
			auditChecks = append(auditChecks, heldOutOffCheck())
			if !*asJSON {
				fmt.Printf("held-out: %s\n", auditChecks[len(auditChecks)-1].Detail)
			}
		} else if !heldoutExplicit && !heldOutAutoSupported(crate) {
			// Keep the upstream default without starting a toolchain the gate has not tested for
			// this unit kind. An explicit count still uses every runner Go's fuzz command has.
			auditChecks = append(auditChecks, heldOutUnsupportedCheck(crate))
			if !*asJSON {
				fmt.Printf("held-out: %s\n", auditChecks[len(auditChecks)-1].Detail)
			}
		} else {
			heldOutStarted := time.Now()
			summary, usedKnown, err := heldOutGateRun(crate, *heldout, *heldoutSeed, *tolerance, *shown, known)
			if err != nil {
				detail := heldOutErrorDetail(err, time.Since(heldOutStarted))
				if strings.Contains(err.Error(), "fuzz does not") || strings.Contains(err.Error(), "every export is blocked") ||
					strings.Contains(err.Error(), "nothing to fuzz") {
					if !*asJSON {
						fmt.Printf("held-out: skipped (%v)\n", err)
					}
					auditChecks = append(auditChecks, audit.GateCheck{
						Name: "held-out", Passed: true, Skipped: true, Detail: "skipped: " + detail,
					})
				} else {
					auditChecks = append(auditChecks, audit.GateCheck{
						Name: "held-out", Passed: false, Detail: detail,
						Fix: "fix the held-out runner error, then gate again",
					})
					failGate(fmt.Errorf("gate: held-out check: %w", err))
				}
			} else {
				// An entry used by this draw is not stale. Remove it before the known-diffs
				// check is reported, as upstream does with d.stale_known.
				if len(usedKnown) > 0 {
					used := make(map[string]bool, len(usedKnown))
					for _, key := range usedKnown {
						used[key] = true
					}
					kept := staleKnown[:0]
					for _, key := range staleKnown {
						if !used[key] {
							kept = append(kept, key)
						}
					}
					staleKnown = kept
				}
				auditHeldOut = summary.auditCounts()
				if summary.Compared == 0 {
					// Upstream treats a draw with no comparable inputs as not run, not as a port
					// failure: the original, not the port, answered none of the fresh calls.
					auditChecks = append(auditChecks, heldOutNoComparisonCheck(summary))
					if !*asJSON {
						fmt.Printf("held-out: %s\n", auditChecks[len(auditChecks)-1].Detail)
					}
				} else {
					heldOutCheck := audit.GateCheck{Name: "held-out", Passed: summary.Failed == 0, Detail: summary.detail()}
					if summary.Failed > 0 {
						heldOutCheck.Fix = fmt.Sprintf(
							"make the port match these fresh inputs; replay this draw with `golang-anything gate %s --held-out-seed %d --held-out-cases %d`",
							app.CLIPath(crate), summary.Seed, *heldout,
						)
					}
					auditChecks = append(auditChecks, heldOutCheck)
					if !*asJSON {
						fmt.Printf("held-out: %s\n", summary.detail())
					}
					if summary.Failed > 0 {
						failGate(fmt.Errorf("gate: held-out check: %d of %d inputs differ (seed %d) — run `golang-anything gate %s --held-out-seed %d --held-out-cases %d`",
							summary.Failed, summary.Compared, summary.Seed, app.CLIPath(crate), summary.Seed, *heldout))
					}
				}
			}
		}
	}
	if len(staleKnown) > 0 {
		failGate(fmt.Errorf("gate: stale known-diff: %s — it matches now or is not a recorded call; remove it from known-diffs.json",
			strings.Join(staleKnown, "; ")))
	}
	setGateCheck(gateBaseChecks(out, len(staleKnown))[1])
	emitChecks()
	if hasModernRecording {
		for _, note := range modernVerification.Notes {
			auditNotes = append(auditNotes, note)
			if !*asJSON {
				fmt.Printf("note: %s\n", note)
			}
		}
		verdict := modernRecordingVerdictNote(modernVerification)
		auditNotes = append(auditNotes, verdict)
		if !*asJSON {
			fmt.Printf("recording: %s\n", verdict)
		}
		if modernVerification.Dropped != nil && *modernVerification.Dropped > 0 &&
			acceptDroppedCount != nil && *acceptDroppedCount >= *modernVerification.Dropped {
			note := fmt.Sprintf("record could not record %d generated cases: accepted with --accept-dropped", *modernVerification.Dropped)
			auditNotes = append(auditNotes, note)
			if !*asJSON {
				fmt.Printf("note: %s\n", note)
			}
		}
		auditChecks = append(auditChecks, audit.GateCheck{Name: "recording", Passed: true})
	}
	if err := checkCoverageFresh(crate); err != nil {
		setGateCheck(audit.GateCheck{
			Name: "recording", Passed: false, Detail: err.Error(),
			Fix: "restore the recording files as `record` wrote them, then gate again",
		})
		failGate(err)
	}
	if cov, ok := readCoverage(crate); ok && !*asJSON {
		fmt.Printf("original coverage: %.1f%% (%d/%d non-blank lines)\n", cov.Percent, cov.Covered, cov.Total)
	}
	// A recording with fewer cases than at the last passing gate makes the port easier to pass.
	// Losing only cases derived from the source's constants, or an intact minimization receipt,
	// is the one shrink that does not fail; anything else needs the owner to say so.
	shrinkReview := checkRecordingShrinkWithVerified(crate, readKnownDiffBaseline(crate), *acceptSmallerRecording, modernVerification)
	if shrinkReview != nil {
		shrinkCheck := audit.GateCheck{
			Name: "recording", Passed: shrinkReview.Passed,
			Detail: shrinkReview.Detail, OwnerOptions: shrinkReview.OwnerOptions,
		}
		if shrinkReview.Passed {
			shrinkCheck.Detail = shrinkReview.Note
		} else {
			shrinkCheck.Fix = "restore cases.jsonl and recorded-from.json as `record` wrote them; if the original changed, run `record` again"
		}
		if hasModernRecording {
			if !shrinkReview.Passed {
				setGateCheck(shrinkCheck)
			}
		} else {
			auditChecks = append(auditChecks, shrinkCheck)
		}
		if shrinkReview.Passed {
			if shrinkReview.Note != "" {
				auditNotes = append(auditNotes, shrinkReview.Note)
				if !*asJSON {
					fmt.Printf("note: %s\n", shrinkReview.Note)
				}
			}
		} else {
			failGate(fmt.Errorf("gate: recording: %s", shrinkReview.failureLine()))
		}
	}
	// A baseline deleted after a passing gate is not a fresh clone: without this check the tests
	// review below would skip its comparison and the passing gate would silently save new counts.
	missingReview := checkMissingBaseline(crate, acceptMissingBaseline)
	if missingReview != nil {
		if !missingReview.Passed {
			auditChecks = append(auditChecks, audit.GateCheck{
				Name: "tests baseline", Passed: false, Detail: missingReview.Detail,
				Fix: missingReview.Fix, OwnerOptions: missingReview.OwnerOptions,
			})
			failGate(fmt.Errorf("gate: tests baseline: %s", missingReview.failureLine()))
		}
		auditNotes = append(auditNotes, missingReview.Note)
		if !*asJSON {
			fmt.Printf("note: %s\n", missingReview.Note)
		}
	}
	// Weakening the port's tests is not a way to pass. A first run has no counts to compare and
	// saves them only after every other check and the baseline write succeed.
	testsReview := checkPortTests(crate)
	testsCheck := audit.GateCheck{Name: "tests", Passed: testsReview.Passed, Skipped: testsReview.Skipped, Detail: testsReview.Detail}
	if !testsReview.Passed {
		testsCheck.Fix = "restore the removed tests or assertions, and drop the skipped tests or panic recoveries added since the last passing gate"
	}
	auditChecks = append(auditChecks, testsCheck)
	if !testsReview.Passed {
		failGate(fmt.Errorf("gate: tests: %s", testsReview.Detail))
	}
	emitChecks()
	// Counting tests catches a deleted test; it says nothing about the tests that remain. Run
	// them so a port with a failing assertion cannot pass gate with an unchanged test count.
	goTestReview := checkGateGoTest(crate)
	auditChecks = append(auditChecks, audit.GateCheck{
		Name: "go test", Passed: goTestReview.Passed, Detail: goTestReview.Detail, Fix: goTestReview.Fix,
	})
	if !goTestReview.Passed {
		failGate(fmt.Errorf("gate: go test: %s", goTestReview.failureLine()))
	}
	if !*asJSON {
		fmt.Printf("go test: %s\n", goTestReview.Detail)
	}
	passed := gateFailure == nil
	for _, check := range auditChecks {
		if !check.Passed {
			passed = false
			break
		}
	}
	if *junitOut != "" {
		if err := os.WriteFile(*junitOut, gateJUnitForChecks(auditChecks), 0o644); err != nil {
			setGateCheck(audit.GateCheck{
				Name: "junit", Passed: false, Detail: err.Error(),
				Fix: "make the JUnit output path writable, then gate again",
			})
			failGate(err)
			passed = false
		}
	}
	if passed {
		var acceptedDroppedReceipt *uint64
		if *acceptDropped > 0 {
			value := uint64(*acceptDropped)
			acceptedDroppedReceipt = &value
		}
		if err := saveGateBaselineWithDropped(crate, knownIDs, failureIDs, bankedAcceptedKnown, acceptedDroppedReceipt); err != nil {
			baselineCheck := audit.GateCheck{
				Name: "tests baseline", Passed: false, Detail: err.Error(),
				Fix: "rerun gate after the known-diffs.json and known-failures.txt changes settle",
			}
			setGateCheck(baselineCheck)
			failGate(fmt.Errorf("gate: tests baseline: %w", err))
			passed = false
		}
	}
	if passed && !*asJSON {
		fmt.Println("\ngate: every case matches, every export is in the port, and every function with a throw path has a failing case.")
	}
	evidence.SaveReplay(crate, out)
	finalizeGate(passed)
	if passed {
		return nil
	}
	if gateFailure != nil {
		return verdictError{gateFailure}
	}
	var failed []string
	for _, check := range auditChecks {
		if !check.Passed {
			failed = append(failed, check.Name)
		}
	}
	return verdictErrorf("gate: %s", strings.Join(failed, "; "))
}

// gateCoverageDetail prefixes the coverage check with the original line coverage record saved,
// matching upstream coverage_check. A recording without a usable coverage object keeps the plain
// sentence. The prefix is evidence, not a second failure condition.
func gateCoverageDetail(crateDir, detail string) string {
	coverage, ok := recording.SavedCoverage(crateDir)
	if !ok {
		return detail
	}
	line, ok := recording.CoverageLine(coverage)
	if !ok {
		return detail
	}
	return line + "; " + detail
}

// printDiffJSON writes the complete diff/gate outcome as indented JSON on stdout.
func printDiffJSON(out diff.Outcome) error {
	raw, err := json.Marshal(out)
	if err != nil {
		return err
	}
	fields := map[string]any{}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	fields["schema"] = state.Schema("diff")
	fields["at"] = state.Now()
	pretty, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(pretty))
	return nil
}

// readCoverage reads the coverage.json `record` writes for a node unit. A crate recorded before this file
// existed, or a language without coverage, simply has no line to print.
func readCoverage(crateDir string) (struct {
	Covered  int     `json:"covered"`
	Total    int     `json:"total"`
	Percent  float64 `json:"percent"`
	Measured bool    `json:"measured"`
}, bool) {
	var cov struct {
		Covered  int     `json:"covered"`
		Total    int     `json:"total"`
		Percent  float64 `json:"percent"`
		Measured bool    `json:"measured"`
	}
	raw, err := os.ReadFile(filepath.Join(crateDir, "coverage.json"))
	if err != nil || json.Unmarshal(raw, &cov) != nil || !cov.Measured || cov.Total == 0 {
		return cov, false
	}
	return cov, true
}

// joinInts prints line numbers the way a person reads them.
func joinInts(lines []int) string {
	parts := make([]string, len(lines))
	for i, n := range lines {
		parts[i] = fmt.Sprint(n)
	}
	return strings.Join(parts, ", ")
}

// manifestChecks reads the crate's manifest for the throw counts and the exports that stay behind.
func manifestChecks(crateDir string) (map[string]int, map[string]string, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return nil, nil, err
	}
	var m struct {
		Exports []struct {
			Name       string `json:"name"`
			ThrowLines []int  `json:"throw_lines"`
			Blocked    string `json:"blocked"`
		} `json:"exports"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, nil, err
	}
	throws := map[string]int{}
	// Every export goes in, with an empty reason when it is portable: the gate's "no recorded case"
	// rule reads this map, and a crate with an empty cases.jsonl passed while only blocked exports were
	// listed.
	blocked := map[string]string{}
	for _, e := range m.Exports {
		throws[e.Name] = len(e.ThrowLines)
		blocked[e.Name] = e.Blocked
	}
	return throws, blocked, nil
}

// runBuild compiles the port and the bridge into <crate>/portctl, the binary the wrappers spawn.
func runBuild(args []string) error {
	fs := newFlagSet("build")
	fast := fs.Bool("fast", false, "also build the in-process bridge (c-shared library + N-API addon)")
	nodeInclude := fs.String("node-include", "", "folder holding node_api.h (found automatically)")
	profile := fs.String("profile", "host", "build profile: host or android")
	var abis multiValue
	fs.Var(&abis, "abi", "Android ABI (repeatable)")
	api := fs.Int("api", 0, "Android API level")
	ndk := fs.String("ndk", "", "Android NDK root")
	jniLibs := fs.String("jni-libs", "", "Android JNI library output directory")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("build takes at most one crate folder")
	}
	dir := "."
	if fs.NArg() == 1 {
		dir = fs.Arg(0)
	}
	if *profile != "host" && *profile != "android" {
		return fmt.Errorf("build: unknown --profile %q (host or android)", *profile)
	}
	if *profile == "android" {
		if *fast {
			return fmt.Errorf("build: --fast is the host bridge; Android builds cmd/portlib as a c-shared library without the Node addon")
		}
		report, err := androiddevice.BuildAndroid(context.Background(), androiddevice.BuildOptions{
			CrateDir: dir, ABIs: []string(abis), API: *api, NDK: *ndk, Out: *jniLibs,
		})
		if err != nil {
			return fmt.Errorf("build: %w", err)
		}
		fmt.Printf("Built %d Android libraries for API %d with NDK %s.\n", len(report.Libraries), report.API, report.NDK)
		for _, library := range report.Libraries {
			info, _ := os.Stat(library.Path)
			size := int64(0)
			if info != nil {
				size = info.Size()
			}
			fmt.Printf("  %s: %s (%s)\n", library.ABI, library.Path, sizeText(size))
		}
		_ = audit.Append(dir, "build", "ok", "android")
		return nil
	}
	if len(abis) > 0 || *api != 0 || *ndk != "" || *jniLibs != "" {
		return fmt.Errorf("build: --abi, --api, --ndk and --jni-libs need --profile android; host build is available")
	}
	if _, err := os.Stat(filepath.Join(dir, "cmd", "portctl")); err != nil {
		// bridge writes cmd/portctl and answer.go; before that `go build ./cmd/portctl` answered
		// "stat .../cmd/portctl: directory not found" wrapped in "building the port: exit status 1".
		return fmt.Errorf("build: %s has no cmd/portctl yet: run `golang-anything bridge %s` once before build (it writes the bridge source and answer.go)", dir, dir)
	}
	out, err := filepath.Abs(filepath.Join(dir, "portctl"))
	if err != nil {
		return err
	}
	cmd := exec.Command(toolchain.Go(), "build", "-o", out, "./cmd/portctl")
	cmd.Dir = dir
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("building the port: %w", err)
	}
	info, err := os.Stat(out)
	if err != nil {
		return err
	}
	fmt.Printf("Built %s (%s).\n", out, sizeText(info.Size()))
	_ = audit.Append(dir, "build", "ok", "")
	// The driver is what `diff` and `fuzz` run in a loop. Build it once into the shared
	// content-addressed cache instead of a legacy work/godriver copy nobody reads.
	driver, err := diff.DriverCachePath(dir)
	if err != nil {
		return fmt.Errorf("building the driver: %w", err)
	}
	fmt.Printf("Built %s: `diff` now runs the comparison without compiling first.\n", driver)
	if *fast {
		return buildFast(dir, *nodeInclude)
	}
	fmt.Println("Copy it next to index.cjs (or set GOLANG_ANYTHING_PORTCTL) and the wrappers will use it.")
	fmt.Println("For the in-process path, add --fast.")
	return nil
}

// runBridge writes the host wrappers for the exports the port carries.
func runBridge(args []string) error {
	fs := newFlagSet("bridge")
	kind := fs.String("kind", "", "TS/JS units: napi or wasm")
	out := fs.String("out", "", "crate folder; defaults to <root>/golang/<name>")
	shortOut := fs.String("o", "", "alias for --out")
	name := fs.String("name", "", "crate name; defaults to <unit>-go")
	force := fs.Bool("force", false, "overwrite scaffold stubs when creating the crate")
	var keep, batch, asJSON commaValue
	fs.Var(&keep, "keep", "keep an export in the original: name or \"name: reason\"; repeatable")
	fs.Var(&batch, "batch", "add a batch class function:param; repeatable")
	fs.Var(&asJSON, "as-json", "bridge this type parameter as JSON values; repeatable")
	allocator := fs.String("allocator", "mimalloc", "global allocator: mimalloc or rusty_alloc")
	endState := fs.String("end-state", "", "bindings end state: replace, bindings or scaffold")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() < 1 || fs.NArg() > 2 {
		return usageErrorf("bridge takes <crate> or <root> <unit>")
	}
	if *kind != "" && *kind != "napi" && *kind != "wasm" {
		return usageErrorf("bridge: unknown --kind %q (napi or wasm)", *kind)
	}
	if *allocator != "mimalloc" && *allocator != "rusty_alloc" {
		return usageErrorf("bridge: unknown --allocator %q (mimalloc or rusty_alloc)", *allocator)
	}
	if *endState != "" && *endState != "replace" && *endState != "bindings" && *endState != "scaffold" {
		return usageErrorf("bridge: unknown --end-state %q (replace, bindings or scaffold)", *endState)
	}
	dir := fs.Arg(0)
	if fs.NArg() == 2 {
		root, unitID := fs.Arg(0), fs.Arg(1)
		dir = *out
		if dir == "" {
			dir = *shortOut
		}
		if dir == "" {
			folder := *name
			if folder == "" {
				base := filepath.Base(filepath.ToSlash(unitID))
				folder = strings.TrimSuffix(base, filepath.Ext(base)) + "-go"
			}
			dir = filepath.Join(root, "golang", folder)
		}
		if _, err := os.Stat(filepath.Join(dir, "golang-anything.json")); os.IsNotExist(err) {
			u, err := unitFrom(root, unitID)
			if err != nil {
				return err
			}
			keepNames := map[string]bool{}
			for _, keepValue := range keep {
				keepName := strings.TrimSpace(strings.SplitN(keepValue, ":", 2)[0])
				if keepName != "" {
					keepNames[keepName] = true
				}
			}
			kept := make([]analyze.Export, 0, len(u.Exports))
			for _, e := range u.Exports {
				if !keepNames[e.Name] {
					kept = append(kept, e)
				}
			}
			if len(kept) == 0 && len(u.Exports) > 0 {
				return fmt.Errorf("bridge: --keep keeps every export of %s; nothing would be built", u.ID)
			}
			u.Exports = kept
			crate := "example.com/" + filepath.Base(dir)
			if modulePath, ok := record.CratePathFromModule(dir); ok {
				crate = modulePath
			}
			if _, err := scaffold.Run(scaffold.Options{CrateDir: dir, Unit: u, Crate: crate, Force: *force}); err != nil {
				return err
			}
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "golang-anything.json"))
	if err != nil {
		return err
	}
	var m struct {
		Crate   string `json:"crate"`
		Unit    string `json:"unit"`
		Exports []struct {
			Name    string `json:"name"`
			Blocked string `json:"blocked"`
		} `json:"exports"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return err
	}
	keepNames := map[string]bool{}
	for _, keepValue := range keep {
		keepName := strings.TrimSpace(strings.SplitN(keepValue, ":", 2)[0])
		if keepName != "" {
			keepNames[keepName] = true
		}
	}
	var names []string
	for _, e := range m.Exports {
		if e.Blocked == "" && !keepNames[e.Name] {
			names = append(names, e.Name)
		}
	}
	var batchPlans []bridge.BatchPlan
	if len(batch) > 0 {
		// A batch class calls the in-process JavaScript addon. PowerShell's generated wrapper speaks
		// the stdio tab protocol, so a batch would silently do nothing the caller asked for.
		if ext := strings.ToLower(filepath.Ext(m.Unit)); ext == ".ps1" || ext == ".psm1" {
			return fmt.Errorf("`--batch` is not available for PowerShell units yet")
		}
		u, err := unitFrom(dir, m.Unit)
		if err != nil {
			return fmt.Errorf("bridge --batch needs the original unit's parameter names: %w", err)
		}
		functions := make([]bridge.BatchFunction, 0, len(u.Exports))
		for _, e := range u.Exports {
			params := make([]bridge.BatchParam, 0, len(e.Params))
			for _, p := range e.Params {
				params = append(params, bridge.BatchParam{Name: p.Name, Type: p.Type})
			}
			functions = append(functions, bridge.BatchFunction{
				Name: e.Name, Params: params, Returns: e.Returns, Async: e.Async, Blocked: e.Blocked,
			})
		}
		batchPlans, err = bridge.PlanBatches([]string(batch), functions)
		if err != nil {
			return err
		}
	}
	files, err := bridge.Run(bridge.Options{CrateDir: dir, Crate: m.Crate, Unit: m.Unit, Exports: names, Batches: batchPlans})
	if err != nil {
		return err
	}
	// Persist the bridge choices upstream keeps in its manifest. The Go bridge still uses its
	// stdio wrappers; these fields preserve the requested metadata and keep --batch/--as-json
	// visible to later commands rather than silently discarding them.
	updates := map[string]any{}
	// The default allocator is not a change worth writing back: bridge runs after record in the
	// normal workflow, and touching the manifest there would invalidate the recorded fingerprint.
	if *allocator != "mimalloc" {
		updates["allocator"] = *allocator
	}
	if *kind != "" {
		updates["kind"] = *kind
	}
	if *endState != "" {
		updates["end_state"] = *endState
	}
	if len(batch) > 0 {
		updates["batch"] = []string(batch)
		batches := make([]map[string]any, 0, len(batchPlans))
		for _, plan := range batchPlans {
			batches = append(batches, map[string]any{
				"function": plan.Function, "param": plan.ParamName, "item": 0,
				"class": plan.Class, "arity": 1, "boolean_bytes": false,
			})
		}
		updates["batches"] = batches
	}
	if len(asJSON) > 0 {
		updates["as_json"] = []string(asJSON)
	}
	if len(keep) > 0 {
		updates["keep"] = []string(keep)
	}
	if len(updates) > 0 {
		if err := applyManifestUpdates(dir, updates); err != nil {
			return err
		}
	}
	fmt.Printf("Wrote %d files for %s (%d exports):\n", len(files), m.Unit, len(names))
	for _, f := range files {
		fmt.Printf("  %s\n", f)
	}
	return nil
}

// runBench times both sides and prints the table.
func runBench(args []string) error {
	fs := newFlagSet("bench")
	minMS := fs.Int("min-ms", 200, "minimum measured time per function and side")
	repeat := fs.Int("repeat", 1, "calls per case in each round")
	asJSON := fs.Bool("json", false, "print the measurement as JSON")
	resolveFrom := fs.String("resolve-from", "", "resolve npm packages the original imports from this folder's node_modules")
	explain := fs.Bool("explain", false, "say per function which side dominates and what to do")
	counts := fs.Bool("counts", false, "count the port's heap allocations per call")
	instructions := fs.Bool("instructions", false, "count the port's instructions per call")
	baseline := fs.Bool("baseline", false, "time the original alone, before there is a port")
	batchSweep := fs.String("batch-sweep", "", "find the smallest tested batch that consistently beats JS for this export")
	batchSizes := fs.String("batch-sizes", "", "comma-separated sizes for a sweep, e.g. 1,2,5,10")
	var nodeArgs, compare multiValue
	fs.Var(&nodeArgs, "node-arg", "extra argument for node; repeatable")
	fs.Var(&compare, "compare", "two saved bench JSON files to compare (before, after)")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	visited := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
	if *batchSizes != "" && *batchSweep == "" {
		return usageErrorf("bench: --batch-sizes requires --batch-sweep")
	}
	if visited["batch-sweep"] && (visited["explain"] || visited["counts"] || visited["instructions"] || visited["baseline"]) {
		return usageErrorf("bench: --batch-sweep cannot be combined with --explain, --counts, --instructions or --baseline")
	}
	if len(compare) > 0 {
		if len(compare) == 1 && fs.NArg() == 1 {
			compare = append(compare, fs.Arg(0))
		}
		if len(compare) != 2 || fs.NArg() != 0 {
			return usageErrorf("bench --compare needs two files: --compare BEFORE AFTER or --compare BEFORE --compare AFTER")
		}
		var runFlags []string
		for _, name := range []string{"min-ms", "repeat", "resolve-from", "node-arg", "explain", "counts", "instructions", "batch-sweep", "batch-sizes", "baseline"} {
			if visited[name] {
				runFlags = append(runFlags, "--"+name)
			}
		}
		if len(runFlags) > 0 {
			sort.Strings(runFlags)
			return usageErrorf("bench --compare does not accept run flags (%s); it compares the two saved files", strings.Join(runFlags, ", "))
		}
		c, err := bench.CompareFiles(compare[0], compare[1])
		if err != nil {
			return err
		}
		if *asJSON {
			raw, err := c.JSON()
			if err != nil {
				return err
			}
			fmt.Println(string(raw))
			return nil
		}
		for _, r := range c.Rows {
			fmt.Printf("%s\tport %.2fns -> %.2fns\toriginal %.2fns -> %.2fns\tspeedup %.2fx -> %.2fx\n",
				r.Name, r.BeforePortNS, r.AfterPortNS, r.BeforeOriginalNS, r.AfterOriginalNS, r.BeforeSpeedup, r.AfterSpeedup)
		}
		return nil
	}
	if fs.NArg() > 1 {
		return usageErrorf("bench takes at most one crate folder")
	}
	crateDir := "."
	if fs.NArg() == 1 {
		crateDir = fs.Arg(0)
	}
	if *batchSweep != "" {
		unlockRecording, err := restore.TakeRecovered(crateDir)
		if err != nil {
			return err
		}
		defer unlockRecording()
		var sizes *string
		if *batchSizes != "" {
			sizes = batchSizes
		}
		report, err := harness.RunSweep(harness.BenchOptions{
			CrateDir: crateDir, MinMS: *minMS, ResolveFrom: *resolveFrom, NodeArgs: []string(nodeArgs),
		}, *batchSweep, sizes, harness.InputCLI, harness.NewGoSweepHost(harness.SweepHostOptions{}))
		if err != nil {
			return err
		}
		if *asJSON {
			raw, err := json.MarshalIndent(report, "", "  ")
			if err != nil {
				return err
			}
			fmt.Println(string(raw))
			return nil
		}
		for _, line := range report.Lines() {
			fmt.Println(line)
		}
		return nil
	}
	if *explain || *baseline || *counts || *instructions {
		missing := "--explain"
		if *baseline {
			missing = "--baseline"
		} else if *counts {
			missing = "--counts"
		} else if *instructions {
			missing = "--instructions"
		}
		return fmt.Errorf("bench: %s needs the upstream language-specific measurement harness, which the Go port does not have yet", missing)
	}
	// A bench reads the recording and the port several times; a fuzz round's
	// temporary cases would make the timing report describe inputs that are not
	// in the recording. Hold the lock and recover a killed round first.
	unlockRecording, err := restore.TakeRecovered(crateDir)
	if err != nil {
		return err
	}
	defer unlockRecording()
	// Stamp the port before timing it: a source edit during the run must make these rows stale,
	// not attach the new code to timings measured on the old code.
	stamp := newBenchStamp(crateDir)
	res, err := bench.Run(bench.Options{CrateDir: crateDir, MinMS: *minMS, Repeat: *repeat, ResolveFrom: *resolveFrom, NodeArgs: []string(nodeArgs)})
	if err != nil {
		return err
	}
	if err := saveBenchResults(crateDir, stamp, res.Rows); err != nil {
		fmt.Fprintf(os.Stderr, "warning: %v\n", err)
	}
	if *asJSON {
		// The table is for a person; a number that another tool has to read should not be scraped out of
		// markdown. `report` and the sweep both want one row per function, and the rows already carry their
		// own JSON tags.
		raw, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}
	fmt.Print(res.Markdown())
	return nil
}

// runMap writes PORT-MAP.md.
func runMap(args []string) error {
	fs := newFlagSet("map")
	dry := fs.Bool("dry-run", false, "print the document and write nothing")
	check := fs.Bool("check", false, "fail if PORT-MAP.md differs from the generated document")
	plan := fs.Bool("plan", false, "render lifecycle stages, next steps and progress from saved receipts")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("map takes at most one repository root")
	}
	root := "."
	if fs.NArg() == 1 {
		root = fs.Arg(0)
	}
	if *dry && *check {
		return fmt.Errorf("map: --dry-run and --check cannot be combined")
	}
	var text string
	var err error
	if *plan {
		text, err = mapdoc.RenderPlan(root)
	} else {
		text, err = mapdoc.Render(root)
	}
	if err != nil {
		return err
	}
	if *dry {
		// The message goes on stderr: on stdout it would be one more line than the file `map` writes, and `map --dry-run | diff - PORT-MAP.md` is how people check a map by hand.
		fmt.Print(text)
		fmt.Fprintln(os.Stderr, "Nothing written: --dry-run.")
		return nil
	}
	if *check {
		existing, err := os.ReadFile(filepath.Join(root, "PORT-MAP.md"))
		if err != nil {
			return fmt.Errorf("map --check: %w", err)
		}
		if string(existing) != text {
			return fmt.Errorf("map --check: PORT-MAP.md is stale")
		}
		fmt.Println("PORT-MAP.md is current.")
		return nil
	}
	if err := mapdoc.Write(root, text); err != nil {
		return err
	}
	fmt.Print(text)
	fmt.Println("\nWrote PORT-MAP.md.")
	return nil
}

// runClean removes the build products and per-run work, and never touches a port's source.
func runMutate(args []string) error {
	fs := newFlagSet("mutate")
	limit := fs.Int("limit", 8, "maximum mutations")
	var variants multiValue
	fs.Var(&variants, "variant", "whole port.go variant (repeatable)")
	jsonOut := fs.Bool("json", false, "print results as JSON")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("mutate takes at most one crate folder")
	}
	dir := "."
	if fs.NArg() == 1 {
		dir = fs.Arg(0)
	}
	rs, err := mutate.Run(dir, *limit, variants)
	if err != nil {
		return err
	}
	passed := true
	for _, r := range rs {
		if !r.Killed {
			passed = false
		}
	}
	evidence.SaveMutation(dir, rs)
	if *jsonOut {
		raw, err := mutate.JSON(rs)
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		if !passed {
			return errVerdictFailed
		}
		return nil
	}
	for _, r := range rs {
		state := "survived"
		if r.Killed {
			state = "killed"
		}
		if r.Error != "" {
			state = "error: " + r.Error
		}
		fmt.Printf("%s\t%s\tmismatches=%d\n", r.Variant, state, r.Mismatches)
	}
	if !passed {
		return errVerdictFailed
	}
	return nil
}

func runEquiv(args []string) error {
	fs := newFlagSet("equiv")
	reference := fs.String("reference", "", "reference port.go")
	jsonOut := fs.Bool("json", false, "print the report as JSON")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("equiv takes at most one crate folder")
	}
	dir := "."
	if fs.NArg() == 1 {
		dir = fs.Arg(0)
	}
	r, err := equiv.Run(dir, *reference)
	if err != nil {
		return err
	}
	if *jsonOut {
		raw, err := r.JSON()
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}
	fmt.Printf("equiv: %d/%d cases match (%d mismatches)\n", r.Matched, r.Cases, r.Mismatches)
	if !r.OK {
		return fmt.Errorf("equiv: reference port differs on %d cases", r.Mismatches)
	}
	return nil
}

func runExplore(args []string) error {
	fs := newFlagSet("explore")
	max := fs.Int("states", 100, "maximum states")
	classes := fs.Bool("classes", false, "show recorded class state machines and shortest call sequences")
	class := fs.String("class", "", "show only this class")
	depth := fs.Int("depth", 8, "longest call sequence to follow")
	dot := fs.String("dot", "", "write a DOT graph to this file (the file must not exist)")
	jsonOut := fs.Bool("json", false, "print states as JSON")
	resolveFrom := fs.String("resolve-from", "", "resolve npm packages from this folder's node_modules")
	sandbox := fs.Bool("sandbox", false, "run the original without network or repository writes")
	var nodeArgs multiValue
	fs.Var(&nodeArgs, "node-arg", "extra argument for node; repeatable")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return usageErrorf("explore takes at most one crate folder")
	}
	if *max < 0 {
		return usageErrorf("explore: --states must not be negative")
	}
	if *max == 0 {
		return usageErrorf("explore: `--states` must be at least 1")
	}
	if *depth < 0 {
		return usageErrorf("explore: --depth must not be negative")
	}
	if err := checkExploreDOT(*dot); err != nil {
		return err
	}
	dir := "."
	if fs.NArg() == 1 {
		dir = fs.Arg(0)
	}
	// The live path runs the original, so the Node-only flags and the language refusal are checked
	// before anything is written or locked, as upstream explore_crate does.
	manifest, err := explore.Inspect(dir)
	if err != nil {
		return err
	}
	if manifest != nil {
		if err := harness.CheckNodeFlags(harness.RecordOptions{
			ResolveFrom: *resolveFrom,
			NodeArgs:    nodeArgs,
		}, harness.Manifest{Root: manifest.Root, Unit: manifest.Unit, Language: recording.Language(manifest.Language)}); err != nil {
			return err
		}
		if why := manifest.Unsupported(); why != "" {
			return fmt.Errorf("explore: %s", why)
		}
		classes := manifest.Explorable()
		if len(classes) == 0 {
			return fmt.Errorf("explore: %s exports no class that crosses the bridge: state exploration calls the methods of the unit's classes", manifest.Unit)
		}
		if *class != "" {
			found := false
			for _, candidate := range classes {
				if candidate.Name == *class {
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("explore: `%s` is not a class of %s (its classes: %s)", *class, manifest.Unit, strings.Join(manifest.ClassNames(), ", "))
			}
		}
	}
	unlockRecording, err := restore.TakeRecovered(dir)
	if err != nil {
		return err
	}
	defer unlockRecording()
	// Upstream explore always explores classes; --classes remains accepted as an explicit request
	// and a crate with a manifest is treated the same way even without the flag.
	useClassGraphs := *classes || *class != ""
	if manifest != nil && len(manifest.Explorable()) > 0 {
		useClassGraphs = true
	}
	if useClassGraphs {
		var graphs []explore.Graph
		if manifest != nil && manifest.IsNode() && manifest.CanRunLive() {
			graphs, err = explore.LiveGraphs(explore.LiveOptions{
				CrateDir:    dir,
				Class:       *class,
				States:      *max,
				Depth:       *depth,
				ResolveFrom: *resolveFrom,
				NodeArgs:    nodeArgs,
				Sandbox:     *sandbox,
			})
		} else {
			graphs, err = explore.Graphs(dir, *max)
		}
		if err != nil {
			return err
		}
		if manifest == nil && *class != "" {
			filtered := graphs[:0]
			for _, g := range graphs {
				if g.Class == *class {
					filtered = append(filtered, g)
				}
			}
			graphs = filtered
		}
		if *dot != "" {
			if err := explore.WriteGraphDOT(*dot, graphs); err != nil {
				return err
			}
		}
		if *jsonOut {
			raw, err := explore.GraphsJSON(graphs)
			if err != nil {
				return err
			}
			fmt.Println(string(raw))
			return nil
		}
		for _, g := range graphs {
			fmt.Println(explore.SummaryLine(g))
			for _, seq := range explore.Shortest(g) {
				if len(seq.Steps) == 0 {
					continue
				}
				parts := make([]string, 0, len(seq.Steps))
				for _, step := range seq.Steps {
					args, _ := json.Marshal(step.Args)
					parts = append(parts, step.Method+string(args))
				}
				fmt.Printf("  state %d: %s\n", seq.State, strings.Join(parts, " -> "))
			}
		}
		return nil
	}
	states, err := explore.Run(dir, *max)
	if err != nil {
		return err
	}
	if *dot != "" {
		if err := explore.WriteDOT(*dot, states); err != nil {
			return err
		}
	}
	if *jsonOut {
		raw, err := explore.JSON(states)
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}
	for _, s := range states {
		fmt.Printf("%s\t%s\t%s\tx%d\n", s.Fn, s.Args, s.Outcome, s.Count)
	}
	return nil
}

// checkExploreDOT mirrors upstream explore check_new_file: the destination must name a file, its
// folder must already exist and an existing file is never replaced.
func checkExploreDOT(path string) error {
	if path == "" {
		return nil
	}
	if filepath.Base(path) == "." || filepath.Base(path) == string(filepath.Separator) {
		return fmt.Errorf("explore: %s names no file", path)
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return fmt.Errorf("explore: the folder %s does not exist: create it first, nothing is created for you", dir)
		}
	}
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("explore: %s already exists: remove it or name another file", path)
	}
	return nil
}

func runResult(args []string) error {
	fs := newFlagSet("result")
	ptr := fs.String("pointer", "", "RFC 6901 JSON pointer")
	offset := fs.Int("offset", 0, "array offset")
	limit := fs.Int("limit", 0, "array limit (0 means all for a local file)")
	dir := fs.String("dir", "work/results", "legacy result directory; retained results use the user cache")
	var matchFlags multiValue
	fs.Var(&matchFlags, "match", "field=value filter for a retained result list (repeatable)")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return usageErrorf("result takes one result id")
	}
	dirSet, limitSet := false, false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "dir":
			dirSet = true
		case "limit":
			limitSet = true
		}
	})
	id := fs.Arg(0)
	// Preserve the original `work/results/<id>.json` behavior, including when --dir was named
	// explicitly. Otherwise a 64-hex id (or --match) addresses the retained result cache.
	localPath := filepath.Join(*dir, id+".json")
	_, localErr := os.Stat(localPath)
	cacheMode := !dirSet && os.IsNotExist(localErr) && (isRetainedID(id) || len(matchFlags) > 0)
	if cacheMode {
		matches := make([]delivery.Match, 0, len(matchFlags))
		for _, text := range matchFlags {
			match, err := delivery.ParseMatch(text)
			if err != nil {
				return err
			}
			matches = append(matches, match)
		}
		var limitPtr *int
		if limitSet {
			if *limit < 1 {
				return usageErrorf("`limit` must be at least 1, not %d", *limit)
			}
			value := *limit
			limitPtr = &value
		}
		v, err := delivery.SelectCached(delivery.Select{
			ID: id, Pointer: *ptr, Matches: matches, Offset: *offset, Limit: limitPtr,
		}, delivery.BudgetFromEnv())
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}
	if len(matchFlags) > 0 {
		return fmt.Errorf("--match reads a retained result; omit --dir and use the id from delivery.result_id")
	}
	v, err := result.LoadFrom(*dir, id)
	if err != nil {
		return err
	}
	if *ptr != "" {
		v, err = result.Pointer(v, *ptr)
		if err != nil {
			return err
		}
	}
	v, err = result.Slice(v, *offset, *limit)
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(raw))
	return nil
}

func isRetainedID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for _, r := range id {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return false
		}
	}
	return true
}

func runSelftest(args []string) error {
	fs := newFlagSet("selftest")
	jsonOut := fs.Bool("json", false, "print results as JSON")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	results := selftest.Run()
	if *jsonOut {
		raw, err := selftest.JSON(results)
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
	} else {
		for _, r := range results {
			status := "ok"
			if !r.OK {
				status = "FAIL"
			}
			fmt.Printf("%s\t%s\n", status, r.Name)
		}
	}
	for _, r := range results {
		if !r.OK {
			return fmt.Errorf("selftest failed: %s", r.Name)
		}
	}
	return nil
}

func runSpec(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("spec takes approve or check")
	}
	action := args[0]
	fs := newFlagSet("spec")
	var cases multiValue
	fs.Var(&cases, "case", "case name (repeatable)")
	run := fs.Bool("run", false, "with check: also run go run . and compare stdout")
	jsonOut := fs.Bool("json", false, "print the outcome as JSON")
	if err := parseInterspersedFlags(fs, args[1:]); err != nil {
		return err
	}
	dir := "."
	if fs.NArg() > 0 {
		if fs.NArg() != 1 {
			return fmt.Errorf("spec takes at most one app folder")
		}
		dir = fs.Arg(0)
	}
	var out spec.Outcome
	var err error
	if action == "check" {
		res, cerr := spec.CheckWithRun(dir, cases, *run)
		if cerr != nil {
			return cerr
		}
		if *jsonOut {
			raw, err := res.JSON()
			if err != nil {
				return err
			}
			fmt.Println(string(raw))
		} else {
			fmt.Printf("spec check: ok=%v", res.Check.OK)
			if len(res.Check.Missing) > 0 {
				fmt.Printf(" missing=%v", res.Check.Missing)
			}
			if len(res.Check.Unapproved) > 0 {
				fmt.Printf(" unapproved=%v", res.Check.Unapproved)
			}
			if len(res.Check.Changed) > 0 {
				fmt.Printf(" changed=%v", res.Check.Changed)
			}
			fmt.Println()
			if res.Run != nil {
				fmt.Printf("spec cases: %d/%d passed\n", res.Run.Passed, res.Run.Cases)
			}
		}
		if !res.Check.OK {
			return fmt.Errorf("spec check: cases are not approved or have changed")
		}
		if res.Run != nil && !res.Run.OK {
			return fmt.Errorf("spec check: failing cases: %v", res.Run.Failed)
		}
		return nil
	}
	switch action {
	case "approve":
		out, err = spec.Approve(dir, cases)
	default:
		return fmt.Errorf("spec takes approve or check")
	}
	if err != nil {
		return err
	}
	if *jsonOut {
		raw, err := out.JSON()
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
	} else {
		fmt.Printf("spec %s: ok=%v", action, out.OK)
		if len(out.Unapproved) > 0 {
			fmt.Printf(" unapproved=%v", out.Unapproved)
		}
		if len(out.Changed) > 0 {
			fmt.Printf(" changed=%v", out.Changed)
		}
		fmt.Println()
	}
	if !out.OK {
		return fmt.Errorf("spec %s: cases are not approved or have changed", action)
	}
	return nil
}

func runObligations(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "waive":
			return runObligationsWaive(args[1:])
		case "attest":
			return runObligationsAttest(args[1:])
		case "fallbacks":
			return runObligationsFallbacks(args[1:])
		}
	}
	fs := flag.NewFlagSet("obligations", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	jsonOut := fs.Bool("json", false, "print the ledger as JSON")
	write := fs.Bool("write", false, "write the ledger to rust/OBLIGATIONS.json")
	check := fs.Bool("check", false, "say what blocks app lift and exit 1 when anything does")
	evidence := fs.Bool("evidence", false, "link each obligation to the recorded cases that exercise it")
	langText := fs.String("lang", "", "source language")
	detailText := fs.String("detail", "complete", "JSON delivery: auto, summary or complete")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	repo := "."
	if fs.NArg() > 0 {
		if fs.NArg() != 1 {
			return fmt.Errorf("obligations takes at most one repository root")
		}
		repo = fs.Arg(0)
	}
	detail, err := delivery.ParseDetail(*detailText)
	if err != nil {
		return err
	}
	var lang *obligations.Language
	if *langText != "" {
		parsed, err := parseObligationLanguage(*langText)
		if err != nil {
			return err
		}
		lang = &parsed
	}
	if *check {
		if lang != nil {
			root, err := canonicalObligationRoot(repo)
			if err != nil {
				return err
			}
			declared, err := obligations.ReadSource(root)
			if err != nil {
				return err
			}
			if declared.Lang == nil || *declared.Lang != *lang {
				return fmt.Errorf("`--check` reads the language from %s, as `app lift` does: write `lang = \"%s\"` there (and `entry = [\"path/to/script\"]` for an executable that is ignored or has no extension), then run `golang-anything obligations %s --check` again",
					obligations.SourceFile, *lang, repo)
			}
		}
		standing, err := obligations.CheckFor(repo)
		if err != nil {
			return err
		}
		if *jsonOut {
			delivered, err := delivery.Deliver("obligations_check", standing, detail, delivery.BudgetFromEnv())
			if err != nil {
				return err
			}
			raw, err := json.MarshalIndent(delivered, "", "  ")
			if err != nil {
				return err
			}
			fmt.Println(string(raw))
		} else {
			fmt.Print(obligations.StandingText(standing, repo))
		}
		if standing.Blocks() {
			return fmt.Errorf("obligations: %d block `app lift`", standing.BlockingCount())
		}
		return nil
	}
	ledger, err := obligations.BuildFor(repo, lang)
	if err != nil {
		return err
	}
	if *evidence {
		found, err := obligations.EvidenceFor(repo, ledger)
		if err != nil {
			return err
		}
		if *write {
			path, err := obligations.WriteLedger(repo, ledger)
			if err != nil {
				return err
			}
			fmt.Printf("Wrote %s\n", path)
			path, err = obligations.WriteEvidence(repo, &found)
			if err != nil {
				return err
			}
			fmt.Printf("Wrote %s\n", path)
		} else if *jsonOut {
			delivered, err := delivery.Deliver("obligations", found, detail, delivery.BudgetFromEnv())
			if err != nil {
				return err
			}
			raw, err := json.MarshalIndent(delivered, "", "  ")
			if err != nil {
				return err
			}
			fmt.Println(string(raw))
		} else {
			fmt.Print(obligations.EvidenceTextFor(found, repo, lang))
		}
		return nil
	}
	if *jsonOut {
		delivered, err := deliverObligations(ledger, detail)
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(delivered, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}
	if *write {
		path, err := obligations.WriteLedger(repo, ledger)
		if err != nil {
			return err
		}
		fmt.Printf("Wrote %s\n", path)
		return nil
	}
	if len(ledger.Obligations) == 0 && len(ledger.Unresolved) == 0 {
		fmt.Printf("No obligations were listed under `%s`; nothing is recorded\n", repo)
		return nil
	}
	fmt.Print(obligations.Text(ledger))
	return nil
}

// deliverObligations keeps the legacy summary schema name for the older delivery contract while
// the complete JSON is the upstream obligations ledger. The units compatibility view stays
// addressable for `result --pointer /units`.
func deliverObligations(payload any, detail delivery.Detail) (any, error) {
	if detail == delivery.DetailComplete {
		return delivery.Deliver("obligations", payload, detail, delivery.BudgetFromEnv())
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	var view map[string]any
	if err := json.Unmarshal(raw, &view); err != nil {
		return nil, err
	}
	delete(view, "schema")
	return delivery.Deliver("obligations", view, detail, delivery.BudgetFromEnv())
}

// parseObligationLanguage reads the names upstream's --lang value enum accepts.
func parseObligationLanguage(text string) (obligations.Language, error) {
	name := strings.ToLower(strings.TrimSpace(text))
	switch name {
	case "ts", "typescript", "javascript", "js":
		return obligations.LangTS, nil
	case "python", "py":
		return obligations.LangPython, nil
	case "c", "go", "ruby", "java", "kotlin", "php", "csharp", "powershell", "swift":
		return obligations.Language(name), nil
	}
	return "", fmt.Errorf("unknown language `%s` (one of ts, python, c, go, ruby, java, kotlin, php, csharp, powershell, swift)", text)
}

// canonicalObligationRoot resolves a repository path the way the obligations reader does.
func canonicalObligationRoot(repo string) (string, error) {
	root, err := filepath.Abs(repo)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		return resolved, nil
	}
	return root, nil
}

func runObligationsWaive(args []string) error {
	fs := flag.NewFlagSet("obligations waive", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	reason := fs.String("reason", "", "why these obligations need no recorded case")
	repo := fs.String("repo", ".", "repository root")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return fmt.Errorf("nothing to waive: name at least one obligation")
	}
	if !strings.Contains(strings.Join(args, " "), "--reason") && *reason == "" {
		return fmt.Errorf("`--reason` is required: say why these obligations need no recorded case")
	}
	done, err := obligations.WaiveObligations(*repo, fs.Args(), *reason)
	if err != nil {
		return err
	}
	fmt.Printf("Waived %d under %s, written in %s and %s:\n", len(done.Items), done.ADR, obligations.ADRFile, obligations.DecisionFile)
	for _, id := range done.Items {
		fmt.Printf("  %s\n", id)
	}
	return nil
}

func runObligationsAttest(args []string) error {
	fs := flag.NewFlagSet("obligations attest", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	reason := fs.String("reason", "", "why a person vouches for the listed families")
	repo := fs.String("repo", ".", "repository root")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return fmt.Errorf("nothing to attest: name at least one family")
	}
	if !strings.Contains(strings.Join(args, " "), "--reason") && *reason == "" {
		return fmt.Errorf("`--reason` is required: say why a person vouches for the listed families")
	}
	families := make([]obligations.Family, 0, fs.NArg())
	for _, name := range fs.Args() {
		family, err := obligations.ParseFamily(name)
		if err != nil {
			return err
		}
		families = append(families, family)
	}
	done, err := obligations.AttestObligations(*repo, families, *reason)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(done.Families))
	for _, family := range done.Families {
		names = append(names, family.Label())
	}
	fmt.Printf("Attested %s under %s, written in %s and %s.\n", strings.Join(names, ", "), done.ADR, obligations.ADRFile, obligations.DecisionFile)
	return nil
}

func runObligationsFallbacks(args []string) error {
	fs := flag.NewFlagSet("obligations fallbacks", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	repo := fs.String("repo", ".", "repository root")
	write := fs.Bool("write", false, "store the entries outside the registry")
	inputs := fs.String("inputs", "", "write app record --inputs lines to this file")
	jsonOut := fs.Bool("json", false, "print the machine-readable report")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return fmt.Errorf("nothing to read: name at least one journal")
	}
	report, err := obligations.RunFallbacks(*repo, fs.Args(), *write, *inputs)
	if err != nil {
		return err
	}
	if *jsonOut {
		raw, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}
	fmt.Print(report.Text())
	return nil
}

func runWorthIt(args []string) error {
	rest := args
	var pre, workload []string
	for i, a := range args {
		if a == "--" {
			pre, workload = args[:i], args[i+1:]
			break
		}
	}
	if pre == nil {
		pre = rest
	}
	fs := newFlagSet("worth-it")
	target := fs.Float64("target", 1.5, "required whole-run speedup")
	top := fs.Int("top", 12, "hot functions to profile")
	timeout := fs.Duration("timeout", 5*time.Minute, "how long the workload may take")
	jsonOut := fs.Bool("json", false, "print the report as JSON")
	if err := parseInterspersedFlags(fs, pre); err != nil {
		return err
	}
	if fs.NArg() != 1 || len(workload) == 0 {
		return fmt.Errorf("worth-it takes one repo, then -- <workload command>")
	}
	repo := fs.Arg(0)
	rep, err := profile.Run(profile.Options{Repo: repo, Command: workload, Timeout: *timeout, Top: *top})
	if err != nil {
		return err
	}
	r := worthit.Choose(repo, rep, *target)
	if *jsonOut {
		raw, err := r.JSON()
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}
	fmt.Printf("worth-it: %s (target %.2fx)\n", r.Verdict, r.Target)
	for _, reason := range r.Reasons {
		fmt.Printf("  %s\n", reason)
	}
	fmt.Print(rep.Markdown())
	return nil
}

func runNew(args []string) error {
	fs := newFlagSet("new")
	name := fs.String("name", "", "package/binary name")
	jsonOut := fs.Bool("json", false, "print the created files as JSON")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("new takes one target folder")
	}
	out, err := newapp.New(fs.Arg(0), *name)
	if err != nil {
		return err
	}
	if *jsonOut {
		raw, err := out.JSON()
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}
	fmt.Printf("Made %s in %s:\n", out.Name, out.Dir)
	for _, f := range out.Files {
		fmt.Printf("  %s\n", f)
	}
	return nil
}

func runConfidence(args []string) error {
	fs := newFlagSet("confidence")
	jsonOut := fs.Bool("json", false, "print the report as JSON")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	dir := "."
	if fs.NArg() > 0 {
		if fs.NArg() != 1 {
			return fmt.Errorf("confidence takes at most one crate folder")
		}
		dir = fs.Arg(0)
	}
	unlockRecording, err := restore.TakeRecovered(dir)
	if err != nil {
		return err
	}
	defer unlockRecording()
	r, err := confidence.Check(dir)
	if err != nil {
		return err
	}
	if *jsonOut {
		raw, err := r.JSON()
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}
	fmt.Printf("confidence: %d/%d exports have cases, %d cases (%d errors), coverage measured=%v (%.1f%%)\n",
		r.ExportsWithCases, r.Exports, r.Cases, r.Errors, r.CoverageMeasured, r.CoveragePercent)
	if r.Recording != "" {
		fmt.Printf("  recording=%s assessment=%s replay=%s gate=%s mutation=%s\n",
			r.Recording, r.Assessment, r.Replay.Status, r.Gate.Status, r.Mutation.Status)
	}
	if r.Replay.Data != nil {
		fmt.Printf("  replay: %d/%d match, %d failed, %d known-failing\n", r.Replay.Data.Matched, r.Replay.Data.Compared, r.Replay.Data.Failed, r.Replay.Data.KnownFailing)
	}
	if r.Gate.Data != nil {
		fmt.Printf("  gate: passed=%v, %d checks", r.Gate.Data.Passed, r.Gate.Data.Checks)
		if h := r.Gate.Data.HeldOut; h != nil {
			fmt.Printf(", held-out %d/%d fresh calls", h.Fresh+h.Explored+h.Perturbed-h.Failed, h.Compared())
		}
		fmt.Println()
	}
	if r.Mutation.Data != nil {
		fmt.Printf("  mutation: %d detected, %d surviving, %d invalid, %d inconclusive\n",
			r.Mutation.Data.Detected, r.Mutation.Data.Surviving, r.Mutation.Data.Invalid, r.Mutation.Data.Inconclusive)
	}
	for _, n := range r.Notes {
		fmt.Printf("  note: %s\n", n)
	}
	return nil
}

func runNext(args []string) error {
	fs := newFlagSet("next")
	jsonOut := fs.Bool("json", false, "print the suggestion as JSON")
	var intervals multiValue
	fs.Var(&intervals, "interval", "FUNCTION:INDEX:LOWER:UPPER input interval (repeatable)")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	dir := "."
	if fs.NArg() > 0 {
		if fs.NArg() != 1 {
			return fmt.Errorf("next takes at most one crate folder")
		}
		dir = fs.Arg(0)
	}
	unlockRecording, err := restore.TakeRecovered(dir)
	if err != nil {
		return err
	}
	defer unlockRecording()
	s, err := next.SuggestWithIntervals(dir, intervals)
	if err != nil {
		return err
	}
	if *jsonOut {
		raw, err := s.JSON()
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}
	fmt.Printf("next: %s\n", s.Command)
	for _, r := range s.Reasons {
		fmt.Printf("  %s\n", r)
	}
	if s.ReviewRequired {
		fmt.Println("review required before proceeding")
	}
	return nil
}

func runDocs(args []string) error {
	if len(args) == 0 {
		text, err := explain.Answer("", "", "")
		if err != nil {
			return err
		}
		fmt.Println(text)
		return nil
	}
	switch args[0] {
	case "-h", "--help", "-help", "help":
		fmt.Fprint(os.Stdout, docsUsage)
		return nil
	case "brief":
		if len(args) == 2 && (args[1] == "-h" || args[1] == "--help") {
			fmt.Fprint(os.Stdout, docsUsage)
			return nil
		}
		if len(args) != 2 {
			return fmt.Errorf("docs brief takes one crate folder")
		}
		text, err := explain.Brief(args[1])
		if err != nil {
			return err
		}
		fmt.Print(text)
		return nil
	case "explain":
		return runDocsExplain(args[1:])
	case "rust":
		return runRustDocs(args[1:])
	default:
		return fmt.Errorf("docs takes brief <crate>, explain [topic] [language], or explain rust [code-or-topic] [--domain <domain>]")
	}
}

const docsUsage = `usage:
  golang-anything docs brief <crate>                                  one-screen crate brief
  golang-anything docs explain [topic] [language] [--domain D]        answer from the docs; types/status take a language
  golang-anything docs explain rust [code-or-topic] [--domain D]      offline Rust migration and caller checks
  golang-anything docs rust [code-or-topic] [--domain D]              same as docs explain rust

Topics: inputs, messages, values, types, status, dev, rust. With no topic, every topic and the
languages types/status accept are listed. --domain applies only to rust.
`

// runDocsExplain routes rust to its own guide (which owns subject and --domain) and answers the
// other topics with at most one subject. Flags may come before or after the positionals, as in
// clap, and --domain on a non-rust topic is refused rather than ignored.
func runDocsExplain(args []string) error {
	if docsHelpRequested(args) {
		fmt.Fprint(os.Stdout, docsUsage)
		return nil
	}
	positionals := docsExplainPositionals(args)
	if len(positionals) > 0 && strings.EqualFold(positionals[0], "rust") {
		// The rust guide parses its own subject and --domain; the topic word itself is not one.
		return runRustDocs(docsDropFirstPositional(args))
	}
	fs := flag.NewFlagSet("docs explain", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var domain string
	fs.StringVar(&domain, "domain", "", "add one caller-domain check; applies only to rust")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return fmt.Errorf("docs explain: %w", err)
	}
	domainSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "domain" {
			domainSet = true
		}
	})
	if domainSet {
		return fmt.Errorf("--domain applies only to `docs explain rust`")
	}
	if fs.NArg() > 2 {
		return fmt.Errorf("docs explain takes a topic and at most one language, not %d arguments", fs.NArg())
	}
	topic, subject := "", ""
	if fs.NArg() > 0 {
		topic = fs.Arg(0)
	}
	if fs.NArg() > 1 {
		subject = fs.Arg(1)
	}
	text, err := explain.Answer(topic, subject, "")
	if err != nil {
		return err
	}
	fmt.Println(text)
	return nil
}

// docsDropFirstPositional removes the first positional word (the `rust` topic) and keeps every
// flag, its value and the remaining positionals in their original order.
func docsDropFirstPositional(args []string) []string {
	out := make([]string, 0, len(args))
	dropped := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			rest := args[i+1:]
			if !dropped && len(rest) > 0 {
				rest = rest[1:]
			}
			return append(out, append([]string{"--"}, rest...)...)
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			if !dropped {
				dropped = true
				continue
			}
			out = append(out, arg)
			continue
		}
		out = append(out, arg)
		name := strings.TrimLeft(arg, "-")
		if strings.Contains(arg, "=") {
			continue
		}
		if name == "domain" || name == "d" {
			if i+1 < len(args) {
				i++
				out = append(out, args[i])
			}
		}
	}
	return out
}

// docsHelpRequested reports whether docs explain was asked for help without mistaking the value of
// --domain for the flag itself.
func docsHelpRequested(args []string) bool {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return false
		}
		if arg == "-h" || arg == "--help" || arg == "-help" {
			return true
		}
		if arg == "--domain" || arg == "-domain" || arg == "-d" {
			i++
		}
	}
	return false
}

// docsExplainPositionals finds the positional words without mistaking a flag's value (for example
// `--domain --help`) for the topic. It is only used to spot a leading `rust` before the real
// parser runs.
func docsExplainPositionals(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			out = append(out, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" || arg == "--" {
			out = append(out, arg)
			continue
		}
		name := strings.TrimLeft(arg, "-")
		if strings.Contains(arg, "=") {
			continue
		}
		if name == "domain" || name == "d" {
			i++
		}
	}
	return out
}

// runRustDocs answers the offline Rust migration checks shared by the CLI and MCP prompts.
func runRustDocs(args []string) error {
	fs := flag.NewFlagSet("docs explain rust", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var domain string
	fs.StringVar(&domain, "domain", "", "add one caller-domain check")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return fmt.Errorf("docs explain rust: %w", err)
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("docs explain rust takes at most one Rust code or topic")
	}
	var issue *string
	if fs.NArg() == 1 {
		value := fs.Arg(0)
		issue = &value
	}
	var domainPtr *string
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "domain" {
			value := domain
			domainPtr = &value
		}
	})
	text, err := rustguide.Explain(issue, domainPtr)
	if err != nil {
		return err
	}
	fmt.Println(text)
	return nil
}

func runContract(args []string) error {
	fs := newFlagSet("contract")
	check := fs.String("check", "", "expected contract digest")
	jsonOut := fs.Bool("json", false, "print the contract as JSON")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	dir := "."
	if fs.NArg() > 0 {
		if fs.NArg() != 1 {
			return fmt.Errorf("contract takes at most one crate folder")
		}
		dir = fs.Arg(0)
	}
	unlockRecording, err := restore.TakeRecovered(dir)
	if err != nil {
		return err
	}
	defer unlockRecording()
	r, err := contract.Check(dir, *check)
	if err != nil {
		return err
	}
	if *jsonOut {
		raw, err := r.JSON()
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}
	fmt.Printf("contract %s: %s (%d cases, %d functions)\n", r.Unit, r.Digest, r.Cases, len(r.Functions))
	return nil
}

func runRules(args []string) error {
	fs := newFlagSet("rules")
	var add multiValue
	fs.Var(&add, "add", "append a rule (repeatable)")
	jsonOut := fs.Bool("json", false, "print the report as JSON")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	root := "."
	if fs.NArg() > 0 {
		if fs.NArg() != 1 {
			return fmt.Errorf("rules takes at most one repository root")
		}
		root = fs.Arg(0)
	}
	out, err := rules.Add(root, add)
	if err != nil {
		return err
	}
	if *jsonOut {
		raw, err := out.JSON()
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}
	for _, r := range out.Added {
		fmt.Printf("Added: %s\n", r)
	}
	for _, r := range out.Skipped {
		fmt.Printf("Already a rule: %s\n", r)
	}
	if len(add) == 0 {
		for _, r := range out.Rules {
			fmt.Printf("- %s\n", r)
		}
		if len(out.Rules) == 0 {
			fmt.Println("no rules yet")
		}
	}
	return nil
}

// multiValue is a repeatable string flag.
type multiValue []string

func (m *multiValue) String() string { return strings.Join(*m, ", ") }
func (m *multiValue) Set(v string) error {
	*m = append(*m, v)
	return nil
}

// commaValue is a repeatable flag that also splits comma-separated values, matching clap's
// value_delimiter = ',' on options such as diff --fn and shadow --side-effects.
type commaValue []string

func (m *commaValue) String() string { return strings.Join(*m, ",") }
func (m *commaValue) Set(v string) error {
	for _, part := range strings.Split(v, ",") {
		if part = strings.TrimSpace(part); part != "" {
			*m = append(*m, part)
		}
	}
	return nil
}

// optionalKeep is fuzz --keep's optional value: bare --keep means mismatches, --keep=all
// keeps every fresh case. It is accepted as a bool-like flag so the bare spelling consumes no
// following argument, as clap's num_args = 0..=1 with require_equals does.
type optionalKeep struct{ value string }

func (k *optionalKeep) String() string   { return k.value }
func (k *optionalKeep) IsBoolFlag() bool { return true }
func (k *optionalKeep) Set(v string) error {
	switch v {
	case "", "true", "mismatches":
		k.value = "mismatches"
	case "all":
		k.value = "all"
	default:
		return fmt.Errorf("invalid value %q for --keep: use --keep or --keep=all", v)
	}
	return nil
}

func runLog(args []string) error {
	fs := newFlagSet("log")
	jsonOut := fs.Bool("json", false, "print entries as JSON")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("log takes at most one repository root or crate folder")
	}
	dir := "."
	if fs.NArg() == 1 {
		dir = fs.Arg(0)
	}
	entries, err := audit.Read(dir)
	if err != nil {
		return err
	}
	if *jsonOut {
		raw, err := json.MarshalIndent(entries, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}
	if len(entries) == 0 {
		fmt.Println("no audit entries")
		return nil
	}
	for _, e := range entries {
		// New entries carry upstream's change format; older commands (build, front-door-new)
		// still write the earlier at/result/detail fields. Show each in its own shape.
		if e.Change != "" {
			fmt.Printf("%s\t%s\t%s\t%s\n", e.Time, e.Command, e.CrateDir, audit.Summary(e))
			continue
		}
		fmt.Printf("%s\t%s\t%s\t%s\t%s\n", e.At, e.Command, e.Crate, e.Result, e.Detail)
	}
	return nil
}

func runCoverage(args []string) error {
	fs := newFlagSet("coverage")
	jsonOut := fs.Bool("json", false, "print the report as JSON")
	var intervals multiValue
	fs.Var(&intervals, "interval", "FUNCTION:INDEX:LOWER:UPPER input interval (repeatable)")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("coverage takes at most one crate folder")
	}
	dir := "."
	if fs.NArg() == 1 {
		dir = fs.Arg(0)
	}
	unlockRecording, err := restore.TakeRecovered(dir)
	if err != nil {
		return err
	}
	defer unlockRecording()
	r, err := coverage.Load(dir)
	if err != nil {
		return err
	}
	var ivs []coverage.Interval
	if len(intervals) > 0 {
		ivs, err = coverage.AuditIntervals(dir, intervals)
		if err != nil {
			return err
		}
		r.Intervals = ivs
	}
	if audit, ok, err := coverage.AuditIfRecorded(dir, ivs); err != nil {
		return err
	} else if ok {
		r.InputAudit = &audit
	}
	if *jsonOut {
		raw, err := r.JSON()
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}
	if r.Lines.Measured {
		fmt.Printf("line coverage: %d/%d (%.1f%%)\n", r.Lines.Covered, r.Lines.Total, r.Lines.Percent)
	} else {
		fmt.Println("line coverage: not measured")
	}
	for _, iv := range ivs {
		fmt.Printf("interval %s[%d] in [%g,%g]: %d/%d cases\n", iv.Function, iv.Index, iv.Lower, iv.Upper, iv.Hits, iv.Total)
	}
	for _, fn := range r.Functions {
		fmt.Printf("  %s: %d cases\n", fn.Name, fn.Cases)
	}
	if r.InputAudit != nil {
		fmt.Print(coverage.RenderAudit(*r.InputAudit))
	}
	return nil
}

func runProjects(args []string) error {
	fs := newFlagSet("projects")
	depth := fs.Int("depth", 3, "how many folders deep to look")
	var results multiValue
	fs.Var(&results, "results", "saved worth-it JSON result (repeatable)")
	jsonOut := fs.Bool("json", false, "print the list as JSON")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return fmt.Errorf("projects needs at least one folder")
	}
	list, err := projects.ListScan(projects.Options{Folders: fs.Args(), Depth: *depth, Results: results})
	if err != nil {
		return err
	}
	if *jsonOut {
		raw, err := list.JSON()
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}
	if len(list.Projects) == 0 {
		fmt.Println("no projects found")
		return nil
	}
	for _, p := range list.Projects {
		fmt.Printf("%s\t%s\tready=%d caution=%d blocked=%d keep=%d exports=%d files=%d lines=%d",
			p.Root, p.Language, p.Units.Ready, p.Units.Caution, p.Units.Blocked, p.Units.Keep, p.Exports, p.Files, p.Lines)
		if p.WorthIt != "" {
			fmt.Printf("\tworth-it=%s", p.WorthIt)
		}
		fmt.Println()
	}
	for _, s := range list.Skipped {
		fmt.Fprintf(os.Stderr, "skipped %s: %s\n", s.Path, s.Why)
	}
	return nil
}

func runCases(args []string) error {
	fs := newFlagSet("cases")
	stats := fs.Bool("stats", false, "count argument, result and marker kinds")
	minimize := fs.Bool("minimize", false, "list exact and shape/outcome duplicates")
	write := fs.Bool("write", false, "with --minimize, rewrite cases.jsonl keeping only the kept cases")
	jsonOut := fs.Bool("json", false, "print the report as JSON")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if *write && !*minimize {
		return fmt.Errorf("--write requires --minimize")
	}
	if *stats && *minimize {
		return fmt.Errorf("--stats and --minimize cannot be combined")
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("cases takes at most one crate folder")
	}
	crateDir := "."
	if fs.NArg() == 1 {
		crateDir = fs.Arg(0)
	}
	if *minimize {
		report, err := cases.MinimizeCrate(crateDir, *write)
		if err != nil {
			return err
		}
		if *jsonOut {
			raw, err := json.MarshalIndent(report, "", "  ")
			if err != nil {
				return err
			}
			fmt.Println(string(raw))
		} else {
			fmt.Print(cases.MinimizeText(report))
		}
		return nil
	}
	list, err := cases.ReadRecorded(crateDir)
	if err != nil {
		return err
	}
	summaries := cases.Summaries(list)
	cases.CountSources(summaries, list, recording.SourcesKept(crateDir))
	warnings := cases.ThrowWarnings(summaries)
	var statsReport []cases.Stats
	if *stats {
		statsReport = cases.BuildStats(list, summaries)
	}
	if *jsonOut {
		report := struct {
			Cases     int                     `json:"cases"`
			Functions []cases.FunctionSummary `json:"functions"`
			Warnings  []string                `json:"warnings"`
			Stats     []cases.Stats           `json:"stats,omitempty"`
		}{len(list), summaries, warnings, statsReport}
		raw, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}
	noun := "cases"
	if len(list) == 1 {
		noun = "case"
	}
	fmt.Printf("%d %s in %s\n", len(list), noun, filepath.Join(crateDir, cases.RecordedCasesFile))
	if *stats {
		for _, line := range cases.StatsLines(statsReport) {
			fmt.Println(line)
		}
	} else {
		for _, line := range cases.SummaryLines(summaries) {
			fmt.Println(line)
		}
	}
	for _, warning := range warnings {
		fmt.Printf("Warning: %s.\n", warning)
	}
	return nil
}

func argsText(args []any) string {
	raw, _ := json.Marshal(args)
	return string(raw)
}

func kindsText(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, m[k]))
	}
	return strings.Join(parts, " ")
}

func runClean(args []string) error {
	fs := newFlagSet("clean")
	dry := fs.Bool("dry-run", false, "only say what would go")
	jsonOut := fs.Bool("json", false, "print the result as JSON")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("clean takes at most one crate folder")
	}
	dir := "."
	if fs.NArg() == 1 {
		dir = fs.Arg(0)
	}
	var total int64
	removed := 0
	var items []string
	// What `build` and `bench` leave behind: per-run state and the stdio bridge. `cmd/gobench` is not in the list because it is generated *source* — `bench` writes
	// `main.go` there and runs it with `go run` — and it is committed, so removing it deleted a tracked file.
	for _, name := range []string{"work", "portctl"} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		size := dirSize(path)
		total += size
		removed++
		items = append(items, name)
		if !*jsonOut {
			fmt.Printf("%-14s %s\n", name, sizeText(size))
		}
		if *dry {
			continue
		}
		if err := os.RemoveAll(path); err != nil {
			return err
		}
		_ = info
	}
	if *jsonOut {
		raw, err := json.MarshalIndent(map[string]any{"dry_run": *dry, "removed": removed, "items": items, "bytes": total}, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}
	if removed == 0 {
		fmt.Println("nothing to remove: the crate has no build products or work folder")
		return nil
	}
	fmt.Printf("%d item(s), %s%s\n", removed, sizeText(total),
		map[bool]string{true: " (dry run)", false: " removed"}[*dry])
	return nil
}

func dirSize(path string) int64 {
	var total int64
	filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if info, err := d.Info(); err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}

// runDoctor checks what a port needs on this machine, and says the command that fixes each gap.
func runDoctor(args []string) error {
	fs := newFlagSet("doctor")
	asJSON := fs.Bool("json", false, "print the report as JSON")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	type check = doctorCheck
	var checks []check
	// Every runtime is probed with the arguments it accepts, and a banner that runs but cannot be
	// read against a minimum is not a pass. Language toolchains are optional; Go, Node and cc are
	// required. This is the Go port's subset of upstream doctor's RUNTIMES.
	nodeVersion := ""
	for _, spec := range doctorRuntimes() {
		check, banner := probeDoctorRuntime(spec)
		checks = append(checks, check)
		if spec.Name == "node" {
			nodeVersion = banner
		}
	}
	// Node has to strip types by itself, or record needs the flag.
	if out, err := exec.Command("node", "-e", "process.stdout.write(process.versions.node)").Output(); err == nil {
		major, minor := 0, 0
		fmt.Sscanf(strings.TrimSpace(string(out)), "%d.%d", &major, &minor)
		// Go has no tuple comparison: spell the version rule out.
		needs := major < 22 || (major == 22 && minor < 18) || (major == 23 && minor < 6)
		checks = append(checks, check{
			Name: "node strips types",
			OK:   !needs,
			Note: strings.TrimSpace(string(out)),
			Fix:  "record adds --experimental-strip-types itself on older Node",
		})
	}
	// Stripping is not transforming: a unit with a parameter property (`constructor(readonly reason: unknown)`) needs
	// --experimental-transform-types, and node 26 removed it. Saying so here beats a SyntaxError in the middle of a
	// recording, which is what it looked like for two rounds.
	{
		canTransform := exec.Command("node", "--experimental-transform-types", "-e", "").Run() == nil
		c := check{Name: "node transforms types", OK: canTransform, Note: "parameter properties"}
		if !canTransform {
			c.Fix = "node 24 or older: newer node strips types only, so a unit with a parameter property cannot be recorded"
		}
		checks = append(checks, c)
	}
	// A GOROOT that does not match the `go` binary compiles nothing, and the error it gives names neither:
	// "compile: version go1.22.5 does not match go tool version go1.26.2". It cost an hour here, so the
	// check compiles something instead of trusting `go env`.
	{
		dir, err := os.MkdirTemp("", "golang-anything-doctor")
		if err == nil {
			defer os.RemoveAll(dir)
			src := filepath.Join(dir, "main.go")
			_ = os.WriteFile(src, []byte("package main\n\nfunc main() {}\n"), 0o644)
			_ = os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module probe\n\ngo 1.24\n"), 0o644)
			build := exec.Command("go", "build", "-o", filepath.Join(dir, "probe"), ".")
			build.Dir = dir
			var stderr strings.Builder
			build.Stderr = &stderr
			runErr := build.Run()
			c := check{Name: "go builds a program", OK: runErr == nil}
			if runErr != nil {
				c.Note = strings.TrimSpace(firstLine(stderr.String()))
				if c.Note == "" {
					c.Note = runErr.Error()
				}
				c.Fix = "the go binary and its GOROOT disagree: set GOROOT to the installation the binary " +
					"came from (export GOROOT=$(brew --prefix go)/libexec on Homebrew)"
			}
			checks = append(checks, c)
		}
	}
	// The parser is a second build of this tool. A build made with cgo is its own parser; a fast build
	// needs one next to it or named by GOLANG_ANYTHING_PARSE.
	{
		ok, note := true, "this build parses TypeScript itself (cgo)"
		if !buildinfo.Cgo {
			// Ask the code that will actually start the helper, not a second copy of its search: doctor
			// reported a missing parser for a setup that worked, because it looked in fewer places.
			if path, err := ts.ParserPath(); err == nil {
				ok, note = true, path
			} else {
				ok = false
				note = "no cgo in this build: set GOLANG_ANYTHING_PARSE or put golang-anything-cgo beside it"
			}
		}
		checks = append(checks, check{
			Name: "parser available", OK: ok, Note: note,
			Fix: "CGO_ENABLED=1 go build -o golang-anything-cgo . — needed by analyze, record, scaffold and refresh",
		})
	}
	// cgo must be on: tree-sitter is C.
	if out, err := exec.Command("go", "env", "CGO_ENABLED").Output(); err == nil {
		on := strings.TrimSpace(string(out)) == "1"
		checks = append(checks, check{
			Name: "cgo", OK: on, Note: strings.TrimSpace(string(out)),
			Fix: "CGO_ENABLED=1 go build: the TypeScript parser is C",
		})
	}
	// The Node on PATH is the one recordings and diffs will start, so compare it
	// with the nearest pins the project declares.
	if dir, err := os.Getwd(); err == nil {
		if projectNode, ok := nodeProjectCheck(dir, nodeVersion); ok {
			projectNode.Optional = true
			checks = append(checks, projectNode)
		}
	}
	checks = append(checks, doctorTestEnvironment(os.Getenv, os.Geteuid() == 0, runtime.GOOS))
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		checks = append(checks, doctorPathCheck(exe, os.Getenv("PATH"), "golang-anything"))
		checks = append(checks, doctorMCPCheck(exe))
	}
	failed := doctorFailed(checks)
	if *asJSON {
		b, _ := json.MarshalIndent(checks, "", "  ")
		fmt.Println(string(b))
		if failed > 0 {
			return fmt.Errorf("doctor: %d check(s) failed", failed)
		}
		return nil
	}
	for _, c := range checks {
		mark := "ok  "
		if !c.OK {
			mark = "MISS"
		}
		note := c.Note
		if note == "" {
			note = c.Version
		}
		fmt.Printf("%s %-20s %s\n", mark, c.Name, note)
		if !c.OK && c.Fix != "" {
			fmt.Printf("     fix: %s\n", c.Fix)
		}
	}
	if failed > 0 {
		return fmt.Errorf("doctor: %d check(s) failed", failed)
	}
	return nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// runFast builds only the in-process bridge.
func runFast(args []string) error {
	fs := newFlagSet("fast")
	nodeInclude := fs.String("node-include", "", "folder holding node_api.h")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("fast takes one crate folder")
	}
	return buildFast(fs.Arg(0), *nodeInclude)
}

// buildFast compiles the c-shared library and the N-API addon for one crate.
func buildFast(dir, nodeInclude string) error {
	m, err := readManifest(dir)
	if err != nil {
		return err
	}
	// The c-shared library is built from `cmd/portlib`, which `bridge` writes; write it here when the
	// crate predates that step, so `build --fast` means what it says.
	if _, err := os.Stat(filepath.Join(dir, "cmd", "portlib")); err != nil {
		if _, err := bridge.Run(bridge.Options{
			CrateDir: dir, Crate: m.Crate, Unit: m.Unit, Exports: m.Names(),
		}); err != nil {
			return err
		}
	}
	files, err := fastbridge.Run(fastbridge.Options{
		CrateDir: dir, Crate: m.Crate, Exports: m.Names(), NodeInclude: nodeInclude,
	})
	if err != nil {
		return err
	}
	for _, f := range files {
		info, err := os.Stat(f)
		if err != nil {
			continue
		}
		if info.Mode().IsRegular() && (strings.HasSuffix(f, ".dylib") || strings.HasSuffix(f, ".so") ||
			strings.HasSuffix(f, ".node") || strings.HasSuffix(f, ".dll")) {
			fmt.Printf("  %s (%s)\n", filepath.Base(f), sizeText(info.Size()))
		}
	}
	fmt.Println("index.cjs uses the addon when it is next to it: no pipe, one function call per call.")
	return nil
}

// manifest is what the CLI needs from golang-anything.json.
type manifest struct {
	Crate   string   `json:"crate"`
	Unit    string   `json:"unit"`
	Files   []string `json:"files"`
	Exports []export `json:"exports"`
}

// export is one manifest entry: what the bridge carries and what shape it has.
type export struct {
	Name       string   `json:"name"`
	Params     []string `json:"params"`
	Returns    string   `json:"returns"`
	Blocked    string   `json:"blocked"`
	ThrowLines []int    `json:"throw_lines"`
	Receiver   string   `json:"receiver,omitempty"`
}

// Names lists the exports the bridge carries.
// Returns and Params carry the type information a Java or Kotlin block needs to reproduce the original's signature.
func (m manifest) Returns() map[string]string {
	out := map[string]string{}
	for _, e := range m.Exports {
		out[e.Name] = e.Returns
	}
	return out
}

func (m manifest) Params() map[string][]string {
	out := map[string][]string{}
	for _, e := range m.Exports {
		out[e.Name] = e.Params
	}
	return out
}

func (m manifest) Names() []string {
	var out []string
	for _, e := range m.Exports {
		if e.Blocked == "" {
			out = append(out, e.Name)
		}
	}
	return out
}

func readManifest(dir string) (manifest, error) {
	var m manifest
	raw, err := os.ReadFile(filepath.Join(dir, "golang-anything.json"))
	if err != nil {
		return m, err
	}
	return m, json.Unmarshal(raw, &m)
}

// checkScript replays cases through the wrapper a caller would use, so the bridge itself is tested:
// the addon and the stdio process must answer exactly what the recorded cases expect.
const checkScript = `import { readFile } from 'node:fs/promises'
import { createRequire } from 'node:module'
const require = createRequire(import.meta.url)
const port = require(process.argv[2] + '/index.cjs')

const decode = v => {
  if (v && typeof v === 'object') {
    if (v.$number === 'NaN') return NaN
    if (v.$number === 'Infinity') return Infinity
    if (v.$number === '-Infinity') return -Infinity
    if (v.$number === '-0') return -0
    if (v.$bigint) return BigInt(v.$bigint)
    if (Array.isArray(v.$utf16)) return String.fromCharCode(...v.$utf16)
    if (v.$undefined) return undefined
    if (Array.isArray(v)) return v.map(decode)
    const out = {}
    for (const k of Object.keys(v)) out[k] = decode(v[k])
    return out
  }
  return v
}

// canon sorts keys: a Go map marshals alphabetically, and JSON.stringify is order-sensitive, so a
// deep compare has to normalise both sides first.
%JSWIRE_CANON%

// show spells a value the way a person can tell apart: -0 is not 0, NaN is not null.
const show = v => {
  if (v === undefined) return 'undefined'
  if (typeof v === 'number') {
    if (Number.isNaN(v)) return 'NaN'
    if (Object.is(v, -0)) return '-0'
    if (!Number.isFinite(v)) return String(v)
    return String(v)
  }
  if (typeof v === 'bigint') return v.toString() + 'n'
  if (Array.isArray(v)) return '[' + v.map(show).join(',') + ']'
  if (v && typeof v === 'object') return '{' + Object.keys(v).sort().map(k => k + ':' + show(v[k])).join(',') + '}'
  return JSON.stringify(v)
}

// Numbers compare with the same tolerance diff uses (1e-9 relative, default): a Go port of float arithmetic
// can be one ulp away from the original's double (arm64 FMA, a different evaluation order) and still be the same
// port. canon alone compared the decimal strings exactly and a Python colorsys port failed check on 643 cases
// that diff had passed. -0 and 0 still differ, as they do in diff.
const tol = Number(process.argv[4] || '1e-9')
const sameValue = (want, got) => {
  if (typeof want === 'number' && typeof got === 'number') {
    if (Number.isNaN(want) || Number.isNaN(got)) return Number.isNaN(want) && Number.isNaN(got)
    if (Object.is(want, got)) return true
    if (want === 0 || got === 0) return false
    if (!Number.isFinite(want) || !Number.isFinite(got)) return false
    const scale = Math.max(1, Math.abs(want), Math.abs(got))
    return Math.abs(want - got) <= tol * scale
  }
  if (Array.isArray(want) && Array.isArray(got)) {
    return want.length === got.length && want.every((w, i) => sameValue(w, got[i]))
  }
  if (want && got && typeof want === 'object' && typeof got === 'object') {
    const kw = Object.keys(want).sort()
    const kg = Object.keys(got).sort()
    if (kw.length !== kg.length || kw.some((k, i) => k !== kg[i])) return false
    return kw.every(k => sameValue(want[k], got[k]))
  }
  return canon(want) === canon(got)
}

const inProcess = port.inProcess === true
const cases = (await readFile(process.argv[3], 'utf8')).split('\n').filter(Boolean).map(JSON.parse)
// Two calls per case, so matched counts calls, not cases: reporting it against the case count is how the
// first version printed "-82 case(s) differ" for a crate that had simply gained a second pass.
let matched = 0
let calls = 0
const bad = []
// Counted over every call, not over the bad list: that list stops at five, and "3 of them are the scaffold"
// when seventeen functions have not been written is the kind of number this file keeps having to correct.
let unported = 0
const unportedFns = new Set()
for (const c of cases) {
  try {
    // The arguments go to the bridge as they were recorded, markers and all: decoding them here turns
    // {"$number":"-0"} into -0, and JSON.stringify([-0]) is "[0]" — the marker never reaches the port,
    // which is how isNegativeZero answered false through the bridge and true through the driver.
    // Two calls per case, because they exercise different halves of the wire:
    //   the markers as recorded — the path the driver takes, and what check has always done;
    //   the values decoded from those markers — the path a real caller takes, where the wrapper has to
    //   encode live -0, NaN and undefined or the port never sees them.
    // Only the second one catches a broken encode, and the first version of this file only did the first:
    // removing the -0 branch from index.cjs left check green while a real call answered false.
    const asRecorded = c.args ?? []
    const asValue = decode(c.args ?? [])
    const want = decode(c.ok)
    for (const args of [asRecorded, asValue]) {
      calls++
      const got = inProcess ? port.callSync(c.fn, ...args) : await port.call(c.fn, args)
      if (sameValue(want, got)) { matched++; continue }
      // A mismatch has to be readable: "want 0, got 0" is what a -0 against 0 looks like when the values
      // are printed the ordinary way.
      const why = show(got)
      if (String(why).includes('not implemented: port ')) { unported++; unportedFns.add(c.fn) }
      if (bad.length < 5) bad.push({ fn: c.fn, args: c.args, want: show(want), got: why })
      break
    }
  } catch (e) {
    if (c.error && String(e.message).split(':')[0] === c.error.split(':')[0]) matched++
    else {
      const why = String(e.message)
      if (why.includes('not implemented: port ')) { unported++; unportedFns.add(c.fn) }
      if (bad.length < 5) bad.push({ fn: c.fn, args: c.args, want: c.error, got: why })
    }
  }
}
console.log(JSON.stringify({ matched, total: calls, cases: cases.length, bad, inProcess, unported, unportedFns: [...unportedFns] }))
port.close?.()
`

// errorLine is the line of a node crash a person can act on: the `Error: …` line, not the frame above it.
// `check` reported `exit status 1` on an unbridged crate until this, and the cause — `Cannot find module
// '…/index.cjs'` — was sitting in stderr the whole time.
func errorLine(stderr string) string {
	for _, line := range strings.Split(stderr, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "Error:") {
			return strings.TrimSpace(line)
		}
	}
	return strings.TrimSpace(firstLine(stderr))
}

// runCheck runs the replay above and reports what the wrapper answered.
func runCheck(args []string) error {
	fs := newFlagSet("check")
	tolerance := fs.Float64("tolerance", 1e-9, "numbers match within this relative tolerance, as in diff")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("check takes one crate folder")
	}
	dir, err := filepath.Abs(fs.Arg(0))
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, "index.cjs")); err != nil {
		// bridge writes index.cjs (and answer.go); before that check died with "Cannot find module
		// '…/index.cjs'", which does not tell a person which command creates it.
		return fmt.Errorf("check: %s has no index.cjs yet: run `golang-anything bridge %s` once before check (it writes the wrappers and answer.go)", fs.Arg(0), fs.Arg(0))
	}
	script := filepath.Join(dir, "work", "check.mjs")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		return err
	}
	text := strings.Replace(checkScript, "%JSWIRE_CANON%", jswire.Canon, 1)
	if err := os.WriteFile(script, []byte(text), 0o644); err != nil {
		return err
	}
	cmd := exec.Command("node", script, dir, filepath.Join(dir, "cases.jsonl"), strconv.FormatFloat(*tolerance, 'g', -1, 64))
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		// The wrapper dies before printing anything when the port is still the scaffold, and `check` used to
		// answer that with `exit status 1` — a message that names neither the port nor the function.
		if strings.Contains(stderr.String(), "not implemented: port ") {
			return fmt.Errorf("check: the port is still the scaffold — every call answers "+
				"`not implemented: port …`, so there is nothing to compare: fill in %s",
				filepath.ToSlash(filepath.Join(dir, "port.go")))
		}
		if detail := errorLine(stderr.String()); detail != "" {
			return fmt.Errorf("replaying through the wrapper: %w (%s)", err, detail)
		}
		return fmt.Errorf("replaying through the wrapper: %w", err)
	}
	var res struct {
		Matched   int  `json:"matched"`
		Total     int  `json:"total"`
		InProcess bool `json:"inProcess"`
		Bad       []struct {
			Fn   string `json:"fn"`
			Want any    `json:"want"`
			Got  any    `json:"got"`
		} `json:"bad"`
		Unported    int      `json:"unported"`
		UnportedFns []string `json:"unportedFns"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return fmt.Errorf("reading the replay result: %w", err)
	}
	path := "stdio process"
	if res.InProcess {
		path = "in-process addon"
	}
	// Calls, not cases: the wrapper is exercised twice per case (markers on the wire, then the typed entry), so the number here is larger than `diff`'s case count and saying "cases" made them look
	// like they disagreed. `diff` answers in cases, `check` answers in calls, and each says so.
	fmt.Printf("%d/%d calls through the %s.\n", res.Matched, res.Total, path)
	for _, b := range res.Bad {
		fmt.Printf("- %s: want %v, got %v\n", b.Fn, b.Want, b.Got)
	}
	if res.Matched != res.Total {
		// A crate whose port was never written and a crate whose port is wrong both read as "cases differ",
		// and they need different work. The scaffold's own words separate them.
		if res.Unported > 0 {
			names := append([]string(nil), res.UnportedFns...)
			sort.Strings(names)
			return fmt.Errorf("check: %d case(s) differ through the bridge; %d of them because the port still "+
				"answers `not implemented: port …` (%s)", res.Total-res.Matched, res.Unported, strings.Join(names, ", "))
		}
		return fmt.Errorf("check: %d case(s) differ through the bridge", res.Total-res.Matched)
	}
	return nil
}

// runPromote writes the shim that makes a state-free instance method callable: Ruby reopens the class in place, the other
// four languages get a proxy file, and each is checked by that language's compiler in smoke.
//
// Nothing is invented: the methods come from the same parse `analyze` reports, and only the ones it calls
// promotable — a class, and a body that reads no state. A module's methods are never offered because a module
// cannot be instantiated, and the shim would answer NoMethodError on the first call.
func runPromote(args []string) error {
	fs := newFlagSet("promote")
	revert := fs.Bool("revert", false, "remove the shim block instead of writing it")
	unit := fs.String("unit", "", "the unit to promote; read from the manifest when it exists")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("promote takes one crate folder")
	}
	dir := fs.Arg(0)
	// A library that is all instance methods has no bridgeable export, so `scaffold` refuses to write a
	// manifest — and promotion is exactly what would give it one. `--unit` is the way in before that exists.
	m, err := readManifest(dir)
	if err != nil {
		if *unit == "" {
			return fmt.Errorf("%w; pass --unit to promote before a manifest exists", err)
		}
		m = manifest{Unit: *unit}
	}
	if *unit != "" {
		m.Unit = *unit
	}
	root, err := unitRoot(dir, m.Unit)
	if err != nil {
		return err
	}
	path := filepath.Join(root, filepath.FromSlash(m.Unit))
	if *revert {
		removed := 0
		for _, target := range []string{path, shimTarget(path)} {
			raw, err := os.ReadFile(target)
			if err != nil {
				continue
			}
			for _, match := range promoteMarker().FindAllStringSubmatch(string(raw), -1) {
				ok, err := promote.Revert(target, match[1])
				if err != nil {
					return err
				}
				if ok {
					removed++
					fmt.Printf("Removed the %s shim from %s.\n", match[1], filepath.ToSlash(target))
				}
			}
		}
		// A proxy file that held nothing but its header is not part of the original: leaving it behind makes the
		// revert visibly incomplete.
		// Java proxies are one file per class, named after it, so a revert looks for them beside the unit.
		if ext := strings.ToLower(filepath.Ext(path)); ext == ".java" || ext == ".kt" || ext == ".cs" {
			matches, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*Promoted"+ext))
			for _, file := range matches {
				raw, err := os.ReadFile(file)
				if err != nil {
					continue
				}
				for _, m := range javaPromoteMarker().FindAllStringSubmatch(string(raw), -1) {
					ok, err := promote.RevertJava(file, m[1])
					if err != nil {
						return err
					}
					if ok {
						removed++
						fmt.Printf("Removed the %s shim from %s.\n", m[1], filepath.ToSlash(file))
						if raw, err := os.ReadFile(file); err == nil && strings.TrimSpace(string(raw)) == "" {
							_ = os.Remove(file)
							fmt.Printf("Removed %s: it held only the proxy.\n", filepath.ToSlash(file))
						}
					}
				}
			}
		}
		if target := shimTarget(path); target != path {
			if raw, err := os.ReadFile(target); err == nil && strings.TrimSpace(string(raw)) == "<?php" {
				_ = os.Remove(target)
				fmt.Printf("Removed %s: it held only the proxy.\n", filepath.ToSlash(target))
			}
		}
		if removed == 0 {
			fmt.Printf("%s has no shim: nothing to remove.\n", filepath.ToSlash(path))
		}
		return nil
	}
	// Only Ruby lets a class be reopened. Writing the Ruby block into a PHP file (which is what this command did
	// before the guard) produced a file that no longer parses, reported as success — `class Timer` twice is fatal in
	// PHP. PHP, Java, Kotlin and C# get a generated proxy instead, each in a file of its own.
	if err := promoteSupported(path, m.Unit); err != nil {
		return err
	}
	file, err := ts.Parse(path)
	if err != nil {
		return err
	}
	byOwner := map[string][]promote.Method{}
	for _, p := range file.Promotable {
		params := make([]promote.Param, len(p.Params))
		for i, want := range p.Params {
			params[i] = promote.Param{Name: want.Name, Type: want.Type}
		}
		byOwner[p.Owner] = append(byOwner[p.Owner], promote.Method{Name: p.Name, Params: params, Returns: p.Returns})
	}
	if len(byOwner) == 0 {
		// Say which of the two reasons it is: a method that reads state cannot be promoted, and a module's method
		// cannot be reached at all. "No class has a state-free instance method" reads as the first even when it is
		// the second, and the numbers are right there in the parse.
		switch {
		case file.InstanceMethods == 0:
			// A Kotlin `object` lands here too: its members are already callable as `Owner.name(...)`, so the sentence
			// says so instead of leaving the reader to wonder why nothing was found.
			return fmt.Errorf("nothing to promote in %s: it declares no instance methods (a Kotlin object's members "+
				"are already callable as Owner.name(...), and a module's cannot be reached at all)", m.Unit)
		case file.InstanceFree == 0:
			return fmt.Errorf("nothing to promote in %s: all %d instance method(s) read state, and a shim that "+
				"skips the constructor would answer differently wherever that state mattered", m.Unit, file.InstanceMethods)
		case file.InstancePromotable == 0:
			// Two shapes land here and the parse cannot tell them apart from counts alone: a module (never
			// instantiable) and a class whose constructors all want arguments. Naming both beats naming the wrong one.
			return fmt.Errorf("nothing to promote in %s: %d instance method(s) touch no state, but their type cannot "+
				"be built without arguments — a module cannot be instantiated, and a class whose constructors take "+
				"parameters or are private needs values, or access, a proxy cannot invent, and an abstract type cannot be "+
				"instantiated at all", m.Unit, file.InstanceFree)
		}
		return fmt.Errorf("nothing to promote in %s: no class has a state-free instance method", m.Unit)
	}
	owners := make([]string, 0, len(byOwner))
	for owner := range byOwner {
		owners = append(owners, owner)
	}
	sort.Strings(owners)
	for _, owner := range owners {
		methods := byOwner[owner]
		sort.Slice(methods, func(i, j int) bool { return methods[i].Name < methods[j].Name })
		names := make([]string, len(methods))
		for i, m := range methods {
			names[i] = m.Name
		}
		var added bool
		var err error
		target := shimTarget(path)
		switch {
		case strings.EqualFold(filepath.Ext(target), ".php"):
			added, err = promote.InsertPHP(target, owner, methods, filepath.Base(path))
		case strings.EqualFold(filepath.Ext(path), ".cs"):
			target = filepath.Join(filepath.Dir(path), owner+"Promoted.cs")
			added, err = promote.InsertCSharp(target, owner, methods)
		case strings.EqualFold(filepath.Ext(path), ".kt"):
			target = filepath.Join(filepath.Dir(path), owner+"Promoted.kt")
			added, err = promote.InsertKotlin(target, owner, methods)
		case strings.EqualFold(filepath.Ext(path), ".java"):
			// One file per class: Java requires the public class to match the file name.
			target = filepath.Join(filepath.Dir(path), owner+"Promoted.java")
			added, err = promote.InsertJava(target, owner, methods)
		default:
			added, err = promote.Insert(target, owner, names)
		}
		if err != nil {
			return err
		}
		if !added {
			fmt.Printf("%s already has a shim in %s.\n", owner, filepath.ToSlash(target))
			continue
		}
		switch strings.ToLower(filepath.Ext(target)) {
		case ".php", ".java", ".kt", ".cs":
			fmt.Printf("%sPromoted::%s now reaches the instance method through a proxy class (%s).\n",
				owner, strings.Join(names, ", "), filepath.ToSlash(target))
			continue
		}
		fmt.Printf("%s.%s now takes an instance through allocate (promoted).\n", owner, strings.Join(names, ", "))
	}
	return nil
}

// promoteSupported refuses a unit whose language has no shim. Five languages have one: Ruby reopens the class in place,
// and PHP, Java, Kotlin and C# get a generated proxy in a file of its own — each checked by that language's compiler.
func promoteSupported(path, unit string) error {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".rb", ".php", ".java", ".kt", ".cs":
		return nil
	}
	return fmt.Errorf("promote has no shim for %s: Ruby reopens the class, and PHP, Java, Kotlin and C# get a "+
		"generated proxy. Another language needs its own renderer, a recorder that calls the plan's path, and a "+
		"compiler check in smoke", unit)
}

// shimTarget is the file a shim goes into. Ruby reopens the class in place; PHP cannot, so the proxy class lives in
// promoted.php beside the unit and `analyze` finds it as its own file.
func shimTarget(unitPath string) string {
	if strings.EqualFold(filepath.Ext(unitPath), ".php") {
		return filepath.Join(filepath.Dir(unitPath), "promoted.php")
	}
	return unitPath
}

// promoteMarker finds the owners a revert can undo, in the file itself: the shim is already there, and the
// manifest does not record it.
var promoteMarker = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`(?m)^# >>> go-anything promote: (.+)$`) })

// javaPromoteMarker is the same marker with Java's comment prefix.
var javaPromoteMarker = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`(?m)^// >>> go-anything promote: (.+)$`) })

// unitRoot walks up from the crate folder until the unit file resolves, the way every other command finds it.
func unitRoot(crateDir, unit string) (string, error) {
	dir, err := filepath.Abs(crateDir)
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(unit))); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no folder above %s holds %s", crateDir, unit)
		}
		dir = parent
	}
}

// runEnable inserts the block that rebinds the unit's exports to the Go port.
func runEnable(args []string) error {
	fs := newFlagSet("enable")
	var only commaValue
	fs.Var(&only, "only", "switch only these exports; repeatable or comma-separated")
	partial := fs.Bool("partial", false, "switch on only the functions whose recorded cases all match")
	force := fs.Bool("force", false, "switch it on even when recorded cases differ")
	async := fs.Bool("async", false, "await the stdio bridge instead of calling in-process")
	jsonOut := fs.Bool("json", false, "print the result as JSON")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("enable takes at most one crate folder")
	}
	if *partial && *force {
		return usageErrorf("enable: --partial cannot be combined with --force")
	}
	if *partial && len(only) > 0 {
		return usageErrorf("enable: --partial cannot be combined with --only")
	}
	dir := "."
	if fs.NArg() == 1 {
		dir = fs.Arg(0)
	}
	// Switching on replays the recording and edits the original. Hold the
	// recording lock across that work, and recover a fuzz round that was killed.
	unlockRecording, err := restore.TakeRecovered(dir)
	if err != nil {
		return err
	}
	defer unlockRecording()
	m, err := readManifest(dir)
	if err != nil {
		return err
	}
	names := []string(only)
	mode := switched.Sync
	if *async {
		mode = switched.Async
	}
	// Select what to switch on and establish the evidence gate before the
	// original source is touched. --force skips the diff and records that it did.
	selected := m.Names()
	var skipped, notes []string
	var lastDiff *audit.Count
	if *partial || (len(names) > 0 && !*force) {
		out, err := diff.Run(diff.Options{CrateDir: dir, Tolerance: 1e-9, Shown: 0, Functions: m.Names()})
		if err != nil {
			return err
		}
		if err := enableGuardCases(dir, out, *force, &notes); err != nil {
			return err
		}
		if *partial {
			selected, skipped, err = switched.SelectMatching(m.Crate, m.Names(), switched.MatchOutcome{Cases: out.Cases, Matched: out.Matched, Fixed: len(out.Fixed), Missing: out.Missing, PerFn: out.PerFn, MatchedByFn: out.MatchedByFn}, nil)
		} else {
			selected, skipped, err = switched.SelectMatching(m.Crate, m.Names(), switched.MatchOutcome{Cases: out.Cases, Matched: out.Matched, Fixed: len(out.Fixed), Missing: out.Missing, PerFn: out.PerFn, MatchedByFn: out.MatchedByFn}, names)
		}
		if err != nil {
			return err
		}
		lastDiff = &audit.Count{Matched: out.Matched, Total: out.Cases}
	} else if len(names) > 0 {
		selected, skipped, err = switched.SelectOnly(m.Crate, m.Names(), names)
		if err != nil {
			return err
		}
		notes = append(notes, "forced: the recorded cases were not diffed first")
	} else if *force {
		notes = append(notes, "forced: the recorded cases were not diffed first")
	} else {
		out, err := diff.Run(diff.Options{CrateDir: dir, Tolerance: 1e-9, Shown: 0, Functions: m.Names()})
		if err != nil {
			return err
		}
		if !switched.AllMatching(m.Names(), switched.MatchOutcome{Cases: out.Cases, Matched: out.Matched, Fixed: len(out.Fixed), Missing: out.Missing, PerFn: out.PerFn, MatchedByFn: out.MatchedByFn}) {
			return fmt.Errorf("%d/%d recorded cases match; switch it on once they all do (`golang-anything diff %s` shows them), or pass --partial / --only / --force",
				out.Matched, out.Cases, dir)
		}
		if err := enableGuardCases(dir, out, *force, &notes); err != nil {
			return err
		}
		lastDiff = &audit.Count{Matched: out.Matched, Total: out.Cases}
	}
	owned := make([]switched.Owned, 0, len(m.Exports))
	for _, e := range m.Exports {
		if e.Blocked != "" {
			continue
		}
		owned = append(owned, switched.Owned{Name: e.Name, Owner: e.Receiver})
	}
	alreadyOn, _ := switched.IsOn(dir, m.Unit, m.Crate)
	enableOnly := []string(nil)
	if *partial || len(names) > 0 {
		enableOnly = selected
	}
	path, err := switched.Enable(switched.Options{
		CrateDir: dir, Unit: m.Unit, Crate: m.Crate, Exports: m.Names(), Mode: mode, Only: enableOnly,
		Owners: owned, Returns: m.Returns(), Params: m.Params(),
	})
	if err != nil {
		return err
	}
	on, err := switched.IsOn(dir, m.Unit, m.Crate)
	if err != nil {
		return err
	}
	if !on {
		return fmt.Errorf("the block did not land in %s", path)
	}
	selection := ""
	if *partial {
		selection = "partial"
	} else if len(names) > 0 {
		selection = "only"
	}
	if *jsonOut {
		raw, err := json.MarshalIndent(map[string]any{
			"unit": filepath.ToSlash(m.Unit), "mode": fmt.Sprint(mode), "path": path, "enabled": true,
			"functions": selected, "skipped": skipped, "notes": notes,
		}, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
	} else {
		for _, note := range notes {
			fmt.Printf("note: %s\n", note)
		}
		for _, skip := range skipped {
			fmt.Printf("- %s\n", skip)
		}
		fmt.Printf("%s now calls the Go port (%s mode).\n", filepath.ToSlash(m.Unit), mode)
		fmt.Printf("  %s\n", path)
		fmt.Println("`golang-anything disable` puts the file back byte for byte.")
	}
	// The audit entry records the switch in upstream's change format. Enabling a unit that was
	// already on writes nothing, so it carries no files; the functions stay, as upstream records them.
	functions := selected
	files := []string{path}
	if alreadyOn {
		files = nil
	}
	audit.Switched(dir, "enable", audit.SwitchOutcome{
		On:        true,
		Files:     files,
		Functions: functions,
		LastDiff:  lastDiff,
	}, selection, *force, notes)
	return nil
}

// runDisable removes the block and says whether there was one.
func runDisable(args []string) error {
	fs := newFlagSet("disable")
	jsonOut := fs.Bool("json", false, "print the result as JSON")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("disable takes at most one crate folder")
	}
	dir := "."
	if fs.NArg() == 1 {
		dir = fs.Arg(0)
	}
	m, err := readManifest(dir)
	if err != nil {
		return err
	}
	path, removed, err := switched.Disable(dir, m.Unit, m.Crate)
	if err != nil {
		return err
	}
	if *jsonOut {
		raw, err := json.MarshalIndent(map[string]any{"unit": filepath.ToSlash(m.Unit), "removed": removed, "path": path}, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
	} else if !removed {
		fmt.Printf("%s was not switched on: nothing to remove.\n", filepath.ToSlash(m.Unit))
	} else {
		fmt.Printf("Removed the block from %s.\n", path)
	}
	// Upstream records a disable even when the unit was not on: "nothing changed" is itself
	// the information the log keeps. The Go port's disable does not expose the functions it
	// put back, so that list stays empty; the file it changed is recorded.
	var files []string
	if removed {
		files = []string{path}
	}
	audit.Switched(dir, "disable", audit.SwitchOutcome{On: false, Files: files}, "", false, nil)
	return nil
}

// runShadow writes the shadow module, or summarizes what it has seen.
func runShadow(args []string, reportOnly bool) error {
	fs := newFlagSet("shadow")
	out := fs.String("out", "", "write the shadow to this path instead of the driver's default")
	shortOut := fs.String("o", "", "alias for --out")
	sample := fs.Float64("sample", 0, "compare this share of calls (above 0 and at most 1; default every call)")
	until := fs.String("until", "", "compare until the end of this UTC day (YYYY-MM-DD)")
	var sideEffects commaValue
	fs.Var(&sideEffects, "side-effects", "export or class with side effects, run original alone; repeatable or comma-separated")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return usageErrorf("shadow takes at most one crate folder")
	}
	dir := "."
	if fs.NArg() == 1 {
		dir = fs.Arg(0)
	}
	if reportOnly {
		rep, err := shadow.ReadReport(dir)
		if err != nil {
			return err
		}
		fmt.Print(rep.Markdown())
		if rep.Lines > 0 {
			return fmt.Errorf("shadow: %d mismatch(es) recorded", rep.Lines)
		}
		return nil
	}
	m, err := readManifest(dir)
	if err != nil {
		return err
	}
	effects := []string(sideEffects)
	outPath := *out
	if outPath == "" {
		outPath = *shortOut
	}
	params := make(map[string][]string, len(m.Exports))
	for _, e := range m.Exports {
		params[e.Name] = e.Params
	}
	path, err := shadow.Run(shadow.Options{
		CrateDir: dir, Unit: m.Unit, Exports: m.Names(), Out: outPath,
		Sample: *sample, Until: *until, SideEffects: effects, Params: params,
	})
	if err != nil {
		return err
	}
	fmt.Printf("Wrote %s for %d export(s).\n", path, len(m.Names()))
	fmt.Println("Require it where you require the original: it answers the original's value and logs differences.")
	fmt.Println("`golang-anything shadow-report` summarizes shadow.jsonl.")
	return nil
}

// runFuzz looks for the difference the recording missed.
func runFuzz(args []string) error {
	fs := newFlagSet("fuzz")
	count := fs.Int("count", 200, "fresh calls per function (Go spelling; upstream spells it --cases)")
	cases := fs.Int("cases", 200, "fresh cases per function (and scenarios per class) in each round")
	seed := fs.Int64("seed", 0, "seed to replay a run; random when left out")
	var budget time.Duration
	fs.Var(fuzzTimeValue{&budget}, "time", "keep starting rounds until this much time has passed (seconds; 0 runs one round)")
	jsonOut := fs.Bool("json", false, "print the result as JSON")
	var keep optionalKeep
	fs.Var(&keep, "keep", "append mismatching cases to cases.jsonl (--keep) or every fresh case (--keep=all)")
	tolerance := fs.Float64("tolerance", 1e-9, "numbers match within this relative tolerance")
	resolveFrom := fs.String("resolve-from", "", "resolve npm packages the original imports from this folder's node_modules")
	sandbox := fs.Bool("sandbox", false, "run the original without network or repository writes")
	generator := fs.String("generator", "", "external command printing JSONL fuzz calls on stdout (gets GOLANG_ANYTHING_SEED and GOLANG_ANYTHING_CASES)")
	exploreStates := fs.Int("explore-states", 100, "states to explore per class in every round")
	exploreDepth := fs.Int("explore-depth", 8, "longest call sequence state exploration follows")
	journal := fs.String("journal", "", "replay calls from a shadow module's JSONL journal instead of generating inputs (no --generator, --seed or --time)")
	var nodeArgs multiValue
	fs.Var(&nodeArgs, "node-arg", "extra argument for node; repeatable")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	visited := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
	if visited["cases"] {
		*count = *cases
	}
	if *count < 0 || *cases < 0 {
		return usageErrorf("fuzz: --cases must be 0 or more")
	}
	if *count == 0 && (visited["cases"] || visited["count"]) {
		return usageErrorf("fuzz: `--cases` must be at least 1")
	}
	if *exploreStates < 0 || *exploreDepth < 0 {
		return usageErrorf("fuzz: --explore-states and --explore-depth must be 0 or more")
	}
	if fs.NArg() > 1 {
		return usageErrorf("fuzz takes at most one crate folder: `fuzz -count 40 <crate>` (got %d argument(s): %s)", fs.NArg(), strings.Join(fs.Args(), " "))
	}
	if *journal != "" && (*generator != "" || *seed != 0 || visited["time"]) {
		return usageErrorf("`--journal` replays the calls a shadow journaled: it takes no `--generator`, `--seed` or `--time`")
	}
	crateDir := "."
	if fs.NArg() == 1 {
		crateDir = fs.Arg(0)
	}
	generatorWords, err := fuzz.SplitCommandLine(*generator)
	if err != nil {
		return usageErrorf("fuzz: %v", err)
	}
	res, err := fuzz.Run(fuzz.Options{
		CrateDir: crateDir, Count: *count, CountSet: visited["cases"] || visited["count"], Seed: *seed, TimeBudget: budget, Keep: keep.value != "", KeepAll: keep.value == "all",
		Tolerance: *tolerance, Generator: generatorWords, GeneratorCommand: *generator, Journal: *journal,
		ResolveFrom: *resolveFrom, NodeArgs: []string(nodeArgs), Sandbox: *sandbox,
		ExploreStates: *exploreStates, ExploreDepth: *exploreDepth,
	})
	if err != nil {
		return err
	}
	if *jsonOut {
		raw, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		compared := res.Calls - res.Skipped
		if res.Journal != nil {
			if compared > 0 && res.Matched != compared {
				return verdictErrorf("fuzz: %d of %d journaled calls differ (journal %s)", compared-res.Matched, compared, res.Journal.Path)
			}
			return nil
		}
		if compared == 0 && (res.Nondeterministic > 0 || res.Dropped > 0) {
			return fuzzNoComparisonError(res)
		}
		if compared > 0 && res.Matched != compared {
			return verdictErrorf("fuzz: %d fresh calls differ", compared-res.Matched)
		}
		return nil
	}
	// A call the original declined is neither a match nor a difference: it is left out of the count, and
	// said out loud, because "61 of 80" reads like nineteen regressions when nineteen calls were skipped.
	compared := res.Calls - res.Skipped
	if res.Journal != nil {
		for _, line := range fuzz.JournalLines(res) {
			fmt.Println(line)
		}
	} else if compared == 0 && res.Nondeterministic == 0 && res.Dropped == 0 {
		rounds := fmt.Sprintf("%d rounds", res.Rounds)
		if res.Rounds == 1 {
			rounds = "1 round"
		}
		fmt.Printf("No fresh cases (%s): every case it generated is already in the recording. Try a larger --cases or another --seed.\n", rounds)
	} else if res.Rounds > 1 {
		fmt.Printf("%d/%d fresh calls match (seed %d, %d rounds).\n", res.Matched, compared, res.Seed, res.Rounds)
	} else {
		fmt.Printf("%d/%d fresh calls match (seed %d).\n", res.Matched, compared, res.Seed)
	}
	if res.Skipped > 0 {
		fmt.Printf("%d call(s) skipped: the original would not answer them within the limits.\n", res.Skipped)
	}
	if res.Journal == nil {
		if res.Nondeterministic > 0 {
			fmt.Printf("%d call(s) answered differently by the original on two runs: not compared, not kept.\n", res.Nondeterministic)
		}
		if res.Dropped > 0 {
			fmt.Printf("%d call(s) dropped: the original did not record them on its first observation.\n", res.Dropped)
		}
	}
	if res.Journal == nil && compared == 0 && (res.Nondeterministic > 0 || res.Dropped > 0) {
		return fuzzNoComparisonError(res)
	}
	if len(res.Mismatch) > 0 {
		fmt.Println()
		for _, m := range res.Mismatch {
			args, _ := json.Marshal(m.Args)
			fmt.Printf("- `%s(%s)`: expected %s, got %s (%s)\n", m.Fn, string(args[1:len(args)-1]),
				m.Expected, m.Got, m.Why)
		}
	}
	if len(res.Untouched) > 0 {
		fmt.Printf("stays in the original: %s\n", strings.Join(res.Untouched, ", "))
	}
	if res.Kept > 0 {
		fmt.Printf("kept %d failing call(s) in cases.jsonl: `diff` and `gate` now check them.\n", res.Kept)
	}
	if compared > 0 && res.Matched != compared {
		if res.Journal != nil {
			return verdictErrorf("fuzz: %d of %d journaled calls differ (journal %s)",
				compared-res.Matched, compared, res.Journal.Path)
		}
		if res.Rounds > 1 {
			return verdictErrorf("fuzz: %d of %d fresh calls differ (replay with --seed %d --time %s)",
				compared-res.Matched, compared, res.Seed, budget)
		}
		return verdictErrorf("fuzz: %d of %d fresh calls differ (replay with --seed %d)",
			compared-res.Matched, compared, res.Seed)
	}
	return nil
}

func fuzzNoComparisonError(res fuzz.Result) error {
	return verdictErrorf("fuzz: no fresh calls were compared: %d answered differently by the original on two runs, %d dropped by the original",
		res.Nondeterministic, res.Dropped)
}

// runRefresh regenerates everything but port.go from the manifest: the stubs a person filled in stay.
func runRefresh(args []string) error {
	fs := newFlagSet("refresh")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("refresh takes at most one crate folder")
	}
	dir := "."
	if fs.NArg() == 1 {
		dir = fs.Arg(0)
	}
	m, err := readManifest(dir)
	if err != nil {
		return err
	}
	unit, err := unitFrom(dir, m.Unit)
	if err != nil {
		return err
	}
	// The port's own file is never rewritten here: it holds the work.
	before := crateStamp(dir)
	files, err := scaffold.Run(scaffold.Options{CrateDir: dir, Unit: unit, Crate: m.Crate, SkipPort: true})
	if err != nil {
		return err
	}
	// Saying whether the bytes changed is the difference between "refresh ran" and "refresh did something": a second run
	// in a row should answer "content unchanged", and that is what makes it safe to put in a loop.
	changed := "content changed"
	if crateStamp(dir) == before {
		changed = "content unchanged"
	}
	fmt.Printf("Regenerated %d file(s) from %s; port.go was left alone; %s.\n", len(files), m.Unit, changed)
	for _, f := range files {
		fmt.Printf("  %s\n", f)
	}
	if _, err := os.Stat(filepath.Join(dir, "index.cjs")); err == nil {
		if err := buildBridge(dir, m); err != nil {
			return err
		}
	}
	return nil
}

// crateStamp hashes every file under dir except port.go, so `refresh` can say whether it changed anything. The files it
// writes are small and the crate is one unit, so a whole-folder hash costs nothing a person would notice.
func crateStamp(dir string) string {
	h := sha256.New()
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || filepath.Base(path) == "port.go" {
			return nil
		}
		if body, err := os.ReadFile(path); err == nil {
			h.Write([]byte(path))
			h.Write(body)
		}
		return nil
	})
	return fmt.Sprintf("%x", h.Sum(nil))
}

// buildBridge rewrites the host wrappers when the crate already had them.
func buildBridge(dir string, m manifest) error {
	files, err := bridge.Run(bridge.Options{CrateDir: dir, Crate: m.Crate, Unit: m.Unit, Exports: m.Names()})
	if err != nil {
		return err
	}
	fmt.Printf("Rewrote %d wrapper file(s).\n", len(files))
	return nil
}

// runReport writes the two files a pull request wants.
func runReport(args []string) error {
	fs := newFlagSet("report")
	out := fs.String("out", "", "output folder; defaults to the crate")
	shortOut := fs.String("o", "", "alias for --out")
	minMS := fs.Int("min-ms", 200, "minimum measured time per function and side")
	skip := fs.Bool("skip-bench", false, "only the case numbers, no timing")
	jsonOut := fs.Bool("json", false, "print the report card as JSON")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("report takes at most one crate folder")
	}
	crateDir := "."
	if fs.NArg() == 1 {
		crateDir = fs.Arg(0)
	}
	outDir := *out
	if outDir == "" {
		outDir = *shortOut
	}
	card, err := report.Run(report.Options{
		CrateDir: crateDir, Out: outDir, MinMS: *minMS, SkipBench: *skip,
	})
	if err != nil {
		return err
	}
	if *jsonOut {
		raw, err := json.MarshalIndent(card, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}
	fmt.Print(card.Text())
	fmt.Printf("Wrote %s and %s\n", card.Markdown, card.SVG)
	return nil
}

// runPackage lays out the installable packages and the workflow that builds the other platforms.
func runPackage(args []string) error {
	fs := newFlagSet("package")
	out := fs.String("out", "", "output folder; defaults to <crate>/package")
	short := fs.String("o", "", "alias for --out")
	name := fs.String("name", "", "package name; defaults to the crate folder")
	version := fs.String("version", "", "package version; defaults to 0.1.0 with a note")
	shape := fs.String("shape", "library", "library, cli or service")
	fallback := fs.String("fallback", "", "library: the module to load where no platform binary fits")
	var bins commaValue
	fs.Var(&bins, "bin", "CLI front door: a command the package installs; repeatable")
	original := fs.String("original", "", "for a CLI: the npm package to fall back to, as name@version")
	dryRun := fs.Bool("dry-run", false, "list files that would be written without touching disk")
	jsonOut := fs.Bool("json", false, "print the package outcome as JSON")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return usageErrorf("package takes at most one crate folder")
	}
	crateDir := "."
	if fs.NArg() == 1 {
		crateDir = fs.Arg(0)
	}
	outDir := *out
	if outDir == "" {
		outDir = *short
	}
	res, err := pkg.Run(pkg.Options{
		CrateDir: crateDir, Out: outDir, Name: *name, Version: *version,
		Shape: *shape, Original: *original, Fallback: *fallback, Bins: []string(bins), DryRun: *dryRun,
	})
	if err != nil {
		return err
	}
	if *jsonOut {
		raw, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}
	verb := "Wrote"
	if res.DryRun {
		verb = "Would write"
	}
	files := "files"
	if len(res.Files) == 1 {
		files = "file"
	}
	fmt.Printf("%s %d %s for %s@%s in %s:\n", verb, len(res.Files), files, res.Name, res.Version, res.Out)
	for _, f := range res.Files {
		fmt.Printf("  %s\n", f)
	}
	for _, n := range res.Notes {
		fmt.Println(n)
	}
	return nil
}

// newAppFlagSet gives each app subcommand its own flag set. Unknown or inapplicable flags are
// returned as errors instead of being accepted by a shared parser and silently ignored.
func newAppFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet("app "+name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// parseAppFlags accepts flags before or after positional arguments for the app subcommands. It is a
// thin wrapper over parseInterspersedFlags so app commands and top-level commands share one parser.
func parseAppFlags(fs *flag.FlagSet, args []string) ([]string, error) {
	if err := parseInterspersedFlags(fs, args); err != nil {
		return nil, err
	}
	return fs.Args(), nil
}

func appFlagWasSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			set = true
		}
	})
	return set
}

// runApp records a whole program, replays a build, captures HTTP, inspects either recording,
// replays dependency traces, or checks client evidence. The subcommands do not share a FlagSet:
// each backend has different options and flags from another mode are errors.
func runApp(args []string) error {
	if len(args) == 0 {
		return usageErrorf("app takes `record`, `replay`, `capture`, `inspect`, `shadow-replay`, `client-check`, `shadow`, `front-door`, `wire`, `lift` or `drift`")
	}
	what := args[0]
	rest := args[1:]
	switch what {
	case "record":
		return runAppRecord(rest)
	case "replay":
		return runAppReplay(rest)
	case "capture":
		return runAppCapture(rest)
	case "inspect":
		return runAppInspect(rest)
	case "shadow-replay":
		return runAppShadowReplay(rest)
	case "client-check":
		return runAppClientCheck(rest)
	case "shadow":
		out, err := app.RunShadowCLI(rest)
		if err != nil {
			return err
		}
		raw, err := out.JSON()
		if err != nil {
			return err
		}
		fmt.Print(string(raw))
		if out.Compared == 0 || len(out.Mismatches) > 0 {
			return fmt.Errorf("app shadow: %d compared, %d mismatches", out.Compared, len(out.Mismatches))
		}
		return nil
	// The upstream CLI spells entry-point takeover as app subcommands. They map onto the
	// top-level front-door implementation so both spellings run the same code.
	case "front-door":
		return runFrontDoorNew("app front-door", rest)
	case "wire":
		return runFrontDoorWire("app wire", rest)
	case "lift":
		return runFrontDoorLift("app lift", rest)
	case "drift":
		return runFrontDoorDrift("app drift", rest)
	default:
		return usageErrorf("app takes `record`, `replay`, `capture`, `inspect`, `shadow-replay`, `client-check`, `shadow`, `front-door`, `wire`, `lift` or `drift`, not %q", what)
	}
}

func runAppRecord(args []string) error {
	fs := newAppFlagSet("record")
	command := fs.String("command", "", "the program to run (Go spelling; upstream passes it after --)")
	prefix := fs.String("args", "", "comma-separated arguments every case gets first")
	inputs := fs.String("inputs", "", "JSONL of extra cases: CLI {\"name\":…, \"argv\":[…], \"stdin\":…} or HTTP {\"method\", \"path\", \"headers\", \"body\", \"flow\"}")
	runs := fs.Int("runs", 2, "how many times to run each case while recording")
	var normalize multiValue
	fs.Var(&normalize, "normalize", "output normalizer: timestamps, uuids, key-order/json or name=regex; repeatable")
	stderrMode := fs.String("stderr", "", "CLI stderr comparison: exact or status-only")
	errorBodies := fs.String("error-bodies", "", "server error body comparison: exact or status-only")
	appName := fs.String("name", "", "the name the app is invoked by in its docs")
	sandbox := fs.Bool("sandbox", false, "run the original without network or repository writes")
	floatTolerance := fs.Float64("float-tolerance", 0, "numbers match within this relative tolerance; 0 removes it")
	allowLargeTolerance := fs.Bool("allow-large-tolerance", false, "allow a float tolerance above 1e-6")
	var floatFiles multiValue
	fs.Var(&floatFiles, "float-file", "raw float file compared within tolerance: PATH=f32le or PATH=f64le; repeatable")
	httpMode := fs.Bool("http", false, "the app is a server: start it and record HTTP cases in http/")
	noHTTP := fs.Bool("no-http", false, "drop a saved server recording and record as a CLI again")
	serverPort := fs.Int("port", 0, "fixed loopback port the server always listens on (implies --http; 0 removes a saved port)")
	var serverArgs, fresh multiValue
	fs.Var(&serverArgs, "arg", "server argument every start gets after its command; repeatable (implies --http)")
	noArgs := fs.Bool("no-args", false, "clear the saved server arguments")
	noArgAlias := fs.Bool("no-arg", false, "alias for --no-args")
	fs.Var(&fresh, "fresh", "repository file or folder snapshotted and copied into a fresh working directory for every CLI case or server start; repeatable")
	noFresh := fs.Bool("no-fresh", false, "clear the saved --fresh paths and remove the saved snapshot")
	pace := fs.Uint64("pace", 0, "milliseconds to wait after each HTTP response before the next request (implies --http; 0 removes it)")
	readyTimeout := fs.Uint64("ready-timeout", 0, "seconds to wait for the server to listen (default 60; implies --http; 0 restores the default)")
	ready := fs.String("ready", "", "HTTP request that says the server is ready, e.g. \"GET /health\" (implies --http)")
	noTraps := fs.Bool("no-traps", false, "leave out the generated HTTP boundary probes")
	jsonOut := fs.Bool("json", false, "print the outcome as JSON")
	timeout := time.Duration(0)
	fs.Var(durationValue{&timeout}, "timeout", "how long one run may take (seconds or duration; 0 uses config, then 30s)")
	var effectKinds, effectEnv, effectResponses, dumped multiValue
	fs.Var(&effectKinds, "effects", "record outbound effects: http, smtp or smtp-raw (comma-separated or repeated)")
	fs.Var(&effectEnv, "effect-env", "point an app setting at a sink: VAR=http-url, VAR=smtp-host, VAR=smtp-port or VAR=smtp-url")
	fs.Var(&effectResponses, "effect-response", "canned HTTP sink response: METHOD /path=STATUS [BODY|@FILE]")
	dbReset := fs.String("db-reset", "", "shell command run before each case to reset the database")
	dbDump := fs.String("db-dump", "", "shell command whose output records the database state after each case")
	fs.Var(&dumped, "dumped", "SQLite file compared by its --db-dump content instead of its bytes; repeatable")
	noDumped := fs.Bool("no-dumped", false, "clear the saved --dumped files")
	pre, workload := splitWorkload(args)
	pos, err := parseAppFlags(fs, pre)
	if err != nil {
		return fmt.Errorf("app record: %w", err)
	}
	if len(pos) > 1 {
		return fmt.Errorf("app record takes at most one repository root")
	}
	appVisited := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { appVisited[f.Name] = true })
	if appVisited["float-tolerance"] {
		if _, err := tolpkg.CheckBounded(*floatTolerance, *allowLargeTolerance); err != nil {
			return err
		}
	}
	if len(workload) > 0 {
		if *command != "" || *prefix != "" {
			return usageErrorf("app record: pass the program after -- or with --command/--args, not both")
		}
		*command = workload[0]
		if len(workload) > 1 {
			*prefix = strings.Join(workload[1:], "\x00")
		}
	}
	if *stderrMode != "" && *stderrMode != "exact" && *stderrMode != "status-only" {
		return usageErrorf("app record: --stderr must be exact or status-only, not %q", *stderrMode)
	}
	if *errorBodies != "" && *errorBodies != "exact" && *errorBodies != "status-only" {
		return usageErrorf("app record: --error-bodies must be exact or status-only, not %q", *errorBodies)
	}
	if len(serverArgs) > 0 && (*noArgs || *noArgAlias) {
		return usageErrorf("app record: --arg and --no-args cannot be combined")
	}
	if *httpMode && *noHTTP {
		return usageErrorf("app record: --http and --no-http cannot be combined")
	}
	repo := "."
	if len(pos) == 1 {
		repo = pos[0]
	}
	if appFlagWasSet(fs, "timeout") && timeout == 0 {
		return fmt.Errorf("app record: --timeout must be at least 1 second")
	}
	if *noDumped && len(dumped) > 0 {
		return fmt.Errorf("app record: --dumped and --no-dumped cannot be used together")
	}
	var resetArg, dumpArg *string
	if appFlagWasSet(fs, "db-reset") {
		resetArg = dbReset
	}
	if appFlagWasSet(fs, "db-dump") {
		dumpArg = dbDump
	}
	effectConfig, err := effects.FromArgsWithResponses([]string(effectKinds), []string(effectEnv), []string(effectResponses), repo, resetArg, dumpArg)
	if err != nil {
		return fmt.Errorf("app record: %w", err)
	}
	effectConfig, err = effects.WithDumped(effectConfig, []string(dumped), *noDumped || len(dumped) > 0)
	if err != nil {
		return fmt.Errorf("app record: %w", err)
	}
	var argv []string
	if *prefix != "" {
		if strings.Contains(*prefix, "\x00") {
			argv = strings.Split(*prefix, "\x00")
		} else {
			argv = strings.Split(*prefix, ",")
		}
	}
	if appFlagWasSet(fs, "fresh") && *noFresh {
		return usageErrorf("app record: --fresh and --no-fresh cannot be used together")
	}
	serverFlagsSet := false
	for _, name := range []string{"http", "no-http", "port", "arg", "no-args", "no-arg", "pace", "ready-timeout", "ready", "no-traps"} {
		if appFlagWasSet(fs, name) {
			serverFlagsSet = true
			break
		}
	}
	freshFlagsSet := appFlagWasSet(fs, "fresh") || *noFresh
	// --fresh alone is a CLI recording's snapshot, as upstream. A saved HTTP
	// recording keeps server mode; an HTTP-only flag makes it a server too.
	if freshFlagsSet && !serverFlagsSet {
		if saved, loadErr := app.LoadConfig(repo); loadErr == nil && saved != nil && len(saved.HTTP) > 0 {
			serverFlagsSet = true
		}
	}
	var httpFlags *app.HTTPRecordFlags
	if serverFlagsSet {
		httpFlags = &app.HTTPRecordFlags{
			HTTP: *httpMode, NoHTTP: *noHTTP, Args: []string(serverArgs),
			NoArgs: *noArgs || *noArgAlias, Fresh: []string(fresh), NoFresh: *noFresh,
			NoTraps: *noTraps,
		}
		if appFlagWasSet(fs, "port") {
			httpFlags.Port = serverPort
		}
		if appFlagWasSet(fs, "pace") {
			httpFlags.PaceMS = pace
		}
		if appFlagWasSet(fs, "ready-timeout") {
			httpFlags.ReadySecs = readyTimeout
		}
		if appFlagWasSet(fs, "ready") {
			httpFlags.Ready = ready
		}
	}
	var floatPtr *float64
	if appVisited["float-tolerance"] {
		value := *floatTolerance
		floatPtr = &value
	}
	var cliFresh []string
	if appFlagWasSet(fs, "fresh") {
		cliFresh = append([]string{}, fresh...)
	}
	res, err := app.Record(app.Options{
		Repo: repo, Command: *command, Args: argv, Inputs: *inputs,
		Runs: *runs, Timeout: timeout, Effects: effectConfig, HTTP: httpFlags,
		Name: *appName, Normalize: []string(normalize), Stderr: *stderrMode, ErrorBodies: *errorBodies,
		FloatTolerance: floatPtr, FloatFiles: []string(floatFiles), Sandbox: *sandbox,
		Fresh: cliFresh, NoFresh: *noFresh && httpFlags == nil,
	})
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSONResult(res)
	}
	fmt.Print(res.Markdown())
	fmt.Printf("Wrote %d case(s) to %s\n", res.Cases, res.Dir)
	if len(res.DuplicateInputs) > 0 {
		fmt.Printf("Duplicate inputs (the same arguments, stdin, environment and files as the case in parentheses; not recorded again): %s\n", strings.Join(res.DuplicateInputs, ", "))
	}
	if res.SameFailure != "" {
		fmt.Printf("Warning: every case failed with the same exit code and the same error, which ends `%s`: the original may never have run. Check the command (a missing module, a wrong path) before porting against this recording.\n", res.SameFailure)
	}
	return nil
}

func isHTTPReplayRepo(repo string) bool {
	raw, err := os.ReadFile(app.ConfigPath(repo))
	if err != nil {
		return false
	}
	var cfg map[string]json.RawMessage
	if json.Unmarshal(raw, &cfg) != nil {
		return false
	}
	_, ok := cfg["http"]
	return ok
}

// isLibraryReplayRepo reports whether app replay should use the library unit
// bindings: the repository has a library front door and no CLI/HTTP recording
// configuration. A config keeps the existing whole-app replay path.
func isLibraryReplayRepo(repo string) bool {
	if cfg, err := app.LoadConfig(repo); err != nil || cfg != nil {
		return false
	}
	state, err := frontdoor.LoadState(repo)
	return err == nil && state.Kind == frontdoor.AppLibrary
}

func runAppReplay(args []string) error {
	fs := newAppFlagSet("replay")
	command := fs.String("command", "", "the program to run")
	build := fs.String("build", "", "HTTP replay build command")
	prefix := fs.String("args", "", "comma-separated arguments every case gets first")
	timeout := time.Duration(0)
	fs.Var(durationValue{&timeout}, "timeout", "how long one run may take (seconds or duration; 0 uses config, then 30s)")
	jsonOut := fs.Bool("json", false, "print the outcome as JSON")
	port := fs.Int("port", 0, "HTTP replay: fixed loopback port the build listens on; 0 picks a free port")
	caseName := fs.String("case", "", "replay only this recorded case (CLI case name, or capture file name without .toml)")
	redact := fs.Bool("redact", false, "write the report and return failures as shapes only, with case names hashed and no outputs, arguments or request paths")
	pos, err := parseAppFlags(fs, args)
	if err != nil {
		return fmt.Errorf("app replay: %w", err)
	}
	if len(pos) > 1 {
		return fmt.Errorf("app replay takes at most one repository root")
	}
	repo := "."
	if len(pos) == 1 {
		repo = pos[0]
	}
	if *command != "" && *build != "" {
		return fmt.Errorf("app replay accepts --command or --build, not both")
	}
	_ = redact
	if *port < 0 || *port > 65535 {
		return fmt.Errorf("app replay: --port must be between 1 and 65535 (0 picks a free port)")
	}
	if isLibraryReplayRepo(repo) {
		if appFlagWasSet(fs, "timeout") && timeout < time.Second {
			return fmt.Errorf("app replay: --timeout must be at least 1 second")
		}
		state, err := frontdoor.LoadState(repo)
		if err != nil {
			return err
		}
		name := state.Name
		refusal := fmt.Sprintf("%s is a library: its cases replay through each unit's bindings, so", name)
		for _, flagName := range []string{"build", "command"} {
			if appFlagWasSet(fs, flagName) {
				return fmt.Errorf("%s --%s does not apply", refusal, flagName)
			}
		}
		if appFlagWasSet(fs, "timeout") {
			return fmt.Errorf("%s --timeout does not apply", refusal)
		}
		if appFlagWasSet(fs, "port") {
			return fmt.Errorf("%s --port does not apply", refusal)
		}
		if appFlagWasSet(fs, "args") || *prefix != "" {
			return fmt.Errorf("app replay: --args applies to recorded CLI cases, not library units")
		}
		res, err := frontdoor.ReplayLibrary(repo, frontdoor.LibraryReplayOptions{Unit: *caseName, Redact: *redact})
		if err != nil {
			return err
		}
		if *jsonOut {
			if err := printJSONResult(res); err != nil {
				return err
			}
		} else {
			fmt.Print(res.Markdown())
		}
		if len(res.Failures) > 0 {
			return fmt.Errorf("app replay: %d failed of %d cases", len(res.Failures), res.Total)
		}
		return nil
	}
	if isHTTPReplayRepo(repo) {
		if *prefix != "" {
			return fmt.Errorf("app replay: --args applies to recorded CLI cases, not HTTP captures")
		}
		b := *build
		if b == "" {
			b = *command
		}
		res, err := app.ReplayHTTP(repo, app.HTTPReplayOptions{
			Build: b, Timeout: timeout, Port: uint16(*port), Case: *caseName, Redact: *redact,
		})
		if err != nil {
			return err
		}
		if *jsonOut {
			return printJSONResult(res)
		}
		fmt.Print(res.Markdown())
		if len(res.Failed) > 0 {
			return fmt.Errorf("app replay: %d of %d cases differ", len(res.Failed), res.Cases)
		}
		return nil
	}
	if *build != "" {
		return fmt.Errorf("app replay: --build applies to recorded HTTP server cases; pass --command for CLI cases")
	}
	if *port != 0 {
		return fmt.Errorf("app replay: --port applies only to recorded HTTP server cases")
	}
	var argv []string
	if *prefix != "" {
		argv = strings.Split(*prefix, ",")
	}
	res, err := app.Replay(app.Options{
		Repo: repo, Command: *command, Args: argv, Timeout: timeout, Case: *caseName, Redact: *redact,
	})
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSONResult(res)
	}
	fmt.Print(res.Markdown())
	if len(res.Failed) > 0 {
		return fmt.Errorf("app replay: %d of %d cases differ", len(res.Failed), res.Cases)
	}
	return nil
}

// errIncompleteCapture marks a capture that ran but had exchanges which were not saved or
// answered. The printed outcome already says which ones, so main only needs the failed status.
var errIncompleteCapture = errors.New("capture incomplete")

func runAppCapture(args []string) error {
	fs := newAppFlagSet("capture")
	upstream := fs.String("upstream", "", "loopback upstream address with a nonzero port, e.g. 127.0.0.1:3000")
	outDir := fs.String("out", "", "new capture directory (must not exist)")
	listen := fs.Int("listen", 0, "IPv4 loopback port to listen on; 0 picks an ephemeral port")
	requests := fs.Int("requests", 0, "stop after this many well-formed requests; 0 runs until interrupted")
	timeout := time.Duration(0)
	fs.Var(durationValue{&timeout}, "timeout", "bound per read phase and the upstream exchange (seconds or duration; 0 uses 30s)")
	saveCases := fs.Bool("save-cases", false, "write plaintext replay fixtures for exchanges that pass the skip rules")
	traps := fs.Bool("traps", false, "after live requests, also record generated bounded boundary probes (requires --save-cases)")
	jsonOut := fs.Bool("json", false, "print the outcome as JSON")
	// Legacy CLI recording options, kept as an explicit split rather than an alias of HTTP capture.
	command := fs.String("command", "", "legacy CLI record mode: the program to run")
	prefix := fs.String("args", "", "legacy CLI record mode: comma-separated arguments every case gets first")
	inputs := fs.String("inputs", "", "legacy CLI record mode: JSONL of extra cases")
	runs := fs.Int("runs", 2, "legacy CLI record mode: how many times to run each case")
	pos, err := parseAppFlags(fs, args)
	if err != nil {
		return fmt.Errorf("app capture: %w", err)
	}

	legacy := len(pos) > 0 || appFlagWasSet(fs, "command") || appFlagWasSet(fs, "args") ||
		appFlagWasSet(fs, "inputs") || appFlagWasSet(fs, "runs")
	if legacy {
		for _, name := range []string{"upstream", "out", "listen", "requests", "save-cases", "traps"} {
			if appFlagWasSet(fs, name) {
				return fmt.Errorf("app capture: --%s belongs to HTTP capture mode and cannot be combined with legacy repo/--command recording", name)
			}
		}
		if len(pos) != 1 {
			return fmt.Errorf("app capture in legacy CLI record mode takes one repository root")
		}
		if *command == "" {
			return fmt.Errorf("app capture in legacy CLI record mode needs --command")
		}
		var argv []string
		if *prefix != "" {
			argv = strings.Split(*prefix, ",")
		}
		res, err := app.Record(app.Options{
			Repo: pos[0], Command: *command, Args: argv, Inputs: *inputs,
			Runs: *runs, Timeout: timeout,
		})
		if err != nil {
			return err
		}
		if *jsonOut {
			return printJSONResult(res)
		}
		fmt.Print(res.Markdown())
		fmt.Printf("Wrote %d case(s) to %s\n", res.Cases, res.Dir)
		return nil
	}

	for _, name := range []string{"command", "args", "inputs", "runs"} {
		if appFlagWasSet(fs, name) {
			return fmt.Errorf("app capture: --%s is a legacy CLI record option; HTTP capture mode takes no positional arguments", name)
		}
	}
	if len(pos) != 0 {
		return fmt.Errorf("app capture HTTP mode takes no positional arguments; legacy CLI recording is `app capture <repo> --command CMD`")
	}
	if appFlagWasSet(fs, "requests") && *requests == 0 {
		return fmt.Errorf("app capture: --requests must be at least 1")
	}
	if appFlagWasSet(fs, "timeout") && timeout == 0 {
		return fmt.Errorf("app capture: --timeout must be at least 1 second")
	}
	if *traps && !*saveCases {
		return fmt.Errorf("app capture: --traps records probe fixtures and needs --save-cases")
	}
	opts := app.CaptureOptions{
		Upstream: *upstream, Out: *outDir, Listen: *listen, Requests: *requests,
		Timeout: timeout, SaveCases: *saveCases, Traps: *traps,
	}
	outcome, err := app.Capture(opts, func(ev app.CaptureEvent) {
		if ev.Listening != "" {
			fmt.Fprintf(os.Stderr, "Capturing on http://%s\n", ev.Listening)
			if *saveCases {
				fmt.Fprintln(os.Stderr, "Saving plaintext cases. Use synthetic data only. Review before sharing or replaying.")
			}
		}
		if ev.Recorded != nil && !*jsonOut {
			status := "upstream error"
			if ev.Recorded.Status != nil {
				status = strconv.Itoa(*ev.Recorded.Status)
			}
			fmt.Printf("#%d %s %s (%d ms, %s)\n", ev.Recorded.Index, ev.Recorded.Method, status,
				ev.Recorded.ElapsedMS, ev.Recorded.Result)
		}
	})
	if err != nil {
		return fmt.Errorf("app capture: %w", err)
	}
	if *jsonOut {
		if err := printJSONResult(outcome); err != nil {
			return err
		}
	} else {
		fmt.Printf("%d/%d responses, %d saved, %d skipped, %d upstream errors\n",
			outcome.Responses, outcome.Requests, outcome.Saved, outcome.Skipped, outcome.UpstreamErrors)
		if *traps {
			fmt.Printf("%d trap fixture(s) saved, %d dropped, %d unanswered\n",
				outcome.Traps, outcome.TrapsDropped, outcome.TrapErrors)
		}
		fmt.Printf("Trace: %s\n", outcome.Trace)
	}
	if outcome.UpstreamErrors > 0 || outcome.Skipped > 0 {
		return fmt.Errorf("%w: %d upstream error(s), %d skipped", errIncompleteCapture,
			outcome.UpstreamErrors, outcome.Skipped)
	}
	return nil
}

func appCaptureStatus(row *app.CaptureExchange) string {
	if row.Status == nil {
		return "-"
	}
	return strconv.Itoa(*row.Status)
}

func printJSONResult(v any) error {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(v); err != nil {
		return err
	}
	_, err := os.Stdout.Write(out.Bytes())
	return err
}

func runAppInspect(args []string) error {
	fs := newAppFlagSet("inspect")
	name := fs.String("name", "", "recorded CLI case name substring")
	exit := fs.Int("exit", -1, "recorded CLI exit code to match")
	method := fs.String("method", "", "capture method category (GET, POST, OTHER, ...)")
	status := fs.Int("status", -1, "capture HTTP status to match")
	minMS := fs.Int64("min-ms", 0, "minimum capture exchange elapsed time in milliseconds")
	limit := fs.Int("limit", app.DefaultCaptureLimit, "maximum capture rows to print (0 shows totals only)")
	showCase := fs.Int("show-case", 0, "1-based capture exchange index whose saved payload to print")
	jsonOut := fs.Bool("json", false, "print the report as JSON")
	pos, err := parseAppFlags(fs, args)
	if err != nil {
		return fmt.Errorf("app inspect: %w", err)
	}
	if len(pos) != 1 {
		return fmt.Errorf("app inspect takes one repository root")
	}
	if appFlagWasSet(fs, "show-case") {
		for _, name := range []string{"method", "status", "min-ms", "limit"} {
			if appFlagWasSet(fs, name) {
				return fmt.Errorf("app inspect: --show-case cannot be combined with --%s", name)
			}
		}
	}
	root := pos[0]
	if _, err := os.Lstat(filepath.Join(root, "trace.jsonl")); err == nil {
		for _, name := range []string{"name", "exit"} {
			if appFlagWasSet(fs, name) {
				return fmt.Errorf("app inspect: --%s filters recorded CLI cases and cannot be used with a capture trace.jsonl root", name)
			}
		}
		if appFlagWasSet(fs, "show-case") && *showCase == 0 {
			return fmt.Errorf("app inspect: no matching saved exchange")
		}
		if appFlagWasSet(fs, "method") && *method == "" {
			return errors.New("unknown method category")
		}
		filter := app.CaptureFilter{Method: *method, MinMS: *minMS, Limit: *limit, ShowCase: *showCase}
		if appFlagWasSet(fs, "status") {
			value := *status
			filter.Status = &value
		}
		report, err := app.InspectCapture(root, filter)
		if err != nil {
			return err
		}
		if *jsonOut {
			return printJSONResult(report)
		}
		return printCaptureReport(report)
	}

	for _, name := range []string{"method", "status", "min-ms", "limit", "show-case"} {
		if appFlagWasSet(fs, name) {
			return fmt.Errorf("app inspect: --%s applies only to a capture root with trace.jsonl; this root uses golang-anything-cases/cases.json", name)
		}
	}
	opts := app.InspectOptions{Name: *name}
	if *exit >= 0 {
		value := *exit
		opts.Exit = &value
	}
	cases, err := app.Inspect(root, opts)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSONResult(cases)
	}
	for _, c := range cases {
		fmt.Printf("%s\texit=%d\tstdout=%d\tstderr=%d\n", c.Name, c.Exit, len(c.Stdout), len(c.Stderr))
	}
	return nil
}

func printCaptureReport(report app.CaptureReport) error {
	fmt.Printf("%d/%d exchanges selected, %d shown\n", report.Selected, report.Total, len(report.Rows))
	if len(report.Statuses) > 0 {
		keys := make([]int, 0, len(report.Statuses))
		for status := range report.Statuses {
			keys = append(keys, status)
		}
		sort.Ints(keys)
		for _, status := range keys {
			fmt.Printf("HTTP %d  %d\n", status, report.Statuses[status])
		}
	}
	if len(report.Outcomes) > 0 {
		keys := make([]string, 0, len(report.Outcomes))
		for outcome := range report.Outcomes {
			keys = append(keys, outcome)
		}
		sort.Strings(keys)
		for _, outcome := range keys {
			fmt.Printf("%s  %d\n", outcome, report.Outcomes[outcome])
		}
	}
	if report.SlowestMS != nil {
		fmt.Printf("Slowest  %d ms\n", *report.SlowestMS)
	}
	for _, row := range report.Rows {
		size := "-"
		if row.ResponseBytes != nil {
			size = strconv.Itoa(*row.ResponseBytes)
		}
		fmt.Printf("#%d %s %s   %d ms   %d / %s bytes   %s\n",
			row.Index, row.Method, appCaptureStatus(&row), row.ElapsedMS, row.RequestBytes, size, row.Result)
	}
	if report.Payload != nil {
		fmt.Println("Saved fixture and response body (plaintext)")
		if err := printJSONResult(report.Payload); err != nil {
			return err
		}
	}
	return nil
}

func runAppShadowReplay(args []string) error {
	report, err := app.RunShadowReplayCLI(args, os.Stdin)
	if err != nil {
		return fmt.Errorf("app shadow-replay: %w", err)
	}
	if err := printJSONResult(report); err != nil {
		return err
	}
	if len(report.Failures) > 0 {
		return fmt.Errorf("app shadow-replay: %d case(s) differ", len(report.Failures))
	}
	return nil
}

func runAppClientCheck(args []string) error {
	fs := newAppFlagSet("client-check")
	local := fs.Bool("local", false, "run the local HTTP transport checks instead of a suite")
	suiteFlag := fs.String("suite", "", "client check suite (positional SUITE is the usual form)")
	original := fs.String("original", "", "original client evidence JSON file")
	candidate := fs.String("candidate", "", "candidate client evidence JSON file")
	pos, err := parseAppFlags(fs, args)
	if err != nil {
		return fmt.Errorf("app client-check: %w", err)
	}
	if *local {
		if len(pos) != 0 || appFlagWasSet(fs, "suite") {
			return fmt.Errorf("app client-check: --local takes no suite argument")
		}
		for _, name := range []string{"original", "candidate"} {
			if appFlagWasSet(fs, name) {
				return fmt.Errorf("app client-check: --%s cannot be used with --local", name)
			}
		}
		raw, err := app.ClientLocalTransport()
		if err != nil {
			return fmt.Errorf("app client-check --local: %w", err)
		}
		fmt.Println(string(raw))
		return nil
	}

	suiteName := ""
	if appFlagWasSet(fs, "suite") {
		if len(pos) != 0 {
			return fmt.Errorf("app client-check: give the suite either positionally or with --suite, not both")
		}
		if *suiteFlag == "" {
			return fmt.Errorf("app client-check: --suite needs a suite name")
		}
		suiteName = *suiteFlag
	} else {
		if len(pos) != 1 {
			return fmt.Errorf("app client-check takes one suite name (or --local)")
		}
		suiteName = pos[0]
	}
	suite, err := app.ParseClientSuite(suiteName)
	if err != nil {
		return err
	}
	raw, passed, err := app.RunClientCheck(suite, *original, *candidate)
	if err != nil {
		return err
	}
	fmt.Println(string(raw))
	if !passed {
		return fmt.Errorf("app client-check %s: evidence differs", suite)
	}
	return nil
}

// runProfile runs a workload under the profiler and prints what it found.
// fuzzTimeValue is fuzz --time's seconds flag. Its message names the range and the offending
// value, as upstream does, while still accepting a Go duration such as 2s for older callers.
type fuzzTimeValue struct{ p *time.Duration }

func (f fuzzTimeValue) String() string {
	if f.p == nil {
		return ""
	}
	return f.p.String()
}

func (f fuzzTimeValue) Set(s string) error {
	bad := func() error {
		return fmt.Errorf("`--time` must be 0 or more seconds (0 runs one round), not %s (seconds of 0 or more required)", s)
	}
	if n, err := strconv.Atoi(s); err == nil {
		if n < 0 {
			return bad()
		}
		*f.p = time.Duration(n) * time.Second
		return nil
	}
	if seconds, err := strconv.ParseFloat(s, 64); err == nil {
		if seconds < 0 || seconds != seconds || seconds > float64(^uint64(0)>>1)/float64(time.Second) {
			return bad()
		}
		*f.p = time.Duration(seconds * float64(time.Second))
		return nil
	}
	v, err := time.ParseDuration(s)
	if err != nil || v < 0 {
		return bad()
	}
	*f.p = v
	return nil
}

type durationValue struct{ p *time.Duration }

func (d durationValue) String() string {
	if d.p == nil {
		return ""
	}
	return d.p.String()
}

func (d durationValue) Set(s string) error {
	if n, err := strconv.Atoi(s); err == nil {
		if n < 0 {
			return fmt.Errorf("duration must be seconds of 0 or more, not %q", s)
		}
		*d.p = time.Duration(n) * time.Second
		return nil
	}
	// Upstream's --time is a float number of seconds (0.5 is valid); a duration unit such as
	// 2s remains accepted by this Go port. Negative, NaN and infinite values are usage errors.
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		if f < 0 || f != f || f > float64(^uint64(0)>>1)/float64(time.Second) {
			return fmt.Errorf("duration must be a finite number of seconds of 0 or more, not %q", s)
		}
		*d.p = time.Duration(f * float64(time.Second))
		return nil
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return err
	}
	*d.p = v
	return nil
}

func splitWorkload(args []string) (pre, workload []string) {
	for i, a := range args {
		if a == "--" {
			return args[:i], args[i+1:]
		}
	}
	return args, nil
}

func runProfile(args []string) error {
	pre, workload := splitWorkload(args)
	fs := newFlagSet("profile")
	command := fs.String("command", "", "the workload: a script node runs, with its arguments")
	nodeArg := fs.String("node-arg", "", "extra argument for node, e.g. --import=tsx")
	pprofPath := fs.String("pprof", "", "import a symbolized Go pprof CPU profile (protobuf, optionally gzip); - reads stdin")
	hotpathOut := fs.Bool("hotpath", false, "replay <crate>/cases.jsonl through its Rust port with hotpath, or read the report a prior run left in <crate>/target/hotpath")
	language := fs.String("lang", "", "source language for --pprof; auto-detected when empty")
	stripPrefix := fs.String("strip-prefix", "", "map a --pprof source directory such as /app onto the repository")
	top := fs.Int("top", 12, "hot functions to show")
	timeout := fs.Duration("timeout", 5*time.Minute, "how long the workload may take")
	jsonOut := fs.Bool("json", false, "print the profile as JSON")
	if err := parseInterspersedFlags(fs, pre); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("profile takes one repository root")
	}
	if len(workload) == 0 {
		workload = strings.Fields(*command)
	}
	if *hotpathOut {
		if *pprofPath != "" {
			return fmt.Errorf("profile accepts either --hotpath or --pprof, not both: --pprof cannot be used with --hotpath")
		}
		if len(workload) != 0 {
			return fmt.Errorf("profile accepts either --hotpath or a workload, not both: a workload cannot be used with --hotpath")
		}
		if *stripPrefix != "" {
			return fmt.Errorf("profile accepts either --hotpath or --strip-prefix, not both: --strip-prefix cannot be used with --hotpath")
		}
		if *language != "" {
			return fmt.Errorf("profile accepts either --hotpath or --lang, not both: --lang cannot be used with --hotpath")
		}
		crate := fs.Arg(0)
		portPath := filepath.Join(crate, "src", "port.rs")
		var rep profile.HotpathReport
		var err error
		if info, statErr := os.Stat(portPath); statErr == nil && info.Mode().IsRegular() {
			// A crate with a port is replayable: upstream runs it in a shadow copy. A report-only
			// fixture without src/port.rs keeps the older read-from-target/hotpath path.
			ctx, stop := signal.NotifyContext(context.Background(), frontDoorServeSignals()...)
			defer stop()
			// The same --timeout that bounds a live workload bounds the build and replay here.
			if *timeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, *timeout)
				defer cancel()
			}
			rep, err = profile.RunHotpathContext(ctx, crate)
		} else {
			rep, err = profile.ReadHotpath(crate, "")
		}
		if err != nil {
			return err
		}
		if *jsonOut {
			raw, err := json.MarshalIndent(rep, "", "  ")
			if err != nil {
				return err
			}
			fmt.Println(string(raw))
			return nil
		}
		fmt.Print(rep.Markdown())
		return nil
	}
	if *pprofPath != "" {
		if len(workload) != 0 {
			return fmt.Errorf("profile accepts either --pprof or a workload, not both: a workload cannot be used with --pprof")
		}
		rep, err := profile.Import(profile.ImportOptions{
			Repo: fs.Arg(0), Path: *pprofPath, Language: *language,
			StripPrefix: *stripPrefix, Top: *top,
		})
		if err != nil {
			return err
		}
		if *jsonOut {
			raw, err := json.MarshalIndent(rep, "", "  ")
			if err != nil {
				return err
			}
			fmt.Println(string(raw))
			return nil
		}
		fmt.Print(rep.Markdown())
		return nil
	}
	if *stripPrefix != "" {
		return fmt.Errorf("--strip-prefix cannot be used without --pprof")
	}
	if *language != "" {
		return fmt.Errorf("--lang cannot be used without --pprof")
	}
	var nodeArgs []string
	if *nodeArg != "" {
		nodeArgs = strings.Split(*nodeArg, ",")
	}
	rep, err := profile.Run(profile.Options{
		Repo: fs.Arg(0), Command: workload, NodeArgs: nodeArgs,
		Timeout: *timeout, Top: *top,
	})
	if err != nil {
		return err
	}
	if *jsonOut {
		raw, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}
	fmt.Print(rep.Markdown())
	return nil
}

// runGo is the one-command path: profile a workload, take the hottest portable unit, and set it up.
func runGo(args []string) error {
	pre, workload := splitWorkload(args)
	fs := newFlagSet("go")
	command := fs.String("command", "", "the workload that shows what is hot")
	root := fs.String("root", "", "repository root (alternative to the positional path)")
	unit := fs.String("unit", "", "port this unit instead of the hottest one")
	crate := fs.String("crate", "", "crate folder to create; defaults to <repo>/go-ports/<unit>-go")
	if err := parseInterspersedFlags(fs, pre); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("go takes at most one repository root")
	}
	if len(workload) == 0 {
		workload = strings.Fields(*command)
	}
	repo := *root
	if fs.NArg() == 1 {
		if repo != "" {
			return fmt.Errorf("go accepts a path or --root, not both")
		}
		repo = fs.Arg(0)
	}
	if repo == "" {
		repo = "."
	}
	target := *unit
	if target == "" {
		rep, err := profile.Run(profile.Options{Repo: repo, Command: workload})
		if err != nil {
			return err
		}
		fmt.Print(rep.Markdown())
		for _, h := range rep.Hot {
			if h.Unit != "" && h.Portable && h.PortableReason == "" {
				target = h.Unit
				break
			}
		}
		if target == "" {
			return fmt.Errorf("nothing portable ran: pass --unit to choose one")
		}
		fmt.Printf("\nHottest portable unit: `%s`\n\n", target)
	}
	plan, err := analyze.Run(repo)
	if err != nil {
		return err
	}
	var chosen *analyze.Unit
	for i := range plan.Units {
		if plan.Units[i].ID == target {
			chosen = &plan.Units[i]
		}
	}
	if chosen == nil {
		return fmt.Errorf("no unit %q in %s", target, repo)
	}
	if chosen.Bridgeable == 0 {
		return fmt.Errorf("`%s` has no export a bridge can carry: %s", target, strings.Join(chosen.Notes, "; "))
	}
	out := *crate
	if out == "" {
		out = filepath.Join(repo, "go-ports", strings.TrimSuffix(filepath.Base(target), filepath.Ext(target))+"-go")
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	// A crate needs an import path: use the module the repository already declares, or a placeholder.
	// The module path is built from the repository's own name; a relative `.` would put a `.` element in the path
	// and Go rejects it ("invalid path element").
	repoAbs, err := filepath.Abs(repo)
	if err != nil {
		return err
	}
	cratePath := "example.com/" + filepath.Base(repoAbs) + "/" + filepath.Base(out)
	if raw, err := os.ReadFile(filepath.Join(repo, "go.mod")); err == nil {
		if module := moduleOf(string(raw)); module != "" {
			rel, err := filepath.Rel(repo, out)
			if err == nil && !strings.HasPrefix(rel, "..") {
				cratePath = module + "/" + filepath.ToSlash(rel)
			}
		}
	}
	// A crate outside any Go module needs its own go.mod: the driver is a Go package and `go build` looks for
	// the module above it, not at the root of a repository that never had one (a Python project).
	if !goModAbove(out) {
		if err := os.WriteFile(filepath.Join(out, "go.mod"), []byte("module "+cratePath+"\n\ngo 1.24\n"), 0o644); err != nil {
			return err
		}
	}
	files, err := scaffold.Run(scaffold.Options{CrateDir: out, Unit: *chosen, Crate: cratePath})
	if err != nil {
		return err
	}
	sum, err := record.Run(record.Options{CrateDir: out, Unit: *chosen})
	if err != nil {
		return err
	}
	res, err := synth.Generate(synth.Options{CrateDir: out})
	for _, skip := range res.Skipped {
		fmt.Fprintf(os.Stderr, "  skipped %s: %s\n", skip.Export, skip.Why)
	}
	if err != nil {
		return err
	}
	wrappers, err := bridge.Run(bridge.Options{
		CrateDir: out, Crate: cratePath, Unit: chosen.ID, Exports: exportNames(*chosen),
	})
	if err != nil {
		return err
	}
	fmt.Printf("Scaffolded %d file(s), recorded %d cases, wrote %d wrapper file(s) for `%s`.\n",
		len(files), sum.Cases, len(wrappers), target)
	fmt.Printf("Synthesised %d export(s): %d from source, %d from the recorded calls.\n",
		len(res.Generated), len(res.FromSource), len(res.Generated)-len(res.FromSource))
	// The rest of the chain runs here: a generated port that has not been gated is not a result.
	if err := runDiff([]string{"--held-out-cases", "0", out}, true); err != nil {
		return fmt.Errorf("gate on the generated port: %w", err)
	}
	if err := runBuild([]string{out}); err != nil {
		return err
	}
	if err := runCheck([]string{out}); err != nil {
		return err
	}
	if err := runReport([]string{out}); err != nil {
		return err
	}
	return nil
}

// goModAbove answers whether a go.mod already governs dir: if one sits in an ancestor, the crate is part of that
// module and must not get a second, nested one.
func goModAbove(dir string) bool {
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// moduleOf reads the module path from a go.mod.
func moduleOf(text string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "module ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "module "))
		}
	}
	return ""
}

// exportNames lists the exports a crate's bridge can carry.
func exportNames(u analyze.Unit) []string {
	var out []string
	for _, e := range u.Exports {
		if e.Blocked == "" {
			out = append(out, e.Name)
		}
	}
	return out
}

// runMCP serves the protocol; nothing but frames may be written to stdout.
func runMCP() error {
	mcp.SetCommands(mcpCommands())
	return mcp.Serve(os.Stdin, os.Stdout, os.Stderr)
}

// mcpCommands wires the tools that already exist as commands to those commands: the same code
// answers both front ends, so a fix cannot land in one and miss the other.
func mcpCommands() map[string]func(map[string]any) (string, error) {
	stringList := func(a map[string]any, key string) []string {
		raw, _ := a[key].([]any)
		out := make([]string, 0, len(raw))
		for _, item := range raw {
			if text, ok := item.(string); ok {
				out = append(out, text)
			}
		}
		return out
	}
	number := func(a map[string]any, key string, fallback int) int {
		if value, ok := a[key].(float64); ok {
			return int(value)
		}
		return fallback
	}
	return map[string]func(map[string]any) (string, error){
		"cases": func(a map[string]any) (string, error) {
			args := []string{"--json"}
			if value, _ := a["stats"].(bool); value {
				args = append(args, "--stats")
			}
			if value, _ := a["minimize"].(bool); value {
				args = append(args, "--minimize")
			}
			args = append(args, str(a, "crate"))
			return captured(func() error { return runCases(args) })
		},
		"coverage": func(a map[string]any) (string, error) {
			args := []string{"--json"}
			for _, interval := range stringList(a, "intervals") {
				args = append(args, "--interval", interval)
			}
			args = append(args, str(a, "crate"))
			return captured(func() error { return runCoverage(args) })
		},
		"confidence": func(a map[string]any) (string, error) {
			return captured(func() error { return runConfidence([]string{"--json", str(a, "crate")}) })
		},
		"next": func(a map[string]any) (string, error) {
			args := []string{"--json"}
			for _, interval := range stringList(a, "intervals") {
				args = append(args, "--interval", interval)
			}
			args = append(args, str(a, "crate"))
			return captured(func() error { return runNext(args) })
		},
		"rules": func(a map[string]any) (string, error) {
			args := []string{}
			for _, rule := range stringList(a, "add") {
				args = append(args, "--add", rule)
			}
			args = append(args, "--json")
			if root := str(a, "root"); root != "" {
				args = append(args, root)
			}
			return captured(func() error { return runRules(args) })
		},
		"log": func(a map[string]any) (string, error) {
			repo := str(a, "repo")
			if repo == "" {
				repo = "."
			}
			return captured(func() error { return runLog([]string{"--json", repo}) })
		},
		"report": func(a map[string]any) (string, error) {
			args := []string{"--json"}
			if out := str(a, "out"); out != "" {
				args = append(args, "--out", out)
			}
			if _, present := a["min_ms"]; present {
				args = append(args, "--min-ms", fmt.Sprint(number(a, "min_ms", 200)))
			}
			args = append(args, str(a, "crate"))
			return captured(func() error { return runReport(args) })
		},
		"package": func(a map[string]any) (string, error) {
			args := []string{"--json"}
			if name := str(a, "name"); name != "" {
				args = append(args, "--name", name)
			}
			if version := str(a, "version"); version != "" {
				args = append(args, "--version", version)
			}
			if out := str(a, "out"); out != "" {
				args = append(args, "--out", out)
			}
			if original := str(a, "original"); original != "" {
				args = append(args, "--original", original)
			}
			if fallback := str(a, "fallback"); fallback != "" {
				args = append(args, "--fallback", fallback)
			}
			for _, bin := range stringList(a, "bin") {
				args = append(args, "--bin", bin)
			}
			if value, _ := a["dry_run"].(bool); value {
				args = append(args, "--dry-run")
			}
			args = append(args, str(a, "crate"))
			return captured(func() error { return runPackage(args) })
		},
		"mutate": func(a map[string]any) (string, error) {
			args := []string{"--json"}
			if _, present := a["limit"]; present {
				args = append(args, "--limit", fmt.Sprint(number(a, "limit", 8)))
			}
			args = append(args, str(a, "crate"))
			return captured(func() error { return runMutate(args) })
		},
		"new": func(a map[string]any) (string, error) {
			args := []string{"--json"}
			if name := str(a, "name"); name != "" {
				args = append(args, "--name", name)
			}
			args = append(args, str(a, "dir"))
			return captured(func() error { return runNew(args) })
		},
		"explore": func(a map[string]any) (string, error) {
			args := []string{"--json"}
			if _, present := a["states"]; present {
				args = append(args, "--states", fmt.Sprint(number(a, "states", 100)))
			}
			if class := str(a, "class"); class != "" {
				args = append(args, "--class", class)
			}
			if _, present := a["depth"]; present {
				args = append(args, "--depth", fmt.Sprint(number(a, "depth", 8)))
			}
			if dot := str(a, "dot"); dot != "" {
				args = append(args, "--dot", dot)
			}
			if resolveFrom := str(a, "resolve_from"); resolveFrom != "" {
				args = append(args, "--resolve-from", resolveFrom)
			}
			if value, _ := a["sandbox"].(bool); value {
				args = append(args, "--sandbox")
			}
			for _, nodeArg := range stringList(a, "node_args") {
				args = append(args, "--node-arg="+nodeArg)
			}
			args = append(args, str(a, "crate"))
			return captured(func() error { return runExplore(args) })
		},
		"check": func(a map[string]any) (string, error) {
			return captured(func() error { return runCheck([]string{str(a, "crate")}) })
		},
		"doctor": func(a map[string]any) (string, error) {
			return captured(func() error { return runDoctor(nil) })
		},
		"bench": func(a map[string]any) (string, error) {
			args := []string{"--json"}
			if _, present := a["min_ms"]; present {
				args = append(args, "--min-ms", fmt.Sprint(number(a, "min_ms", 200)))
			}
			if resolveFrom := str(a, "resolve_from"); resolveFrom != "" {
				args = append(args, "--resolve-from", resolveFrom)
			}
			for _, arg := range stringList(a, "node_args") {
				args = append(args, "--node-arg", arg)
			}
			for _, name := range []string{"explain", "counts", "instructions", "baseline"} {
				if value, _ := a[name].(bool); value {
					args = append(args, "--"+strings.ReplaceAll(name, "_", "-"))
				}
			}
			if sweep := str(a, "batch_sweep"); sweep != "" {
				args = append(args, "--batch-sweep", sweep)
			}
			if sizes := str(a, "batch_sizes"); sizes != "" {
				args = append(args, "--batch-sizes", sizes)
			}
			args = append(args, str(a, "crate"))
			return captured(func() error { return runBench(args) })
		},
		"shadow-report": func(a map[string]any) (string, error) {
			return captured(func() error { return runShadow([]string{str(a, "crate")}, true) })
		},
		"enable": func(a map[string]any) (string, error) {
			args := []string{}
			if only := stringList(a, "only"); len(only) > 0 {
				args = append(args, "--only", strings.Join(only, ","))
			}
			if value, _ := a["partial"].(bool); value {
				args = append(args, "--partial")
			}
			if value, _ := a["force"].(bool); value {
				args = append(args, "--force")
			}
			args = append(args, "--json", str(a, "crate"))
			return captured(func() error { return runEnable(args) })
		},
		"disable": func(a map[string]any) (string, error) {
			return captured(func() error { return runDisable([]string{str(a, "crate")}) })
		},
		"clean": func(a map[string]any) (string, error) {
			return captured(func() error { return runClean([]string{str(a, "crate")}) })
		},
		"refresh": func(a map[string]any) (string, error) {
			return captured(func() error { return runRefresh([]string{str(a, "crate")}) })
		},
		"bridge": func(a map[string]any) (string, error) {
			return captured(func() error { return runBridge([]string{str(a, "crate")}) })
		},
		"build": func(a map[string]any) (string, error) {
			args := []string{}
			if value, _ := a["fast"].(bool); value {
				args = append(args, "--fast")
			}
			if include := str(a, "node_include"); include != "" {
				args = append(args, "--node-include", include)
			}
			if profile := str(a, "profile"); profile != "" {
				args = append(args, "--profile", profile)
			}
			for _, abi := range stringList(a, "abi") {
				args = append(args, "--abi", abi)
			}
			if _, present := a["api"]; present {
				args = append(args, "--api", fmt.Sprint(number(a, "api", 0)))
			}
			if ndk := str(a, "ndk"); ndk != "" {
				args = append(args, "--ndk", ndk)
			}
			if libs := str(a, "jni_libs"); libs != "" {
				args = append(args, "--jni-libs", libs)
			}
			args = append(args, str(a, "crate"))
			return captured(func() error { return runBuild(args) })
		},
		"go": func(a map[string]any) (string, error) {
			command := stringList(a, "command")
			unit := str(a, "unit")
			if unit == "" {
				// `function` names the hot function to port, which is a unit in
				// this Go pipeline; it is the upstream alias of `unit`.
				unit = str(a, "function")
			}
			if len(command) == 0 && unit == "" {
				return "", fmt.Errorf("go needs `command` unless `unit` is given")
			}
			args := []string{}
			if root := str(a, "root"); root != "" {
				args = append(args, "--root", root)
			}
			if unit != "" {
				args = append(args, "--unit", unit)
			}
			if crate := str(a, "crate"); crate != "" {
				args = append(args, "--crate", crate)
			}
			if len(command) > 0 {
				args = append(args, "--")
				args = append(args, command...)
			}
			out, err := captured(func() error { return runGo(args) })
			if err != nil {
				return "", err
			}
			// The CLI prints a human pipeline log. MCP callers also get a stage
			// and the log, so a successful go call carries the same structured
			// verdict shape as the other workflow tools.
			raw, err := json.Marshal(map[string]any{"stage": "passed", "ok": true, "output": out})
			return string(raw), err
		},
		"shadow": func(a map[string]any) (string, error) {
			return captured(func() error { return runShadow([]string{str(a, "crate")}, false) })
		},
		"selftest": func(a map[string]any) (string, error) {
			results := selftest.Run()
			passed := true
			for _, result := range results {
				if !result.OK {
					passed = false
				}
			}
			raw, err := json.MarshalIndent(map[string]any{"checks": results, "passed": passed}, "", "  ")
			return string(raw), err
		},
		"spec_check": func(a map[string]any) (string, error) {
			only := []string{}
			if name := str(a, "case"); name != "" {
				only = append(only, name)
			}
			result, err := spec.CheckWithRun(str(a, "dir"), only, true)
			if err != nil {
				return "", err
			}
			out := map[string]any{"done": result.OK(), "check": result.Check}
			if result.Run != nil {
				out["run"] = *result.Run
			}
			raw, err := json.MarshalIndent(out, "", "  ")
			return string(raw), err
		},
		"obligations_check": func(a map[string]any) (string, error) {
			detail := delivery.DetailAuto
			if rawDetail, present := a["detail"]; present {
				text, _ := rawDetail.(string)
				parsed, err := delivery.ParseDetail(text)
				if err != nil {
					return "", err
				}
				detail = parsed
			}
			standing, err := obligations.CheckFor(str(a, "repo"))
			if err != nil {
				return "", err
			}
			delivered, err := delivery.Deliver("obligations_check", standing, detail, delivery.BudgetFromEnv())
			if err != nil {
				return "", err
			}
			raw, err := json.MarshalIndent(delivered, "", "  ")
			return string(raw), err
		},
		"obligations_fallbacks": func(a map[string]any) (string, error) {
			args := []string{"--json", "--repo", str(a, "repo")}
			if value, _ := a["write"].(bool); value {
				args = append(args, "--write")
			}
			if inputs := str(a, "inputs"); inputs != "" {
				args = append(args, "--inputs", inputs)
			}
			args = append(args, stringList(a, "journals")...)
			return captured(func() error { return runObligationsFallbacks(args) })
		},
	}
}

// captured runs a command with stdout redirected, so a tool answers with the command's own output. The
// alternative — a second implementation of what the command does — is the drift this project keeps paying
// for, so the redirect is the cheaper honesty.
func captured(run func() error) (string, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return "", err
	}
	saved := os.Stdout
	os.Stdout = w
	done := make(chan string, 1)
	go func() {
		var b strings.Builder
		io.Copy(&b, r)
		done <- b.String()
	}()
	runErr := run()
	os.Stdout = saved
	w.Close()
	out := <-done
	r.Close()
	if runErr != nil {
		return "", runErr
	}
	return out, nil
}

// str reads a string argument by name, or "" when it is absent.
func str(args map[string]any, key string) string {
	v, _ := args[key].(string)
	return v
}

const setupUsage = `usage: golang-anything setup [--agent AGENT]... [--remove] [--dry-run] [--no-backup] [--json] [--print]

Register golang-anything with the coding agents on this machine: the MCP server in each agent's
own settings file and, where the agent reads skills, the workflow skill. Other settings are kept
and a file that does not parse is left alone with an error.

  --agent AGENT   claude, codex, cursor, gemini, opencode or all; repeatable. Default: every agent found.
  --remove        take the golang-anything entries and skill files out again.
  --dry-run       show what would change, write nothing.
  --no-backup     change settings files in place without saving a .golang-anything.bak copy first.
  --json          print the machine-readable report as JSON.
  --print         print the MCP server configuration block and change nothing.
`

// setupHelpRequested reports whether setup was asked for help without mistaking the value of
// --agent for a flag.
func setupHelpRequested(args []string) bool {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return false
		}
		if arg == "-h" || arg == "--help" || arg == "-help" {
			return true
		}
		if arg == "--agent" || arg == "-agent" {
			i++
		}
	}
	return false
}

// setupAgentList collects the repeatable --agent flag. "all" is accepted for compatibility with
// the old single-value flag and means the usual detection pass.
type setupAgentList []string

func (a *setupAgentList) String() string {
	if len(*a) == 0 {
		return "all"
	}
	return strings.Join(*a, ",")
}

func (a *setupAgentList) Set(value string) error {
	for _, part := range strings.Split(value, ",") {
		if part = strings.TrimSpace(part); part != "" {
			*a = append(*a, part)
		}
	}
	return nil
}

func setupLegacyConfig(exe string) (map[string]any, []byte, error) {
	cfg := map[string]any{
		"mcpServers": map[string]any{
			"golang-anything": map[string]any{"command": exe, "args": []string{"mcp"}},
		},
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	return cfg, raw, err
}

// runSetup registers the MCP server (and workflow skill) with coding agents. The old --print,
// --dry-run and --json fields stay available; --remove and --no-backup add the upstream removal
// and backup controls.
func runSetup(args []string) error {
	if setupHelpRequested(args) {
		fmt.Fprint(os.Stdout, setupUsage)
		return nil
	}
	fs := newFlagSet("setup")
	var requested setupAgentList
	fs.Var(&requested, "agent", "claude, codex, cursor, gemini, opencode, or all; repeatable")
	print := fs.Bool("print", false, "only print the configuration")
	dryRun := fs.Bool("dry-run", false, "show what would be written without changing files")
	jsonOut := fs.Bool("json", false, "print the setup result as JSON")
	remove := fs.Bool("remove", false, "remove the golang-anything entries and skill again")
	noBackup := fs.Bool("no-backup", false, "change settings in place without a .golang-anything.bak copy")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("setup takes no positional arguments, got %q", fs.Arg(0))
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cfg, raw, err := setupLegacyConfig(exe)
	if err != nil {
		return err
	}
	if *print {
		fmt.Println(string(raw))
		return nil
	}
	home, err := setup.Home()
	if err != nil {
		return err
	}
	all := len(requested) == 0
	var agents []setup.Agent
	var unknown []string
	for _, name := range requested {
		if strings.EqualFold(name, "all") {
			all = true
			continue
		}
		agent, ok := setup.ParseAgent(name)
		if !ok {
			unknown = append(unknown, name)
			continue
		}
		agents = append(agents, agent)
	}
	// Keep the old fallback for an unrecognised agent name: print the block for the reader to
	// paste instead of touching a file. A mix of known and unknown names is a usage error.
	if len(unknown) > 0 {
		if len(agents) > 0 || all || *remove {
			return fmt.Errorf("unknown agent %q; use claude, codex, cursor, gemini, opencode, or all", unknown[0])
		}
		if *jsonOut {
			out, err := json.MarshalIndent(map[string]any{
				"agent": strings.Join(requested, ","), "dry_run": *dryRun, "planned": []string{},
				"wrote": []string{}, "config": cfg,
			}, "", "  ")
			if err != nil {
				return err
			}
			fmt.Println(string(out))
			return nil
		}
		if *dryRun {
			// The old dry-run path printed nothing when no target matched.
			return nil
		}
		fmt.Println("No agent configuration found. Print the block and paste it where your agent keeps MCP servers:")
		fmt.Println(string(raw))
		return nil
	}
	if all {
		detected := setup.DetectAgents(home)
		// Existing behavior has always written ~/.claude.json when no agent folder was found;
		// keep Claude in the default pass so an existing setup script remains idempotent.
		found := false
		for _, agent := range detected {
			if agent == setup.Claude {
				found = true
				break
			}
		}
		if !found {
			detected = append([]setup.Agent{setup.Claude}, detected...)
		}
		agents = detected
	}
	report, err := setup.Run(setup.Options{
		Home: home, Agents: agents, Command: exe, Remove: *remove, DryRun: *dryRun, Backup: !*noBackup,
	})
	if err != nil {
		return err
	}
	isConfigChange := func(change setup.Change) bool {
		return change.File == change.Agent.ConfigPath(home)
	}
	planned := []string{}
	wrote := []string{}
	for _, change := range report.Changes {
		if !isConfigChange(change) || change.Action == "absent" {
			continue
		}
		label := string(change.Agent) + " (" + change.File + ")"
		planned = append(planned, label)
		if change.Action == "added" || change.Action == "updated" || change.Action == "removed" {
			wrote = append(wrote, label)
		}
	}
	if *jsonOut {
		agentName := "all"
		if !all && len(requested) > 0 {
			agentName = strings.Join(requested, ",")
		}
		out, err := json.MarshalIndent(map[string]any{
			"agent": agentName, "dry_run": *dryRun, "planned": planned, "wrote": wrote, "config": cfg,
			"command": report.Command, "args": report.Args, "agents": report.Agents, "changes": report.Changes,
			"failed": report.Failed, "remove": report.Remove,
		}, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(out))
	} else {
		fmt.Print(setup.Text(report))
		// Keep the old success line for scripts that looked for it. The report above carries the
		// action and path for people; this line names the same changed configurations.
		if !*remove && !*dryRun {
			for _, change := range report.Changes {
				if isConfigChange(change) && change.Action != "absent" {
					fmt.Printf("Registered golang-anything with %s (%s)\n", change.Agent, change.File)
				}
			}
		}
	}
	if len(report.Failed) > 0 {
		return fmt.Errorf("setup failed for %d file(s)", len(report.Failed))
	}
	return nil
}

// mergeServers adds the server to an agent's JSON config without touching its other keys.
func mergeServers(path string, cfg map[string]any) error {
	existing := map[string]any{}
	if raw, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(raw, &existing); err != nil {
			return fmt.Errorf("%s is not JSON: %w", path, err)
		}
	}
	servers, _ := existing["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	mine, _ := cfg["mcpServers"].(map[string]any)
	for k, v := range mine {
		servers[k] = v
	}
	existing["mcpServers"] = servers
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	out, err := json.MarshalIndent(existing, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(out, '\n'), 0o644)
}

// frontDoorUsage lists the entry-point commands. The top-level front-door spelling is
// kept; `app front-door`/`wire`/`lift`/`drift` route to the same implementations.
const frontDoorUsage = `usage:
  golang-anything front-door new    [--original CMD] [--name NAME] [--out DIR] [--library] [--check] <repo>
  golang-anything front-door wire   <dir> --command CMD --call FN [--port MODULE]
  golang-anything front-door wire   <dir> --route ROUTE --call FN [--port MODULE]
  golang-anything front-door wire   <dir> --unit UNIT [--crate CRATE] [--port PATH] [--shadow PATH] [--keep EXPORT ...] [--skip-gate] [--check]
  golang-anything front-door build  <dir> [--target-dir DIR] [--json]
  golang-anything front-door replay <dir> [--case UNIT] [--json]
  golang-anything front-door lift   <dir>
  golang-anything front-door drift  <dir> [--binary FILE]
  golang-anything front-door serve  <dir> --command CMD [--listen 127.0.0.1:0] [-- original args...]
`

// newFrontDoorFlagSet gives one front-door subcommand its own flag set. A flag defined by a
// sibling subcommand is refused by scanFrontDoorFlags instead of being accepted and ignored.
func newFrontDoorFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// frontDoorFlagOwners names the subcommand that defines each front-door flag, so a flag given to
// the wrong subcommand is refused by name and points at the subcommand that owns it.
var frontDoorFlagOwners = sync.OnceValue(func() map[string]string {
	return map[string]string{
		"original": "new", "name": "new", "out": "new", "library": "new",
		"check": "new and wire", "target-dir": "build", "json": "build and replay", "case": "replay",
		"command": "wire", "route": "wire", "port": "wire", "call": "wire",
		"unit": "wire", "crate": "wire", "shadow": "wire", "keep": "wire", "skip-gate": "wire",
		"binary": "drift",
		"listen": "serve", "workdir": "serve", "ready-request": "serve",
		"ready-timeout": "serve", "probe-timeout": "serve", "poll-interval": "serve",
		"drain": "serve", "journal": "serve", "fallback-log": "serve", "max-body-bytes": "serve",
	}
})

// scanFrontDoorFlags rejects flags this subcommand does not define before the parser sees them.
// The flag package alone would leave an unknown flag after a positional in the positional list,
// where the arity check would report a wrong argument count instead of the real mistake. It also
// finds -h/--help without mistaking a flag's value (for example `--command --help`) for help.
func scanFrontDoorFlags(scope string, fs *flag.FlagSet, args []string) (bool, error) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return false, nil
		}
		if len(arg) < 2 || arg[0] != '-' {
			continue
		}
		name := strings.TrimLeft(arg, "-")
		hasValue := false
		if j := strings.IndexByte(name, '='); j >= 0 {
			name, hasValue = name[:j], true
		}
		if name == "h" || name == "help" {
			return true, nil
		}
		f := fs.Lookup(name)
		if f == nil {
			if owner, ok := frontDoorFlagOwners()[name]; ok {
				return false, fmt.Errorf("%s does not accept --%s; --%s belongs to front-door %s", scope, name, name, owner)
			}
			return false, fmt.Errorf("%s does not accept --%s", scope, name)
		}
		if hasValue {
			continue
		}
		if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
			continue
		}
		// The next token is this flag's value, even when it looks like a flag.
		if i+1 < len(args) {
			i++
		}
	}
	return false, nil
}

// parseFrontDoorFlags parses one subcommand's flags, accepts flags after positional arguments,
// and prints the subcommand's usage on -h/--help. The bool reports whether help was printed.
func parseFrontDoorFlags(scope string, fs *flag.FlagSet, synopsis string, args []string) (bool, error) {
	help, err := scanFrontDoorFlags(scope, fs, args)
	if err != nil {
		// A flag this subcommand does not define is a usage error, not a failed run: the JSON
		// envelope must classify it the way clap classifies an unexpected argument.
		return false, usageError{err}
	}
	if help {
		fmt.Fprintf(os.Stdout, "usage: golang-anything %s%s\n\n", scope, synopsis)
		fs.SetOutput(os.Stdout)
		fs.PrintDefaults()
		fs.SetOutput(io.Discard)
		return true, nil
	}
	if err := parseInterspersedFlags(fs, args); err != nil {
		return false, fmt.Errorf("%s: %w", scope, err)
	}
	return false, nil
}

// runFrontDoor scaffolds the front door, wires a port into it, lifts the fallback away,
// reports drift, or serves the original through the HTTP proxy. Each subcommand parses
// only its own flags.
func runFrontDoor(args []string) error {
	if len(args) == 0 {
		// Keep the legacy wording for callers that only know the original four.
		return fmt.Errorf("front-door takes `new`, `wire`, `lift` or `drift`")
	}
	switch args[0] {
	case "-h", "--help", "-help", "help":
		fmt.Fprint(os.Stdout, frontDoorUsage)
		return nil
	case "new":
		return runFrontDoorNew("front-door new", args[1:])
	case "wire":
		return runFrontDoorWire("front-door wire", args[1:])
	case "build":
		return runFrontDoorBuild("front-door build", args[1:])
	case "replay":
		return runFrontDoorReplay("front-door replay", args[1:])
	case "lift":
		return runFrontDoorLift("front-door lift", args[1:])
	case "drift":
		return runFrontDoorDrift("front-door drift", args[1:])
	case "serve":
		return runFrontDoorServe("front-door serve", args[1:])
	}
	return fmt.Errorf("front-door takes `new`, `wire`, `build`, `replay`, `lift`, `drift` or `serve`, not %q", args[0])
}

// runFrontDoorNew builds the takeover binary: Go for the recorded commands, the original program
// for everything else. scope is the spelling the caller used, so errors name the command they ran.
func runFrontDoorNew(scope string, args []string) error {
	fs := newFrontDoorFlagSet(scope)
	original := fs.String("original", "", "the program to fall back to; taken from the recording when empty")
	name := fs.String("name", "", "binary or library name; defaults to the repository folder")
	out := fs.String("out", "", "output folder; defaults to <repo>/go-app")
	library := fs.Bool("library", false, "scaffold a library crate from the repository's public API")
	check := fs.Bool("check", false, "build and replay the generated front door")
	if help, err := parseFrontDoorFlags(scope, fs, " [--original CMD] [--name NAME] [--out DIR] [--library] [--check] <repo>", args); err != nil || help {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("%s takes one repository root", scope)
	}
	repo := fs.Arg(0)
	makeLibrary := *library
	if !makeLibrary && !appFlagWasSet(fs, "library") && !appFlagWasSet(fs, "original") {
		makeLibrary = looksLikeLibrary(repo)
	}
	if makeLibrary && appFlagWasSet(fs, "original") {
		return fmt.Errorf("%s: --original applies only to CLI front doors, not --library", scope)
	}
	res, err := frontdoor.Scaffold(frontdoor.Options{
		Repo: repo, Original: *original, Name: *name, Out: *out,
		Library: makeLibrary, Check: *check,
	})
	if err != nil {
		return err
	}
	if res.Kind == frontdoor.AppLibrary {
		display := *name
		if display == "" {
			display = filepath.Base(repo)
		}
		fmt.Printf("Library front door for `%s` in %s (%d public API units, crate %s):\n",
			display, res.Dir, len(res.API), res.Package)
		for _, f := range res.Files {
			fmt.Printf("  %s\n", f)
		}
		if res.Replay != nil {
			fmt.Print(res.Replay.Markdown())
		}
		fmt.Printf("Next: `golang-anything front-door wire %s --unit UNIT --crate CRATE --port PATH`, then `front-door build` and `front-door replay`.\n", res.Dir)
		_ = audit.Append(repo, "front-door-new", "ok", res.Dir)
		return nil
	}
	if res.Kind == frontdoor.AppHTTP {
		fmt.Printf("HTTP front door for `%s` in %s (%d recorded routes):\n", res.Original, res.Dir, len(res.Routes))
	} else {
		fmt.Printf("Front door for `%s` in %s (%d recorded commands):\n", res.Original, res.Dir, len(res.Commands))
	}
	for _, f := range res.Files {
		fmt.Printf("  %s\n", f)
	}
	if res.Check != nil {
		fmt.Printf("Replayed %d of %d cases against %s.\n", res.Check.Passed, res.Check.Cases, res.Check.Binary)
	}
	if res.Check != nil && len(res.Check.Failed) > 0 {
		for _, failed := range res.Check.Failed {
			fmt.Printf("  %s\n", failed)
		}
		return fmt.Errorf("%s: %d of %d cases failed", scope, len(res.Check.Failed), res.Check.Cases)
	}
	if res.Kind == frontdoor.AppHTTP {
		fmt.Println("Next: `golang-anything front-door wire --route … --port … --call … <dir>`, edit the unit glue it creates, then build it.")
	} else {
		fmt.Println("Next: `golang-anything front-door wire --command … --port … --call … <dir>`, then build it.")
	}
	_ = audit.Append(repo, "front-door-new", "ok", res.Dir)
	return nil
}

// looksLikeLibrary is the auto-detection used when no --original or CLI
// recording exists: only a repository the planner calls a library, with at
// least one public export, takes the library path.
func looksLikeLibrary(repo string) bool {
	if cfg, err := app.LoadConfig(repo); err != nil || cfg != nil {
		return false
	}
	if _, err := os.Stat(filepath.Join(app.CasesDir(repo), "cases.json")); err == nil {
		return false
	}
	report, err := analyze.Run(repo)
	if err != nil || analyze.PlanWholeApp(repo, report).Shape != analyze.WholeAppLibrary {
		return false
	}
	return len(frontdoor.PublicAPI(repo, report)) > 0
}

// runFrontDoorWire sends one recorded command or HTTP route to a function in the port,
// or records one public API unit in a library front door.
func runFrontDoorWire(scope string, args []string) error {
	fs := newFrontDoorFlagSet(scope)
	key := fs.String("command", "", "the recorded command, e.g. \"--count\"")
	var routeValues multiValue
	fs.Var(&routeValues, "route", "for an http front door: a route the handler answers, e.g. \"GET /users/{id}\" (repeatable)")
	unit := fs.String("unit", "", "for a library front door: the public API unit id, e.g. \"src/textkit\"")
	crate := fs.String("crate", "", "for a library unit: the unit crate; kept from the previous wiring when empty")
	shadow := fs.String("shadow", "", "for a library unit: the drop-in shadow path; kept from the previous wiring when empty")
	var keptValues multiValue
	fs.Var(&keptValues, "keep", "for a library unit: an export that stays in the original language (repeatable)")
	portModule := fs.String("port", "", "import path of the port crate or library unit")
	portFunc := fs.String("call", "", "the port function that answers the command or route")
	check := fs.Bool("check", false, "for a materialized library front door: build it and replay after wiring")
	skipGate := fs.Bool("skip-gate", false, "for a library unit: wire without running the unit gate first")
	if help, err := parseFrontDoorFlags(scope, fs, " <dir> (--command CMD | --route ROUTE) --call FN [--port MODULE] | --unit UNIT [--crate CRATE] [--port PATH] [--shadow PATH] [--keep EXPORT ...] [--skip-gate] [--check]", args); err != nil || help {
		return err
	}
	commandSet := appFlagWasSet(fs, "command")
	routeSet := appFlagWasSet(fs, "route")
	unitSet := appFlagWasSet(fs, "unit")
	if unitSet {
		if commandSet || routeSet {
			return fmt.Errorf("%s takes --unit or --command/--route, not both", scope)
		}
		if fs.NArg() != 1 || strings.TrimSpace(*unit) == "" {
			return fmt.Errorf("%s needs --unit and one front door folder", scope)
		}
		if appFlagWasSet(fs, "call") {
			return fmt.Errorf("%s --unit takes no --call: a library unit answers its exports", scope)
		}
		opts := frontdoor.LibraryWireOptions{
			Unit:     *unit,
			Crate:    *crate,
			Path:     *portModule,
			Shadow:   *shadow,
			SkipGate: *skipGate,
		}
		if appFlagWasSet(fs, "keep") {
			opts.Kept = append([]string{}, keptValues...)
		}
		dir, err := filepath.Abs(fs.Arg(0))
		if err != nil {
			return err
		}
		var entry frontdoor.WiredUnit
		var replay *frontdoor.LibraryReplayOutcome
		_, cargoErr := os.Stat(filepath.Join(dir, "Cargo.toml"))
		switch {
		case cargoErr == nil:
			outcome, err := frontdoor.WireLibraryCrate(dir, opts, *check)
			if err != nil {
				return err
			}
			entry, replay = outcome.WiredUnit, outcome.Replay
		case !os.IsNotExist(cargoErr):
			return cargoErr
		case *check:
			return fmt.Errorf("%s: --check needs a generated library crate with Cargo.toml in %s", scope, dir)
		default:
			// State-only repositories from before the crate flow keep their
			// existing behavior: wire records the unit and writes nothing else.
			entry, err = frontdoor.WireLibrary(dir, opts)
			if err != nil {
				return err
			}
		}
		unitID := entry.Name
		if entry.Unit != nil {
			unitID = *entry.Unit
		}
		fmt.Printf("Wired library unit %q as %q to %s in %s; %s=original sends it back to the original\n",
			unitID, entry.Name, entry.Crate, filepath.Join(dir, frontdoor.StateFile), entry.Switch)
		if entry.Shadow != nil {
			fmt.Printf("Shadow: %s\n", *entry.Shadow)
		}
		if cargoErr == nil {
			fmt.Println("Updated crate: Cargo.toml, src/lib.rs")
		}
		if replay != nil {
			fmt.Print(replay.Markdown())
		}
		audit.Wired(auditRepoForFrontDoor(dir), audit.WireOutcome{
			CrateDir: dir,
			Unit:     entry.Name,
			Shadow:   stringValue(entry.Shadow),
		}, false)
		return nil
	}
	for _, name := range []string{"crate", "shadow", "keep", "check", "skip-gate"} {
		if appFlagWasSet(fs, name) {
			return fmt.Errorf("%s: --%s applies only to --unit library wiring", scope, name)
		}
	}
	if commandSet && routeSet {
		return fmt.Errorf("%s takes --command or --route, not both", scope)
	}
	if !commandSet && !routeSet {
		// Keep the legacy error spelling for callers that omit both flags.
		return fmt.Errorf("%s needs --command and --call, and one front door folder", scope)
	}
	if fs.NArg() != 1 || *portFunc == "" {
		if routeSet {
			return fmt.Errorf("%s needs --route and --call, and one front door folder", scope)
		}
		return fmt.Errorf("%s needs --command and --call, and one front door folder", scope)
	}
	if *portModule == "" {
		// Default to `<front door module>/portstore`: the wiring is inside this module, and a
		// path from outside it does not compile without a go.mod change.
		raw, err := os.ReadFile(filepath.Join(fs.Arg(0), "go.mod"))
		if err != nil {
			return fmt.Errorf("%s is not a front door: %w", fs.Arg(0), err)
		}
		module := moduleOf(string(raw))
		if module == "" {
			return fmt.Errorf("pass --port: %s/go.mod has no module line", fs.Arg(0))
		}
		*portModule = module + "/portstore"
	}
	if routeSet {
		statePath, routes, err := frontdoor.WireRoutes(fs.Arg(0), []string(routeValues), handlerName(routeValues[0]), "", *portModule, *portFunc)
		if err != nil {
			return err
		}
		keys := make([]string, 0, len(routes))
		for _, route := range routes {
			keys = append(keys, route.Key())
		}
		if len(keys) == 1 {
			fmt.Printf("Wired route %q to %s.%s in %s\n", keys[0], *portModule, *portFunc, statePath)
		} else {
			fmt.Printf("Wired %d routes to %s.%s in %s\n", len(keys), *portModule, *portFunc, statePath)
		}
		audit.Wired(auditRepoForFrontDoor(fs.Arg(0)), audit.WireOutcome{
			CrateDir: fs.Arg(0),
			Routes:   keys,
		}, false)
		return nil
	}
	path, err := frontdoor.Wire(fs.Arg(0), *key, handlerName(*key), "", *portModule, *portFunc)
	if err != nil {
		return err
	}
	fmt.Printf("Wired %q to %s.%s in %s\n", *key, *portModule, *portFunc, path)
	// Upstream records app wire at the repository root: the front door is <repo>/go-app, and
	// the command it now routes is the route list. The Go wire has no replay or gate outcome,
	// so those fields stay empty.
	audit.Wired(auditRepoForFrontDoor(fs.Arg(0)), audit.WireOutcome{
		CrateDir: fs.Arg(0),
		Commands: []string{*key},
	}, false)
	return nil
}

// runFrontDoorBuild builds a generated library crate with cargo. The folder may
// be the front door itself or its repository root.
func runFrontDoorBuild(scope string, args []string) error {
	fs := newFrontDoorFlagSet(scope)
	targetDir := fs.String("target-dir", "", "Cargo target directory; defaults to <front door>/target")
	jsonOut := fs.Bool("json", false, "print the build outcome as JSON")
	if help, err := parseFrontDoorFlags(scope, fs, " <dir> [--target-dir DIR] [--json]", args); err != nil || help {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("%s takes one front door folder or repository", scope)
	}
	res, err := frontdoor.BuildLibrary(fs.Arg(0), *targetDir)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSONResult(res)
	}
	fmt.Printf("Built library front door `%s` in %s (target %s)\n", res.Package, res.Dir, res.Target)
	return nil
}

// runFrontDoorReplay replays the wired unit bindings and reports how much of
// the public API still falls back to the original.
func runFrontDoorReplay(scope string, args []string) error {
	fs := newFrontDoorFlagSet(scope)
	caseName := fs.String("case", "", "replay only this wired library unit")
	jsonOut := fs.Bool("json", false, "print the replay outcome as JSON")
	if help, err := parseFrontDoorFlags(scope, fs, " <dir> [--case UNIT] [--json]", args); err != nil || help {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("%s takes one front door folder or repository", scope)
	}
	res, err := frontdoor.ReplayLibrary(fs.Arg(0), frontdoor.LibraryReplayOptions{Unit: *caseName})
	if err != nil {
		return err
	}
	if *jsonOut {
		if err := printJSONResult(res); err != nil {
			return err
		}
	} else {
		fmt.Print(res.Markdown())
	}
	if len(res.Failures) > 0 {
		return fmt.Errorf("%s: %d failed of %d cases", scope, len(res.Failures), res.Total)
	}
	return nil
}

// runFrontDoorLift drops the fallback once every recorded command is wired.
func runFrontDoorLift(scope string, args []string) error {
	fs := newFrontDoorFlagSet(scope)
	if help, err := parseFrontDoorFlags(scope, fs, " <dir>", args); err != nil || help {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("%s takes one front door folder", scope)
	}
	path, err := frontdoor.Lift(fs.Arg(0))
	if err != nil {
		return err
	}
	fmt.Printf("Lifted: %s no longer carries the original.\n", path)
	// A completed lift is recorded in upstream's lift format. The Go front door has no unit
	// crates to name, so the units list stays empty; a refused lift never reaches this line.
	audit.Lifted(auditRepoForFrontDoor(fs.Arg(0)), audit.LiftOutcome{Lifted: true})
	return nil
}

// runFrontDoorDrift reports whether the built front-door binary is older than its sources.
func runFrontDoorDrift(scope string, args []string) error {
	fs := newFrontDoorFlagSet(scope)
	binary := fs.String("binary", "", "for drift: built front-door binary")
	if help, err := parseFrontDoorFlags(scope, fs, " <dir> [--binary FILE]", args); err != nil || help {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("%s takes one front door folder", scope)
	}
	d, err := frontdoor.Drift(fs.Arg(0), *binary)
	if err != nil {
		return err
	}
	if d.Stale {
		fmt.Printf("front door is stale: %s\n", d.Reason)
		return nil
	}
	fmt.Printf("front door is current: %s\n", d.Reason)
	return nil
}

// frontDoorServeOptions is the parsed form of front-door serve. The original command is the
// --command program followed by the positionals after the front door folder; those words may
// contain "{port}", which StartOriginalProcess replaces with the private loopback port.
type frontDoorServeOptions struct {
	frontDoor string
	command   []string
	workdir   string
	listen    string

	readyRequest string
	readyTimeout time.Duration
	probeTimeout time.Duration
	pollInterval time.Duration
	drain        time.Duration

	journal     string
	fallbackLog string
	maxBody     int64
}

// runFrontDoorServe serves the original through the HTTP front door until interrupt.
func runFrontDoorServe(scope string, args []string) error {
	opts, help, err := parseFrontDoorServe(scope, args)
	if err != nil || help {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), frontDoorServeSignals()...)
	defer stop()
	return serveFrontDoor(ctx, scope, opts)
}

// serveFrontDoor is runFrontDoorServe with the caller's cancellation context, so tests and
// other callers can stop the server without sending a process signal.
func serveFrontDoor(ctx context.Context, scope string, opts frontDoorServeOptions) error {
	server, err := frontdoor.StartServer(ctx, frontdoor.ServerOptions{
		FrontDoor:       opts.frontDoor,
		Command:         opts.command,
		Dir:             opts.workdir,
		Listen:          opts.listen,
		ReadyRequest:    opts.readyRequest,
		ReadyTimeout:    opts.readyTimeout,
		ProbeTimeout:    opts.probeTimeout,
		PollInterval:    opts.pollInterval,
		Drain:           opts.drain,
		JournalPath:     opts.journal,
		FallbackLogPath: opts.fallbackLog,
		MaxBodyBytes:    opts.maxBody,
	})
	if err != nil {
		return err
	}
	fmt.Printf("front door serving %s on http://%s (loopback only)\n", opts.frontDoor, server.Addr())
	if err := server.Wait(); err != nil {
		return fmt.Errorf("%s: %w", scope, err)
	}
	return nil
}

// parseFrontDoorServe parses front-door serve and keeps the legacy wire --command untouched:
// here --command names the original program, while the remaining positionals are its fixed argv.
func parseFrontDoorServe(scope string, args []string) (frontDoorServeOptions, bool, error) {
	fs := newFrontDoorFlagSet(scope)
	command := fs.String("command", "", "original server program; positionals after <dir> are its fixed arguments (use {port} for the selected port)")
	listen := fs.String("listen", "127.0.0.1:0", "loopback address for the front door; wildcard and other hosts are refused")
	workdir := fs.String("workdir", "", "original server working directory; defaults to the current directory")
	readyRequest := fs.String("ready-request", "", "HTTP readiness request for the original, e.g. \"GET /health\"; empty probes TCP")
	readyTimeout := fs.Duration("ready-timeout", frontdoor.DefaultOriginalReadyTimeout, "how long to wait for the original to become ready")
	probeTimeout := fs.Duration("probe-timeout", frontdoor.DefaultOriginalProbeTimeout, "bound for each readiness probe")
	pollInterval := fs.Duration("poll-interval", frontdoor.DefaultOriginalPollInterval, "pause between failed readiness probes")
	drain := fs.Duration("drain", frontdoor.DefaultHTTPDrain, "graceful shutdown bound for open responses")
	journal := fs.String("journal", "", "path for the bounded JSON fallback journal; empty uses "+frontdoor.FallbackJournalEnv)
	fallbackLog := fs.String("fallback-log", "", "path for the fallback text log; empty uses "+frontdoor.FallbackLogEnv)
	maxBody := fs.Int64("max-body-bytes", 0, "largest forwarded request body; zero uses the built-in 64 MiB bound, negative leaves it unbounded")
	if help, err := parseFrontDoorFlags(scope, fs, " <dir> --command CMD [-- original args...]", args); err != nil || help {
		return frontDoorServeOptions{}, help, err
	}
	if fs.NArg() < 1 || *command == "" {
		return frontDoorServeOptions{}, false, fmt.Errorf("%s needs one front door folder and --command CMD", scope)
	}
	commandWords := append([]string{*command}, fs.Args()[1:]...)
	return frontDoorServeOptions{
		frontDoor:    fs.Arg(0),
		command:      commandWords,
		workdir:      *workdir,
		listen:       *listen,
		readyRequest: *readyRequest,
		readyTimeout: *readyTimeout,
		probeTimeout: *probeTimeout,
		pollInterval: *pollInterval,
		drain:        *drain,
		journal:      *journal,
		fallbackLog:  *fallbackLog,
		maxBody:      *maxBody,
	}, false, nil
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// handlerName turns a command key into a Go identifier the wire step can name.
func handlerName(key string) string {
	var b strings.Builder
	for _, r := range key {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "run"
	}
	return "run" + strings.ToUpper(b.String()[:1]) + b.String()[1:]
}

// runWasm builds the port as a WebAssembly reactor plus its wrapper.
func runWasm(args []string) error {
	fs := newFlagSet("wasm")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("wasm takes one crate folder")
	}
	dir := fs.Arg(0)
	m, err := readManifest(dir)
	if err != nil {
		return err
	}
	var typed []wasmbridge.Export
	for _, e := range m.Exports {
		if e.Blocked != "" {
			continue
		}
		typed = append(typed, wasmbridge.Export{Name: e.Name, Params: e.Params, Returns: e.Returns})
	}
	files, err := wasmbridge.Run(wasmbridge.Options{
		CrateDir: dir, Crate: m.Crate, Exports: m.Names(), Typed: typed,
	})
	if err != nil {
		return err
	}
	fmt.Printf("Built the WebAssembly port for %d export(s):\n", len(m.Names()))
	for _, f := range files {
		if info, err := os.Stat(f); err == nil {
			fmt.Printf("  %s (%s)\n", filepath.Base(f), sizeText(info.Size()))
			continue
		}
		fmt.Printf("  %s\n", f)
	}
	fmt.Println("`index.wasm.mjs` calls it in-process: no pipe, no addon, one function call per call.")
	return nil
}

// knownDiff is one accepted difference between the recording and the port: the exact call, and why it is
// accepted. The file sits beside cases.jsonl. An entry that no longer mismatches is stale and fails the gate:
// otherwise a fixed difference would stay accepted forever.
type knownDiff struct {
	Fn   string `json:"fn"`
	Args []any  `json:"args"`
	Why  string `json:"why"`
}

// loadKnownDiffs reads known-diffs.json, or returns nil when the crate has none.
func loadKnownDiffs(crateDir string) (map[string]string, error) {
	entries, err := loadKnownDiffEntries(crateDir)
	if err != nil {
		return nil, err
	}
	if entries == nil {
		return nil, nil
	}
	out := make(map[string]string, len(entries))
	for _, d := range entries {
		out[diff.CallKey(d.Fn, d.Args)] = d.Why
	}
	return out, nil
}

// loadKnownDiffState reads each accepted difference once, returning both the call lookup the
// replay uses and the reason-independent permission identities the review baseline records.
func loadKnownDiffState(crateDir string) (map[string]string, []string, error) {
	entries, err := loadKnownDiffEntries(crateDir)
	if err != nil {
		return nil, nil, err
	}
	known := make(map[string]string, len(entries))
	ids := make([]string, 0, len(entries))
	for _, d := range entries {
		known[diff.CallKey(d.Fn, d.Args)] = d.Why
		ids = append(ids, knownDiffID(d))
	}
	jsonl, err := loadKnownDiffJSONLIDs(crateDir)
	if err != nil {
		return nil, nil, err
	}
	ids = append(ids, jsonl...)
	sort.Strings(ids)
	return known, ids, nil
}

func loadKnownDiffEntries(crateDir string) ([]knownDiff, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "known-diffs.json"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := rejectDuplicateJSONKeys(raw); err != nil {
		return nil, fmt.Errorf("known-diffs.json: %w", err)
	}
	var rawList []struct {
		Fn   *string `json:"fn"`
		Args *[]any  `json:"args"`
		Why  *string `json:"why"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rawList); err != nil {
		return nil, fmt.Errorf("known-diffs.json: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("known-diffs.json: trailing data after the entry list")
		}
		return nil, fmt.Errorf("known-diffs.json: %w", err)
	}
	entries := make([]knownDiff, 0, len(rawList))
	seen := map[string]bool{}
	for _, d := range rawList {
		if d.Fn == nil || strings.TrimSpace(*d.Fn) == "" {
			return nil, fmt.Errorf("known-diffs.json: an entry has no fn")
		}
		if d.Args == nil {
			return nil, fmt.Errorf("known-diffs.json: the entry for %s is missing args (use [] for a zero-argument call)", *d.Fn)
		}
		if d.Why == nil || strings.TrimSpace(*d.Why) == "" {
			return nil, fmt.Errorf("known-diffs.json: the entry for %s has no why", *d.Fn)
		}
		key := diff.CallKey(*d.Fn, *d.Args)
		if seen[key] {
			return nil, fmt.Errorf("known-diffs.json: duplicate entry for %s", *d.Fn)
		}
		seen[key] = true
		entries = append(entries, knownDiff{Fn: *d.Fn, Args: *d.Args, Why: *d.Why})
	}
	return entries, nil
}

// coverageUnitPath resolves the recorded unit id (manifest.unit, relative to the repository root) by walking
// up from the crate directory until the file exists.
func coverageUnitPath(crateDir string) string {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return ""
	}
	var m struct {
		Unit string `json:"unit"`
	}
	if json.Unmarshal(raw, &m) != nil || strings.TrimSpace(m.Unit) == "" {
		return ""
	}
	if filepath.IsAbs(m.Unit) {
		if st, err := os.Stat(m.Unit); err == nil && !st.IsDir() {
			return m.Unit
		}
		return ""
	}
	dir := crateDir
	for i := 0; i < 10; i++ {
		cand := filepath.Join(dir, filepath.FromSlash(m.Unit))
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

// checkCoverageFresh rejects a coverage.json whose recorded unit hash no longer matches the source. Older
// crates without a sha256 field keep their previous behavior.
func checkCoverageFresh(crateDir string) error {
	raw, err := os.ReadFile(filepath.Join(crateDir, "coverage.json"))
	if err != nil {
		return nil
	}
	var cov struct {
		SHA256   string `json:"sha256"`
		Measured bool   `json:"measured"`
	}
	if json.Unmarshal(raw, &cov) != nil || cov.SHA256 == "" || !cov.Measured {
		return nil
	}
	unit := coverageUnitPath(crateDir)
	if unit == "" {
		return fmt.Errorf("gate: stale coverage: cannot locate the recorded unit to verify coverage.json — re-run record")
	}
	src, err := os.ReadFile(unit)
	if err != nil {
		return fmt.Errorf("gate: stale coverage: cannot read %s to verify coverage.json: %w", unit, err)
	}
	sum := sha256.Sum256(src)
	got := hex.EncodeToString(sum[:])
	if got != cov.SHA256 {
		return fmt.Errorf("gate: stale coverage: coverage.json was recorded for a different version of %s — re-run record", unit)
	}
	return nil
}

// rejectDuplicateJSONKeys rejects objects with duplicate members. encoding/json otherwise keeps the last
// value, so a duplicated "args" or "why" can silently change a known-diff entry.
func rejectDuplicateJSONKeys(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var walk func() error
	walk = func() error {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		delim, ok := tok.(json.Delim)
		if !ok {
			return nil
		}
		switch delim {
		case '{':
			seen := map[string]bool{}
			for dec.More() {
				keyTok, err := dec.Token()
				if err != nil {
					return err
				}
				key, ok := keyTok.(string)
				if !ok {
					return fmt.Errorf("object key is not a string")
				}
				if seen[key] {
					return fmt.Errorf("duplicate key %q", key)
				}
				seen[key] = true
				if err := walk(); err != nil {
					return err
				}
			}
			_, err = dec.Token()
			return err
		case '[':
			for dec.More() {
				if err := walk(); err != nil {
					return err
				}
			}
			_, err = dec.Token()
			return err
		}
		return nil
	}
	if err := walk(); err != nil {
		return err
	}
	if dec.More() {
		return fmt.Errorf("trailing data after the JSON value")
	}
	return nil
}

// checkCasesFresh verifies that cases.jsonl still matches the cases_sha256 recorded by the last record.
// Older recordings have no cases_sha256 field and keep working; a changed case table (the prompt's "改
// cases") otherwise lets a wrong port look green.
func checkCasesFresh(crateDir string) error {
	raw, err := os.ReadFile(filepath.Join(crateDir, "recorded-from.json"))
	if err != nil {
		return nil
	}
	var meta struct {
		CasesSHA256 string `json:"cases_sha256"`
	}
	if json.Unmarshal(raw, &meta) != nil || meta.CasesSHA256 == "" {
		return nil
	}
	casesPath := filepath.Join(crateDir, "cases.jsonl")
	got, err := record.FingerprintOf(casesPath)
	if err != nil {
		return fmt.Errorf("gate: stale cases: cannot read cases.jsonl to verify the recording: %w", err)
	}
	if got != meta.CasesSHA256 {
		return fmt.Errorf("gate: stale cases: cases.jsonl changed since record (sha256 mismatch) — re-record or restore the recorded cases")
	}
	return nil
}

// checkRecordingFresh verifies that the recorded unit still has the fingerprint written by the last record.
// The source changing without a new record makes every recorded case stale even if the port is unchanged.
func checkRecordingFresh(crateDir string) error {
	raw, err := os.ReadFile(filepath.Join(crateDir, "recorded-from.json"))
	if err != nil {
		return nil
	}
	var meta struct {
		SHA256      string `json:"sha256"`
		Unit        string `json:"unit"`
		SourceFiles []struct {
			Path   string `json:"path"`
			SHA256 string `json:"sha256"`
		} `json:"source_files"`
	}
	if json.Unmarshal(raw, &meta) != nil || strings.TrimSpace(meta.SHA256) == "" {
		return nil
	}
	unit := strings.TrimSpace(meta.Unit)
	if unit == "" {
		return fmt.Errorf("gate: stale recording: recorded-from.json has no unit — re-record")
	}
	cleanUnit := filepath.ToSlash(filepath.Clean(unit))
	if filepath.IsAbs(unit) || cleanUnit == ".." || strings.HasPrefix(cleanUnit, "../") {
		return fmt.Errorf("gate: stale recording: recorded-from.json unit path %q is not relative — re-record", unit)
	}
	if len(meta.SourceFiles) > 0 {
		files := make([]string, 0, len(meta.SourceFiles))
		for _, f := range meta.SourceFiles {
			files = append(files, f.Path)
		}
		root := crateDir
		for i := 0; i < 10; i++ {
			if st, err := os.Stat(filepath.Join(root, filepath.FromSlash(files[0]))); err == nil && !st.IsDir() {
				break
			}
			parent := filepath.Dir(root)
			if parent == root {
				return fmt.Errorf("gate: stale recording: cannot locate Go package files for %s — re-record", unit)
			}
			root = parent
		}
		_, got, err := record.FingerprintSources(root, files)
		if err != nil {
			return fmt.Errorf("gate: stale recording: cannot verify Go package %s: %w", unit, err)
		}
		if got != meta.SHA256 {
			return fmt.Errorf("gate: stale recording: Go package %s changed since record (fingerprint mismatch) — re-record", unit)
		}
		return nil
	}
	var unitPath string
	dir := crateDir
	for i := 0; i < 10; i++ {
		cand := filepath.Join(dir, filepath.FromSlash(unit))
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			unitPath = cand
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	if unitPath == "" {
		return fmt.Errorf("gate: stale recording: cannot locate recorded unit %s — re-record", unit)
	}
	got, err := record.FingerprintOf(unitPath)
	if err != nil {
		return fmt.Errorf("gate: stale recording: cannot read %s to verify the recording: %w", unitPath, err)
	}
	if got != meta.SHA256 {
		return fmt.Errorf("gate: stale recording: %s changed since record (fingerprint mismatch) — re-record", unit)
	}
	return nil
}

// checkManifestFresh verifies that golang-anything.json still matches the manifest_sha256 written by the
// last record. Editing the manifest can drop exports from the gate's required set.
func checkManifestFresh(crateDir string) error {
	raw, err := os.ReadFile(filepath.Join(crateDir, "recorded-from.json"))
	if err != nil {
		return nil
	}
	var meta struct {
		ManifestSHA256 string `json:"manifest_sha256"`
		Unit           string `json:"unit"`
	}
	if json.Unmarshal(raw, &meta) != nil || meta.ManifestSHA256 == "" {
		return nil
	}
	manifestPath := filepath.Join(crateDir, "golang-anything.json")
	manifestRaw, err := os.ReadFile(manifestPath)
	if err != nil {
		return fmt.Errorf("gate: stale manifest: cannot read golang-anything.json to verify the recording: %w", err)
	}
	var m struct {
		Crate   string   `json:"crate"`
		Unit    string   `json:"unit"`
		Files   []string `json:"files"`
		Exports []struct {
			Name string `json:"name"`
		} `json:"exports"`
	}
	manifestParsed := json.Unmarshal(manifestRaw, &m) == nil
	if manifestParsed && m.Unit != "" {
		if clean := filepath.ToSlash(filepath.Clean(m.Unit)); filepath.IsAbs(m.Unit) || clean == ".." || strings.HasPrefix(clean, "../") {
			return fmt.Errorf("gate: stale manifest: golang-anything.json has unsafe unit path %q — re-record", m.Unit)
		}
	}
	if meta.Unit != "" && manifestParsed && m.Unit != "" && m.Unit != meta.Unit {
		return fmt.Errorf("gate: stale manifest: golang-anything.json unit %q does not match recorded-from unit %q — re-record", m.Unit, meta.Unit)
	}
	if manifestParsed {
		seenExports := map[string]bool{}
		for _, e := range m.Exports {
			if e.Name == "" {
				return fmt.Errorf("gate: stale manifest: golang-anything.json has an empty export name — re-record")
			}
			if e.Name != strings.TrimSpace(e.Name) {
				return fmt.Errorf("gate: stale manifest: golang-anything.json export name %q has surrounding whitespace — re-record", e.Name)
			}
			if seenExports[e.Name] {
				return fmt.Errorf("gate: stale manifest: golang-anything.json repeats export %q — re-record", e.Name)
			}
			seenExports[e.Name] = true
		}
	}
	if manifestParsed && m.Unit != "" {
		listed := false
		unitClean := filepath.ToSlash(filepath.Clean(m.Unit))
		seen := map[string]bool{}
		for _, f := range m.Files {
			clean := filepath.ToSlash(filepath.Clean(f))
			if f == "" || filepath.IsAbs(f) || clean == ".." || strings.HasPrefix(clean, "../") {
				return fmt.Errorf("gate: stale manifest: golang-anything.json has unsafe file path %q — re-record", f)
			}
			if seen[f] {
				return fmt.Errorf("gate: stale manifest: golang-anything.json repeats file %q — re-record", f)
			}
			seen[f] = true
			if f == m.Unit || (unitClean != "" && filepath.ToSlash(filepath.Dir(clean)) == unitClean) {
				listed = true
			}
		}
		if !listed {
			return fmt.Errorf("gate: stale manifest: golang-anything.json files do not include its unit %q — re-record", m.Unit)
		}
	}
	if manifestParsed && m.Crate != "" {
		if want, ok := record.CratePathFromModule(crateDir); ok && m.Crate != want {
			return fmt.Errorf("gate: stale manifest: golang-anything.json crate %q does not match module path %q — re-scaffold", m.Crate, want)
		}
	}
	got, err := record.FingerprintOf(manifestPath)
	if err != nil {
		return fmt.Errorf("gate: stale manifest: cannot read golang-anything.json to verify the recording: %w", err)
	}
	if got != meta.ManifestSHA256 {
		return fmt.Errorf("gate: stale manifest: golang-anything.json changed since record (fingerprint mismatch) — re-record")
	}
	return nil
}

// checkDriverFresh verifies the generated cmd/godriver/main.go against the driver_sha256 stored by record.
// The driver reads the cases and calls the port; editing it could bypass the port without tripping the
// cheat guard, which intentionally skips generated cmd drivers.
func checkDriverFresh(crateDir string) error {
	driverPath := filepath.Join(crateDir, "cmd", "godriver", "main.go")
	if driverRaw, err := os.ReadFile(driverPath); err == nil {
		if manifestRaw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json")); err == nil {
			var m struct {
				Crate string `json:"crate"`
			}
			if json.Unmarshal(manifestRaw, &m) == nil {
				if m.Crate == "" {
					return fmt.Errorf("gate: stale manifest: golang-anything.json has no crate — re-scaffold")
				}
				if string(driverRaw) != scaffold.DriverSource(m.Crate) {
					return fmt.Errorf("gate: stale driver: cmd/godriver/main.go does not match the generated driver — re-scaffold")
				}
			}
		}
	}
	raw, err := os.ReadFile(filepath.Join(crateDir, "recorded-from.json"))
	if err != nil {
		return nil
	}
	var meta struct {
		DriverSHA256 string `json:"driver_sha256"`
	}
	if json.Unmarshal(raw, &meta) != nil || meta.DriverSHA256 == "" {
		return nil
	}
	got, err := record.FingerprintOf(driverPath)
	if err != nil {
		return fmt.Errorf("gate: stale driver: cannot read cmd/godriver/main.go to verify the recording: %w", err)
	}
	if got != meta.DriverSHA256 {
		return fmt.Errorf("gate: stale driver: cmd/godriver/main.go changed since record (fingerprint mismatch) — re-record")
	}
	return nil
}

// checkAnswerFresh compares answer.go with the bridge template. The helper is compiled into the port
// package and carries Call/invoke/safeCall; an edited copy can bypass port dispatch.
func checkAnswerFresh(crateDir string) error {
	path := filepath.Join(crateDir, "answer.go")
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	if string(raw) != bridge.AnswerSource() {
		return fmt.Errorf("gate: stale generated file: answer.go does not match the bridge template — run bridge")
	}
	return nil
}

// checkWireFresh compares wire.go with the scaffold template. The codec marks NaN/Infinity/-0/undefined
// and UTF-16; an edited copy can rewrite recorded arguments or answers before the port sees them.
func checkWireFresh(crateDir string) error {
	path := filepath.Join(crateDir, "wire.go")
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	if string(raw) != scaffold.WireSource() {
		return fmt.Errorf("gate: stale generated file: wire.go does not match the scaffold template — re-scaffold")
	}
	return nil
}

// checkControlFresh compares cmd/portctl/main.go with the bridge template. The CLI `check` uses portctl;
// an edited copy could report answers the port never produced even when gate's diff passed.
func checkControlFresh(crateDir string) error {
	path := filepath.Join(crateDir, "cmd", "portctl", "main.go")
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	manifestRaw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return nil
	}
	var m struct {
		Crate string `json:"crate"`
	}
	if json.Unmarshal(manifestRaw, &m) != nil {
		return nil
	}
	if m.Crate == "" {
		return fmt.Errorf("gate: stale manifest: golang-anything.json has no crate — re-scaffold")
	}
	if string(raw) != bridge.ControlSource(m.Crate) {
		return fmt.Errorf("gate: stale generated file: cmd/portctl/main.go does not match the bridge template — run bridge")
	}
	return nil
}

// checkWasmSupportFresh compares wasm_support.go with the wasmbridge template for the manifest's
// typed exports. The wasm wrapper calls port functions directly; an edited support file could lie
// about the call path even when the native gate passes.
func checkWasmSupportFresh(crateDir string) error {
	path := filepath.Join(crateDir, "wasm_support.go")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	manifestRaw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return nil
	}
	var m struct {
		Exports []struct {
			Name    string   `json:"name"`
			Params  []string `json:"params"`
			Returns string   `json:"returns"`
			Blocked string   `json:"blocked"`
		} `json:"exports"`
	}
	if json.Unmarshal(manifestRaw, &m) != nil {
		return nil
	}
	typed := make([]wasmbridge.Export, 0, len(m.Exports))
	for _, e := range m.Exports {
		if e.Blocked != "" {
			continue
		}
		typed = append(typed, wasmbridge.Export{Name: e.Name, Params: e.Params, Returns: e.Returns})
	}
	if string(raw) != wasmbridge.SupportSource(crateDir, typed) {
		return fmt.Errorf("gate: stale generated file: wasm_support.go does not match the wasmbridge template — run wasm")
	}
	return nil
}

// checkWasmMainFresh compares cmd/portwasm/main.go with the wasmbridge module template and manifest crate.
func checkWasmMainFresh(crateDir string) error {
	path := filepath.Join(crateDir, "cmd", "portwasm", "main.go")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	manifestRaw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return nil
	}
	var m struct {
		Crate   string `json:"crate"`
		Exports []struct {
			Name    string   `json:"name"`
			Params  []string `json:"params"`
			Returns string   `json:"returns"`
			Blocked string   `json:"blocked"`
		} `json:"exports"`
	}
	if json.Unmarshal(manifestRaw, &m) != nil || m.Crate == "" {
		return nil
	}
	typed := make([]wasmbridge.Export, 0, len(m.Exports))
	for _, e := range m.Exports {
		if e.Blocked != "" {
			continue
		}
		typed = append(typed, wasmbridge.Export{Name: e.Name, Params: e.Params, Returns: e.Returns})
	}
	if string(raw) != wasmbridge.ModuleSource(crateDir, m.Crate, typed) {
		return fmt.Errorf("gate: stale generated file: cmd/portwasm/main.go does not match the wasmbridge template — run wasm")
	}
	return nil
}

// checkWasmWrapperFresh compares index.wasm.mjs with the wasmbridge wrapper template and the manifest's
// export names/typed shapes.
func checkWasmWrapperFresh(crateDir string) error {
	path := filepath.Join(crateDir, "index.wasm.mjs")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	manifestRaw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return nil
	}
	var m struct {
		Exports []struct {
			Name    string   `json:"name"`
			Params  []string `json:"params"`
			Returns string   `json:"returns"`
			Blocked string   `json:"blocked"`
		} `json:"exports"`
	}
	if json.Unmarshal(manifestRaw, &m) != nil {
		return nil
	}
	names := make([]string, 0, len(m.Exports))
	typed := make([]wasmbridge.Export, 0, len(m.Exports))
	for _, e := range m.Exports {
		names = append(names, e.Name)
		if e.Blocked != "" {
			continue
		}
		typed = append(typed, wasmbridge.Export{Name: e.Name, Params: e.Params, Returns: e.Returns})
	}
	if string(raw) != wasmbridge.WrapperSource(crateDir, names, typed) {
		return fmt.Errorf("gate: stale generated file: index.wasm.mjs does not match the wasmbridge template — run wasm")
	}
	return nil
}

// checkIndexFresh compares index.cjs with the bridge template and the manifest export names.
func checkIndexFresh(crateDir string) error {
	path := filepath.Join(crateDir, "index.cjs")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	manifestRaw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return nil
	}
	var m struct {
		Exports []struct {
			Name    string `json:"name"`
			Blocked string `json:"blocked"`
		} `json:"exports"`
	}
	if json.Unmarshal(manifestRaw, &m) != nil {
		return nil
	}
	names := make([]string, 0, len(m.Exports))
	for _, e := range m.Exports {
		if e.Blocked != "" {
			continue
		}
		names = append(names, e.Name)
	}
	if string(raw) != bridge.IndexSource(names) {
		return fmt.Errorf("gate: stale generated file: index.cjs does not match the bridge template — run bridge")
	}
	return nil
}

// checkPythonFresh compares port.py with the bridge template and the manifest's non-blocked exports.
func checkPythonFresh(crateDir string) error {
	path := filepath.Join(crateDir, "port.py")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	manifestRaw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return nil
	}
	var m struct {
		Exports []struct {
			Name    string `json:"name"`
			Blocked string `json:"blocked"`
		} `json:"exports"`
	}
	if json.Unmarshal(manifestRaw, &m) != nil {
		return nil
	}
	names := make([]string, 0, len(m.Exports))
	for _, e := range m.Exports {
		if e.Blocked != "" {
			continue
		}
		names = append(names, e.Name)
	}
	if string(raw) != bridge.PythonSource(names) {
		return fmt.Errorf("gate: stale generated file: port.py does not match the bridge template — run bridge")
	}
	return nil
}

// checkRubyFresh compares port.rb with the bridge template and the manifest's non-blocked exports.
func checkRubyFresh(crateDir string) error {
	path := filepath.Join(crateDir, "port.rb")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	manifestRaw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return nil
	}
	var m struct {
		Exports []struct {
			Name    string `json:"name"`
			Blocked string `json:"blocked"`
		} `json:"exports"`
	}
	if json.Unmarshal(manifestRaw, &m) != nil {
		return nil
	}
	names := make([]string, 0, len(m.Exports))
	for _, e := range m.Exports {
		if e.Blocked != "" {
			continue
		}
		names = append(names, e.Name)
	}
	if string(raw) != bridge.RubySource(names) {
		return fmt.Errorf("gate: stale generated file: port.rb does not match the bridge template — run bridge")
	}
	return nil
}

// checkBashFresh compares port.sh with the bridge Bash template.
func checkBashFresh(crateDir string) error {
	path := filepath.Join(crateDir, "port.sh")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if string(raw) != bridge.BashSource() {
		return fmt.Errorf("gate: stale generated file: port.sh does not match the bridge template — run bridge")
	}
	return nil
}

// checkElixirBridgeFresh compares port.exs with the bridge template and manifest exports.
func checkElixirBridgeFresh(crateDir string) error {
	path := filepath.Join(crateDir, "port.exs")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	names, ok := bridgeManifestNames(crateDir)
	if !ok {
		return nil
	}
	if string(raw) != bridge.ElixirSource(names) {
		return fmt.Errorf("gate: stale generated file: port.exs does not match the bridge template — run bridge")
	}
	return nil
}

// checkScalaBridgeFresh compares Port.scala with the bridge template and manifest exports.
func checkScalaBridgeFresh(crateDir string) error {
	path := filepath.Join(crateDir, "Port.scala")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	names, ok := bridgeManifestNames(crateDir)
	if !ok {
		return nil
	}
	if string(raw) != bridge.ScalaSource(names) {
		return fmt.Errorf("gate: stale generated file: Port.scala does not match the bridge template — run bridge")
	}
	return nil
}

// bridgeManifestNames lists non-blocked manifest exports for generated wrapper checks.
func bridgeManifestNames(crateDir string) ([]string, bool) {
	manifestRaw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return nil, false
	}
	var m struct {
		Exports []struct {
			Name    string `json:"name"`
			Blocked string `json:"blocked"`
		} `json:"exports"`
	}
	if json.Unmarshal(manifestRaw, &m) != nil {
		return nil, false
	}
	names := make([]string, 0, len(m.Exports))
	for _, e := range m.Exports {
		if e.Blocked != "" {
			continue
		}
		names = append(names, e.Name)
	}
	return names, true
}

// checkLuaFresh compares port.lua with the bridge Lua template.
func checkLuaFresh(crateDir string) error {
	path := filepath.Join(crateDir, "port.lua")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if string(raw) != bridge.LuaSource() {
		return fmt.Errorf("gate: stale generated file: port.lua does not match the bridge template — run bridge")
	}
	return nil
}

// checkPHPFresh compares port.php with the bridge template and the manifest's non-blocked exports.
func checkPHPFresh(crateDir string) error {
	path := filepath.Join(crateDir, "port.php")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	manifestRaw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return nil
	}
	var m struct {
		Exports []struct {
			Name    string `json:"name"`
			Blocked string `json:"blocked"`
		} `json:"exports"`
	}
	if json.Unmarshal(manifestRaw, &m) != nil {
		return nil
	}
	names := make([]string, 0, len(m.Exports))
	for _, e := range m.Exports {
		if e.Blocked != "" {
			continue
		}
		names = append(names, e.Name)
	}
	if string(raw) != bridge.PHPSource(names) {
		return fmt.Errorf("gate: stale generated file: port.php does not match the bridge template — run bridge")
	}
	return nil
}

// checkCSharpFresh compares Port.cs with the bridge template and the manifest's non-blocked exports.
func checkCSharpFresh(crateDir string) error {
	path := filepath.Join(crateDir, "Port.cs")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	manifestRaw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return nil
	}
	var m struct {
		Exports []struct {
			Name    string `json:"name"`
			Blocked string `json:"blocked"`
		} `json:"exports"`
	}
	if json.Unmarshal(manifestRaw, &m) != nil {
		return nil
	}
	names := make([]string, 0, len(m.Exports))
	for _, e := range m.Exports {
		if e.Blocked != "" {
			continue
		}
		names = append(names, e.Name)
	}
	if string(raw) != bridge.CSharpSource(names) {
		return fmt.Errorf("gate: stale generated file: Port.cs does not match the bridge template — run bridge")
	}
	return nil
}

// checkJavaFresh compares Port.java with the bridge template and the manifest's non-blocked exports.
func checkJavaFresh(crateDir string) error {
	path := filepath.Join(crateDir, "Port.java")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	manifestRaw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return nil
	}
	var m struct {
		Exports []struct {
			Name    string `json:"name"`
			Blocked string `json:"blocked"`
		} `json:"exports"`
	}
	if json.Unmarshal(manifestRaw, &m) != nil {
		return nil
	}
	names := make([]string, 0, len(m.Exports))
	for _, e := range m.Exports {
		if e.Blocked != "" {
			continue
		}
		names = append(names, e.Name)
	}
	if string(raw) != bridge.JavaSource(names) {
		return fmt.Errorf("gate: stale generated file: Port.java does not match the bridge template — run bridge")
	}
	return nil
}

// checkKotlinFresh compares Port.kt with the bridge template and the manifest's non-blocked exports.
func checkKotlinFresh(crateDir string) error {
	path := filepath.Join(crateDir, "Port.kt")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	manifestRaw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return nil
	}
	var m struct {
		Exports []struct {
			Name    string `json:"name"`
			Blocked string `json:"blocked"`
		} `json:"exports"`
	}
	if json.Unmarshal(manifestRaw, &m) != nil {
		return nil
	}
	names := make([]string, 0, len(m.Exports))
	for _, e := range m.Exports {
		if e.Blocked != "" {
			continue
		}
		names = append(names, e.Name)
	}
	if string(raw) != bridge.KotlinSource(names) {
		return fmt.Errorf("gate: stale generated file: Port.kt does not match the bridge template — run bridge")
	}
	return nil
}

// checkPowerShellFresh compares port.ps1 with the bridge template and the manifest's non-blocked exports.
func checkPowerShellFresh(crateDir string) error {
	path := filepath.Join(crateDir, "port.ps1")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	manifestRaw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return nil
	}
	var m struct {
		Exports []struct {
			Name    string `json:"name"`
			Blocked string `json:"blocked"`
		} `json:"exports"`
	}
	if json.Unmarshal(manifestRaw, &m) != nil {
		return nil
	}
	names := make([]string, 0, len(m.Exports))
	for _, e := range m.Exports {
		if e.Blocked != "" {
			continue
		}
		names = append(names, e.Name)
	}
	if string(raw) != bridge.PowerShellSource(names) {
		return fmt.Errorf("gate: stale generated file: port.ps1 does not match the bridge template — run bridge")
	}
	return nil
}

// checkSwiftFresh compares Port.swift with the bridge template and the manifest's non-blocked exports.
func checkSwiftFresh(crateDir string) error {
	path := filepath.Join(crateDir, "Port.swift")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	manifestRaw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return nil
	}
	var m struct {
		Exports []struct {
			Name    string `json:"name"`
			Blocked string `json:"blocked"`
		} `json:"exports"`
	}
	if json.Unmarshal(manifestRaw, &m) != nil {
		return nil
	}
	names := make([]string, 0, len(m.Exports))
	for _, e := range m.Exports {
		if e.Blocked != "" {
			continue
		}
		names = append(names, e.Name)
	}
	if string(raw) != bridge.SwiftSource(names) {
		return fmt.Errorf("gate: stale generated file: Port.swift does not match the bridge template — run bridge")
	}
	return nil
}

// checkGobenchFresh compares cmd/gobench/main.go with the bench template (typed or registry fallback).
func checkGobenchFresh(crateDir string) error {
	path := filepath.Join(crateDir, "cmd", "gobench", "main.go")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	manifestRaw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return nil
	}
	var m struct {
		Crate   string `json:"crate"`
		Unit    string `json:"unit"`
		Exports []struct {
			Name    string   `json:"name"`
			Params  []string `json:"params"`
			Returns string   `json:"returns"`
			Blocked string   `json:"blocked"`
		} `json:"exports"`
	}
	if json.Unmarshal(manifestRaw, &m) != nil {
		return nil
	}
	typed := make([]bench.Export, 0, len(m.Exports))
	for _, e := range m.Exports {
		if e.Blocked != "" {
			continue
		}
		typed = append(typed, bench.Export{Name: e.Name, Params: e.Params, Returns: e.Returns})
	}
	if string(raw) != bench.GobenchSource(m.Crate, m.Unit, typed) && string(raw) != bench.GobenchPlainSource(m.Crate, m.Unit) {
		return fmt.Errorf("gate: stale generated file: cmd/gobench/main.go does not match the bench template — run bench")
	}
	return nil
}

// checkPortlibFresh compares cmd/portlib/main.go with the fastbridge template and manifest crate.
func checkPortlibFresh(crateDir string) error {
	path := filepath.Join(crateDir, "cmd", "portlib", "main.go")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	manifestRaw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return nil
	}
	var m struct {
		Crate string `json:"crate"`
	}
	if json.Unmarshal(manifestRaw, &m) != nil || m.Crate == "" {
		return nil
	}
	if string(raw) != fastbridge.LibSource(m.Crate) {
		return fmt.Errorf("gate: stale generated file: cmd/portlib/main.go does not match the fastbridge template — run build --fast")
	}
	return nil
}

// checkAddonFresh compares work/addon.c with the fastbridge N-API template when the file exists.
func checkAddonFresh(crateDir string) error {
	path := filepath.Join(crateDir, "work", "addon.c")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if string(raw) != fastbridge.AddonSource() {
		return fmt.Errorf("gate: stale generated file: work/addon.c does not match the fastbridge template — run build --fast")
	}
	return nil
}
