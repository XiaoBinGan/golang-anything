package recording

import (
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// FileDigestsField is the key under which recorded-from.json keeps each original file's
// SHA-256 digest, by its path from the repository root.
const FileDigestsField = "file_sha256"

// FileDigests maps repository-relative file names to their SHA-256 digests, the shape saved
// under FileDigestsField.
type FileDigests map[string]string

// FileChanges lists the files that differ between the digests a recording saved and the
// original as it is now. Every list is sorted by path.
type FileChanges struct {
	Changed []string
	Added   []string
	Removed []string
}

// IsEmpty reports whether no file changed, appeared, or disappeared.
func (c FileChanges) IsEmpty() bool {
	return len(c.Changed) == 0 && len(c.Added) == 0 && len(c.Removed) == 0
}

// FileChangesFrom compares the digests saved in recorded-from.json with the digests of the
// unit's files now. The second result is false for a recording made before file digests were
// kept, or when the saved value is not a digest object. A saved digest that is not a string
// does not match the file and is reported as changed.
func FileChangesFrom(saved map[string]any, now FileDigests) (FileChanges, bool) {
	raw, present := saved[FileDigestsField]
	if !present {
		return FileChanges{}, false
	}
	then, ok := raw.(map[string]any)
	if !ok || then == nil {
		return FileChanges{}, false
	}
	var changes FileChanges
	nowFiles := make([]string, 0, len(now))
	for file := range now {
		nowFiles = append(nowFiles, file)
	}
	sort.Strings(nowFiles)
	for _, file := range nowFiles {
		digest := now[file]
		was, present := then[file]
		if !present {
			changes.Added = append(changes.Added, file)
			continue
		}
		wasString, ok := was.(string)
		if !ok || wasString != digest {
			changes.Changed = append(changes.Changed, file)
		}
	}
	thenFiles := make([]string, 0, len(then))
	for file := range then {
		thenFiles = append(thenFiles, file)
	}
	sort.Strings(thenFiles)
	for _, file := range thenFiles {
		if _, present := now[file]; !present {
			changes.Removed = append(changes.Removed, file)
		}
	}
	return changes, true
}

// DigestKey names a file in FileDigests the way a person writes its path from the repository
// root, with "." and ".." resolved and forward slashes. A path outside the repository keeps
// only its file name, so a committed recorded-from.json never carries a machine-local path.
// A path that is not valid UTF-8 is percent-encoded under "./bytes/", a prefix normal paths
// cannot produce.
func DigestKey(relative string) string {
	slashed := filepath.ToSlash(relative)
	if filepath.IsAbs(relative) || strings.HasPrefix(slashed, "/") {
		name := path.Base(slashed)
		if name == "/" || name == "." || strings.HasSuffix(name, ":") {
			name = ""
		}
		return "(outside the repository)/" + strings.ToValidUTF8(name, "\uFFFD")
	}
	if !utf8.ValidString(slashed) {
		return "./bytes/" + percentEncodeNonAlphanumeric(slashed)
	}
	parts := make([]string, 0, strings.Count(slashed, "/")+1)
	for _, part := range strings.Split(slashed, "/") {
		switch part {
		case "", ".":
			continue
		case "..":
			if n := len(parts); n > 0 && parts[n-1] != ".." {
				parts = parts[:n-1]
			} else {
				parts = append(parts, part)
			}
		default:
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, "/")
}

// percentEncodeNonAlphanumeric keeps ASCII letters and digits and percent-encodes every other
// byte in upper-case hex.
func percentEncodeNonAlphanumeric(value string) string {
	const hex = "0123456789ABCDEF"
	var out strings.Builder
	out.Grow(len(value))
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			out.WriteByte(c)
			continue
		}
		out.WriteByte('%')
		out.WriteByte(hex[c>>4])
		out.WriteByte(hex[c&0x0f])
	}
	return out.String()
}
