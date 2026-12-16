package profile

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// isPhpWorkload recognises `php script.php [args...]`: the executable is php, and the next word is the
// script (not an option). A command like `php -d ... script.php` is not recognised and falls through to the
// node runner with a message, which beats pretending to instrument the wrong file.
func isPhpWorkload(command []string) bool {
	if len(command) < 2 {
		return false
	}
	base := filepath.Base(command[0])
	return (base == "php" || strings.HasPrefix(base, "php8")) && !strings.HasPrefix(command[1], "-")
}

// phpProfiler is a wrapper the profiler writes next to the recording. It starts xhprof, runs the target
// script with the same arguments, and on shutdown writes both the xhprof call table and the file/line of
// every user function and method (xhprof records names, not files).
const phpProfiler = `<?php
$out = $argv[1];
$target = $argv[2];
$args = array_slice($argv, 2);
$argv = $args;
$_SERVER['argv'] = $args;
$_SERVER['argc'] = count($args);
xhprof_enable(XHPROF_FLAGS_CPU | XHPROF_FLAGS_MEMORY | XHPROF_FLAGS_NO_BUILTINS);
register_shutdown_function(function () use ($out) {
    $data = function_exists('xhprof_disable') ? xhprof_disable() : [];
    $locs = [];
    foreach ((get_defined_functions()['user'] ?? []) as $fn) {
        try {
            $r = new ReflectionFunction($fn);
            $locs[$fn] = [$r->getFileName(), $r->getStartLine()];
        } catch (Throwable $e) {}
    }
    foreach (get_declared_classes() as $class) {
        try {
            $rc = new ReflectionClass($class);
            if (!$rc->isUserDefined()) continue;
            foreach ($rc->getMethods() as $m) {
                if ($m->isUserDefined()) {
                    $locs[$class . '::' . $m->getName()] = [$m->getFileName(), $m->getStartLine()];
                }
            }
        } catch (Throwable $e) {}
    }
    file_put_contents($out, json_encode(['xhprof' => $data, 'locs' => $locs]));
});
require $target;
`

// phpProfile is the file the wrapper writes: xhprof's own entries plus reflection locations.
type phpProfile struct {
	Xhprof map[string]struct {
		Ct  int64 `json:"ct"`
		Wt  int64 `json:"wt"`
		Cpu int64 `json:"cpu"`
		Mu  int64 `json:"mu"`
		Pmu int64 `json:"pmu"`
	} `json:"xhprof"`
	Locs map[string][]json.RawMessage `json:"locs"`
}

// phpNeedsXhprof checks that the php binary that will run the workload has the xhprof extension.
func phpNeedsXhprof(bin string) error {
	if err := exec.Command(bin, "-r", "exit(extension_loaded('xhprof') ? 0 : 1);").Run(); err != nil {
		return fmt.Errorf("profiling a PHP workload needs the xhprof extension in %s (`pecl install xhprof`; on PHP 8.6 with Homebrew pcre2 pass CFLAGS=-I/opt/homebrew/include): %w", bin, err)
	}
	return nil
}

// summarisePHP turns xhprof's inclusive wall times into self time per user function and maps each function
// to the repository file reflection reported for it.
func summarisePHP(raw []byte, repo string) ([]Hot, int, error) {
	// xhprof's reflection paths resolve symlinks (/tmp -> /private/tmp on macOS); compare against the real
	// repository path or every frame looks like it lives "../private/tmp/...".
	if real, err := filepath.EvalSymlinks(repo); err == nil {
		repo = real
	}
	var prof phpProfile
	if err := json.Unmarshal(raw, &prof); err != nil {
		return nil, 0, fmt.Errorf("php profile json: %w", err)
	}
	// xhprof records "main()" plus one entry per caller==>callee edge; a function has no entry of its own.
	// Inclusive time for a node is the sum of the edge times leading into it (a function called from two
	// parents appears in two edges), and self time is that inclusive minus the edges leading out.
	inclusive := map[string]int64{}
	outgoing := map[string]int64{}
	for key, row := range prof.Xhprof {
		if i := strings.Index(key, "==>"); i >= 0 {
			parent, child := key[:i], key[i+3:]
			inclusive[child] += row.Wt
			outgoing[parent] += row.Wt
		} else {
			inclusive[key] += row.Wt
		}
	}
	// Locations are written as [file, line]; decode defensively because reflection can answer nulls.
	type loc struct {
		file string
		line int
	}
	locs := map[string]loc{}
	for fn, pair := range prof.Locs {
		if len(pair) < 2 {
			continue
		}
		var file string
		var line int
		if err := json.Unmarshal(pair[0], &file); err != nil {
			continue
		}
		if err := json.Unmarshal(pair[1], &line); err != nil {
			continue
		}
		locs[fn] = loc{file: file, line: line}
	}
	merged := map[string]*Hot{}
	totalSelf := int64(0)
	for fn := range inclusive {
		where, ok := locs[fn]
		if !ok || where.file == "" {
			continue
		}
		file := where.file
		if !filepath.IsAbs(file) {
			file = filepath.Join(repo, file)
		}
		rel, err := filepath.Rel(repo, file)
		if err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		self := inclusive[fn] - outgoing[fn]
		if self < 0 {
			self = 0
		}
		totalSelf += self
		name := fn
		if i := strings.LastIndex(name, "::"); i >= 0 {
			name = name[i+2:]
		}
		merged[fn] = &Hot{Function: name, File: filepath.ToSlash(rel), Line: where.line, Share: float64(self)}
	}
	if totalSelf == 0 {
		// No wall time recorded (or no user functions): return what exists with zero shares rather than NaN.
		for _, h := range merged {
			h.Share = 0
		}
	} else {
		for _, h := range merged {
			h.Share = h.Share * 100 / float64(totalSelf)
		}
	}
	out := make([]Hot, 0, len(merged))
	for _, h := range merged {
		out = append(out, *h)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Share != out[j].Share {
			return out[i].Share > out[j].Share
		}
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		return out[i].Function < out[j].Function
	})
	return out, len(out), nil
}
