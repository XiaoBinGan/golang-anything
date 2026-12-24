package delivery

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/cache"
)

const (
	// KeepFor is how long an unused retained result survives.
	KeepFor = 7 * 24 * time.Hour
	// temporaryFor removes stray partial writes left by an interrupted retain.
	temporaryFor = 24 * time.Hour
)

// Retained names a complete result stored for later retrieval.
type Retained struct {
	ID   string
	Path string
}

// ResultsDir is the private per-user folder holding complete results.
func ResultsDir() (string, error) {
	dir := filepath.Join(cache.UserCache(), "golang-anything", "results")
	if err := privateDir(dir); err != nil {
		return "", err
	}
	return dir, nil
}

// privateDir creates dir when needed, refuses a link or file in its place, and restricts it to
// its owner on Unix.
func privateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("reading %s: %w", dir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a folder (a link or a file is in its place)", dir)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o777 != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("making %s private: %w", dir, err)
		}
	}
	return nil
}

func sha256Hex(text []byte) string {
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:])
}

// Retain keeps text under its SHA-256, written to a fresh file and renamed into place so a link
// planted at the name is replaced and never followed. Retaining the same bytes again reuses the
// file. Expired and least-recently-used results are pruned afterwards.
func Retain(dir string, text []byte) (Retained, error) {
	if err := privateDir(dir); err != nil {
		return Retained{}, err
	}
	if int64(len(text)) > CacheCap {
		return Retained{}, fmt.Errorf("the complete result is %d bytes, more than the %d bytes kept results may take", len(text), CacheCap)
	}
	id := sha256Hex(text)
	path := filepath.Join(dir, id+".json")
	reusable := false
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && info.Size() == int64(len(text)) {
		if raw, err := os.ReadFile(path); err == nil && sha256Hex(raw) == id {
			reusable = true
		}
	}
	if reusable {
		touch(path)
	} else {
		temp := filepath.Join(dir, fmt.Sprintf("%s.%d.%d.tmp", id, os.Getpid(), time.Now().UnixNano()))
		file, err := os.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return Retained{}, fmt.Errorf("keeping the result in %s: %w", dir, err)
		}
		written := false
		defer func() {
			if !written {
				_ = os.Remove(temp)
			}
		}()
		if _, err := file.Write(text); err != nil {
			_ = file.Close()
			return Retained{}, fmt.Errorf("keeping the result in %s: %w", dir, err)
		}
		if err := file.Close(); err != nil {
			return Retained{}, fmt.Errorf("keeping the result in %s: %w", dir, err)
		}
		if err := os.Rename(temp, path); err != nil {
			return Retained{}, fmt.Errorf("keeping the result in %s: %w", dir, err)
		}
		written = true
	}
	prune(dir, path)
	return Retained{ID: id, Path: path}, nil
}

func touch(path string) {
	now := time.Now()
	_ = os.Chtimes(path, now, now)
}

// prune removes expired kept results and stale temporary files, then the least recently used
// results until the rest fit CacheCap. keep always stays.
func prune(dir, keep string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	now := time.Now()
	type candidate struct {
		used time.Time
		size int64
		path string
	}
	var left []candidate
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if path == keep {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		isTemp := strings.HasSuffix(entry.Name(), ".tmp")
		if !isTemp && !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		used := info.ModTime()
		if used.IsZero() {
			used = now
		}
		age := now.Sub(used)
		limit := KeepFor
		if isTemp {
			limit = temporaryFor
		}
		if age > limit {
			_ = os.Remove(path)
			continue
		}
		if !isTemp {
			left = append(left, candidate{used: used, size: info.Size(), path: path})
		}
	}
	var total int64
	if info, err := os.Stat(keep); err == nil {
		total = info.Size()
	}
	for _, item := range left {
		total += item.size
	}
	sort.Slice(left, func(i, j int) bool {
		if !left[i].used.Equal(left[j].used) {
			return left[i].used.Before(left[j].used)
		}
		if left[i].size != left[j].size {
			return left[i].size < left[j].size
		}
		return left[i].path < left[j].path
	})
	for _, item := range left {
		if total <= CacheCap {
			break
		}
		if err := os.Remove(item.path); err == nil {
			total -= item.size
		}
	}
}
