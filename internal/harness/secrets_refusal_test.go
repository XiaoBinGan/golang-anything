package harness

import (
	"iter"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const refusalSecret = "EXAMPLE-1111-fake"

func writeRefusalCases(t *testing.T, content string) (dir, cases string) {
	t.Helper()
	dir = t.TempDir()
	cases = filepath.Join(dir, "cases.jsonl")
	if err := os.WriteFile(cases, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, cases
}

func TestRefuseRecordedSecretsRestoresACleanPreviousRecording(t *testing.T) {
	leaked := "{\"fn\":\"f\",\"args\":[],\"ok\":\"" + refusalSecret + "\"}\n"
	previous := []byte("{\"fn\":\"f\",\"args\":[],\"ok\":\"old\"}\n")
	_, cases := writeRefusalCases(t, leaked)

	err := RefuseRecordedSecrets(cases, previous, pairs([][2]string{{"MY_API_TOKEN", refusalSecret}}))
	if err == nil {
		t.Fatal("expected a refusal for a recording holding a secret")
	}
	got, readErr := os.ReadFile(cases)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(got) != string(previous) {
		t.Fatalf("recording = %q, want previous %q", got, previous)
	}
	for _, want := range []string{"MY_API_TOKEN (in f)", "meant to be committed", "previous recording put back"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to contain %q", err, want)
		}
	}
	if strings.Contains(err.Error(), refusalSecret) {
		t.Fatalf("error leaked the secret value: %q", err)
	}
}

func TestRefuseRecordedSecretsRemovesTheRecordingWithoutACleanPrevious(t *testing.T) {
	leaked := "{\"fn\":\"f\",\"args\":[],\"ok\":\"" + refusalSecret + "\"}\n"
	env := pairs([][2]string{{"MY_API_TOKEN", refusalSecret}})

	for name, previous := range map[string][]byte{
		"no previous":    nil,
		"dirty previous": []byte(leaked),
	} {
		t.Run(name, func(t *testing.T) {
			_, cases := writeRefusalCases(t, leaked)
			err := RefuseRecordedSecrets(cases, previous, env)
			if err == nil {
				t.Fatal("expected a refusal")
			}
			if _, statErr := os.Stat(cases); !os.IsNotExist(statErr) {
				t.Fatalf("recording still exists: %v", statErr)
			}
			if name == "dirty previous" && strings.Contains(err.Error(), "put back") {
				t.Fatalf("a previous recording holding the secret was put back: %q", err)
			}
			if !strings.Contains(err.Error(), "it was removed") {
				t.Fatalf("error = %q, want it to say the recording was removed", err)
			}
		})
	}
}

func TestRefuseRecordedSecretsRestoresANonNilEmptyPrevious(t *testing.T) {
	leaked := "{\"fn\":\"f\",\"args\":[],\"ok\":\"" + refusalSecret + "\"}\n"
	_, cases := writeRefusalCases(t, leaked)
	err := RefuseRecordedSecrets(cases, []byte{}, pairs([][2]string{{"MY_API_TOKEN", refusalSecret}}))
	if err == nil {
		t.Fatal("expected a refusal")
	}
	got, readErr := os.ReadFile(cases)
	if readErr != nil {
		t.Fatalf("empty previous recording was not put back: %v", readErr)
	}
	if len(got) != 0 {
		t.Fatalf("recording = %q, want empty", got)
	}
	if !strings.Contains(err.Error(), "previous recording put back") {
		t.Fatalf("error = %q", err)
	}
}

func TestRefuseRecordedSecretsLeavesACleanRecordingAlone(t *testing.T) {
	clean := "{\"fn\":\"f\",\"args\":[],\"ok\":\"fine\"}\n"
	_, cases := writeRefusalCases(t, clean)
	previous := []byte("{\"fn\":\"f\",\"args\":[],\"ok\":\"old\"}\n")
	if err := RefuseRecordedSecrets(cases, previous, pairs([][2]string{{"MY_API_TOKEN", refusalSecret}})); err != nil {
		t.Fatalf("clean recording refused: %v", err)
	}
	got, err := os.ReadFile(cases)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != clean {
		t.Fatalf("recording changed to %q", got)
	}
}

func TestRefuseRecordedSecretsIgnoresAMissingOrInvalidRecording(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.jsonl")
	if err := RefuseRecordedSecrets(missing, nil, pairs([][2]string{{"MY_API_TOKEN", refusalSecret}})); err != nil {
		t.Fatalf("missing recording refused: %v", err)
	}
	invalid := filepath.Join(dir, "invalid.jsonl")
	// Invalid UTF-8 cannot be searched as text, matching upstream's
	// read_to_string, which declines to read it.
	if err := os.WriteFile(invalid, []byte{0xff, 0xfe}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RefuseRecordedSecrets(invalid, nil, pairs([][2]string{{"MY_API_TOKEN", refusalSecret}})); err != nil {
		t.Fatalf("invalid recording refused: %v", err)
	}
}

func TestRefuseRecordedSecretsReadsTheEnvironmentOnce(t *testing.T) {
	leaked := "{\"fn\":\"f\",\"args\":[],\"ok\":\"" + refusalSecret + "\"}\n"
	_, cases := writeRefusalCases(t, leaked)
	// A sequence that can only be consumed once catches an implementation that
	// reuses it to check the previous recording: that would wrongly believe a
	// dirty backup was clean and restore it.
	used := false
	once := iter.Seq2[string, string](func(yield func(string, string) bool) {
		if used {
			return
		}
		used = true
		yield("MY_API_TOKEN", refusalSecret)
	})
	err := RefuseRecordedSecrets(cases, []byte(leaked), once)
	if err == nil {
		t.Fatal("expected a refusal")
	}
	if _, statErr := os.Stat(cases); !os.IsNotExist(statErr) {
		t.Fatalf("dirty previous recording was restored: %v", statErr)
	}
}

func TestRefuseRecordedSecretsEmptiesWhenTheRecordingCannotBeRemoved(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("folder permissions do not block removal here")
	}
	dir, cases := writeRefusalCases(t, "{\"fn\":\"f\",\"args\":[],\"ok\":\""+refusalSecret+"\"}\n")
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	err := RefuseRecordedSecrets(cases, nil, pairs([][2]string{{"MY_API_TOKEN", refusalSecret}}))
	if err == nil {
		t.Fatal("expected a refusal")
	}
	got, readErr := os.ReadFile(cases)
	if readErr != nil {
		t.Fatalf("recording was neither removed nor left to empty: %v", readErr)
	}
	if len(got) != 0 {
		t.Fatalf("recording = %q, want empty", got)
	}
	if !strings.Contains(err.Error(), "it was emptied") {
		t.Fatalf("error = %q", err)
	}
}

func TestRefuseRecordedSecretsExplainsWhenNeitherRemovalNorEmptyingWorks(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file and folder permissions do not block writes here")
	}
	dir, cases := writeRefusalCases(t, "{\"fn\":\"f\",\"args\":[],\"ok\":\""+refusalSecret+"\"}\n")
	t.Cleanup(func() {
		_ = os.Chmod(dir, 0o755)
		_ = os.Chmod(cases, 0o644)
	})
	if err := os.Chmod(cases, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	err := RefuseRecordedSecrets(cases, nil, pairs([][2]string{{"MY_API_TOKEN", refusalSecret}}))
	if err == nil {
		t.Fatal("expected a refusal")
	}
	if !strings.Contains(err.Error(), "could be neither removed nor emptied: delete it by hand") {
		t.Fatalf("error = %q", err)
	}
}
