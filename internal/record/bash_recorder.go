package record

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// bashRecorder writes a Bash harness that sources the unit once, calls each planned function with shell
// literals, captures stdout as the answer, and prints the JSONL case shape. Bash has no static parameter
// types or return annotations, so values are strings and errors are a non-zero exit status.
func bashRecorder(plan map[string]planEntry, unitPath string, only map[string]bool, extras ...[]inputCall) string {
	return bashRecorderSource(plan, unitPath, only, true, extras...)
}

// BashCall is one call for BashAnswersSource: the fuzz runner supplies its own call list rather than
// letting the recorder also generate the default literal grid.
type BashCall struct {
	Fn    string
	Args  []any
	Types []string
}

// BashAnswersSource returns a harness that sources the unit and calls exactly the given calls, writing
// JSONL answers to arg[1].
func BashAnswersSource(unitPath string, calls []BashCall) string {
	plan := map[string]planEntry{}
	var extras []inputCall
	for _, c := range calls {
		plan[c.Fn] = planEntry{Types: c.Types}
		extras = append(extras, inputCall{Fn: c.Fn, Args: c.Args})
	}
	return bashRecorderSource(plan, unitPath, nil, false, extras)
}

func bashRecorderSource(plan map[string]planEntry, unitPath string, only map[string]bool, includePlan bool, extras ...[]inputCall) string {
	names := make([]string, 0, len(plan))
	for name := range plan {
		if len(only) > 0 && !only[name] {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("#!/usr/bin/env bash\n")
	b.WriteString("set -u\n")
	b.WriteString("if [ $# -lt 1 ]; then echo 'usage: recorder.sh OUT' >&2; exit 2; fi\n")
	b.WriteString("exec > \"$1\"\n")
	b.WriteString("if [ $# -ge 2 ]; then\n")
	b.WriteString("  exec 3>\"$2\"\n")
	b.WriteString("  BASH_XTRACEFD=3\n")
	b.WriteString("  PS4='@${BASH_SOURCE[0]}:${LINENO}@ '\n")
	b.WriteString("  set -x\n")
	b.WriteString("fi\n")
	b.WriteString("jesc() {\n")
	b.WriteString("  local s=$1\n")
	b.WriteString("  s=${s//\\\\/\\\\\\\\}\n")
	b.WriteString("  s=${s//\\\"/\\\\\\\"}\n")
	b.WriteString("  s=${s//$'\\n'/\\\\n}\n")
	b.WriteString("  s=${s//$'\\r'/\\\\r}\n")
	b.WriteString("  s=${s//$'\\t'/\\\\t}\n")
	b.WriteString("  printf '%s' \"$s\"\n")
	b.WriteString("}\n")
	b.WriteString("emit() { printf '{\"fn\":\"%s\",\"args\":%s,\"ok\":\"%s\"}\\n' \"$(jesc \"$1\")\" \"$2\" \"$(jesc \"$3\")\"; }\n")
	b.WriteString("fail() { printf '{\"fn\":\"%s\",\"args\":%s,\"error\":\"%s\"}\\n' \"$(jesc \"$1\")\" \"$2\" \"$(jesc \"Error: $3\")\"; }\n")
	b.WriteString("source " + bashLiteral(unitPath) + " || exit 1\n")
	b.WriteString("call() {\n")
	b.WriteString("  local fn=$1 argsjson=$2; shift 2\n")
	b.WriteString("  if ! declare -F \"$fn\" >/dev/null 2>&1; then fail \"$fn\" \"$argsjson\" 'not a function'; return; fi\n")
	b.WriteString("  local out\n")
	b.WriteString("  if out=$(\"$fn\" \"$@\" 2>&1); then emit \"$fn\" \"$argsjson\" \"$out\"; else fail \"$fn\" \"$argsjson\" \"$out\"; fi\n")
	b.WriteString("}\n")
	addCall := func(name string, args []any, types []string) {
		lits := make([]string, len(args))
		parts := make([]string, len(args))
		for i, v := range args {
			lits[i] = bashLiteral(v)
			parts[i] = wireJSON(v, types[i])
		}
		argsJSON := "[" + strings.Join(parts, ",") + "]"
		b.WriteString("call " + bashLiteral(name) + " " + bashLiteral(argsJSON))
		if len(lits) > 0 {
			b.WriteString(" " + strings.Join(lits, " "))
		}
		b.WriteString("\n")
	}
	if includePlan {
		for _, name := range names {
			entry := plan[name]
			for _, args := range planCalls(entry.Types) {
				addCall(name, args, entry.Types)
			}
		}
	}
	for _, list := range extras {
		for _, c := range list {
			entry, ok := plan[c.Fn]
			if !ok || (len(only) > 0 && !only[c.Fn]) || len(c.Args) != len(entry.Types) {
				continue
			}
			addCall(c.Fn, c.Args, entry.Types)
		}
	}
	b.WriteString("if [ $# -ge 2 ]; then set +x; exec 3>&-; fi\n")
	return b.String()
}

func bashLiteral(v any) string {
	var s string
	switch x := v.(type) {
	case string:
		s = x
	case int64:
		s = strconv.FormatInt(x, 10)
	case float64:
		switch {
		case math.IsNaN(x):
			s = "nan"
		case math.IsInf(x, 1):
			s = "inf"
		case math.IsInf(x, -1):
			s = "-inf"
		default:
			s = strconv.FormatFloat(x, 'g', -1, 64)
		}
	case bool:
		if x {
			s = "true"
		} else {
			s = "false"
		}
	case nil:
		s = ""
	default:
		s = fmt.Sprint(v)
	}
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}
