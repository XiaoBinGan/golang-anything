// This file ports the recorded-case matching half of upstream
// src/obligations/evidence/lens.rs: body digests, body comparison, and the exact CLI/HTTP
// recorded-case checks. The registry indexes, gain aggregation, and the full Sources reader stay
// outside this bounded port; callers supply the already-read cases.

package obligations

import "slices"

// evidenceRecordedCasesDir is upstream app::CASES_DIR, the folder recorded CLI cases live in.
const evidenceRecordedCasesDir = "rust/app-cases"

// evidenceDigest is the length and FNV-1a digest of a stdin or request body, as the fallback
// journal writes them. It is the same value as upstream lens::Digest and the public
// FallbackDigest the registry's classification port already uses.
type evidenceDigest = FallbackDigest

// evidenceDigestOf returns the byte length and 16-hex-digit FNV-1a fingerprint of data.
func evidenceDigestOf(data []byte) evidenceDigest {
	return evidenceDigest{Bytes: uint64(len(data)), FNV: Fingerprint(data)}
}

// evidenceBodyKind is the three-way state of upstream RecordedBody. Bytes that were not read
// (an unsupported form, an undecodable body, or two forms at once) are Unread, never a guess.
type evidenceBodyKind uint8

const (
	evidenceBodyNone evidenceBodyKind = iota
	evidenceBodyBytes
	evidenceBodyUnread
)

// evidenceRecordedBody is the body of a recorded HTTP case, as far as the lens reads it.
type evidenceRecordedBody struct {
	kind  evidenceBodyKind
	bytes []byte
}

// evidenceSameBody reports whether a recorded body is the fallback's body. No body and an empty
// byte body both mean the fallback had none. An unread body matches nothing.
func evidenceSameBody(sent evidenceRecordedBody, want *evidenceDigest) bool {
	switch sent.kind {
	case evidenceBodyNone:
		return want == nil
	case evidenceBodyBytes:
		if want == nil {
			return len(sent.bytes) == 0
		}
		return len(sent.bytes) > 0 && evidenceDigestOf(sent.bytes) == *want
	default:
		return false
	}
}

// evidenceRecordedStatusKind is the part of upstream RecordedStatus the lens distinguishes.
type evidenceRecordedStatusKind uint8

const (
	evidenceStatusCode evidenceRecordedStatusKind = iota
	evidenceStatusFailed
	evidenceStatusInterrupted
	evidenceStatusSkipped
)

// evidenceRecordedStatus is a CLI case's recorded exit expectation. Only a Code(0) case can
// record a fallback.
type evidenceRecordedStatus struct {
	kind evidenceRecordedStatusKind
	code int
}

// evidenceRecordedStdinKind says where a recorded CLI case keeps its stdin.
type evidenceRecordedStdinKind uint8

const (
	evidenceRecordedStdinInline evidenceRecordedStdinKind = iota
	evidenceRecordedStdinFile
)

// evidenceRecordedStdin is inline stdin text or a file next to the case. A file is read only
// when a fallback carries a digest and the other CLI fields already match.
type evidenceRecordedStdin struct {
	kind evidenceRecordedStdinKind
	text string
	file string
}

// evidenceRecordedCase is the part of an upstream RecordedCase the lens checks.
type evidenceRecordedCase struct {
	Name   string
	Args   []string
	EnvAdd map[string]string
	Status evidenceRecordedStatus
	Stdin  evidenceRecordedStdin
}

// evidenceCaseStdin returns the stdin digest of a recorded case. A missing stdin file is empty
// stdin, like the recorder's replay path. A refused file yields no digest: the case records
// nothing.
func evidenceCaseStdin(root string, stdin evidenceRecordedStdin) (evidenceDigest, bool) {
	switch stdin.kind {
	case evidenceRecordedStdinInline:
		return evidenceDigestOf([]byte(stdin.text)), true
	case evidenceRecordedStdinFile:
		opened := evidenceOpenBytes(root, evidenceRecordedCasesDir+"/"+stdin.file)
		switch opened.kind {
		case evidenceSourceAbsent:
			return evidenceDigestOf(nil), true
		case evidenceSourceBytes:
			return evidenceDigestOf(opened.bytes), true
		default:
			return evidenceDigest{}, false
		}
	default:
		return evidenceDigest{}, false
	}
}

// evidenceCLIRecorded reports whether one recorded CLI case has exactly these arguments, exits
// 0, adds no environment variables, and, when stdin is given, sends that stdin. A case reading a
// refused stdin file is skipped; no error or refusal from the filesystem leaks into the answer.
func evidenceCLIRecorded(root string, cases []evidenceRecordedCase, args []string, stdin *evidenceDigest) bool {
	for _, recorded := range cases {
		if recorded.Status.kind != evidenceStatusCode || recorded.Status.code != 0 {
			continue
		}
		if len(recorded.EnvAdd) > 0 || !slices.Equal(recorded.Args, args) {
			continue
		}
		if stdin == nil {
			return true
		}
		got, ok := evidenceCaseStdin(root, recorded.Stdin)
		if ok && got == *stdin {
			return true
		}
	}
	return false
}

// evidenceRecordedRequest is the part of an upstream RecordedRequest the lens checks. Path is
// the route path without its query; FullPath is the request target as recorded, query included.
type evidenceRecordedRequest struct {
	Name     string
	Method   string
	Path     string
	FullPath string
	Body     evidenceRecordedBody
	Status   int
}

// evidenceHTTPRecorded reports whether one recorded HTTP case has the same method, the same full
// path (query included), a 2xx response, and the same body.
func evidenceHTTPRecorded(cases []evidenceRecordedRequest, method, target string, body *evidenceDigest) bool {
	for _, recorded := range cases {
		if recorded.Status >= 200 && recorded.Status < 300 &&
			recorded.Method == method && recorded.FullPath == target &&
			evidenceSameBody(recorded.Body, body) {
			return true
		}
	}
	return false
}
