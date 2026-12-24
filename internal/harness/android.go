package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// This file ports the host-side validation from upstream src/android_device.rs.
// The adb transport itself lives in internal/androiddevice; installing its
// output is kept here because it must use the same case accounting, secret
// scan, dropped listing and atomic install as every host recording.

// InstallAndroidRecording checks the output a device driver produced and
// installs it as cases.jsonl only when every generated input is accounted for.
//
// written is the JSONL pulled from the device. progress is the device's progress
// log, or nil when the driver wrote none; its lines name the input it started
// with "N", "N invalid" or "N too-large". cases are the generated host inputs,
// and allowed is the number of generated inputs the caller accepts losing
// (AllowDropped can raise it from the environment). The returned listing
// includes inputs whose arguments did not fit the original's parameter types,
// as upstream's install_android_recording does.
//
// A refusal, a malformed outcome or a secret leaves dest untouched. Only after
// all checks pass are work/dropped.json and dest replaced.
func InstallAndroidRecording(crateDir, written string, progress *string, dest string, cases []map[string]any, allowed int) ([]DroppedCase, error) {
	raw, err := os.ReadFile(written)
	if err != nil {
		return nil, fmt.Errorf("reading the Android recording %s: %w", written, err)
	}
	text := string(raw)
	generated := len(cases)

	reached := generated
	skipped := map[int]string{}
	if progress != nil {
		reached, skipped = androidProgress(*progress, 0)
	}

	count := 0
	for i, line := range rustLines(text) {
		value, err := parseDeep(line)
		if err != nil {
			return nil, fmt.Errorf("invalid Android outcome at line %d: %w", i+1, err)
		}
		row, ok := value.(map[string]any)
		if !ok || !androidOutcome(row) {
			return nil, fmt.Errorf("invalid Android outcome at line %d", i+1)
		}
		count++
	}
	if reached > generated || count+len(skipped) > reached {
		return nil, fmt.Errorf("Android output disagrees with input count or progress")
	}

	counted := accountForSkipped(cases, text, reached, skipped)
	inapplicable := 0
	dropped := make([]DroppedCase, 0, len(counted))
	for _, item := range counted {
		if item.Kind == Inapplicable {
			inapplicable++
			continue
		}
		dropped = append(dropped, item)
	}
	if inapplicable > 0 {
		fmt.Fprintf(os.Stderr, "%d of %d generated inputs do not fit the original's parameter types, so it cannot be called with them: they are not in the recording\n", inapplicable, generated)
	}
	if len(dropped) > AllowDropped(allowed) {
		return nil, fmt.Errorf("%s", androidDroppedRefusal(generated, dropped, crateDir, androidFileExists(dest)))
	}

	if err := RefuseRecordedSecrets(written, nil, UnicodeEnv()); err != nil {
		return nil, err
	}
	if err := WriteDropped(filepath.Join(crateDir, WorkDir), generated, counted); err != nil {
		return nil, err
	}
	if err := Install(written, dest); err != nil {
		return nil, err
	}
	return counted, nil
}

// androidOutcome reports whether a driver line carries one of the outcomes a
// recording can compare: a result, an error, or the per-call results of a class.
func androidOutcome(row map[string]any) bool {
	for _, key := range []string{"ok", "error", "results"} {
		if _, ok := row[key]; ok {
			return true
		}
	}
	return false
}

func androidFileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// androidProgress reads the driver's progress log the way upstream's
// progress_counts does. The largest started input is reached-1; "invalid" and
// "too-large" label inputs that have no output line. skip is the number of
// inputs recorded before the attempt whose progress this is.
func androidProgress(text string, skip int) (int, map[int]string) {
	if skip < 0 {
		skip = 0
	}
	maxInt := int(^uint(0) >> 1)
	lastStarted := -1
	skipped := map[int]string{}
	for _, line := range rustLines(text) {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		number, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil || number >= uint64(maxInt) {
			continue
		}
		index := int(number)
		if index > lastStarted {
			lastStarted = index
		}
		if len(fields) < 2 || index < skip {
			continue
		}
		switch fields[1] {
		case "invalid":
			skipped[index-skip] = Inapplicable
		case "too-large":
			skipped[index-skip] = TooLarge
		}
	}
	if lastStarted < 0 {
		return 0, skipped
	}
	// upstream saturates after adding one, then subtracts skip, so a progress log
	// that only mentions attempts before skip reaches zero.
	if lastStarted+1 <= skip {
		return 0, skipped
	}
	return lastStarted + 1 - skip, skipped
}

func androidDroppedRefusal(generated int, dropped []DroppedCase, crateDir string, hadPrevious bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d of %d generated inputs are not in the recording, so no port is ever checked against them:", len(dropped), generated)
	for i, item := range dropped {
		if i == 20 {
			fmt.Fprintf(&b, "\n  ... and %d more", len(dropped)-20)
			break
		}
		fmt.Fprintf(&b, "\n  - %s (input %s): %s", item.Function, item.Input, item.Kind)
	}
	display := crateDir
	if absolute, err := filepath.Abs(crateDir); err == nil {
		display = absolute
	}
	fmt.Fprintf(&b, "\nChange the original or the inputs so each one records. To accept the loss, run `golang-anything record %s --profile android --allow-dropped %d`. ", display, len(dropped))
	if hadPrevious {
		b.WriteString("The previous cases.jsonl was kept.")
	} else {
		b.WriteString("No cases.jsonl was written.")
	}
	return b.String()
}
