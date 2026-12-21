// Fingerprinting functions ported from rust-anything's src/contract.rs.
package contract

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// ContractFiles are the recording files hashed by a contract.
var ContractFiles = []string{"golang-anything.json", "cases.jsonl", "recorded-from.json", "pinned.json"}

// HashFile streams one file into a hasher.
func HashFile(path string, h io.Writer) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	buf := make([]byte, 16*1024)
	for {
		n, err := f.Read(buf)
		if n > 0 {
			if _, werr := h.Write(buf[:n]); werr != nil {
				return werr
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// Fingerprint returns the hex SHA-256 contract digest over files relative to dir.
// Missing files have a presence marker distinct from empty files.
func Fingerprint(dir string, files []string) (string, error) {
	return FingerprintWith(dir, files, map[string][32]byte{})
}

// FingerprintWith reuses per-file digests in cache.
func FingerprintWith(dir string, files []string, cache map[string][32]byte) (string, error) {
	h := sha256.New()
	h.Write([]byte("golang-anything/contract@1\x00"))
	for _, name := range files {
		h.Write([]byte(name))
		h.Write([]byte{0})
		path := filepath.Join(dir, filepath.FromSlash(name))
		st, err := os.Lstat(path)
		if os.IsNotExist(err) {
			h.Write([]byte{0})
			continue
		}
		if err != nil {
			return "", fmt.Errorf("reading %s: %w", path, err)
		}
		if st.Mode()&os.ModeSymlink != 0 {
			st, err = os.Stat(path)
			if err != nil {
				return "", fmt.Errorf("reading %s: %w", path, err)
			}
		}
		if !st.Mode().IsRegular() {
			return "", fmt.Errorf("%s is not a regular file", path)
		}
		digest, ok := cache[path]
		if !ok {
			fh := sha256.New()
			if err := HashFile(path, fh); err != nil {
				return "", fmt.Errorf("reading %s: %w", path, err)
			}
			copy(digest[:], fh.Sum(nil))
			cache[path] = digest
		}
		h.Write([]byte{1})
		h.Write(digest[:])
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// AgentInputs hashes the recording-side inputs shared with the Go agent.
func AgentInputs(dir string) (string, error) {
	files := append([]string{}, ContractFiles...)
	files = append(files, "known-diffs.jsonl", "known-failures.txt", "gate-settings.json")
	return Fingerprint(dir, files)
}
