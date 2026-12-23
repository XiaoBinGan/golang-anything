package obligations

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestEvidenceDigestIsLengthAndFNV(t *testing.T) {
	data := []byte("hello")
	got := evidenceDigestOf(data)
	want := evidenceDigest{Bytes: 5, FNV: Fingerprint(data)}
	if got != want {
		t.Fatalf("digest = %+v, want %+v", got, want)
	}
	if got.FNV != "a430d84680aabd0b" {
		t.Fatalf("FNV of hello = %q", got.FNV)
	}
	if empty := evidenceDigestOf(nil); empty.Bytes != 0 || empty.FNV != Fingerprint(nil) {
		t.Fatalf("empty digest = %+v", empty)
	}
}

func TestEvidenceSameBodyMatchesUpstreamBodyStates(t *testing.T) {
	data := []byte("body")
	digest := evidenceDigestOf(data)
	empty := evidenceDigestOf(nil)
	tests := []struct {
		name string
		sent evidenceRecordedBody
		want *evidenceDigest
		ok   bool
	}{
		{"none without digest", evidenceRecordedBody{kind: evidenceBodyNone}, nil, true},
		{"none with digest", evidenceRecordedBody{kind: evidenceBodyNone}, &digest, false},
		{"empty bytes without digest", evidenceRecordedBody{kind: evidenceBodyBytes}, nil, true},
		{"empty bytes with digest", evidenceRecordedBody{kind: evidenceBodyBytes}, &digest, false},
		{"matching bytes", evidenceRecordedBody{kind: evidenceBodyBytes, bytes: data}, &digest, true},
		{"mismatching bytes", evidenceRecordedBody{kind: evidenceBodyBytes, bytes: []byte("other")}, &digest, false},
		{"empty bytes with empty digest", evidenceRecordedBody{kind: evidenceBodyBytes}, &empty, false},
		{"unread without digest", evidenceRecordedBody{kind: evidenceBodyUnread}, nil, false},
		{"unread with digest", evidenceRecordedBody{kind: evidenceBodyUnread}, &digest, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := evidenceSameBody(tc.sent, tc.want); got != tc.ok {
				t.Fatalf("same body = %v, want %v", got, tc.ok)
			}
		})
	}
}

