package app

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/effects"
)

// effectCapture is one run's effects together with the --dumped probes made
// while that run was in flight. text is nil when effects were not enabled.
type effectCapture struct {
	text   []byte
	probes []dumpProbe
}

// effectFilePath is where a case's recorded effects live. Ordinary case names
// keep upstream's <name>.effects shape; names containing a path separator or
// another filesystem-unsafe byte get a stable suffix so they cannot escape the
// cases directory or collide with a sanitized sibling.
func effectFilePath(dir, name string) string {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\:\x00") ||
		strings.ContainsRune(name, os.PathSeparator) {
		sum := sha256.Sum256([]byte(name))
		return filepath.Join(dir, fmt.Sprintf("case-%x.effects", sum[:8]))
	}
	return filepath.Join(dir, name+"."+effects.Ext)
}

func withProbe(config *effects.EffectsConfig) *effects.EffectsConfig {
	if config == nil || len(config.Dumped) == 0 {
		return config
	}
	probing := *config
	probing.ProbeDump = true
	return &probing
}

func hasDumped(config *effects.EffectsConfig) bool {
	return config != nil && len(config.Dumped) > 0
}

// checkDumped enforces the settings --dumped needs: the file comparison is
// replaced by --db-dump, so the command has to be present.
func checkDumped(config *effects.EffectsConfig) error {
	if !hasDumped(config) || config.DBDump != nil {
		return nil
	}
	return fmt.Errorf("--dumped (%s) stops the byte comparison of that file, so a command has to show its content: add --db-dump \"sqlite3 %s .dump\", or clear the setting with --no-dumped",
		strings.Join(config.Dumped, ", "), config.Dumped[0])
}

// runCaseWithEffects runs one case with the configured sinks. The sinks are
// bound before the process starts, the database is reset in the folder the
// case runs in, and the case receives the sink environment. Without effects
// this is the same execution path as run1.
func runCaseWithEffects(bin string, argv []string, in Case, timeout time.Duration, config *effects.EffectsConfig,
	repo string, normalizer *OutputNormalizer, sandbox *appSandbox, workDir string, aliases ...string) (Case, *effectCapture, error) {
	if config == nil {
		run, err := runWithEnvSandbox(bin, argv, in, timeout, nil, sandbox, workDir, aliases...)
		return run, nil, err
	}
	cwd := workDir
	if cwd == "" {
		var err error
		cwd, err = os.Getwd()
		if err != nil {
			return Case{}, nil, err
		}
	}
	sinks, err := effects.Start(config)
	if err != nil {
		return Case{}, nil, err
	}
	defer sinks.Close()
	if err := sinks.Reset(cwd, repo); err != nil {
		return Case{}, nil, err
	}
	var additions []string
	for _, pair := range sinks.Env() {
		additions = append(additions, pair.Name+"="+pair.Value)
	}
	var heldBefore []heldDump
	if config.ProbeDump {
		heldBefore = holdDumped(cwd, config.Dumped)
	}
	run, err := runWithEnvSandbox(bin, argv, in, timeout, additions, sandbox, workDir, aliases...)
	if err != nil {
		return Case{}, nil, err
	}
	if !config.ProbeDump {
		return run, &effectCapture{text: sinks.Take(cwd, repo)}, nil
	}
	heldAfter := holdDumped(cwd, config.Dumped)
	text, dump := sinks.TakeParts(cwd, repo)
	dumped := ""
	if dump != nil {
		dumped = *dump
	}
	probes, err := probeDumped(cwd, repo, sinks, in.Name, config, heldBefore, heldAfter, dumped, normalizer)
	if err != nil {
		return Case{}, nil, err
	}
	text += "db\n" + dumped
	return run, &effectCapture{text: []byte(text), probes: probes}, nil
}

// heldDump is the on-disk state of one --dumped file, including SQLite's WAL.
// The permission bits are kept too: the probe must not leave a restrictive
// database readable by other users after putting its bytes back.
type heldDump struct {
	Path    string
	HasFile bool
	File    []byte
	Mode    os.FileMode
	HasWAL  bool
	WAL     []byte
	WALMode os.FileMode
}

