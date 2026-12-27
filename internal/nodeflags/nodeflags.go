// Package nodeflags picks the TypeScript flag a node run needs.
//
// Node can strip types, which is fast and refuses anything that is not erasable — parameter properties,
// enums and namespaces all fail with ERR_UNSUPPORTED_TYPESCRIPT_SYNTAX. It can also transform them, which
// runs a real TypeScript transform. A unit that extends Error with `constructor(readonly reason: unknown)`
// is ordinary TypeScript and has to load, so the transform flag is the default and the strip flag is the
// fallback for a node too old to know it.
package nodeflags

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// NodeFlag is the flag that makes node load TypeScript, or "" when node cannot.
var (
	once sync.Once
	flag string
)

func detectFlag() string {
	out, err := exec.Command("node", "--help").Output()
	if err != nil {
		return ""
	}
	if strings.Contains(string(out), "experimental-transform-types") {
		return "--experimental-transform-types"
	}
	return "--experimental-strip-types"
}

func argsFor(flag string) []string {
	if flag != "" {
		return []string{flag, "--no-warnings=ExperimentalWarning"}
	}
	return []string{"--no-warnings=ExperimentalWarning"}
}

// TypeScript is "--experimental-transform-types", or "--experimental-strip-types" on an older node.
func TypeScript() string {
	once.Do(func() {
		flag = detectFlag()
	})
	return flag
}

// Args is the prefix every node invocation that loads TypeScript should use.
func Args() []string {
	return argsFor(TypeScript())
}

// argsCache validates a remembered probe against the exact node executable. A node upgrade changes
// the path or file identity and forces a fresh `node --help`.
type argsCache struct {
	Node  string `json:"node"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
	Flag  string `json:"flag"`
}

func nodeIdentity() (path string, size, mtime int64, ok bool) {
	path, err := exec.LookPath("node")
	if err != nil {
		return "", 0, 0, false
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", 0, 0, false
	}
	return path, info.Size(), info.ModTime().UnixNano(), true
}

// ArgsCached is Args with the probe remembered under cacheDir. The cache only stores the result
// of `node --help`; a missing, malformed, or stale entry runs the probe again, and a cache that
// cannot be written never fails a command.
func ArgsCached(cacheDir string) []string {
	if cacheDir != "" {
		if cached, ok := readArgsCache(cacheDir); ok {
			return argsFor(cached)
		}
	}
	detected := detectFlag()
	if cacheDir != "" {
		writeArgsCache(cacheDir, detected)
	}
	return argsFor(detected)
}

func readArgsCache(cacheDir string) (string, bool) {
	path, size, mtime, ok := nodeIdentity()
	if !ok {
		return "", false
	}
	raw, err := os.ReadFile(filepath.Join(cacheDir, "nodeflags.json"))
	if err != nil {
		return "", false
	}
	var entry argsCache
	if err := json.Unmarshal(raw, &entry); err != nil {
		return "", false
	}
	if entry.Node != path || entry.Size != size || entry.Mtime != mtime {
		return "", false
	}
	if entry.Flag != "" && entry.Flag != "--experimental-transform-types" && entry.Flag != "--experimental-strip-types" {
		return "", false
	}
	return entry.Flag, true
}

func writeArgsCache(cacheDir, detected string) {
	path, size, mtime, ok := nodeIdentity()
	if !ok {
		return
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return
	}
	raw, err := json.Marshal(argsCache{Node: path, Size: size, Mtime: mtime, Flag: detected})
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(cacheDir, ".nodeflags-*.tmp")
	if err != nil {
		return
	}
	name := tmp.Name()
	_, werr := tmp.Write(raw)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(name, filepath.Join(cacheDir, "nodeflags.json"))
	}
	if werr != nil {
		_ = os.Remove(name)
	}
}
