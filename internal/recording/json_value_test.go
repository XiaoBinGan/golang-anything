package recording

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDecodeJSONValueKeepsNumbersAndRejectsDuplicateMembers(t *testing.T) {
	value, err := decodeJSONValue([]byte(`{"big":18446744073709551615,"decimal":1.0,"array":[{"a":1},{"a":2}]}`))
	if err != nil {
		t.Fatalf("decodeJSONValue: %v", err)
	}
	object := value.(map[string]any)
	if got := object["big"].(json.Number).String(); got != "18446744073709551615" {
		t.Fatalf("big integer = %q, want the exact spelling", got)
	}
	if got := object["decimal"].(json.Number).String(); got != "1.0" {
		t.Fatalf("decimal = %q, want 1.0", got)
	}
	for _, body := range []string{
		`{"unit":"one","unit":"two"}`,
		`{"coverage":{"lines":1,"\u006cines":2}}`,
	} {
		if _, err := decodeJSONValue([]byte(body)); err == nil || !strings.Contains(err.Error(), "duplicate JSON key") {
			t.Errorf("decodeJSONValue(%s) error = %v, want duplicate JSON key", body, err)
		}
	}
}

func TestSaveInvocationRejectsDuplicatesWithoutRewritingTheManifest(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, RecordedFromFile)
	original := []byte("{\"unit\":\"first\",\"unit\":\"second\"}\n")
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}
	err := SaveInvocation(dir, []string{"record"}, dir)
	if err == nil || !strings.Contains(err.Error(), "duplicate JSON key") {
		t.Fatalf("SaveInvocation error = %v, want duplicate JSON key", err)
	}
	after, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(after) != string(original) {
		t.Fatalf("SaveInvocation rewrote a duplicate-bearing manifest: %q", after)
	}
}
