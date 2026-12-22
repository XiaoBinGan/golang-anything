package frontdoor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHTTPJournalLineMatchesUpstreamShape(t *testing.T) {
	if got, want := fnv1a64Hex([]byte("hello")), "a430d84680aabd0b"; got != want {
		t.Fatalf("FNV-1a 64 of hello = %s, want %s", got, want)
	}
	tests := []struct {
		name   string
		method string
		target string
		body   []byte
		status int
		want   string
	}{
		{
			name:   "body and status",
			method: "POST",
			target: "/api/a%20b?x=1",
			body:   []byte("hello"),
			status: 201,
			want:   `{"v":1,"kind":"http","method":"POST","path":"/api/a%20b?x=1","body_bytes":5,"body_fnv":"a430d84680aabd0b","status":201}`,
		},
		{
			name:   "empty body and no answer",
			method: "GET",
			target: "/",
			status: 0,
			want:   `{"v":1,"kind":"http","method":"GET","path":"/"}`,
		},
		{
			name:   "minimum status",
			method: "GET",
			target: "/x",
			status: FallbackStatusMin,
			want:   `{"v":1,"kind":"http","method":"GET","path":"/x","status":100}`,
		},
		{
			name:   "maximum status",
			method: "GET",
			target: "/x",
			status: FallbackStatusMax,
			want:   `{"v":1,"kind":"http","method":"GET","path":"/x","status":999}`,
		},
		{
			name:   "status below range is no answer",
			method: "GET",
			target: "/x",
			status: FallbackStatusMin - 1,
			want:   `{"v":1,"kind":"http","method":"GET","path":"/x"}`,
		},
		{
			name:   "status above range is no answer",
			method: "GET",
			target: "/x",
			status: FallbackStatusMax + 1,
			want:   `{"v":1,"kind":"http","method":"GET","path":"/x"}`,
		},
		{
			name:   "quotes backslashes and controls are JSON escaped",
			method: "G\"ET\\\n\t",
			target: "/a\"b\\c\x01",
			want:   `{"v":1,"kind":"http","method":"G\"ET\\\u000a\u0009","path":"/a\"b\\c\u0001"}`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := HTTPJournalLine(test.method, test.target, test.body, test.status); got != test.want {
				t.Fatalf("journal line = %s, want %s", got, test.want)
			}
		})
	}
}

func TestHTTPJournalLineSkipsNonOriginTargetsAndOverlongLines(t *testing.T) {
	target := "http://example.test/private?token=secret"
	got := HTTPJournalLine("GET", target, nil, 200)
	if !strings.HasPrefix(got, `{"v":1,"kind":"skipped","bytes":`) {
		t.Fatalf("non-origin target was not skipped: %s", got)
	}
	if strings.Contains(got, "example.test") || strings.Contains(got, "secret") {
		t.Fatalf("skipped record leaked the target: %s", got)
	}
	if want := fmt.Sprintf(`"bytes":%d`, len(target)); !strings.Contains(got, want) {
		t.Fatalf("skipped record = %s, want %s", got, want)
	}
	if want := fmt.Sprintf(`"fnv":"%s"`, fnv1a64Hex([]byte(target))); !strings.Contains(got, want) {
		t.Fatalf("skipped record = %s, want %s", got, want)
	}

	longTarget := "/" + strings.Repeat("a", FallbackJournalMaxLine)
	got = HTTPJournalLine("GET", longTarget, nil, 200)
	if !strings.HasPrefix(got, `{"v":1,"kind":"skipped","bytes":`) {
		t.Fatalf("overlong line was not skipped: %.80s", got)
	}
	if strings.Contains(got, longTarget) {
		t.Fatal("overlong line kept its target")
	}
}

func TestRecordHTTPFallbackAppendsAndEnforcesBounds(t *testing.T) {
	dir := t.TempDir()
	journal := filepath.Join(dir, "fallback.jsonl")

	RecordHTTPFallback(journal, "POST", "/first", []byte("hello"), 201)
	RecordHTTPFallback(journal, "GET", "/second", nil, 0)

	data, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	want := HTTPJournalLine("POST", "/first", []byte("hello"), 201) + "\n" +
		HTTPJournalLine("GET", "/second", nil, 0) + "\n"
	if string(data) != want {
		t.Fatalf("journal:\n%s\nwant:\n%s", data, want)
	}
	info, err := os.Stat(journal)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("journal mode %o exposes the file to other users", info.Mode().Perm())
	}

	full := filepath.Join(dir, "full.jsonl")
	if err := os.WriteFile(full, make([]byte, FallbackJournalMaxFile), 0o600); err != nil {
		t.Fatal(err)
	}
	RecordHTTPFallback(full, "GET", "/ignored", nil, 200)
	info, err = os.Stat(full)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != FallbackJournalMaxFile {
		t.Fatalf("full journal grew from %d to %d bytes", FallbackJournalMaxFile, info.Size())
	}

	// A directory and a destination whose parent is missing are not regular
	// journal files; the writer leaves both untouched instead of failing.
	RecordHTTPFallback(dir, "GET", "/ignored", nil, 200)
	RecordHTTPFallback(filepath.Join(dir, "missing", "journal.jsonl"), "GET", "/ignored", nil, 200)
	if _, err := os.Stat(filepath.Join(dir, "missing", "journal.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("journal below a missing directory was created: %v", err)
	}
	RecordHTTPFallback("", "GET", "/ignored", nil, 200)
}

func TestRecordHTTPFallbackDoesNotWriteIntoStandardOutput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stdout.jsonl")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdout
	os.Stdout = file
	RecordHTTPFallback(path, "GET", "/would-corrupt-output", nil, 200)
	os.Stdout = original
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 0 {
		t.Fatalf("journal wrote into stdout: %q", data)
	}
}
