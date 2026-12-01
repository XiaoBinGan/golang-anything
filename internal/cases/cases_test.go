package cases

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWriteThenReadGivesTheSameCases covers the format the whole tool stands on: `record` writes it, `diff` and `gate` read it, and a round trip that loses or reorders a case
// would show up as a mismatch nobody caused.
func TestWriteThenReadGivesTheSameCases(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cases.jsonl")
	want := []Case{
		{Fn: "pad", Args: []any{"a", float64(2)}, Ok: "aa"},
		{Fn: "count", Args: []any{""}, Err: "empty"},
		{Fn: "ratio", Args: []any{float64(1), float64(0)}, Panic: "division by zero"},
	}
	if err := Write(path, want); err != nil {
		t.Fatalf("Write: %v", err)
	}
	got, err := Read(path)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("read %d cases, wrote %d", len(got), len(want))
	}
	for i := range want {
		if got[i].Fn != want[i].Fn || got[i].Err != want[i].Err || got[i].Panic != want[i].Panic {
			t.Errorf("case %d: got %+v, want %+v", i, got[i], want[i])
		}
		if len(got[i].Args) != len(want[i].Args) {
			t.Errorf("case %d: %d args, want %d", i, len(got[i].Args), len(want[i].Args))
		}
	}
}

// TestReadNamesTheLineItCannotParse: a case file with a bad line has to say which line, or the reader is left to guess where the recording went wrong.
func TestReadNamesTheLineItCannotParse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cases.jsonl")
	body := "{\"fn\":\"pad\",\"args\":[]}\n not json\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Read(path)
	if err == nil {
		t.Fatal("a broken line was accepted")
	}
	if !strings.Contains(err.Error(), ":2:") {
		t.Errorf("the error does not name line 2: %v", err)
	}
}

// TestReadKeepsALongLine — one case can be a few hundred kilobytes, and a Scanner-based reader used to stop at its buffer with "token too long", which read as the tool being
// broken rather than the case being big.
func TestReadKeepsALongLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cases.jsonl")
	long := strings.Repeat("x", 200_000)
	if err := Write(path, []Case{{Fn: "pad", Args: []any{long}, Ok: long}}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	got, err := Read(path)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(got) != 1 || got[0].Args[0] != long {
		t.Fatalf("a 200 KB case did not survive the round trip")
	}
}