func holdOne(cwd, path string) heldDump {
	held := heldDump{Path: path}
	full := filepath.Join(cwd, filepath.FromSlash(path))
	if info, err := os.Stat(full); err == nil {
		held.Mode = info.Mode().Perm()
	}
	if raw, err := os.ReadFile(full); err == nil {
		held.HasFile, held.File = true, raw
	}
	if info, err := os.Stat(full + "-wal"); err == nil {
		held.WALMode = info.Mode().Perm()
	}
	if raw, err := os.ReadFile(full + "-wal"); err == nil {
		held.HasWAL, held.WAL = true, raw
	}
	return held
}

func holdDumped(cwd string, paths []string) []heldDump {
	held := make([]heldDump, 0, len(paths))
	for _, path := range paths {
		held = append(held, holdOne(cwd, path))
	}
	return held
}

func (h heldDump) digest() [32]byte {
	sum := sha256.New()
	if h.HasFile {
		sum.Write([]byte{1})
	} else {
		sum.Write([]byte{0})
	}
	sum.Write(h.File)
	if h.HasWAL {
		sum.Write([]byte{1})
	} else {
		sum.Write([]byte{0})
	}
	sum.Write(h.WAL)
	var out [32]byte
	copy(out[:], sum.Sum(nil))
	return out
}

func sameHeld(a, b heldDump) bool {
	if a.HasFile != b.HasFile || a.HasWAL != b.HasWAL {
		return false
	}
	return bytes.Equal(a.File, b.File) && bytes.Equal(a.WAL, b.WAL)
}

func removeIfPresent(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// restoreHeld puts a dumped file and its WAL back. SQLite's shared-memory and
// journal companions describe a transient state of the file that is restored,
// so they are removed rather than replayed.
func restoreHeld(cwd string, held heldDump) error {
	full := filepath.Join(cwd, filepath.FromSlash(held.Path))
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if err := removeIfPresent(full + suffix); err != nil {
			return err
		}
	}
	if held.HasFile {
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, held.File, held.Mode); err != nil {
			return err
		}
		// WriteFile applies its mode only when it creates the file; the case
		// may have changed an existing file's permissions before the restore.
		if err := os.Chmod(full, held.Mode); err != nil {
			return err
		}
	} else if err := removeIfPresent(full); err != nil {
		return err
	}
	if held.HasWAL {
		if err := os.WriteFile(full+"-wal", held.WAL, held.WALMode); err != nil {
			return err
		}
		if err := os.Chmod(full+"-wal", held.WALMode); err != nil {
			return err
		}
	}
	return nil
}

const sqliteMagic = "SQLite format 3\x00"

func isSQLiteFile(held heldDump) bool {
	return held.HasFile && (len(held.File) == 0 || bytes.HasPrefix(held.File, []byte(sqliteMagic)))
}

// dumpProbe records what one case did to one --dumped file and what
// --db-dump showed before and after those bytes changed.
type dumpProbe struct {
	Case           string
	Path           string
	SQLite         bool
	Before         [32]byte
	After          [32]byte
	Earlier        string
	EarlierOK      bool
	EarlierLogical string
	Dump           string
	DumpLogical    string
}

// probeDumped runs --db-dump against the case's earlier and later file state
// without draining sink events. The later state is put back before returning,
// so the recorded effects and the rest of the run see what the case produced.
func probeDumped(cwd, repo string, sinks *effects.Sinks, caseName string, config *effects.EffectsConfig,
	before, after []heldDump, afterDump string, normalizer *OutputNormalizer) ([]dumpProbe, error) {
	var probes []dumpProbe
	for i := range before {
		if i >= len(after) || before[i].Path != after[i].Path {
			continue
		}
		was, is := before[i], after[i]
		if !is.HasFile || sameHeld(was, is) {
			continue
		}
		if err := restoreHeld(cwd, was); err != nil {
			return nil, err
		}
		earlier := sinks.Dump(cwd, repo)
		earlierText, earlierOK := "", false
		if earlier != nil {
			if _, failed := effects.DumpFailure([]byte(*earlier)); !failed {
				earlierText, earlierOK = *earlier, true
			}
		}
		if err := restoreHeld(cwd, is); err != nil {
			return nil, err
		}
		probe := dumpProbe{
			Case: caseName, Path: is.Path, SQLite: isSQLiteFile(is),
			Before: was.digest(), After: is.digest(),
			Earlier: earlierText, EarlierOK: earlierOK, Dump: afterDump,
		}
		probe.EarlierLogical = normalizer.Apply(probe.Earlier)
		probe.DumpLogical = normalizer.Apply(probe.Dump)
		probes = append(probes, probe)
	}
	return probes, nil
}

