// Package audit records and reads the small JSONL trail of enable/disable/gate/build actions.
package audit

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Entry is one audited action.
type Entry struct {
	At      string `json:"at"`
	Command string `json:"command"`
	Crate   string `json:"crate"`
	Result  string `json:"result"`
	Detail  string `json:"detail,omitempty"`
}

// Append writes an entry to <crate>/work/audit.jsonl.
func Append(crateDir, command, result, detail string) error {
	work := filepath.Join(crateDir, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		return err
	}
	entry := Entry{At: time.Now().UTC().Format(time.RFC3339Nano), Command: command, Crate: crateDir, Result: result, Detail: detail}
	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(work, "audit.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(raw, '\n'))
	return err
}

// Read collects audit entries from <repo>/work/audit.jsonl and nested crate work folders.
func Read(repo string) ([]Entry, error) {
	var out []Entry
	err := filepath.WalkDir(repo, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "node_modules" || name == "vendor" || name == "target" || name == "dist" || name == "__pycache__" {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Base(path) != "audit.jsonl" || filepath.Base(filepath.Dir(path)) != "work" {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			var e Entry
			if json.Unmarshal([]byte(line), &e) == nil {
				out = append(out, e)
			}
		}
		return sc.Err()
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At < out[j].At })
	return out, nil
}

// UTC formats seconds since the Unix epoch like rust-anything's audit::utc.
func UTC(secs uint64) string {
	return time.Unix(int64(secs), 0).UTC().Format("2006-01-02T15:04:05Z")
}

// Commit returns the short HEAD commit of repo, or empty when unavailable.
func Commit(repo string) string {
	out, err := exec.Command("git", "-C", repo, "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
