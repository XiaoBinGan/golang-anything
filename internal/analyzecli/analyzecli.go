// Package analyzecli implements the analyze command so the full engine and the lean analyze
// binary share one implementation and print identical reports.
package analyzecli

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/delivery"
	"github.com/XiaoBinGan/golang-anything/internal/state"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// Usage is the per-command help text. It is the single copy used by `golang-anything analyze
// --help`, `golang-anything help analyze`, and the lean analyze binary.
const Usage = `Usage:
  golang-anything analyze [--json] [--out FILE|-o FILE] [--lang LANG] [--whole-app]
                          [--detail complete|summary|auto] [--package NAME]...
                          [--include GLOB]... [--exclude GLOB]... [root]
`

// UsageError marks a bad flag combination or value (exit 2, error code usage).
type UsageError struct{ error }

func usageErrorf(format string, args ...any) error {
	return UsageError{fmt.Errorf(format, args...)}
}

func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

type multiValue []string

func (m *multiValue) String() string { return strings.Join(*m, ", ") }
func (m *multiValue) Set(v string) error {
	*m = append(*m, v)
	return nil
}

// parseInterspersedFlags parses known flags wherever they appear before "--", including after
// positional arguments. It mirrors the engine's helper so `analyze . --json` behaves the same.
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
			if j := strings.IndexByte(name, '='); j >= 0 {
				name = name[:j]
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
		return UsageError{err}
	}
	return nil
}

func joinInts(lines []int) string {
	parts := make([]string, len(lines))
	for i, n := range lines {
		parts[i] = fmt.Sprint(n)
	}
	return strings.Join(parts, ", ")
}

