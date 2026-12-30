package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/fingerprint"
	"github.com/XiaoBinGan/golang-anything/internal/recording"
	"github.com/XiaoBinGan/golang-anything/internal/restore"
)

func TestGateWaitsForTheRecordingLockAndRecoversBeforeReading(t *testing.T) {
	_, crate, _ := writeModernVerifyFixture(t,
		`{"fn":"f","args":[1],"ok":2}`,
		`{"fn":"f","args":[2],"ok":3}`,
	)
	if _, err := restore.SavePoint(crate); err != nil {
		t.Fatalf("SavePoint: %v", err)
	}
	// A killed fuzz round left a line gate's recording checks refuse.
	if err := os.WriteFile(filepath.Join(crate, recording.CasesFile), []byte("not a case line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	unlock, err := restore.LockRecording(crate)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- runDiff([]string{crate}, true)
	}()
	select {
	case err := <-done:
		unlock()
		t.Fatalf("gate finished while another run held the recording lock: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	unlock()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("gate did not continue after the recording lock was released")
	}
	got, err := os.ReadFile(filepath.Join(crate, recording.CasesFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "not a case line") || !strings.Contains(string(got), `{"fn":"f","args":[1],"ok":2}`) {
		t.Fatalf("gate read or kept the interrupted cases: %q", got)
	}
	if _, err := os.Stat(restore.Dir(crate)); !os.IsNotExist(err) {
		t.Fatalf("gate did not consume the restore snapshot: %v", err)
	}
}

func TestContractCLIRecoversAnInterruptedFuzzRound(t *testing.T) {
	dir := t.TempDir()
	manifest := []byte(`{"unit":"a.ts","exports":[{"name":"twice","blocked":""}]}`)
	cases := []byte("{\"fn\":\"twice\",\"args\":[2],\"ok\":4}\n")
	meta := []byte(fmt.Sprintf(`{"manifest_sha256":%q,"cases_sha256":%q,"unit":"a.ts"}`,
		fingerprint.Of(manifest), fingerprint.Of(cases)))
	for name, data := range map[string][]byte{
		"golang-anything.json": manifest,
		"cases.jsonl":          cases,
		"recorded-from.json":   meta,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := restore.SavePoint(dir); err != nil {
		t.Fatalf("SavePoint: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte("not a case line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runContract([]string{dir}); err != nil {
		t.Fatalf("runContract after interrupted fuzz: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(cases) {
		t.Fatalf("contract read or kept the interrupted cases: %q", got)
	}
	if _, err := os.Stat(restore.Dir(dir)); !os.IsNotExist(err) {
		t.Fatalf("contract did not consume the restore snapshot: %v", err)
	}
}

func TestRecordWaitsForTheRecordingLockBeforeChangingSettings(t *testing.T) {
	repo := t.TempDir()
	crate := filepath.Join(repo, "go-ports", "unit-go")
	if err := os.MkdirAll(filepath.Join(repo, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "src", "unit.ts"),
		[]byte("export function clock(n: number): number { return n }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := []byte(`{"schema":"golang-anything/port@1","unit":"src/unit.ts",` +
		`"crate":"example.com/record-lock/unit-go","files":["src/unit.ts"],` +
		`"exports":[{"name":"clock","params":["number"],"returns":"number","line":1,` +
		`"throw_lines":[],"blocked":"","receiver":""}]}`)
	path := filepath.Join(crate, "golang-anything.json")
	if err := os.WriteFile(path, manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	unlock, err := restore.LockRecording(crate)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- runRecord([]string{
			"--float-tolerance", "1e-9",
			"--inputs", filepath.Join(repo, "no-such-inputs.jsonl"),
			crate,
		})
	}()
	select {
	case err := <-done:
		unlock()
		t.Fatalf("record finished while another run held the recording lock: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	during, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(during) != string(manifest) {
		unlock()
		t.Fatalf("record changed the settings while another run held the lock:\n%s", during)
	}
	unlock()
	var recordErr error
	select {
	case recordErr = <-done:
		if recordErr == nil {
			t.Fatal("record succeeded with missing inputs")
		}
	case <-time.After(15 * time.Second):
		t.Fatal("record did not continue after the recording lock was released")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(manifest) {
		t.Fatalf("failed record did not put the settings back: %v\n%s", recordErr, after)
	}
}
