package record

import (
	"fmt"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

// BashBenchSource generates a Bash timing harness for the recorded calls. It uses Bash 5 EPOCHREALTIME
// (falling back to python3's clock only when needed), warms up each function, then loops until minMS.
func BashBenchSource(unitPath string, list []cases.Case, minMS, repeat int) string {
	byFn := map[string][][]any{}
	for _, c := range list {
		if c.Fn != "" {
			byFn[c.Fn] = append(byFn[c.Fn], c.Args)
		}
	}
	names := make([]string, 0, len(byFn))
	for n := range byFn {
		names = append(names, n)
	}
	sort.Strings(names)
	callLine := func(name string, args []any) string {
		var b strings.Builder
		b.WriteString("quiet ")
		b.WriteString(bashLiteral(name))
		for _, a := range args {
			b.WriteString(" ")
			b.WriteString(bashLiteral(a))
		}
		b.WriteString("\n")
		return b.String()
	}
	var b strings.Builder
	b.WriteString("#!/usr/bin/env bash\n")
	b.WriteString("set -u\n")
	b.WriteString("LC_ALL=C\n")
	b.WriteString("if [ $# -lt 1 ]; then echo 'usage: bench.sh OUT' >&2; exit 2; fi\n")
	b.WriteString("exec > \"$1\"\n")
	b.WriteString("jesc() {\n  local s=$1\n  s=${s//\\\\/\\\\\\\\}; s=${s//\\\"/\\\\\\\"}\n  printf '%s' \"$s\"\n}\n")
	b.WriteString("now_ns() {\n")
	b.WriteString("  if [ -n \"${EPOCHREALTIME:-}\" ]; then\n")
	b.WriteString("    local sec=${EPOCHREALTIME%.*} us=${EPOCHREALTIME#*.}\n")
	b.WriteString("    us=${us}000000; us=${us:0:6}\n")
	b.WriteString("    printf '%s' $(( sec * 1000000000 + 10#$us * 1000 ))\n")
	b.WriteString("  else\n")
	b.WriteString("    python3 -c 'import time; print(int(time.time()*1e9))'\n")
	b.WriteString("  fi\n")
	b.WriteString("}\n")
	b.WriteString("quiet() { \"$@\" >/dev/null 2>&1 || true; }\n")
	b.WriteString("source " + bashLiteral(unitPath) + " || exit 1\n")
	b.WriteString("rows=()\n")
	for _, name := range names {
		argsets := byFn[name]
		b.WriteString("if declare -F " + bashLiteral(name) + " >/dev/null 2>&1; then\n")
		b.WriteString("  ncases=" + fmt.Sprint(len(argsets)) + "\n")
		for _, args := range argsets {
			b.WriteString("  " + callLine(name, args))
		}
		b.WriteString("  started=$(now_ns)\n  rounds=0\n  while :; do\n    r=0\n")
		b.WriteString("    while [ \"$r\" -lt " + fmt.Sprint(repeat) + " ]; do\n")
		for _, args := range argsets {
			b.WriteString("      " + callLine(name, args))
		}
		b.WriteString("      r=$((r + 1))\n    done\n")
		b.WriteString("    rounds=$((rounds + 1))\n    ended=$(now_ns)\n    elapsed=$((ended - started))\n")
		b.WriteString("    if [ $((elapsed / 1000000)) -ge " + fmt.Sprint(minMS) + " ] || [ \"$rounds\" -ge 10000 ]; then break; fi\n  done\n")
		b.WriteString("  ns=$((elapsed / (rounds * " + fmt.Sprint(repeat) + " * ncases)))\n")
		b.WriteString("  rows+=(\"{\\\"name\\\":\\\"$(jesc " + bashLiteral(name) + ")\\\",\\\"cases\\\":$ncases,\\\"ns\\\":$ns}\")\n")
		b.WriteString("fi\n")
	}
	b.WriteString("printf '['\nsep=''\n")
	b.WriteString("for row in \"${rows[@]}\"; do printf '%s%s' \"$sep\" \"$row\"; sep=','; done\n")
	b.WriteString("printf ']'\n")
	return b.String()
}
