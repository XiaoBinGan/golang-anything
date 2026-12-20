package contract

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/fingerprint"
)

func TestCheckVerifiesDigest(t *testing.T) {
	dir := t.TempDir()
	manifest := []byte(`{"unit":"a.ts","exports":[{"name":"twice","blocked":""}]}`)
	cases := []byte(`{"fn":"twice","args":[2],"ok":4}` + "\n")
	meta := []byte(`{"manifest_sha256":"` + fingerprint.Of(manifest) + `","cases_sha256":"` + fingerprint.Of(cases) + `","unit":"a.ts"}`)
	for name, data := range map[string][]byte{"golang-anything.json": manifest, "cases.jsonl": cases, "recorded-from.json": meta} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r, err := Check(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Cases != 1 || len(r.Functions) != 1 || r.Digest == "" {
		t.Fatalf("result = %+v", r)
	}
	if _, err := Check(dir, r.Digest); err != nil {
		t.Fatal(err)
	}
	if _, err := Check(dir, "wrong"); err == nil {
		t.Fatal("wrong digest accepted")
	}
}