// Run executes analyze with the given arguments (without the command name) and writes its report.
func Run(args []string) error {
	fs := newFlagSet("analyze")
	asJSON := fs.Bool("json", false, "print the report as JSON")
	out := fs.String("out", "", "write the report to this file")
	short := fs.String("o", "", "alias for --out")
	wholeApp := fs.Bool("whole-app", false, "also plan entry points, port pieces and decisions for the whole app")
	detailText := fs.String("detail", "complete", "JSON delivery: auto, summary or complete")
	language := fs.String("lang", "", "source language; detected from the repository when omitted")
	var packages, includes, excludes multiValue
	fs.Var(&packages, "package", "plan only this package (its name or folder); repeatable")
	fs.Var(&includes, "include", "plan only files matching this gitignore-style glob; repeatable")
	fs.Var(&excludes, "exclude", "leave out files matching this gitignore-style glob; repeatable")
	if err := parseInterspersedFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return usageErrorf("analyze takes at most one repository root")
	}
	if *language != "" {
		canonical, err := analyze.NormalizeLanguage(*language)
		if err != nil {
			return UsageError{err}
		}
		*language = canonical
	}
	detailSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "detail" {
			detailSet = true
		}
	})
	// Upstream's --detail requires --json: a summary of a Markdown plan would be meaningless.
	if detailSet && !*asJSON {
		return usageErrorf("analyze: --detail requires --json")
	}
	detail, err := delivery.ParseDetail(*detailText)
	if err != nil {
		return UsageError{err}
	}
	root := "."
	if fs.NArg() == 1 {
		root = fs.Arg(0)
	}
	// A CLI analyze is one short-lived process and allocates heavily in go/parser. Go and non-Go
	// parses now overlap, so more syntax trees are live at once than the old sequential walk held.
	// Two is the Go default; the old four was tuned for that sequential walk and let the overlap's
	// peak grow past it. Respect an explicit GOGC from the caller.
	if os.Getenv("GOGC") == "" {
		previous := debug.SetGCPercent(200)
		defer debug.SetGCPercent(previous)
	}
	rep, err := analyze.Run(root)
	if err != nil {
		return err
	}
	if err := analyze.FilterScope(rep, *language, []string(packages), []string(includes), []string(excludes)); err != nil {
		return UsageError{err}
	}
	for _, warning := range analyzeNodeWarnings(rep.Root) {
		fmt.Fprintln(os.Stderr, "warning: "+warning)
	}
	if *wholeApp {
		rep.WholeApp = analyze.PlanWholeApp(root, rep)
	}
	var buf bytes.Buffer
	if *asJSON {
		var payload any = rep
		if detail != delivery.DetailComplete {
			payload, err = delivery.Deliver("analyze", rep, detail, delivery.BudgetFromEnv())
			if err != nil {
				return err
			}
		}
		b, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintln(&buf, string(b))
		outPath := *out
		if outPath == "" {
			outPath = *short
		}
		if outPath != "" {
			return os.WriteFile(outPath, buf.Bytes(), 0o644)
		}
		_, err = os.Stdout.Write(buf.Bytes())
		return err
	}
	fmt.Fprintf(&buf, "# Port plan: %s (%s)\n\n", filepath.Base(rep.Root), rep.Language)
	if len(rep.Unsupported) > 0 {
		kinds := make([]string, 0, len(rep.Unsupported))
		exts := make([]string, 0, len(rep.Unsupported))
		total := 0
		for ext, n := range rep.Unsupported {
			kinds = append(kinds, fmt.Sprintf("%s ×%d", ext, n))
			exts = append(exts, ext)
			total += n
		}
		sort.Strings(kinds)
		fmt.Fprintf(&buf, "%d source file(s) in languages this tool does not read: %s\n"+
			"  it reads %s.\n", total, strings.Join(kinds, ", "), strings.Join(analyze.ReadableExtensions, " "))
		if pending := analyze.Planned(exts); len(pending) > 0 {
			fmt.Fprintf(&buf, "  on the roadmap, grammar already in the parser: %s — see ROADMAP 第六节.\n", strings.Join(pending, ", "))
		}
		fmt.Fprintln(&buf)
	}
	carryable, blocked := 0, 0
	for _, u := range rep.Units {
		free := 0
		for _, e := range u.Exports {
			if e.Blocked == "" {
				free++
			}
		}
		if free > 0 {
			carryable++
		} else {
			blocked++
		}
	}
	if blocked > 0 {
		fmt.Fprintf(&buf, "%d units with something a bridge can carry, %d with only blocked exports.\n\n", carryable, blocked)
	} else {
		fmt.Fprintf(&buf, "%d units with something a bridge can carry.\n\n", carryable)
	}
	fmt.Fprintf(&buf, "| Unit | Lines | Exports | Wave | Readiness | Priority |\n| --- | ---: | ---: | ---: | ---: | ---: |\n")
	for _, u := range rep.Units {
		fmt.Fprintf(&buf, "| `%s` | %d | %d | %d | %d | %d |\n", u.ID, u.Loc, len(u.Exports), u.Wave, u.Readiness, u.Priority)
	}
	if len(rep.StartHere) > 0 {
		fmt.Fprintf(&buf, "\nStart here: %s\n", strings.Join(rep.StartHere, ", "))
	}
	if reasons := rep.Reasons(); len(reasons) > 0 {
		type row struct {
			why string
			n   int
		}
		rows := make([]row, 0, len(reasons))
		for why, n := range reasons {
			rows = append(rows, row{why, n})
		}
		sort.Slice(rows, func(i, j int) bool {
			if rows[i].n != rows[j].n {
				return rows[i].n > rows[j].n
			}
			return rows[i].why < rows[j].why
		})
		fmt.Fprintf(&buf, "\n## Why exports stay behind\n\n| Reason | Exports |\n| --- | ---: |\n")
		for _, r := range rows {
			fmt.Fprintf(&buf, "| %s | %d |\n", r.why, r.n)
		}
	}
	noteLines := 0
	for _, u := range rep.Units {
		if len(u.Notes) > 0 {
			noteLines++
		}
	}
	if noteLines > 0 {
		fmt.Fprintf(&buf, "\n## Notes\n\n")
		for _, u := range rep.Units {
			for _, n := range u.Notes {
				fmt.Fprintf(&buf, "- `%s`: %s\n", u.ID, n)
			}
		}
	}
	for _, u := range rep.Units {
		if len(u.Exports) == 0 {
			continue
		}
		fmt.Fprintf(&buf, "\n## Exports in `%s`\n", u.ID)
		for _, e := range u.Exports {
			var params []string
			for _, p := range e.Params {
				name := p.Name
				if p.Optional {
					name += "?"
				}
				if p.Rest {
					name = "..." + name
				}
				params = append(params, name+": "+p.Type)
			}
			rets := e.Returns
			if rets == "" {
				rets = "any"
			}
			line := fmt.Sprintf("- `%s(%s): %s`", e.Name, strings.Join(params, ", "), rets)
			if e.Method {
				line = fmt.Sprintf("- `%s.%s(...)`", e.Receiver, e.Name)
			}
			if e.Blocked != "" {
				line += " — stays in the original: " + e.Blocked
			}
			if len(e.ThrowLines) > 0 {
				line += fmt.Sprintf(" — %d throw path(s) at %s", len(e.ThrowLines), joinInts(e.ThrowLines))
			}
			fmt.Fprintln(&buf, line)
		}
	}
	for _, u := range rep.Units {
		if len(u.Risks) == 0 {
			continue
		}
		fmt.Fprintf(&buf, "\n## Risks in `%s`\n", u.ID)
		seen := map[string]bool{}
		for _, r := range u.Risks {
			if seen[r.Kind] {
				continue
			}
			seen[r.Kind] = true
			fmt.Fprintf(&buf, "- %s (weight %g): %s\n", r.Kind, r.Weight, strings.Join(r.Lines, ", "))
		}
	}
	if guide := analyze.RenderRiskGuide(rep); guide != "" {
		fmt.Fprintf(&buf, "\n%s", guide)
	}
	fmt.Fprintf(&buf, "\nExports, types and risks come from a tree-sitter parse; a blocked export says why in its details.\n")
	analyze.WriteWholeApp(&buf, rep.WholeApp)
	outPath := *out
	if outPath == "" {
		outPath = *short
	}
	if outPath != "" {
		return os.WriteFile(outPath, buf.Bytes(), 0o644)
	}
	_, err = os.Stdout.Write(buf.Bytes())
	return err
}

