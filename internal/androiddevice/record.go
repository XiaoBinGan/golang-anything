package androiddevice

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/harness"
)

// RecordOptions drives an explicit JVM driver JAR in its record mode (a
// low-level compatibility path). The CLI's record --profile android generates a
// self-contained Recorder instead and needs no driver JAR. The host has already
// generated the inputs; this bounded transport pushes the driver, targets and
// inputs, runs them under ART, pulls the outcomes and progress, and installs the
// recording only when every input is accounted for.
type RecordOptions struct {
	CrateDir    string
	Serial      string
	DriverJar   string
	TargetsPath string
	CasesPath   string
	Allowed     int
	// Progress receives short status lines. Nil keeps the command quiet.
	Progress func(string)
}

// RecordResult is the installed recording and the inputs the driver did not
// record. A short recording is refused by harness.InstallAndroidRecording.
type RecordResult struct {
	Destination string
	Dropped     []harness.DroppedCase
}

// RunRecord is the bounded adb half of upstream android_device::record. It
// expects a driver JAR exposing rustanything.RustAnythingDriver's record mode;
// the CLI's generated Recorder path uses Device.Main instead.
func RunRecord(ctx context.Context, opts RecordOptions) (RecordResult, error) {
	if opts.CrateDir == "" || opts.DriverJar == "" || opts.TargetsPath == "" || opts.CasesPath == "" {
		return RecordResult{}, fmt.Errorf("Android record needs a crate, driver JAR, targets file and cases file")
	}
	driverJar, err := filepath.Abs(opts.DriverJar)
	if err != nil {
		return RecordResult{}, err
	}
	targets, err := filepath.Abs(opts.TargetsPath)
	if err != nil {
		return RecordResult{}, err
	}
	inputCases, err := filepath.Abs(opts.CasesPath)
	if err != nil {
		return RecordResult{}, err
	}
	for name, path := range map[string]string{"driver": driverJar, "targets": targets, "inputs": inputCases} {
		if info, statErr := os.Stat(path); statErr != nil || info.IsDir() {
			return RecordResult{}, fmt.Errorf("Android record %s is not a file: %s", name, path)
		}
	}
	crate, err := filepath.Abs(opts.CrateDir)
	if err != nil {
		return RecordResult{}, err
	}
	if _, _, err := CheckAndroidManifest(crate); err != nil {
		return RecordResult{}, err
	}
	work, err := WorkDir(crate, "record")
	if err != nil {
		return RecordResult{}, err
	}
	device, err := Connect(ctx, opts.Serial)
	if err != nil {
		return RecordResult{}, err
	}
	defer device.Close()
	if opts.Progress != nil {
		opts.Progress("connected to " + device.Serial)
	}
	remoteJar, err := device.Push(ctx, driverJar, "driver.jar")
	if err != nil {
		return RecordResult{}, err
	}
	remoteTargets, err := device.Push(ctx, targets, "targets.json")
	if err != nil {
		return RecordResult{}, err
	}
	remoteCases, err := device.Push(ctx, inputCases, "cases.json")
	if err != nil {
		return RecordResult{}, err
	}
	remoteOut := device.Dir + "/out.jsonl"
	remoteProgress := device.Dir + "/progress"
	if err := device.Driver(ctx, remoteJar, nil, "record", []string{remoteTargets, remoteCases, remoteOut, "0"}, remoteProgress); err != nil {
		return RecordResult{}, err
	}
	localOut := filepath.Join(work, "out.jsonl")
	if err := device.Pull(ctx, remoteOut, localOut); err != nil {
		return RecordResult{}, err
	}
	progress, present, err := device.PullIfWritten(ctx, remoteProgress, filepath.Join(work, "progress"))
	if err != nil {
		return RecordResult{}, err
	}
	var progressPtr *string
	if present {
		progressPtr = &progress
	}
	// Decode the generated host inputs so installation can align outcomes and
	// apply the same dropped-input allowance as the host recorder.
	cases, err := readInputCases(inputCases)
	if err != nil {
		return RecordResult{}, err
	}
	dest := filepath.Join(crate, "cases.jsonl")
	before, _ := os.Stat(dest)
	dropped, err := harness.InstallAndroidRecording(crate, localOut, progressPtr, dest, cases, opts.Allowed)
	if err != nil {
		return RecordResult{}, err
	}
	if opts.Progress != nil {
		if before != nil {
			opts.Progress("installed recording over the previous cases.jsonl")
		} else {
			opts.Progress("installed recording as cases.jsonl")
		}
	}
	return RecordResult{Destination: dest, Dropped: dropped}, nil
}

func readInputCases(path string) ([]map[string]any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(string(raw))
	// The host writes one JSON array, as upstream's driver record mode reads.
	// Also accept JSONL so a prebuilt bounded fixture can be checked in directly.
	var array []map[string]any
	if strings.HasPrefix(trimmed, "[") {
		raw = []byte(trimmed)
		if err := unmarshalJSON(raw, &array); err != nil {
			return nil, fmt.Errorf("reading Android record inputs %s: %w", path, err)
		}
		return array, nil
	}
	text := trimmed
	for len(text) > 0 {
		line, rest := cutLine(text)
		text = rest
		if len(line) == 0 {
			continue
		}
		var value map[string]any
		if err := unmarshalJSON([]byte(line), &value); err != nil {
			return nil, fmt.Errorf("reading Android record inputs %s: %w", path, err)
		}
		array = append(array, value)
	}
	return array, nil
}