func TestEvidenceCLIRecordedChecksArgsExitEnvAndStdin(t *testing.T) {
	root := evidenceTestRoot(t)
	args := []string{"serve", "--port", "0"}
	inline := evidenceDigestOf([]byte("hello"))
	base := evidenceRecordedCase{
		Name:   "serve",
		Args:   args,
		Status: evidenceRecordedStatus{kind: evidenceStatusCode, code: 0},
		Stdin:  evidenceRecordedStdin{kind: evidenceRecordedStdinInline, text: "hello"},
	}
	cases := []evidenceRecordedCase{base}

	if !evidenceCLIRecorded(root, cases, args, &inline) {
		t.Fatal("exact inline stdin case did not match")
	}
	if !evidenceCLIRecorded(root, cases, args, nil) {
		t.Fatal("a case matched without stdin when the fallback carries no digest")
	}
	if evidenceCLIRecorded(root, cases, []string{"serve"}, &inline) {
		t.Fatal("different arguments matched")
	}
	if evidenceCLIRecorded(root, cases, args, ptrEvidenceDigest(evidenceDigestOf([]byte("other")))) {
		t.Fatal("different stdin matched")
	}

	withEnv := base
	withEnv.EnvAdd = map[string]string{"MODE": "test"}
	if evidenceCLIRecorded(root, []evidenceRecordedCase{withEnv}, args, nil) {
		t.Fatal("a case adding environment variables recorded a fallback")
	}

	for _, status := range []evidenceRecordedStatus{
		{kind: evidenceStatusCode, code: 1},
		{kind: evidenceStatusFailed},
		{kind: evidenceStatusInterrupted},
		{kind: evidenceStatusSkipped},
	} {
		failed := base
		failed.Status = status
		if evidenceCLIRecorded(root, []evidenceRecordedCase{failed}, args, nil) {
			t.Fatalf("status %+v recorded a fallback", status)
		}
	}

	payload := []byte{0xff, 0x00, 'x'}
	evidenceWriteTestFile(t, filepath.Join(root, "rust", "app-cases", "file.stdin"), string(payload))
	fileCase := base
	fileCase.Stdin = evidenceRecordedStdin{kind: evidenceRecordedStdinFile, file: "file.stdin"}
	if !evidenceCLIRecorded(root, []evidenceRecordedCase{fileCase}, args, ptrEvidenceDigest(evidenceDigestOf(payload))) {
		t.Fatal("file stdin did not match, including non-text bytes")
	}
	if evidenceCLIRecorded(root, []evidenceRecordedCase{fileCase}, args, ptrEvidenceDigest(evidenceDigestOf([]byte("other")))) {
		t.Fatal("different file stdin matched")
	}

	missingCase := base
	missingCase.Stdin = evidenceRecordedStdin{kind: evidenceRecordedStdinFile, file: "missing.stdin"}
	if !evidenceCLIRecorded(root, []evidenceRecordedCase{missingCase}, args, ptrEvidenceDigest(evidenceDigestOf(nil))) {
		t.Fatal("a missing stdin file did not read as empty stdin")
	}
	if evidenceCLIRecorded(root, []evidenceRecordedCase{missingCase}, args, &inline) {
		t.Fatal("a missing stdin file matched non-empty stdin")
	}

	dirPath := filepath.Join(root, "rust", "app-cases", "dir.stdin")
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		t.Fatalf("mkdir stdin directory: %v", err)
	}
	dirCase := base
	dirCase.Stdin = evidenceRecordedStdin{kind: evidenceRecordedStdinFile, file: "dir.stdin"}
	if evidenceCLIRecorded(root, []evidenceRecordedCase{dirCase}, args, ptrEvidenceDigest(evidenceDigestOf(nil))) {
		t.Fatal("a directory stdin was read")
	}
}

