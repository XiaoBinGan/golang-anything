package frontdoor

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

const (
	// FallbackJournalEnv names the optional HTTP fallback journal. A generated
	// front door writes one bounded JSON line per request that reaches the
	// original server.
	FallbackJournalEnv = "GOLANG_ANYTHING_FALLBACK_JOURNAL"
	// FallbackLogEnv names the optional text log of requests sent to the
	// original server, one "METHOD /path" line per fallback.
	FallbackLogEnv = "GOLANG_ANYTHING_FALLBACK_LOG"
	// FallbackJournalMaxFile is the largest journal that is appended to.
	FallbackJournalMaxFile int64 = 1024 * 1024
	// FallbackJournalMaxLine is the largest JSON line written verbatim. A
	// longer line is replaced by a skipped record with the same bounds.
	FallbackJournalMaxLine = 64 * 1024
	// FallbackStatusMin and FallbackStatusMax are the status codes a journal
	// line can carry. Any other status is written as no answer.
	FallbackStatusMin = 100
	FallbackStatusMax = 999
)

// HTTPJournalLine formats one HTTP fallback for the journal. It contains the
// request's method and path/query plus only the length and FNV-1a digest of its
// body; headers and body bytes are never written. status 0, or a value outside
// the HTTP range, means the original did not answer. A target that is not an
// origin-form path is recorded as skipped rather than written verbatim.
func HTTPJournalLine(method, target string, body []byte, status int) string {
	if !strings.HasPrefix(target, "/") {
		return skippedJournalLine(len(target), []byte(target))
	}
	var line strings.Builder
	line.WriteString(`{"v":1,"kind":"http","method":`)
	line.WriteString(quoteJournalText(method))
	line.WriteString(`,"path":`)
	line.WriteString(quoteJournalText(target))
	if len(body) > 0 {
		fmt.Fprintf(&line, `,"body_bytes":%d,"body_fnv":"%s"`, len(body), fnv1a64Hex(body))
	}
	if status >= FallbackStatusMin && status <= FallbackStatusMax {
		fmt.Fprintf(&line, `,"status":%d`, status)
	}
	line.WriteByte('}')
	return boundedJournalLine(line.String())
}

// RecordHTTPFallback appends one HTTP fallback to the journal at path. An empty
// path, a missing or non-regular destination, a journal already at its size
// limit, a line over its length limit, and an output stream named as the
// journal are all ignored, matching the generated writer's best-effort rules.
func RecordHTTPFallback(path, method, target string, body []byte, status int) {
	if path == "" {
		return
	}
	appendFallbackLine(path, HTTPJournalLine(method, target, body, status))
}

func fnv1a64Hex(data []byte) string {
	hash := uint64(0xcbf29ce484222325)
	for _, b := range data {
		hash ^= uint64(b)
		hash *= 0x100000001b3
	}
	return fmt.Sprintf("%016x", hash)
}

// quoteJournalText writes the JSON string subset used by the generated
// journal: only quotes, backslashes and bytes below U+0020 are escaped. Valid
// UTF-8 and all other bytes pass through unchanged.
func quoteJournalText(text string) string {
	var out strings.Builder
	out.Grow(len(text) + 2)
	out.WriteByte('"')
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c == '"':
			out.WriteString(`\"`)
		case c == '\\':
			out.WriteString(`\\`)
		case c < 0x20:
			fmt.Fprintf(&out, `\u%04x`, c)
		default:
			out.WriteByte(c)
		}
	}
	out.WriteByte('"')
	return out.String()
}

func skippedJournalLine(size int, what []byte) string {
	return fmt.Sprintf(`{"v":1,"kind":"skipped","bytes":%d,"fnv":"%s"}`, size, fnv1a64Hex(what))
}

func boundedJournalLine(line string) string {
	if len(line) > FallbackJournalMaxLine {
		return skippedJournalLine(len(line), []byte(line))
	}
	return line
}

// appendFallbackLine writes the line and its newline in one append. Every
// failure is swallowed: a fallback must never fail because its journal could
// not be written.
func appendFallbackLine(path, line string) {
	if path == "" {
		return
	}
	if info, err := os.Stat(path); err == nil {
		if !info.Mode().IsRegular() {
			return
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() >= FallbackJournalMaxFile {
		return
	}
	if isStandardStream(file) {
		return
	}
	_, _ = file.Write(append([]byte(line), '\n'))
}

// isStandardStream reports whether file is the same open file as stdout or
// stderr. A journal redirected there would become part of the program's output.
func isStandardStream(file *os.File) bool {
	info, err := file.Stat()
	if err != nil {
		return true
	}
	for _, standard := range []*os.File{os.Stdout, os.Stderr} {
		if standard == nil {
			continue
		}
		standardInfo, statErr := standard.Stat()
		if statErr == nil && os.SameFile(info, standardInfo) {
			return true
		}
	}
	return false
}
