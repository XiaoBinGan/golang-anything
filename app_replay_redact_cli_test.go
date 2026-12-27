package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/app"
)

func TestAppReplayRedactJSONAndReport(t *testing.T) {
	repo := t.TempDir()
	writeAppReplayHTTPTestManifest(t, repo, "http/capture-0000000001.toml")
	writeAppReplayHTTPTestFixture(t, repo, "capture-0000000001", "/ok", http.StatusInternalServerError, "expected-secret-body")
	rawOut, _, rawErr := runAppCaptured(t, "replay", "--build", appReplayHTTPTestBuild(t), "--json", repo)
	if rawErr != nil {
		t.Fatalf("unredacted app replay --json: %v (output %q)", rawErr, rawOut)
	}
	if !strings.Contains(rawOut, "capture-0000000001") {
		t.Fatalf("unredacted replay did not name its failed fixture: %s", rawOut)
	}
	out, _, err := runAppCaptured(t, "replay", "--build", appReplayHTTPTestBuild(t), "--redact", "--json", repo)
	if err != nil {
		t.Fatalf("app replay --redact --json: %v (output %q)", err, out)
	}
	for _, secret := range []string{"capture-0000000001", "expected-secret-body", "/ok"} {
		if strings.Contains(out, secret) {
			t.Errorf("redacted replay output repeats %q: %s", secret, out)
		}
	}
	if !strings.Contains(out, "body differs") && !strings.Contains(out, "status differs") {
		t.Errorf("redacted replay lost the failure shape: %s", out)
	}
	report, err := os.ReadFile(filepath.Join(repo, app.Dir, app.ReportFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"capture-0000000001", "expected-secret-body", "/ok"} {
		if strings.Contains(string(report), secret) {
			t.Errorf("redacted replay report repeats %q:\n%s", secret, report)
		}
	}
}
