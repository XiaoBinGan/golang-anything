package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func androidCases(t *testing.T, raw string) []map[string]any {
	t.Helper()
	value, err := parseDeep(raw)
	if err != nil {
		t.Fatal(err)
	}
	items, ok := value.([]any)
	if !ok {
		t.Fatalf("cases are not an array: %#v", value)
	}
	cases := make([]map[string]any, 0, len(items))
	for _, item := range items {
		object, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("case is not an object: %#v", item)
		}
		cases = append(cases, object)
	}
	return cases
}

func progressOf(text string) *string { return &text }

func androidFixture(t *testing.T, written, previous string) (crateDir, pulled, dest string) {
	t.Helper()
	crateDir = t.TempDir()
	if err := os.MkdirAll(filepath.Join(crateDir, WorkDir), 0o755); err != nil {
		t.Fatal(err)
	}
	pulled = filepath.Join(crateDir, "out.jsonl")
	if err := os.WriteFile(pulled, []byte(written), 0o644); err != nil {
		t.Fatal(err)
	}
	dest = filepath.Join(crateDir, "cases.jsonl")
	if previous != "" {
		if err := os.WriteFile(dest, []byte(previous), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return crateDir, pulled, dest
}

func fileLines(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

func TestInstallAndroidRecordingRequiresEveryInput(t *testing.T) {
	cases := androidCases(t, `[{"fn":"add","args":[1,2]},{"fn":"add","args":[2,3]},{"fn":"add","args":[3,4]}]`)
	first := "{\"fn\":\"add\",\"args\":[1,2],\"ok\":3,\"post\":true}\n"
	old := "{\"fn\":\"add\",\"args\":[9,9],\"ok\":18}\n"
	wantRefusal := []string{"1 of 3 generated inputs", "--profile android --allow-dropped 1", "previous cases.jsonl was kept"}

	t.Run("short with one inapplicable refuses and keeps the old file", func(t *testing.T) {
		t.Setenv("RUST_ANYTHING_ALLOW_DROPPED", "")
		crate, pulled, dest := androidFixture(t, first, old)
		counted, err := InstallAndroidRecording(crate, pulled, progressOf("0\n1 invalid\n1\n"), dest, cases, 0)
		if err == nil {
			t.Fatalf("installed a short recording: %#v", counted)
		}
		for _, part := range wantRefusal {
			if !strings.Contains(err.Error(), part) {
				t.Fatalf("error = %q, want %q", err, part)
			}
		}
		if got := fileLines(t, dest); len(got) != 1 || got[0] != strings.TrimSpace(old) {
			t.Fatalf("dest = %#v, want the previous recording", got)
		}
	})

	t.Run("the same inputs with the inapplicable one listed install", func(t *testing.T) {
		t.Setenv("RUST_ANYTHING_ALLOW_DROPPED", "")
		written := first + "{\"fn\":\"add\",\"args\":[3,4],\"ok\":7,\"post\":true}\n"
		crate, pulled, dest := androidFixture(t, written, old)
		counted, err := InstallAndroidRecording(crate, pulled, progressOf("0\n1 invalid\n2\n"), dest, cases, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(counted) != 1 || counted[0].Kind != Inapplicable {
			t.Fatalf("counted = %#v", counted)
		}
		if got := fileLines(t, dest); len(got) != 2 || got[0] != strings.TrimSpace(first) {
			t.Fatalf("dest = %#v, want the whole recording", got)
		}
	})

	t.Run("without progress a count of lines is all there is", func(t *testing.T) {
		t.Setenv("RUST_ANYTHING_ALLOW_DROPPED", "")
		crate, pulled, dest := androidFixture(t, first, old)
		if _, err := InstallAndroidRecording(crate, pulled, nil, dest, cases, 0); err == nil {
			t.Fatal("installed when two inputs had no line and no progress")
		}
		if got := fileLines(t, dest); len(got) != 1 || got[0] != strings.TrimSpace(old) {
			t.Fatalf("dest = %#v, want the previous recording", got)
		}

		if err := WriteDropped(filepath.Join(crate, WorkDir), 3, nil); err != nil {
			t.Fatal(err)
		}
		counted, err := InstallAndroidRecording(crate, pulled, nil, dest, cases, 2)
		if err != nil {
			t.Fatal(err)
		}
		if len(counted) != 2 || counted[0].Kind != NotEncoded || counted[1].Kind != NotEncoded {
			t.Fatalf("counted = %#v", counted)
		}
		if got := fileLines(t, dest); len(got) != 1 || got[0] != strings.TrimSpace(first) {
			t.Fatalf("dest = %#v, want the single written line", got)
		}
		generated, dropped, ok := ReadDropped(filepath.Join(crate, WorkDir))
		if !ok || generated != 3 || len(dropped) != 2 {
			t.Fatalf("dropped.json = %d, %#v, %v", generated, dropped, ok)
		}
	})

	t.Run("malformed JSON is refused even when all losses are allowed", func(t *testing.T) {
		t.Setenv("RUST_ANYTHING_ALLOW_DROPPED", "")
		crate, pulled, dest := androidFixture(t, "{bad json\n", old)
		if _, err := InstallAndroidRecording(crate, pulled, nil, dest, cases, 3); err == nil {
			t.Fatal("malformed JSON was installed")
		}
		if got := fileLines(t, dest); len(got) != 1 || got[0] != strings.TrimSpace(old) {
			t.Fatalf("dest = %#v, want the previous recording", got)
		}
	})
}

func TestInstallAndroidRecordingKeepsTooLargeDistinctFromInapplicable(t *testing.T) {
	t.Setenv("RUST_ANYTHING_ALLOW_DROPPED", "")
	cases := androidCases(t, `[{"fn":"f","args":[1]},{"fn":"f","args":[2]}]`)
	first := "{\"fn\":\"f\",\"args\":[1],\"ok\":1}\n"
	old := "{\"fn\":\"f\",\"args\":[9],\"ok\":9}\n"
	crate, pulled, dest := androidFixture(t, first, old)

	_, err := InstallAndroidRecording(crate, pulled, progressOf("0\n1 too-large\n"), dest, cases, 0)
	if err == nil || !strings.Contains(err.Error(), "over the size limit") {
		t.Fatalf("error = %v, want a too-large dropped kind", err)
	}
	if got := fileLines(t, dest); len(got) != 1 || got[0] != strings.TrimSpace(old) {
		t.Fatalf("dest = %#v after refusal", got)
	}

	counted, err := InstallAndroidRecording(crate, pulled, progressOf("0\n1 too-large\n"), dest, cases, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(counted) != 1 || counted[0].Kind != TooLarge {
		t.Fatalf("counted = %#v, want one TooLarge", counted)
	}
	if got := fileLines(t, dest); len(got) != 1 || got[0] != strings.TrimSpace(first) {
		t.Fatalf("dest = %#v", got)
	}
}

func TestInstallAndroidRecordingDoesNotSpendTheAllowanceOnInapplicableInputs(t *testing.T) {
	t.Setenv("RUST_ANYTHING_ALLOW_DROPPED", "")
	cases := androidCases(t, `[{"fn":"f","args":[1]},{"fn":"f","args":[2]}]`)
	second := "{\"fn\":\"f\",\"args\":[2],\"ok\":2}\n"
	crate, pulled, dest := androidFixture(t, second, "")
	counted, err := InstallAndroidRecording(crate, pulled, progressOf("0 invalid\n1\n"), dest, cases, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(counted) != 1 || counted[0].Kind != Inapplicable {
		t.Fatalf("counted = %#v", counted)
	}
	if got := fileLines(t, dest); len(got) != 1 || got[0] != strings.TrimSpace(second) {
		t.Fatalf("dest = %#v", got)
	}
	generated, dropped, ok := ReadDropped(filepath.Join(crate, WorkDir))
	if !ok || generated != 2 || len(dropped) != 1 || dropped[0].Kind != Inapplicable {
		t.Fatalf("dropped.json = %d, %#v, %v", generated, dropped, ok)
	}
}

func TestInstallAndroidRecordingRejectsOutcomesAndDisagreeingProgress(t *testing.T) {
	cases := androidCases(t, `[{"fn":"f","args":[1]},{"fn":"f","args":[2]}]`)
	old := "{\"fn\":\"f\",\"args\":[9],\"ok\":9}\n"
	tests := []struct {
		name     string
		written  string
		progress *string
		want     string
	}{
		{
			name:     "line without an outcome",
			written:  "{\"fn\":\"f\",\"args\":[1]}\n",
			progress: progressOf("0\n"),
			want:     "invalid Android outcome at line 1",
		},
		{
			name:     "progress beyond the generated inputs",
			written:  "{\"fn\":\"f\",\"args\":[1],\"ok\":1}\n",
			progress: progressOf("2\n"),
			want:     "disagrees with input count or progress",
		},
		{
			name:     "more output than reached inputs",
			written:  "{\"fn\":\"f\",\"args\":[1],\"ok\":1}\n{\"fn\":\"f\",\"args\":[2],\"ok\":2}\n",
			progress: progressOf("0\n"),
			want:     "disagrees with input count or progress",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("RUST_ANYTHING_ALLOW_DROPPED", "")
			crate, pulled, dest := androidFixture(t, test.written, old)
			_, err := InstallAndroidRecording(crate, pulled, test.progress, dest, cases, 2)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
			if got := fileLines(t, dest); len(got) != 1 || got[0] != strings.TrimSpace(old) {
				t.Fatalf("dest = %#v, want the previous recording", got)
			}
			if _, err := os.Stat(filepath.Join(crate, WorkDir, DroppedFile)); !os.IsNotExist(err) {
				t.Fatalf("a refused recording wrote dropped.json: %v", err)
			}
		})
	}
}

func TestInstallAndroidRecordingRefusesASecretWithoutTouchingThePreviousFile(t *testing.T) {
	t.Setenv("RUST_ANYTHING_ALLOW_DROPPED", "")
	const name = "GA_ANDROID_TEST_API_TOKEN"
	const value = "EXAMPLE-9999-android-secret"
	t.Setenv(name, value)
	old := "{\"fn\":\"f\",\"args\":[9],\"ok\":9}\n"
	written := "{\"fn\":\"f\",\"args\":[1],\"ok\":\"" + value + "\"}\n"
	cases := androidCases(t, `[{"fn":"f","args":[1]}]`)
	crate, pulled, dest := androidFixture(t, written, old)

	_, err := InstallAndroidRecording(crate, pulled, progressOf("0\n"), dest, cases, 0)
	if err == nil {
		t.Fatal("installed a recording holding an environment secret")
	}
	if strings.Contains(err.Error(), value) {
		t.Fatalf("error leaked the secret value: %q", err)
	}
	if got := fileLines(t, dest); len(got) != 1 || got[0] != strings.TrimSpace(old) {
		t.Fatalf("dest = %#v, want the previous recording", got)
	}
}

func TestAndroidProgressLabelsSkippedInputsAndHonorsSkip(t *testing.T) {
	text := "0\n1 invalid\n2 too-large\n3\njunk\n4 unknown\n"
	reached, skipped := androidProgress(text, 0)
	if reached != 5 {
		t.Fatalf("reached = %d, want 5", reached)
	}
	if skipped[1] != Inapplicable || skipped[2] != TooLarge || len(skipped) != 2 {
		t.Fatalf("skipped = %#v", skipped)
	}
	reached, skipped = androidProgress("0\n1\n", 3)
	if reached != 0 || len(skipped) != 0 {
		t.Fatalf("progress before skip = %d, %#v", reached, skipped)
	}
	reached, skipped = androidProgress(text, 2)
	if reached != 3 || skipped[0] != TooLarge || len(skipped) != 1 {
		t.Fatalf("progress after skip = %d, %#v", reached, skipped)
	}
	reached, skipped = androidProgress("+3\n+3 invalid\n", 0)
	if reached != 4 || skipped[3] != Inapplicable || len(skipped) != 1 {
		t.Fatalf("plus-prefixed progress = %d, %#v", reached, skipped)
	}
	maxInt := int(^uint(0) >> 1)
	reached, _ = androidProgress(fmt.Sprintf("%d\n", maxInt), 0)
	if reached != maxInt {
		t.Fatalf("largest progress index reached %d, want saturation at %d", reached, maxInt)
	}
	reached, _ = androidProgress(fmt.Sprintf("%d\n", maxInt), 2)
	if reached != maxInt-2 {
		t.Fatalf("largest progress index after skip = %d, want %d", reached, maxInt-2)
	}
}
