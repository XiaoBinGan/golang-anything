// Package androiddevice ports the transport and bounded build side of upstream
// src/android_device.rs: selecting a connected device, moving a driver and its
// inputs to a unique scratch directory, running it under ART, bringing output
// and progress back, and building the Go c-shared port for Android ABIs.
// Generating the Java/Kotlin JNI wrapper used by a diff driver remains outside
// this package.
package androiddevice

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	controlTimeout  = 10 * time.Second
	transferTimeout = 60 * time.Second
	buildTimeout    = 10 * time.Minute
)

var scratchCounter atomic.Uint64

// ScratchDir returns a device folder no other run uses. The process id alone is
// shared by two hosts on one device and by a later run after a crash left its
// folder behind, so the time and a process-local counter are part of the name.
func ScratchDir() string {
	now := time.Now().UnixNano()
	if now < 0 {
		now = 0
	}
	return fmt.Sprintf("/data/local/tmp/rust-anything-%d-%d-%d", os.Getpid(), now, scratchCounter.Add(1))
}

// Property is one -Dkey=value property passed to app_process.
type Property struct {
	Key   string
	Value string
}

// Device is a connected device and its scratch directory. Call Close when the
// run ends; it removes the directory even when the recording or diff failed.
type Device struct {
	Serial string
	Dir    string

	closeOnce sync.Once
	closeErr  error
}

// Select chooses the device to use: an explicit serial, else ANDROID_SERIAL,
// else the only connected device. A missing adb is reported only when one of
// the fallbacks needs it.
func Select(ctx context.Context, explicit string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	if serial := os.Getenv("ANDROID_SERIAL"); strings.TrimSpace(serial) != "" {
		return serial, nil
	}
	list, err := runADB(ctx, "", []string{"devices"}, "device list", controlTimeout)
	if err != nil {
		return "", err
	}
	devices := make([]string, 0)
	for _, line := range strings.Split(list, "\n") {
		line = strings.TrimSuffix(line, "\r")
		serial, ok := strings.CutSuffix(line, "\tdevice")
		if !ok {
			continue
		}
		if serial = strings.TrimSpace(serial); serial != "" {
			devices = append(devices, serial)
		}
	}
	switch len(devices) {
	case 0:
		return "", fmt.Errorf("no connected Android device; connect one or pass --device <serial>")
	case 1:
		return devices[0], nil
	default:
		return "", fmt.Errorf("%d Android devices connected (%s); pass --device <serial>", len(devices), strings.Join(devices, ", "))
	}
}

// Connect selects a device and creates its scratch directory. A failure to
// create the directory returns no Device and therefore leaves nothing to clean
// up; the unique name means a half-created directory is not reused.
func Connect(ctx context.Context, explicit string) (*Device, error) {
	serial, err := Select(ctx, explicit)
	if err != nil {
		return nil, err
	}
	dir := ScratchDir()
	if _, err := runADB(ctx, serial, []string{"shell", "mkdir", dir}, "device scratch directory", controlTimeout); err != nil {
		return nil, err
	}
	return &Device{Serial: serial, Dir: dir}, nil
}

// Push copies local to name in the device's scratch directory and returns the
// remote path.
func (d *Device) Push(ctx context.Context, local, name string) (string, error) {
	remote := d.Dir + "/" + name
	if _, err := runADB(ctx, d.Serial, []string{"push", local, remote}, "push "+name, transferTimeout); err != nil {
		return "", err
	}
	return remote, nil
}

// Pull copies remote into local.
func (d *Device) Pull(ctx context.Context, remote, local string) error {
	_, err := runADB(ctx, d.Serial, []string{"pull", remote, local}, "pull "+remote, transferTimeout)
	return err
}

// PullIfWritten pulls remote into local when the driver wrote it. A failed pull
// is an absent file: a run that reached no case writes no progress, and only
// the count of what it left out is lost, not the recording. Cancellation is
// never mistaken for an absent file.
func (d *Device) PullIfWritten(ctx context.Context, remote, local string) (string, bool, error) {
	if err := d.Pull(ctx, remote, local); err != nil {
		if ctx.Err() != nil {
			return "", false, fmt.Errorf("Android recording was cancelled: %w", ctx.Err())
		}
		return "", false, nil
	}
	if ctx.Err() != nil {
		return "", false, fmt.Errorf("Android recording was cancelled: %w", ctx.Err())
	}
	raw, err := os.ReadFile(local)
	if err != nil {
		return "", false, err
	}
	return string(raw), true, nil
}

// ABI returns the device's ro.product.cpu.abi, trimmed. An empty answer is an
// error: a diff cannot choose a JNI library without it.
func (d *Device) ABI(ctx context.Context) (string, error) {
	out, err := runADB(ctx, d.Serial, []string{"shell", "getprop", "ro.product.cpu.abi"}, "device ABI", controlTimeout)
	if err != nil {
		return "", err
	}
	abi := strings.TrimSpace(out)
	if abi == "" {
		return "", fmt.Errorf("the device did not report ro.product.cpu.abi")
	}
	return abi, nil
}

