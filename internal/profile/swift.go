package profile

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// isSwiftWorkload recognises a compiled Swift executable: a Mach-O binary that links libswiftCore.
// A `swift script.swift` invocation is the interpreter, not this path.
func isSwiftWorkload(command []string) bool {
	if len(command) == 0 || runtime.GOOS != "darwin" {
		return false
	}
	bin := command[0]
	if !strings.Contains(bin, "/") {
		p, err := exec.LookPath(bin)
		if err != nil {
			return false
		}
		bin = p
	}
	out, err := exec.Command("otool", "-L", bin).Output()
	if err != nil {
		return false
	}
	return strings.Contains(string(out), "libswiftCore")
}

var swiftCallFrameOnce sync.Once
var swiftCallFrameCache *regexp.Regexp

// swiftCallFrame compiles once on first use; zero-value vars keep this package init-task free.
func swiftCallFrame() *regexp.Regexp {
	swiftCallFrameOnce.Do(func() {
		swiftCallFrameCache = regexp.MustCompile(`^[\s+!:|]*(\d+)\s+(.*?)  \(in ([^)]+)\)`)
	})
	return swiftCallFrameCache
}

var swiftLocationOnce sync.Once
var swiftLocationCache *regexp.Regexp

// swiftLocation is the native C/C++/Rust source location macOS `sample` records the same way Swift does.
func swiftLocation() *regexp.Regexp {
	swiftLocationOnce.Do(func() {
		swiftLocationCache = regexp.MustCompile(`([^\s]+\.(?:swift|c|cc|cpp|cxx|rs|h|hpp)):(\d+)`)
	})
	return swiftLocationCache
}

// summariseSwiftSample reads macOS `sample` output: call-graph frames give a Swift symbol's source
// location, and the "Sort by top of stack" section gives self sample counts (the leaf frame of each
// sample). Only app frames whose location lies inside the repository become Hot rows.
func summariseSwiftSample(raw []byte, repo string) ([]Hot, int, error) {
	return summariseSample(raw, repo, false)
}

// summariseNativeSample keeps frames whose symbols have no source location, so profile.Run can map C++
// symbols back to a unit export by name.
func summariseNativeSample(raw []byte, repo string) ([]Hot, int, error) {
	return summariseSample(raw, repo, true)
}

func summariseSample(raw []byte, repo string, includeUnknown bool) ([]Hot, int, error) {
	if real, err := filepath.EvalSymlinks(repo); err == nil {
		repo = real
	}
	type loc struct {
		file string
		line int
	}
	locations := map[string]loc{}
	text := string(raw)
	lines := strings.Split(text, "\n")
	inCallGraph := false
	for _, line := range lines {
		if strings.Contains(line, "Call graph:") {
			inCallGraph = true
			continue
		}
		if !inCallGraph {
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(line), "Total number in stack") ||
			strings.HasPrefix(strings.TrimSpace(line), "Sort by top of stack") {
			inCallGraph = false
			continue
		}
		m := swiftCallFrame().FindStringSubmatch(line)
		if m == nil {
			continue
		}
		symbol := strings.TrimSpace(m[2])
		lm := swiftLocation().FindStringSubmatch(line)
		if lm == nil {
			continue
		}
		file := lm[1]
		if !filepath.IsAbs(file) {
			file = filepath.Join(repo, file)
		}
		if real, err := filepath.EvalSymlinks(file); err == nil {
			file = real
		}
		rel, err := filepath.Rel(repo, file)
		if err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		lineNo, _ := strconv.Atoi(lm[2])
		locations[symbol] = loc{file: filepath.ToSlash(rel), line: lineNo}
	}
	inSummary := false
	merged := map[string]*Hot{}
	total := 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "Sort by top of stack") {
			inSummary = true
			continue
		}
		if !inSummary || trimmed == "" {
			continue
		}
		// A summary row ends with its sample count; the symbol may contain spaces and parentheses.
		fields := strings.Fields(trimmed)
		if len(fields) < 2 {
			continue
		}
		count, err := strconv.Atoi(fields[len(fields)-1])
		if err != nil {
			continue
		}
		total += count
		body := strings.TrimSpace(strings.TrimSuffix(trimmed, fields[len(fields)-1]))
		if i := strings.Index(body, "  (in "); i >= 0 {
			body = strings.TrimSpace(body[:i])
		}
		where := locations[body]
		if where.file == "" && !includeUnknown {
			continue
		}
		name := body
		if i := strings.IndexAny(name, "("); i > 0 {
			name = name[:i]
		}
		if i := strings.LastIndex(name, "::"); i >= 0 {
			name = name[i+2:]
		}
		h, ok := merged[body]
		if !ok {
			h = &Hot{Function: name, File: where.file, Line: where.line, Share: float64(count)}
			merged[body] = h
		} else {
			h.Share += float64(count)
		}
	}
	if total == 0 {
		return nil, 0, fmt.Errorf("sample produced no top-of-stack rows (the workload finished before it could be sampled; make it run longer)")
	}
	out := make([]Hot, 0, len(merged))
	for _, h := range merged {
		h.Share = h.Share * 100 / float64(total)
		out = append(out, *h)
	}
	sortHot(out)
	return out, total, nil
}

// isNativeWorkload recognizes a directly executed Mach-O executable, which macOS `sample` can inspect.
// Script interpreters (node/python/ruby/php/bash) are excluded by requiring a path that is a regular file.
func isNativeWorkload(command []string) bool {
	if len(command) == 0 || runtime.GOOS != "darwin" {
		return false
	}
	path := command[0]
	if !strings.Contains(path, "/") {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
		return false
	}
	switch filepath.Base(path) {
	case "node", "nodejs", "deno", "bun", "python", "python3", "ruby", "php", "java", "dotnet",
		"pwsh", "bash", "sh", "zsh", "lua", "luajit", "elixir", "scala":
		return false
	}
	return true
}
