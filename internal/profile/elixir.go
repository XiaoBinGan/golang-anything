package profile

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// isElixirWorkload recognizes `elixir script.exs args...`.
func isElixirWorkload(command []string) (script string, args []string, ok bool) {
	if len(command) == 0 {
		return "", nil, false
	}
	base := filepath.Base(command[0])
	if base == "elixir" {
		for i := 1; i < len(command); i++ {
			if strings.HasPrefix(command[i], "-") {
				continue
			}
			if strings.HasSuffix(command[i], ".exs") || strings.HasSuffix(command[i], ".ex") {
				return command[i], command[i+1:], true
			}
			break
		}
	}
	if strings.HasSuffix(command[0], ".exs") || strings.HasSuffix(command[0], ".ex") {
		return command[0], command[1:], true
	}
	return "", nil, false
}

func elixirProfileWrapper() string {
	return `[script | _rest] = System.argv()
:eprof.start()
:eprof.start_profiling([self()])
Code.require_file(script)
:eprof.stop_profiling()
:eprof.analyze(:total)
`
}

var elixirProfileLineOnce sync.Once
var elixirProfileLineCache *regexp.Regexp

func elixirProfileLine() *regexp.Regexp {
	elixirProfileLineOnce.Do(func() {
		elixirProfileLineCache = regexp.MustCompile(`^'?([^':]+)'?:([^/]+)/[0-9]+\s+([0-9]+)\s+([0-9.]+)\s+([0-9]+)\s+\[`)
	})
	return elixirProfileLineCache
}

// summariseElixir parses eprof's total table: calls, percent and microseconds per function.
func summariseElixir(path string) ([]Hot, int) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, 0
	}
	var out []Hot
	totalCalls := 0
	for _, line := range strings.Split(string(raw), "\n") {
		m := elixirProfileLine().FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		calls, _ := strconv.Atoi(m[3])
		share, _ := strconv.ParseFloat(m[4], 64)
		us, _ := strconv.ParseFloat(m[5], 64)
		totalCalls += calls
		out = append(out, Hot{Function: m[2], SelfMS: us / 1000, Share: share})
	}
	sortHot(out)
	return out, totalCalls
}