func runningNodeVersion() string {
	raw, err := exec.Command("node", "--version").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func requirementParts(results []ts.RequirementResult) (met, missed, unread []string) {
	for _, result := range results {
		label := fmt.Sprintf("`%s` (%s in %s)", result.Spec, result.Source, result.File)
		switch result.Status {
		case ts.RequirementMet:
			met = append(met, label)
		case ts.RequirementMissed:
			missed = append(missed, label)
		default:
			unread = append(unread, label)
		}
	}
	return met, missed, unread
}

func analyzeNodeWarnings(root string) []string {
	if len(ts.Requirements(root)) == 0 {
		return nil
	}
	nodeVersion := runningNodeVersion()
	if nodeVersion == "" {
		return nil
	}
	_, missed, unread := requirementParts(ts.CheckRequirements(root, nodeVersion))
	var warnings []string
	if len(missed) > 0 {
		warnings = append(warnings, "node "+nodeVersion+" does not match "+strings.Join(missed, ", ")+"; put a matching Node first on PATH before recording")
	}
	if len(unread) > 0 {
		warnings = append(warnings, "node "+nodeVersion+": could not read "+strings.Join(unread, ", ")+"; check by hand that it is the version the project asks for")
	}
	return warnings
}

func wantsJSON(args []string) bool {
	for i, arg := range args {
		if arg == "--" {
			args = args[:i]
			break
		}
	}
	for _, arg := range args {
		if arg == "--json" {
			return true
		}
	}
	return false
}

func misplacedFlag(args []string) string {
	valueFlags := map[string]bool{"out": true, "o": true, "detail": true, "lang": true, "package": true, "include": true, "exclude": true}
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
			if !strings.Contains(name, "=") && valueFlags[name] {
				expectValue = true
			}
			continue
		}
		seenPath = true
	}
	return ""
}

func emitErrorJSON(code, message string) {
	env := struct {
		Schema string `json:"schema"`
		Error  struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}{Schema: state.Schema("error")}
	env.Error.Code = code
	env.Error.Message = message
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(env) == nil {
		_, _ = os.Stdout.Write(buf.Bytes())
	}
}

// Main is the lean binary's entry point. args may include the leading "analyze" word because the
// dispatcher execs the binary with the original argument vector.
func Main(args []string) int {
	if len(args) > 0 && args[0] == "analyze" {
		args = args[1:]
	}
	for _, a := range args {
		if a == "--" {
			break
		}
		if a == "--help" || a == "-h" {
			fmt.Print(Usage)
			return 0
		}
	}
	err := Run(args)
	if err == nil {
		return 0
	}
	var ue UsageError
	code := "failed"
	if errors.As(err, &ue) {
		code = "usage"
	} else if strings.Contains(err.Error(), "no such file or directory") {
		code = "not_found"
	}
	message := err.Error()
	if code == "usage" && strings.Contains(message, "takes at most one") {
		if bad := misplacedFlag(args); bad != "" {
			message += "\nthe flag " + bad + " came after an argument; flags go before the paths — see `golang-anything analyze --help`"
		}
	}
	if wantsJSON(args) {
		emitErrorJSON(code, message)
	}
	fmt.Fprintln(os.Stderr, "error:", message)
	return 2
}