func TestEvidenceCLIRecordedRefusesStdinLinkLeavingRoot(t *testing.T) {
	root := evidenceTestRoot(t)
	outside := evidenceTestRoot(t)
	secret := []byte("secret")
	evidenceWriteTestFile(t, filepath.Join(outside, "secret.stdin"), string(secret))
	if err := os.MkdirAll(filepath.Join(root, "rust", "app-cases"), 0o755); err != nil {
		t.Fatalf("mkdir cases: %v", err)
	}
	link := filepath.Join(root, "rust", "app-cases", "leak.stdin")
	if err := os.Symlink(filepath.Join(outside, "secret.stdin"), link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	args := []string{"serve"}
	recorded := evidenceRecordedCase{
		Args:   args,
		Status: evidenceRecordedStatus{kind: evidenceStatusCode},
		Stdin:  evidenceRecordedStdin{kind: evidenceRecordedStdinFile, file: "leak.stdin"},
	}
	for _, digest := range []evidenceDigest{evidenceDigestOf(secret), evidenceDigestOf(nil)} {
		if evidenceCLIRecorded(root, []evidenceRecordedCase{recorded}, args, &digest) {
			t.Fatalf("a stdin link leaving the root counted for digest %+v", digest)
		}
	}
}

func TestEvidenceHTTPRecordedChecksMethodTargetStatusAndBody(t *testing.T) {
	body := []byte(`{"a":1}`)
	digest := evidenceDigestOf(body)
	requests := []evidenceRecordedRequest{
		{
			Name: "ok", Method: "POST", Path: "/items", FullPath: "/items?page=2",
			Body: evidenceRecordedBody{kind: evidenceBodyBytes, bytes: body}, Status: 201,
		},
		{
			Name: "none", Method: "GET", Path: "/empty", FullPath: "/empty",
			Body: evidenceRecordedBody{kind: evidenceBodyNone}, Status: 200,
		},
		{
			Name: "unread", Method: "GET", Path: "/unread", FullPath: "/unread",
			Body: evidenceRecordedBody{kind: evidenceBodyUnread}, Status: 200,
		},
		{
			Name: "redirect", Method: "POST", Path: "/items", FullPath: "/items?page=2",
			Body: evidenceRecordedBody{kind: evidenceBodyBytes, bytes: body}, Status: 302,
		},
	}

	if !evidenceHTTPRecorded(requests, "POST", "/items?page=2", &digest) {
		t.Fatal("matching request with query and body did not match")
	}
	if evidenceHTTPRecorded(requests, "POST", "/items", &digest) {
		t.Fatal("request without its query matched")
	}
	if evidenceHTTPRecorded(requests, "GET", "/items?page=2", &digest) {
		t.Fatal("request with a different method matched")
	}
	if !evidenceHTTPRecorded(requests, "GET", "/empty", nil) {
		t.Fatal("request with no body did not match no digest")
	}
	if evidenceHTTPRecorded(requests, "GET", "/empty", &digest) {
		t.Fatal("request with no body matched a digest")
	}
	if evidenceHTTPRecorded(requests, "GET", "/unread", nil) ||
		evidenceHTTPRecorded(requests, "GET", "/unread", ptrEvidenceDigest(evidenceDigestOf(nil))) {
		t.Fatal("an unread body matched")
	}
	onlyRedirect := requests[3:]
	if evidenceHTTPRecorded(onlyRedirect, "POST", "/items?page=2", &digest) {
		t.Fatal("a non-2xx case recorded a fallback")
	}
	for _, status := range []int{199, 300, 404, 500} {
		request := requests[0]
		request.Status = status
		if evidenceHTTPRecorded([]evidenceRecordedRequest{request}, "POST", "/items?page=2", &digest) {
			t.Fatalf("status %d recorded a fallback", status)
		}
	}
}

func TestEvidenceRecordedAggregatesPreserveOrder(t *testing.T) {
	root := evidenceTestRoot(t)
	args := []string{"status"}
	digest := evidenceDigestOf([]byte("ok"))
	cases := []evidenceRecordedCase{
		{Args: []string{"status", "--short"}, Status: evidenceRecordedStatus{kind: evidenceStatusCode}, Stdin: evidenceRecordedStdin{kind: evidenceRecordedStdinInline, text: "ok"}},
		{Args: args, Status: evidenceRecordedStatus{kind: evidenceStatusCode}, Stdin: evidenceRecordedStdin{kind: evidenceRecordedStdinInline, text: "ok"}},
	}
	if !evidenceCLIRecorded(root, cases, args, &digest) {
		t.Fatal("a later matching case was not seen")
	}
	requests := []evidenceRecordedRequest{
		{Method: "GET", FullPath: "/a", Body: evidenceRecordedBody{kind: evidenceBodyNone}, Status: 404},
		{Method: "GET", FullPath: "/a", Body: evidenceRecordedBody{kind: evidenceBodyNone}, Status: 200},
	}
	if !evidenceHTTPRecorded(requests, "GET", "/a", nil) {
		t.Fatal("a later matching request was not seen")
	}
}

func ptrEvidenceDigest(digest evidenceDigest) *evidenceDigest { return &digest }

func TestEvidenceSameBodyPointerNilIsDistinctFromEmptyDigest(t *testing.T) {
	empty := evidenceDigestOf(nil)
	got := []bool{
		evidenceSameBody(evidenceRecordedBody{kind: evidenceBodyNone}, nil),
		evidenceSameBody(evidenceRecordedBody{kind: evidenceBodyNone}, &empty),
		evidenceSameBody(evidenceRecordedBody{kind: evidenceBodyBytes}, nil),
		evidenceSameBody(evidenceRecordedBody{kind: evidenceBodyBytes}, &empty),
	}
	want := []bool{true, false, true, false}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("body state decisions = %v, want %v", got, want)
	}
}