// dumpedResult is the bounded outcome for one --dumped path.
type dumpedResult struct {
	Path      string
	Written   int
	Unchanged []string
}

func caseCount(n int) string {
	if n == 1 {
		return "1 case"
	}
	return fmt.Sprintf("%d cases", n)
}

func codeSpan(text string) string {
	if !strings.ContainsRune(text, '`') {
		return "`" + text + "`"
	}
	return "``" + text + "``"
}

// judgeDumped refuses a --dumped recording whose --db-dump command cannot see
// the data that changed, and reports files no case wrote.
func judgeDumped(config *effects.EffectsConfig, probes []dumpProbe) ([]dumpedResult, error) {
	var results []dumpedResult
	for _, path := range config.Dumped {
		writes := make([]dumpProbe, 0)
		for _, probe := range probes {
			if probe.Path == path {
				writes = append(writes, probe)
			}
		}
		result := dumpedResult{Path: path, Written: len(writes)}
		if len(writes) == 0 {
			results = append(results, result)
			continue
		}
		for _, probe := range writes {
			if !probe.SQLite {
				return nil, fmt.Errorf("--dumped %s: the file case %s wrote is not a SQLite file. Leave out --dumped for it, and it is compared byte for byte. Nothing was written",
					path, probe.Case)
			}
		}
		unchanged := map[string]bool{}
		for i, probe := range writes {
			shown := probe.EarlierOK && probe.EarlierLogical != probe.DumpLogical
			var others []dumpProbe
			for j, other := range writes {
				if i == j || other.Before != probe.Before || other.After == probe.After {
					continue
				}
				others = append(others, other)
			}
			if !shown {
				for _, other := range others {
					if other.DumpLogical != probe.DumpLogical {
						shown = true
						break
					}
				}
			}
			sameDump := false
			for _, other := range others {
				if other.DumpLogical == probe.DumpLogical {
					sameDump = true
					break
				}
			}
			if !shown || sameDump {
				unchanged[probe.Case] = true
			}
		}
		for _, probe := range writes {
			if unchanged[probe.Case] {
				result.Unchanged = append(result.Unchanged, probe.Case)
			}
		}
		if len(result.Unchanged) == len(writes) {
			command := ""
			if config.DBDump != nil {
				command = *config.DBDump
			}
			return nil, fmt.Errorf("the --db-dump command %s does not show what changed in %s (%s wrote it): with --dumped nothing would compare that file. Use a command that prints its rows, such as --db-dump \"sqlite3 %s .dump\", and record again. Nothing was written",
				codeSpan(command), path, caseCount(len(writes)), path)
		}
		results = append(results, result)
	}
	return results, nil
}

// dumpedLines are the human notes matching upstream's RecordOutcome.dumped.
func dumpedLines(results []dumpedResult) []string {
	var lines []string
	for _, result := range results {
		if result.Written == 0 {
			lines = append(lines, fmt.Sprintf("No case wrote %s, so --dumped has nothing to compare there: check the path, which is relative to the folder the case runs in.", result.Path))
			continue
		}
		lines = append(lines, fmt.Sprintf("Compared by its content, not byte for byte: %s (--dumped), written in %s. --db-dump is the only check of its rows.", result.Path, caseCount(result.Written)))
		if len(result.Unchanged) > 0 {
			lines = append(lines, fmt.Sprintf("Warning: the --db-dump command does not show what changed in %s in %s: what those cases wrote there is not compared. Make the command print every table.", result.Path, strings.Join(result.Unchanged, ", ")))
		}
	}
	return lines
}
