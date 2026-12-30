package recording

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"os"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// StripEnableBlocks removes the marked blocks `golang-anything enable` (and upstream
// rust-anything enable) added to source text. The last block goes first, as disable does in the
// reverse order of enable. A block without its closing marker is left alone, together with the
// blocks before it.
func StripEnableBlocks(text string) string {
	for {
		tool, owner, ok := lastEnableBlock(text)
		if !ok {
			return text
		}
		restored, ok := removeEnableBlock(text, tool, owner)
		if !ok {
			return text
		}
		text = restored
	}
}

// OriginalBytes is the file as the original wrote it: without any block enable put there. An
// invalid UTF-8 or UTF-16 file is returned as bytes so the difference stays visible in the snapshot.
func OriginalBytes(file string) ([]byte, error) { return originalBytes(file) }

// originalBytes is the file as the original wrote it: without any block enable put there. An
// invalid UTF-8 or UTF-16 file is returned as bytes so the difference stays visible in the
// snapshot. A UTF-16 byte-order mark keeps its byte order and mark.
func originalBytes(file string) ([]byte, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	if len(raw) >= 2 && (raw[0] == 0xff && raw[1] == 0xfe || raw[0] == 0xfe && raw[1] == 0xff) {
		text, ok := decodeUTF16BOM(raw)
		if !ok {
			return raw, nil
		}
		return encodeUTF16BOM(raw, StripEnableBlocks(text)), nil
	}
	if !utf8.Valid(raw) {
		return raw, nil
	}
	return []byte(StripEnableBlocks(string(raw))), nil
}

// OriginalText reads a source file as a person's editor would, then strips the enable blocks
// from it. The second result is false when the file cannot be read.
func OriginalText(file string) (string, bool) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return "", false
	}
	return StripEnableBlocks(sourceText(raw)), true
}

// OriginalTextWithShift is OriginalText plus the number of lines removed by stripping enable
// blocks. The second result is false when the file cannot be read.
func OriginalTextWithShift(file string) (string, int, bool) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return "", 0, false
	}
	text := sourceText(raw)
	original := StripEnableBlocks(text)
	shift := len(rustLines(text)) - len(rustLines(original))
	if shift < 0 {
		shift = 0
	}
	return original, shift, true
}

// sourceText reads source bytes the way the analyzer does: strict UTF-8, then a UTF-16
// byte-order mark, then a replacement for each invalid UTF-8 sequence.
func sourceText(raw []byte) string {
	if utf8.Valid(raw) {
		return string(raw)
	}
	if text, ok := decodeUTF16BOM(raw); ok {
		return text
	}
	return strings.ToValidUTF8(string(raw), "\uFFFD")
}

// decodeUTF16BOM decodes a strictly valid UTF-16 source with a byte-order mark. Odd lengths and
// unpaired surrogates are invalid, so a caller can keep the raw bytes visible.
func decodeUTF16BOM(raw []byte) (string, bool) {
	if len(raw) < 2 || len(raw)%2 != 0 {
		return "", false
	}
	little := false
	switch {
	case raw[0] == 0xff && raw[1] == 0xfe:
		little = true
	case raw[0] == 0xfe && raw[1] == 0xff:
	default:
		return "", false
	}
	units := make([]uint16, (len(raw)-2)/2)
	for i := range units {
		at := 2 + i*2
		if little {
			units[i] = binary.LittleEndian.Uint16(raw[at:])
		} else {
			units[i] = binary.BigEndian.Uint16(raw[at:])
		}
	}
	for i := 0; i < len(units); i++ {
		unit := units[i]
		if unit >= 0xd800 && unit <= 0xdbff {
			if i+1 >= len(units) || units[i+1] < 0xdc00 || units[i+1] > 0xdfff {
				return "", false
			}
			i++
		} else if unit >= 0xdc00 && unit <= 0xdfff {
			return "", false
		}
	}
	return string(utf16.Decode(units)), true
}

// encodeUTF16BOM writes text with the same byte order and byte-order mark as original.
func encodeUTF16BOM(original []byte, text string) []byte {
	units := utf16.Encode([]rune(text))
	out := make([]byte, 2+2*len(units))
	little := original[0] == 0xff
	if little {
		out[0], out[1] = 0xff, 0xfe
	} else {
		out[0], out[1] = 0xfe, 0xff
	}
	for i, unit := range units {
		at := 2 + i*2
		if little {
			binary.LittleEndian.PutUint16(out[at:], unit)
		} else {
			binary.BigEndian.PutUint16(out[at:], unit)
		}
	}
	return out
}

// lastEnableBlock names the tool and crate whose enable block starts last in text.
func lastEnableBlock(text string) (tool, owner string, ok bool) {
	lines := rustLines(text)
	for i := len(lines) - 1; i >= 0; i-- {
		for _, candidate := range []string{"golang-anything", "rust-anything"} {
			prefix := ">>> " + candidate + ": "
			at := strings.Index(lines[i], prefix)
			if at < 0 {
				continue
			}
			name, _, found := strings.Cut(lines[i][at+len(prefix):], " is on.")
			if found && name != "" {
				return candidate, name, true
			}
		}
	}
	return "", "", false
}

// removeEnableBlock removes the first complete block of owner and puts back the declarations
// that the Go takeover had renamed before writing the block.
func removeEnableBlock(text, tool, owner string) (string, bool) {
	startTag := ">>> " + tool + ": " + owner + " is on."
	closeTag := "<<< " + tool + ": " + owner
	at := strings.Index(text, startTag)
	if at < 0 {
		return text, false
	}
	start := strings.LastIndexByte(text[:at], '\n') + 1
	pos := start
	for pos < len(text) {
		lineEnd := strings.IndexByte(text[pos:], '\n')
		if lineEnd < 0 {
			lineEnd = len(text)
		} else {
			lineEnd += pos
		}
		trimmed := strings.TrimRight(text[pos:lineEnd], " \t\r")
		if strings.HasSuffix(trimmed, closeTag) || strings.HasSuffix(trimmed, closeTag+" (newline added)") {
			end := lineEnd
			if end < len(text) && text[end] == '\n' {
				end++
			}
			block := text[start:end]
			restored := text[:start] + text[end:]
			for _, name := range renamedInEnableBlock(block) {
				restored = strings.Replace(restored, "__go_anything_original_"+name+"(", name+"(", 1)
			}
			return restored, true
		}
		if lineEnd == len(text) {
			break
		}
		pos = lineEnd + 1
	}
	return text, false
}

func renamedInEnableBlock(block string) []string {
	for _, line := range rustLines(block) {
		const prefix = "// golang-anything renamed: "
		if rest, ok := strings.CutPrefix(line, prefix); ok {
			return strings.Fields(rest)
		}
	}
	return nil
}

func sha256Digest(bytes []byte) string {
	sum := sha256.Sum256(bytes)
	return hex.EncodeToString(sum[:])
}
