package androiddevice

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

// androidBuildRecordPath is the crate-local record of what each Android ABI
// was built from. It is upstream built_from::Place::android in Go form: a
// timestamp can be preserved when a file changes, so diff also compares the
// current build inputs and the installed artifact with what the build saw.
const androidBuildRecordPath = ".golang-anything/android-builds.json"

type androidBuildRecord struct {
	Schema    int               `json:"schema"`
	Inputs    string            `json:"inputs"`
	Artifacts map[string]string `json:"artifacts"`
}

func emptyAndroidBuildRecord(inputs string) androidBuildRecord {
	return androidBuildRecord{Schema: 1, Inputs: inputs, Artifacts: map[string]string{}}
}

func androidBuildRecordFile(crateDir string) string {
	return filepath.Join(crateDir, filepath.FromSlash(androidBuildRecordPath))
}

// loadAndroidBuildRecord returns present=false when no Android library has
// ever been built here. A malformed record is an error rather than a silent
// fallback: an unusable provenance file must not make a stale library look
// current.
func loadAndroidBuildRecord(crateDir string) (androidBuildRecord, bool, error) {
	path := androidBuildRecordFile(crateDir)
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return androidBuildRecord{}, false, nil
		}
		return androidBuildRecord{}, false, fmt.Errorf("reading Android build record %s: %w", path, err)
	}
	var record androidBuildRecord
	if err := json.Unmarshal(raw, &record); err != nil {
		return androidBuildRecord{}, true, fmt.Errorf("reading Android build record %s: %w", path, err)
	}
	if record.Schema != 1 || record.Inputs == "" || record.Artifacts == nil {
		return androidBuildRecord{}, true, fmt.Errorf("Android build record %s is not usable; rebuild with `golang-anything build <crate> --profile android`", path)
	}
	return record, true, nil
}

func saveAndroidBuildRecord(crateDir string, record androidBuildRecord) error {
	path := androidBuildRecordFile(crateDir)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(dir, ".android-builds-*.json")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	keep = true
	return nil
}

// androidInputsDigest hashes the relative path and contents of every file the
// Go Android build consumes. Work folders, SDK outputs and installed libraries
// are excluded. Sorting makes the digest independent of directory iteration.
func androidInputsDigest(crateDir string) (string, error) {
	files := make([]string, 0)
	err := filepath.WalkDir(crateDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if path == crateDir {
				return nil
			}
			if androidBuildOutputDir(entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type().IsRegular() && androidBuildInput(path) {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("reading Android build inputs: %w", err)
	}
	sort.Strings(files)
	hash := sha256.New()
	var size [8]byte
	for _, path := range files {
		rel, err := filepath.Rel(crateDir, path)
		if err != nil {
			return "", err
		}
		rel = filepath.ToSlash(rel)
		binary.LittleEndian.PutUint64(size[:], uint64(len(rel)))
		hash.Write(size[:])
		hash.Write([]byte(rel))
		file, err := os.Open(path)
		if err != nil {
			return "", fmt.Errorf("reading Android build input %s: %w", path, err)
		}
		info, err := file.Stat()
		if err != nil {
			file.Close()
			return "", err
		}
		binary.LittleEndian.PutUint64(size[:], uint64(info.Size()))
		hash.Write(size[:])
		if _, err := io.Copy(hash, file); err != nil {
			file.Close()
			return "", fmt.Errorf("reading Android build input %s: %w", path, err)
		}
		if err := file.Close(); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// androidBuildOutputDir names directories that hold build products or
// dependency caches rather than sources. cmd/portlib is deliberately not here:
// its generated main.go is the port the Android library compiles.
func androidBuildOutputDir(name string) bool {
	switch name {
	case ".git", ".golang-anything", ".rust-anything", "jniLibs", "node_modules", "target", "vendor", "work":
		return true
	}
	return false
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
