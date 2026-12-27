package recording

import "fmt"

// verifyDepthLimit is upstream recording::verify's inspection bound: recording evidence may
// contain printer trees deeper than serde_json's default parser limit, but verification refuses
// rows more than 2048 containers deep before parsing them. The error is a recording problem, not
// a panic or a silent skip.
const verifyDepthLimit = 2 * 1024

// verifyRowNesting counts open arrays and objects outside JSON strings. A backslash inside a
// string escapes the next byte, so escaped quotes do not start or end a string. The walk stops
// at the first limit crossing, as upstream's coverage::nesting does.
func verifyRowNesting(line string, limit int) int {
	depth, peak := 0, 0
	quoted := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quoted {
			switch c {
			case '\\':
				i++
			case '"':
				quoted = false
			}
			continue
		}
		switch c {
		case '"':
			quoted = true
		case '[', '{':
			depth++
			if depth > peak {
				peak = depth
				if peak > limit {
					return peak
				}
			}
		case ']', '}':
			if depth > 0 {
				depth--
			}
		}
	}
	return peak
}

// verificationDepthProblem is upstream coverage::inspect_rows' verify-only depth refusal. Short
// rows cannot exceed the bound, so ordinary recordings pay one length check per line. The line
// number is physical, matching the other recording diagnostics.
func verificationDepthProblem(text string) string {
	for i, line := range rustLines(text) {
		if len(line) <= 128 {
			continue
		}
		if verifyRowNesting(line, verifyDepthLimit) > verifyDepthLimit {
			return fmt.Sprintf("%s line %d exceeds the verification depth limit of %d",
				CasesFile, i+1, verifyDepthLimit)
		}
	}
	return ""
}
