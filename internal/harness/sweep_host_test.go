package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/bridge"
	"github.com/XiaoBinGan/golang-anything/internal/contract"
	"github.com/XiaoBinGan/golang-anything/internal/fingerprint"
)

type goSweepFixture struct {
	root       string
	crate      string
	source     string
	manifest   []byte
	cases      []byte
	meta       []byte
	sourceText string
}

func newGoSweepFixture(t *testing.T) goSweepFixture {
	t.Helper()
	root := t.TempDir()
	sourceRel := "src/index.ts"
	sourceText := "export function sum(values: number[]) { return values.reduce((a, b) => a + b, 0) }\n"
	source := filepath.Join(root, filepath.FromSlash(sourceRel))
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte(sourceText), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(root, "crate with space")
	if err := os.MkdirAll(filepath.Join(crate, "cmd", "portlib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(crate, "work"), 0o755); err != nil {
		t.Fatal(err)
	}

	manifest := []byte(`{
  "schema": "golang-anything/port@1",
  "crate": "example.com/sum",
  "unit": "src/index.ts",
  "files": ["src/index.ts"],
  "kind": "napi",
  "language": "ts",
  "batches": [{"function":"sum","param":"values","item":0,"class":"SumBatch","arity":1,"boolean_bytes":true}],
  "exports": [{"name":"sum","file":"src/index.ts","blocked":""}]
}
`)
	cases := []byte("{\"fn\":\"sum\",\"args\":[[1]],\"ok\":1}\n{\"fn\":\"sum\",\"args\":[[2]],\"ok\":2}\n")
	meta, err := json.MarshalIndent(map[string]any{
		"unit":            sourceRel,
		"sha256":          fingerprint.Of([]byte(sourceText)),
		"cases_sha256":    fingerprint.Of(cases),
		"manifest_sha256": fingerprint.Of(manifest),
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]string{
		"golang-anything.json": string(manifest),
		"cases.jsonl":          string(cases),
		"recorded-from.json":   string(meta) + "\n",
		"index.cjs":            bridge.IndexSource([]string{"sum"}),
		"go.mod":               "module example.com/sum\n\ngo 1.23\n",
		"port.go":              "package port\n",
		"answer.go":            "package port\n",
		"wire.go":              "package port\n",
		"cmd/portlib/main.go":  "package main\nfunc main() {}\n",
		"work/addon.c":         "/* addon */\n",
	}
	for name, body := range inputs {
		path := filepath.Join(crate, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	addon := filepath.Join(crate, "addon.node")
	if err := os.WriteFile(addon, []byte("addon"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Keep a wide margin for filesystems with coarse timestamps: the addon is
	// newer than every build input in a crate that is ready to sweep.
	older := time.Now().Add(-time.Minute)
	for name := range inputs {
		if strings.HasSuffix(name, ".go") || name == "go.mod" || name == "work/addon.c" {
			if err := os.Chtimes(filepath.Join(crate, filepath.FromSlash(name)), older, older); err != nil {
				t.Fatal(err)
			}
		}
	}
	return goSweepFixture{
		root: root, crate: crate, source: source,
		manifest: manifest, cases: cases, meta: meta, sourceText: sourceText,
	}
}

func TestGoSweepHostRunsSweepFromACrate(t *testing.T) {
	f := newGoSweepFixture(t)
	host := NewGoSweepHost(SweepHostOptions{
		Timings: func(opts BenchOptions, manifest SweepManifest, config SweepDriverConfig) ([]byte, error) {
			if opts.CrateDir != f.crate || opts.MinMS != 25 {
				t.Fatalf("timed options = %#v", opts)
			}
			if manifest.crate != "example.com/sum" {
				t.Fatalf("manifest crate = %q", manifest.crate)
			}
			want := SweepDriverConfig{
				Name: "sum", Item: 0, Class: "SumBatch", Arity: 1, Sizes: []int{2}, BooleanBytes: true,
			}
			if config.Name != want.Name || config.Item != want.Item || config.Class != want.Class ||
				config.Arity != want.Arity || config.BooleanBytes != want.BooleanBytes || len(config.Sizes) != 1 || config.Sizes[0] != 2 {
				t.Fatalf("driver config = %#v, want %#v", config, want)
			}
			return timingOutput(t), nil
		},
	})
	sizes := "2"
	report, err := RunSweep(BenchOptions{CrateDir: f.crate, MinMS: 25}, "sum", &sizes, InputCLI, host)
	if err != nil {
		t.Fatal(err)
	}
	if report.Function != "sum" || report.Parameter != "values" || report.OriginalFile != "src/index.ts" {
		t.Fatalf("report header = %#v", report)
	}
	if report.Schema != "golang-anything/batch-sweep@1" || report.Cases != 2 || len(report.Rows) != 1 {
		t.Fatalf("report = %#v", report)
	}
	if _, err := os.Stat(filepath.Join(f.crate, ".golang-anything", "recording.lock")); err != nil {
		t.Fatalf("recording lock file was not created: %v", err)
	}
}

func TestGoSweepHostManifestAdaptsTheGoManifest(t *testing.T) {
	dir := t.TempDir()
	raw := `{
  "crate": "example.com/unit",
  "unit": "src/index.ts",
  "files": ["src/index.ts"],
  "exports": [
    {"name": "sum", "blocked": ""},
    {"name": "kept", "blocked": "needs a class"}
  ],
  "batches": [{"function": "sum", "param": "values"}]
}`
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	host := NewGoSweepHost(SweepHostOptions{})
	manifest, err := host.Manifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Kind != SweepKindNAPI || manifest.Language != SweepLanguageTS {
		t.Fatalf("kind/language = %q/%q", manifest.Kind, manifest.Language)
	}
	if len(manifest.Batches) != 1 || manifest.Batches[0].Function != "sum" || manifest.Batches[0].Parameter != "values" {
		t.Fatalf("batches = %#v", manifest.Batches)
	}
	if len(manifest.Exports) != 2 || manifest.Exports[0].File != "src/index.ts" || manifest.Exports[1].File != "src/index.ts" {
		t.Fatalf("exports = %#v", manifest.Exports)
	}
	if len(manifest.loaderExports) != 1 || manifest.loaderExports[0] != "sum" {
		t.Fatalf("loader exports = %v", manifest.loaderExports)
	}
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := host.Manifest(dir); err == nil || !strings.Contains(err.Error(), "golang-anything.json") {
		t.Fatalf("bad manifest err = %v", err)
	}
}

func TestGoSweepHostSnapshotRequiresRealFilesAndTracksContracts(t *testing.T) {
	f := newGoSweepFixture(t)
	host := NewGoSweepHost(SweepHostOptions{})
	manifest, err := host.Manifest(f.crate)
	if err != nil {
		t.Fatal(err)
	}
	before, err := host.Snapshot(f.crate, manifest)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != 64 {
		t.Fatalf("contract fingerprint = %q, want 64 hex characters", before)
	}
	if err := os.WriteFile(filepath.Join(f.crate, "cases.jsonl"), append(append([]byte{}, f.cases...), []byte("{\"fn\":\"sum\",\"args\":[[3]],\"ok\":3}\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	after, err := host.Snapshot(f.crate, manifest)
	if err != nil {
		t.Fatal(err)
	}
	if after == before {
		t.Fatal("snapshot did not change after cases.jsonl changed")
	}

	index := filepath.Join(f.crate, "index.cjs")
	if err := os.Remove(index); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.crate, "standin.cjs"), index); err != nil {
		t.Fatal(err)
	}
	if _, err := host.Snapshot(f.crate, manifest); err == nil || err.Error() != "batch sweeps need a regular file for index.cjs. Run refresh and rebuild" {
		t.Fatalf("symlinked loader err = %v", err)
	}
	if err := os.Remove(index); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(index, []byte(bridge.IndexSource([]string{"sum"})), 0o644); err != nil {
		t.Fatal(err)
	}
	addon := filepath.Join(f.crate, "addon.node")
	if err := os.Remove(addon); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.crate, "standin.cjs"), addon); err != nil {
		t.Fatal(err)
	}
	if _, err := host.Snapshot(f.crate, manifest); err == nil || err.Error() != "batch sweeps need a regular file for addon.node. Run refresh and rebuild" {
		t.Fatalf("symlinked addon err = %v", err)
	}
}

func TestGoSweepHostRecordedReportsTheFirstMalformedCase(t *testing.T) {
	dir := t.TempDir()
	host := NewGoSweepHost(SweepHostOptions{})
	text, invalid, err := host.Recorded(dir)
	if err != nil || text != nil || invalid != "" {
		t.Fatalf("missing recording = %v %q %v", text, invalid, err)
	}
	valid := "{\"fn\":\"sum\",\"args\":[[1]],\"ok\":1}\n\n"
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte(valid), 0o644); err != nil {
		t.Fatal(err)
	}
	text, invalid, err = host.Recorded(dir)
	if err != nil || text == nil || *text != valid || invalid != "" {
		t.Fatalf("valid recording = %v %q %v", text, invalid, err)
	}
	bad := "{\"fn\":\"sum\",\"args\":[[1]],\"ok\":1,\"okk\":2}\n{\"fn\":\"sum\",\"args\":\n"
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	_, invalid, err = host.Recorded(dir)
	if err != nil || !strings.HasPrefix(invalid, "cases.jsonl line 1: unknown field `okk`") {
		t.Fatalf("invalid recording = %q, err = %v", invalid, err)
	}
}

func TestGoSweepHostVerifyChecksContractCasesAndOriginalSource(t *testing.T) {
	f := newGoSweepFixture(t)
	host := NewGoSweepHost(SweepHostOptions{})
	manifest, err := host.Manifest(f.crate)
	if err != nil {
		t.Fatal(err)
	}
	verdict, err := host.Verify(f.crate, manifest)
	if err != nil {
		t.Fatal(err)
	}
	if !verdict.OK || verdict.Legacy || verdict.Cases != 2 || verdict.OriginalDigests == nil {
		t.Fatalf("verdict = %#v", verdict)
	}
	if *verdict.OriginalDigests != fingerprint.Of([]byte(f.sourceText)) {
		t.Fatalf("digest = %q", *verdict.OriginalDigests)
	}

	if err := os.WriteFile(f.source, []byte(f.sourceText+"// edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	verdict, err = host.Verify(f.crate, manifest)
	if err != nil || verdict.OK || !strings.Contains(verdict.Refusal, "the original changed since `record`") {
		t.Fatalf("changed source verdict = %#v, err = %v", verdict, err)
	}

	f = newGoSweepFixture(t)
	manifest, err = host.Manifest(f.crate)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.crate, "golang-anything.json"), append(append([]byte{}, f.manifest...), '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	verdict, err = host.Verify(f.crate, manifest)
	if err != nil || verdict.OK || !strings.Contains(verdict.Refusal, "contract: manifest changed since record") {
		t.Fatalf("changed manifest verdict = %#v, err = %v", verdict, err)
	}

	if err := os.WriteFile(filepath.Join(f.crate, "recorded-from.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	verdict, err = host.Verify(f.crate, manifest)
	if err != nil || verdict.OK || !strings.Contains(verdict.Refusal, "recorded-from.json") {
		t.Fatalf("bad metadata verdict = %#v, err = %v", verdict, err)
	}
}

func TestGoSweepHostVerifyReportsLegacyAndMissingDigest(t *testing.T) {
	f := newGoSweepFixture(t)
	var saved map[string]any
	if err := json.Unmarshal(f.meta, &saved); err != nil {
		t.Fatal(err)
	}
	saved["legacy_recording"] = true
	raw, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.crate, "recorded-from.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	host := NewGoSweepHost(SweepHostOptions{})
	manifest, err := host.Manifest(f.crate)
	if err != nil {
		t.Fatal(err)
	}
	verdict, err := host.Verify(f.crate, manifest)
	if err != nil || !verdict.Legacy || !verdict.OK {
		t.Fatalf("legacy verdict = %#v, err = %v", verdict, err)
	}

	delete(saved, "sha256")
	raw, err = json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.crate, "recorded-from.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	verdict, err = host.Verify(f.crate, manifest)
	if err != nil || verdict.OK || !strings.Contains(verdict.Refusal, "has no original source fingerprint") {
		t.Fatalf("missing digest verdict = %#v, err = %v", verdict, err)
	}
}

func TestGoSweepHostStaleBuildSeesNewerGoSources(t *testing.T) {
	f := newGoSweepFixture(t)
	host := NewGoSweepHost(SweepHostOptions{})
	manifest, err := host.Manifest(f.crate)
	if err != nil {
		t.Fatal(err)
	}
	stale, err := host.StaleBuild(f.crate, manifest)
	if err != nil || stale {
		t.Fatalf("fresh build stale=%t err=%v", stale, err)
	}
	now := time.Now()
	if err := os.Chtimes(filepath.Join(f.crate, "port.go"), now, now); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(f.crate, "addon.node"), now.Add(-time.Minute), now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	stale, err = host.StaleBuild(f.crate, manifest)
	if err != nil || !stale {
		t.Fatalf("newer port.go stale=%t err=%v", stale, err)
	}
	if err := os.Remove(filepath.Join(f.crate, "addon.node")); err != nil {
		t.Fatal(err)
	}
	stale, err = host.StaleBuild(f.crate, manifest)
	if err != nil || stale {
		t.Fatalf("missing addon stale=%t err=%v", stale, err)
	}
}

func TestGoSweepHostCheckLoaderUsesTheGeneratedBridgeOrOverride(t *testing.T) {
	f := newGoSweepFixture(t)
	manifest, err := NewGoSweepHost(SweepHostOptions{}).Manifest(f.crate)
	if err != nil {
		t.Fatal(err)
	}
	target, err := SelectSweepTarget(manifest, f.crate, "sum")
	if err != nil {
		t.Fatal(err)
	}
	host := NewGoSweepHost(SweepHostOptions{})
	if err := host.CheckLoader(f.crate, manifest, target); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(f.crate, "index.cjs")
	if err := os.WriteFile(index, []byte("module.exports = {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := host.CheckLoader(f.crate, manifest, target); err == nil || !strings.Contains(err.Error(), "batch sweeps require the generated index.cjs") {
		t.Fatalf("edited loader err = %v", err)
	}
	called := false
	host = NewGoSweepHost(SweepHostOptions{CheckLoader: func(string, SweepManifest, SweepTarget) error {
		called = true
		return nil
	}})
	if err := host.CheckLoader(f.crate, manifest, target); err != nil || !called {
		t.Fatalf("override err=%v called=%t", err, called)
	}
}

func TestGoSweepHostLockAndMissingTimingDriver(t *testing.T) {
	dir := t.TempDir()
	host := NewGoSweepHost(SweepHostOptions{})
	unlock, err := host.Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	if _, err := os.Stat(filepath.Join(dir, ".golang-anything")); !os.IsNotExist(err) {
		t.Fatalf("lock created state for a folder without a crate: %v", err)
	}

	f := newGoSweepFixture(t)
	unlock, err = host.Lock(f.crate)
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	unlock()
	unlock2, err := host.Lock(f.crate)
	if err != nil {
		t.Fatal(err)
	}
	unlock2()
	manifest, err := host.Manifest(f.crate)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := host.RunTimings(BenchOptions{CrateDir: f.crate, MinMS: 1}, manifest, SweepDriverConfig{}); err == nil ||
		!strings.Contains(err.Error(), "needs a timing driver") {
		t.Fatalf("missing driver err = %v", err)
	}
}

func TestGoSweepHostOriginalDigestsCombinesMultipleFiles(t *testing.T) {
	root := t.TempDir()
	sourceDir := filepath.Join(root, "src")
	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "index.ts"), []byte("index"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "helper.ts"), []byte("helper"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := SweepManifest{crate: "example.com/unit", unit: "src/index.ts", root: root, files: []string{"src/helper.ts", "src/index.ts"}}
	host := NewGoSweepHost(SweepHostOptions{})
	first, err := host.OriginalDigests(filepath.Join(root, "crate"), manifest)
	if err != nil || first == nil {
		t.Fatalf("digest = %v, err = %v", first, err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "helper.ts"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	second, err := host.OriginalDigests(filepath.Join(root, "crate"), manifest)
	if err != nil || second == nil {
		t.Fatalf("digest = %v, err = %v", second, err)
	}
	if *first == *second {
		t.Fatal("multi-file digest did not change")
	}
}

func TestGoSweepHostSnapshotMatchesContractFingerprint(t *testing.T) {
	f := newGoSweepFixture(t)
	manifest, err := NewGoSweepHost(SweepHostOptions{}).Manifest(f.crate)
	if err != nil {
		t.Fatal(err)
	}
	got, err := NewGoSweepHost(SweepHostOptions{}).Snapshot(f.crate, manifest)
	if err != nil {
		t.Fatal(err)
	}
	files := append([]string{}, contract.ContractFiles...)
	files = append(files, "index.cjs", "addon.node", "port.go", "answer.go", "wire.go", "cmd/portlib/main.go")
	want, err := contract.Fingerprint(f.crate, files)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("snapshot = %q, want %q", got, want)
	}
}

func TestRecordingLockTryDoesNotWaitForAnotherHolder(t *testing.T) {
	f := newGoSweepFixture(t)
	unlock, err := LockRecording(f.crate)
	if err != nil {
		t.Fatal(err)
	}
	if _, taken, err := TryLockRecording(f.crate); err != nil || taken {
		t.Fatalf("TryLockRecording while held = taken %t, err %v; want false, nil", taken, err)
	}
	acquired := make(chan error, 1)
	go func() {
		again, err := LockRecording(f.crate)
		if err == nil {
			again()
		}
		acquired <- err
	}()
	select {
	case err := <-acquired:
		t.Fatalf("LockRecording did not wait for the holder: %v", err)
	case <-time.After(120 * time.Millisecond):
	}
	unlock()
	if err := <-acquired; err != nil {
		t.Fatal(err)
	}
	unlock2, taken, err := TryLockRecording(f.crate)
	if err != nil || !taken {
		t.Fatalf("TryLockRecording after release = taken %t, err %v; want true, nil", taken, err)
	}
	unlock2()

	dir := t.TempDir()
	release, taken, err := TryLockRecording(dir)
	if err != nil || taken {
		t.Fatalf("TryLockRecording on a non-crate = taken %t, err %v; want false, nil", taken, err)
	}
	release()
	if _, err := os.Stat(filepath.Join(dir, ".golang-anything")); !os.IsNotExist(err) {
		t.Fatalf("TryLockRecording created state for a non-crate: %v", err)
	}
}
