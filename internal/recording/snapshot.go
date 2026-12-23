package recording

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// ManifestFile is the unit manifest rust-anything writes. It carries the comparison
// settings a recording was made under and, for an older recording, the legacy mark.
const ManifestFile = "rust-anything.json"

// Snapshot is what a recording keeps of the original's unit: the FNV-1a fingerprint
// recordings have always carried, the number of files it covers, and each file's SHA-256
// digest by its path from the repository root.
type Snapshot struct {
	Hash    string
	Files   int
	Digests FileDigests
}

// SnapshotFiles hashes the given files, named relative to root. Paths are read in sorted
// order, and each contributes its slash-separated name, a NUL, its original bytes without any
// enable block, and a NUL to the FNV-1a fingerprint. Digests are keyed with DigestKey, so no
// machine-local absolute path reaches a committed recording. The result is the Go form of
// upstream's hash_files.
func SnapshotFiles(root string, files []string) (Snapshot, error) {
	ordered := append([]string(nil), files...)
	sort.Slice(ordered, func(i, j int) bool { return legacyPathLess(ordered[i], ordered[j]) })
	hash := uint64(0xcbf29ce484222325)
	eat := func(bytes []byte) {
		for _, b := range bytes {
			hash ^= uint64(b)
			hash *= 0x0100000001b3
		}
	}
	digests := make(FileDigests, len(ordered))
	for _, relative := range ordered {
		path := filepath.Join(root, filepath.FromSlash(relative))
		bytes, err := originalBytes(path)
		if err != nil {
			return Snapshot{}, fmt.Errorf("reading %s: %w", path, err)
		}
		eat([]byte(strings.ReplaceAll(relative, "\\", "/")))
		eat([]byte{0})
		eat(bytes)
		eat([]byte{0})
		digests[DigestKey(relative)] = sha256Digest(bytes)
	}
	return Snapshot{Hash: fmt.Sprintf("%016x", hash), Files: len(ordered), Digests: digests}, nil
}

// SavedSnapshot reads the snapshot fields recorded-from.json saved: `fingerprint`, `files`
// and `file_sha256`. The second result is false when the digest object or fingerprint is
// absent or not of the recorded shape.
func SavedSnapshot(saved map[string]any) (Snapshot, bool) {
	hash, ok := saved["fingerprint"].(string)
	if !ok {
		return Snapshot{}, false
	}
	raw, ok := saved[FileDigestsField].(map[string]any)
	if !ok || raw == nil {
		return Snapshot{}, false
	}
	digests := make(FileDigests, len(raw))
	for file, value := range raw {
		digest, ok := value.(string)
		if !ok {
			continue
		}
		digests[file] = digest
	}
	files, _ := asUint64(saved["files"])
	return Snapshot{Hash: hash, Files: int(files), Digests: digests}, true
}
