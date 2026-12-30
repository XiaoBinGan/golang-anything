// Package state ports the result-stamp and last-result storage part of rust-anything's src/state.rs.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Last-result locations, kept per crate like the upstream .rust-anything files.
const (
	LastMutation = ".golang-anything/last-mutation.json"
	LastGate     = ".golang-anything/last-gate.json"
	LastDiff     = ".golang-anything/last-diff.json"
)

// Schema names the JSON schema for a command result.
func Schema(command string) string { return "golang-anything/" + command + "@1" }

// schemaNames is the set `--version --json` advertises. It follows upstream's SCHEMAS list, so a
// consumer reading either tool's version report sees the same schema names for the same commands.
var schemaNames = [...]string{
	"batch-sweep",
	"coverage",
	"mutate",
	"confidence",
	"next",
	"contract",
	"map",
	"gate",
	"diff",
	"report",
	"enable",
	"disable",
	"selftest",
	"error",
	"spec-check",
	"spec-approve",
	"spec-approved",
	"analyze",
	"profile",
	"obligations",
	"evidence",
	"standing",
	"fallbacks",
	"explore",
	"minimize",
}

// SchemaNames returns the command names whose result schemas this tool knows, in upstream order.
// It returns a fresh slice so callers can sort or filter it without changing the registry.
func SchemaNames() []string {
	return append([]string(nil), schemaNames[:]...)
}

// Stamp identifies the time, schema and port version of a saved result.
type Stamp struct {
	Schema     string `json:"schema"`
	At         string `json:"at"`
	Port       string `json:"port"`
	VerifierID string `json:"verifier_id,omitempty"`
}

// Now returns UTC time to the second.
func Now() string { return time.Now().UTC().Format("2006-01-02T15:04:05Z") }

// NewStamp builds a stamp for a run.
func NewStamp(port, command string) Stamp {
	return Stamp{Schema: Schema(command), At: Now(), Port: port}
}

func writeWhole(path string, raw []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".state-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(raw)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(name, path)
	}
	if werr != nil {
		_ = os.Remove(name)
	}
	return werr
}

// Write writes value as pretty JSON atomically and returns any failure to the caller.
func Write(crateDir, rel string, value any) error {
	path := filepath.Join(crateDir, rel)
	raw, err := json.MarshalIndent(value, "", "  ")
	if err == nil {
		raw = append(raw, '\n')
		err = writeWhole(path, raw)
	}
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// Save writes value as pretty JSON atomically. A write failure is reported as a warning and false.
func Save(crateDir, rel string, value any) bool {
	if err := Write(crateDir, rel, value); err != nil {
		fmt.Fprintf(os.Stderr, "warning: %v\n", err)
		return false
	}
	return true
}

// Load reads a saved JSON value; a missing or malformed file is reported as an error.
func Load(crateDir, rel string, value any) error {
	raw, err := os.ReadFile(filepath.Join(crateDir, rel))
	if err != nil {
		return err
	}
	if len(raw) == 0 {
		return errors.New("empty saved result")
	}
	return json.Unmarshal(raw, value)
}
