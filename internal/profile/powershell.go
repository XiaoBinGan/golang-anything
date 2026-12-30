package profile

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// isPowerShellWorkload recognises `pwsh -File script.ps1 args` and `powershell -File ...`.
func isPowerShellWorkload(command []string) (script string, args []string, ok bool) {
	if len(command) == 0 {
		return "", nil, false
	}
	base := filepath.Base(command[0])
	if base != "pwsh" && base != "powershell" {
		return "", nil, false
	}
	for i := 1; i < len(command); i++ {
		switch command[i] {
		case "-File", "-file", "-f":
			if i+1 < len(command) {
				return command[i+1], command[i+2:], true
			}
		}
		if strings.HasSuffix(strings.ToLower(command[i]), ".ps1") {
			return command[i], command[i+1:], true
		}
	}
	return "", nil, false
}

var psFunctionLineOnce sync.Once
var psFunctionLineCache *regexp.Regexp

func psFunctionLine() *regexp.Regexp {
	psFunctionLineOnce.Do(func() {
		psFunctionLineCache = regexp.MustCompile(`(?mi)^\s*(?:function|filter)\s+(?:global:)?([A-Za-z_][A-Za-z0-9_-]*)`)
	})
	return psFunctionLineCache
}

func powershellFunctions(path string) []string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, m := range psFunctionLine().FindAllStringSubmatch(string(raw), -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	return out
}

func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// powershellProfileWrapper sets command-entry breakpoints for the unit's functions, appends a timestamp
// and function name to the trace log, and runs the original script with the remaining arguments.
func powershellProfileWrapper(unit, logPath string, fns []string) string {
	var b strings.Builder
	b.WriteString("param(\n  [string]$Unit,\n  [string]$LogPath,\n  [Parameter(ValueFromRemainingArguments = $true)]$Rest\n)\n")
	b.WriteString("$ErrorActionPreference = 'Stop'\n")
	b.WriteString("$global:__gaProfileLog = " + psQuote(logPath) + "\n")
	b.WriteString("$unitPath = (Resolve-Path " + psQuote(unit) + ").Path\n")
	for _, fn := range fns {
		b.WriteString("Set-PSBreakpoint -Command " + psQuote(fn) + " -Action { [IO.File]::AppendAllText($global:__gaProfileLog, \"$([DateTime]::UtcNow.Ticks)`t" + fn + "`n\") }.GetNewClosure() | Out-Null\n")
	}
	b.WriteString("& $unitPath @Rest\n")
	return b.String()
}

// summarisePowerShell turns breakpoint entry timestamps into self-time per function. Each timestamp marks
// the start of a function; the delta until the next entry is attributed to that function.
func summarisePowerShell(path string) ([]Hot, int) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, 0
	}
	type sample struct {
		t  int64
		fn string
	}
	var samples []sample
	for _, line := range strings.Split(string(raw), "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), "\t", 2)
		if len(parts) != 2 {
			continue
		}
		t, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil || t <= 0 {
			continue
		}
		samples = append(samples, sample{t: t, fn: parts[1]})
	}
	if len(samples) == 0 {
		return nil, 0
	}
	rows := map[string]*Hot{}
	for i := 0; i+1 < len(samples); i++ {
		d := float64(samples[i+1].t-samples[i].t) / 1e7
		if d <= 0 {
			continue
		}
		h, ok := rows[samples[i].fn]
		if !ok {
			h = &Hot{Function: samples[i].fn}
			rows[samples[i].fn] = h
		}
		h.SelfMS += d * 1000
		h.Share += d
	}
	var out []Hot
	var total float64
	for _, h := range rows {
		total += h.Share
		out = append(out, *h)
	}
	if total > 0 {
		for i := range out {
			out[i].Share = out[i].Share * 100 / total
		}
	}
	sortHot(out)
	return out, len(samples) - 1
}
