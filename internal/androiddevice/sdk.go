package androiddevice

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// DefaultAPI is the API level Android libraries and drivers target when no
// other level is given. The generated driver uses APIs unavailable below 26.
const DefaultAPI = 26

// SDKTools finds d8 from the newest installed build-tools and android.jar from
// the newest installed platform. It returns the d8 path first and the platform
// jar second.
func SDKTools() (string, string, error) {
	sdk := ""
	for _, candidate := range sdkCandidates() {
		if candidate == "" {
			continue
		}
		if isDirectory(filepath.Join(candidate, "build-tools")) && isDirectory(filepath.Join(candidate, "platforms")) {
			sdk = candidate
			break
		}
	}
	if sdk == "" {
		return "", "", fmt.Errorf("Android SDK not found; set ANDROID_HOME")
	}

	buildTools := filepath.Join(sdk, "build-tools")
	d8Name := "d8"
	if runtime.GOOS == "windows" {
		buildToolsName := "d8.bat"
		buildToolsPath := newest(buildTools, buildToolsName)
		if buildToolsPath == "" {
			buildToolsPath = newest(buildTools, "d8")
		}
		if buildToolsPath == "" {
			return "", "", fmt.Errorf("no d8 in the SDK's build-tools; install build-tools with sdkmanager")
		}
		d8Path := filepath.Join(buildToolsPath, buildToolsName)
		if !isFile(d8Path) {
			d8Path = filepath.Join(buildToolsPath, "d8")
		}
		jar := newest(filepath.Join(sdk, "platforms"), "android.jar")
		if jar == "" {
			return "", "", fmt.Errorf("no android.jar in the SDK's platforms; install a platform with sdkmanager")
		}
		return d8Path, filepath.Join(jar, "android.jar"), nil
	}

	d8Dir := newest(buildTools, d8Name)
	if d8Dir == "" {
		return "", "", fmt.Errorf("no d8 in the SDK's build-tools; install build-tools with sdkmanager")
	}
	platformDir := newest(filepath.Join(sdk, "platforms"), "android.jar")
	if platformDir == "" {
		return "", "", fmt.Errorf("no android.jar in the SDK's platforms; install a platform with sdkmanager")
	}
	return filepath.Join(d8Dir, d8Name), filepath.Join(platformDir, "android.jar"), nil
}

// sdkCandidates mirrors upstream: the two environment variables first, then
// the usual SDK locations. An environment variable can point at an old or
// deleted SDK, so SDKTools skips candidates that do not contain both folders.
func sdkCandidates() []string {
	out := make([]string, 0, 8)
	for _, name := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if value := os.Getenv(name); value != "" {
			out = append(out, value)
		}
	}
	if home := os.Getenv("HOME"); home != "" {
		out = append(out,
			filepath.Join(home, "Android", "Sdk"),
			filepath.Join(home, "Library", "Android", "sdk"),
			filepath.Join(home, "Documents", "Android", "Sdk"),
		)
	}
	if runtime.GOOS == "windows" {
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			out = append(out, filepath.Join(local, "Android", "Sdk"))
		}
	}
	out = append(out, "/usr/lib/android-sdk", "/opt/android-sdk")
	return out
}

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// newest returns the directory below root with file in it whose version sorts
// highest, or "" when none has the file.
func newest(root, file string) string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	type candidate struct {
		key  versionKey
		path string
	}
	found := make([]candidate, 0, len(entries))
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name())
		if !isFile(filepath.Join(path, file)) {
			continue
		}
		found = append(found, candidate{key: versionKeyOf(entry.Name()), path: path})
	}
	sort.SliceStable(found, func(i, j int) bool {
		return found[i].key.compare(found[j].key) < 0
	})
	if len(found) == 0 {
		return ""
	}
	return found[len(found)-1].path
}

type versionKey struct {
	numbers []int
	release bool
}

// versionKeyOf orders SDK directory names by version. A final release sorts
// above a release candidate of the same numeric version, while a newer numeric
// version still wins.
func versionKeyOf(name string) versionKey {
	key := versionKey{release: true}
	for _, part := range strings.FieldsFunc(name, func(r rune) bool {
		return r == '-' || r == '_' || r == '.'
	}) {
		lower := strings.ToLower(part)
		if strings.HasPrefix(lower, "alpha") || strings.HasPrefix(lower, "beta") ||
			strings.HasPrefix(lower, "rc") || strings.HasPrefix(lower, "preview") {
			key.release = false
			break
		}
		for i := 0; i < len(part); {
			if part[i] < '0' || part[i] > '9' {
				i++
				continue
			}
			start := i
			for i < len(part) && part[i] >= '0' && part[i] <= '9' {
				i++
			}
			if number, err := strconv.Atoi(part[start:i]); err == nil {
				key.numbers = append(key.numbers, number)
			}
		}
	}
	return key
}

func (k versionKey) compare(other versionKey) int {
	limit := min(len(k.numbers), len(other.numbers))
	for i := 0; i < limit; i++ {
		if k.numbers[i] < other.numbers[i] {
			return -1
		}
		if k.numbers[i] > other.numbers[i] {
			return 1
		}
	}
	if len(k.numbers) != len(other.numbers) {
		if len(k.numbers) < len(other.numbers) {
			return -1
		}
		return 1
	}
	if k.release != other.release {
		if k.release {
			return 1
		}
		return -1
	}
	return 0
}

// Package compiles the Java classes in classesDir, plus any input JARs, into
// one dexed JAR ART can put on its classpath. It returns the path of driver.jar
// in work.
func Package(ctx context.Context, classesDir string, inputJars []string, work string) (string, error) {
	d8, androidJar, err := SDKTools()
	if err != nil {
		return "", err
	}
	dex := filepath.Join(work, "dex")
	if err := os.RemoveAll(dex); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dex, 0o755); err != nil {
		return "", err
	}
	// Bundle the compiled class tree into one input JAR. Passing every .class
	// path to d8 can exceed the command-line limit on large Windows projects.
	inputJar := filepath.Join(work, "driver-classes.jar")
	if err := runTool(ctx, "jar", []string{"cf", inputJar, "-C", classesDir, "."}, "jar (bundle driver classes)"); err != nil {
		return "", err
	}
	d8Args := []string{
		"--min-api", strconv.Itoa(DefaultAPI),
		"--lib", androidJar,
		"--output", dex,
		inputJar,
	}
	d8Args = append(d8Args, inputJars...)
	if err := runTool(ctx, d8, d8Args, "d8 (dex driver)"); err != nil {
		return "", err
	}
	jarPath := filepath.Join(work, "driver.jar")
	if err := runTool(ctx, "jar", []string{"cf", jarPath, "-C", dex, "classes.dex"}, "jar (package driver)"); err != nil {
		return "", err
	}
	return jarPath, nil
}

func runTool(parent context.Context, name string, args []string, what string) error {
	ctx := parent
	cancel := func() {}
	if _, hasDeadline := parent.Deadline(); !hasDeadline {
		ctx, cancel = context.WithTimeout(parent, buildTimeout)
	}
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return fmt.Errorf("running %s: %w", what, ctx.Err())
	}
	text := strings.TrimSpace(stderr.String())
	if text == "" {
		text = strings.TrimSpace(stdout.String())
	}
	if text != "" {
		return fmt.Errorf("%s failed: %s", what, text)
	}
	return fmt.Errorf("running %s: %w", what, err)
}