// Driver runs the dexed driver under ART. RA_EXIT lets us tell a driver failure
// (a stack trace on the device) apart from an adb transport failure.
func (d *Device) Driver(ctx context.Context, jar string, properties []Property, mode string, args []string, progress string) error {
	parts := []string{"CLASSPATH=" + shellQuote(jar)}
	if progress != "" {
		// Where the driver writes N as it starts input N. The env assignments
		// must come before app_process, in the form CLASSPATH=x ... app_process.
		parts = append(parts, "RUST_ANYTHING_PROGRESS="+shellQuote(progress))
	}
	parts = append(parts, "app_process", "-Dfile.encoding=UTF-8")
	for _, property := range properties {
		parts = append(parts, shellQuote("-D"+property.Key+"="+property.Value))
	}
	parts = append(parts, shellQuote("/system/bin"), shellQuote("rustanything.RustAnythingDriver"), shellQuote(mode))
	for _, arg := range args {
		parts = append(parts, shellQuote(arg))
	}
	script := strings.Join(parts, " ") + " 2>&1; echo RA_EXIT=$?"
	out, err := runADB(ctx, d.Serial, []string{"shell", script}, fmt.Sprintf("driver (%s)", mode), buildTimeout)
	if err != nil {
		return err
	}
	code := "missing"
	for _, line := range strings.Split(out, "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "RA_EXIT="); ok {
			code = value
		}
	}
	if code != "0" {
		return fmt.Errorf("the Android driver failed (exit %s):\n%s", code, strings.TrimSpace(out))
	}
	return nil
}

// Main runs a generated Java/Kotlin recorder class under ART and returns the
// lines it printed. Unlike Driver, the class is not the fixed JVM driver: the
// host recorder prints one JSONL outcome per call itself. A trailing RA_EXIT
// marker distinguishes a class failure from an adb transport failure.
func (d *Device) Main(ctx context.Context, jar, class string, args []string) (string, error) {
	parts := []string{"CLASSPATH=" + shellQuote(jar), "app_process", "-Dfile.encoding=UTF-8",
		shellQuote("/system/bin"), shellQuote(class)}
	for _, arg := range args {
		parts = append(parts, shellQuote(arg))
	}
	script := strings.Join(parts, " ") + " 2>&1; echo RA_EXIT=$?"
	out, err := runADB(ctx, d.Serial, []string{"shell", script}, "driver ("+class+")", buildTimeout)
	if err != nil {
		return "", err
	}
	code := "missing"
	output := make([]string, 0, strings.Count(out, "\n")+1)
	for _, line := range strings.Split(out, "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "RA_EXIT="); ok {
			code = value
			continue
		}
		output = append(output, line)
	}
	if code != "0" {
		return "", fmt.Errorf("the Android driver failed (exit %s):\n%s", code, strings.TrimSpace(out))
	}
	text := strings.TrimRight(strings.Join(output, "\n"), "\r\n")
	if strings.TrimSpace(text) == "" {
		return "", nil
	}
	return text + "\n", nil
}

// Close removes the device's scratch directory. It is safe to call more than
// once and returns the cleanup error from the first call.
func (d *Device) Close() error {
	if d == nil {
		return nil
	}
	d.closeOnce.Do(func() {
		if d.Dir == "" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), controlTimeout)
		defer cancel()
		_, d.closeErr = runADB(ctx, d.Serial, []string{"shell", "rm", "-rf", d.Dir}, "device cleanup", controlTimeout)
	})
	return d.closeErr
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func runADB(parent context.Context, serial string, args []string, what string, timeout time.Duration) (string, error) {
	ctx := parent
	cancel := func() {}
	if _, hasDeadline := parent.Deadline(); !hasDeadline {
		ctx, cancel = context.WithTimeout(parent, timeout)
	}
	defer cancel()

	argv := make([]string, 0, len(args)+2)
	if serial != "" {
		argv = append(argv, "-s", serial)
	}
	argv = append(argv, args...)
	cmd := exec.CommandContext(ctx, "adb", argv...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return stdout.String(), nil
	}
	if ctx.Err() != nil {
		return "", fmt.Errorf("adb %s: %w", what, ctx.Err())
	}
	text := strings.TrimSpace(stderr.String())
	if text == "" {
		text = strings.TrimSpace(stdout.String())
	}
	if text != "" {
		return "", fmt.Errorf("adb %s failed: %s", what, text)
	}
	if errors.Is(err, exec.ErrNotFound) {
		return "", fmt.Errorf("running adb (%s); is adb on PATH?: %w", what, err)
	}
	return "", fmt.Errorf("adb %s failed: %w", what, err)
}
