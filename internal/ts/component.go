package ts

import "strings"

// IsComponent reports whether path is a single-file component (vue/svelte/astro).
func IsComponent(path string) bool {
	for _, ext := range []string{".vue", ".svelte", ".astro"} {
		if strings.HasSuffix(path, ext) {
			return true
		}
	}
	return false
}

// ScriptOf returns text for ordinary files, or only script blocks with other text blanked for SFCs.
func ScriptOf(path, text string) string {
	if !IsComponent(path) {
		return text
	}
	var out strings.Builder
	rest := text
	for {
		open := strings.Index(rest, "<script")
		if open < 0 {
			break
		}
		for _, r := range rest[:open] {
			if r == '\n' {
				out.WriteRune('\n')
			}
		}
		after := rest[open:]
		tagEnd := strings.IndexByte(after, '>')
		if tagEnd < 0 {
			break
		}
		for _, r := range after[:tagEnd+1] {
			if r == '\n' {
				out.WriteRune('\n')
			}
		}
		body := after[tagEnd+1:]
		close := strings.Index(body, "</script>")
		if close < 0 {
			close = len(body)
		}
		chunk := body[:close]
		out.WriteString(chunk)
		if !strings.HasSuffix(chunk, "\n") {
			out.WriteByte(' ')
		}
		rest = body[close:]
		rest = strings.TrimPrefix(rest, "</script>")
	}
	return out.String()
}
