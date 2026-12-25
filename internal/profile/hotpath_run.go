package profile

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cache"
)

// RunHotpath builds an instrumented copy of a bridge crate, replays its recorded cases through
// the Rust port under hotpath, and returns the measured report. The crate itself is left alone:
// sources, the generated replay program and hotpath's report all live under target/hotpath.
// This is upstream profile_hotpath::profile.
func RunHotpath(crateDir string) (HotpathReport, error) {
	return RunHotpathContext(context.Background(), crateDir)
}

// RunHotpathContext is RunHotpath with caller cancellation. Build and replay commands are
// bounded per stage as well, so a stalled cargo invocation does not hold the caller forever.
func RunHotpathContext(ctx context.Context, crateDir string) (HotpathReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return HotpathReport{}, err
	}
	crate, err := filepath.Abs(crateDir)
	if err != nil {
		return HotpathReport{}, err
	}
	portPath := filepath.Join(crate, "src", "port.rs")
	if info, statErr := os.Stat(portPath); statErr != nil || !info.Mode().IsRegular() {
		return HotpathReport{}, fmt.Errorf("no src/port.rs in %s (`profile --hotpath` takes a crate made by `bridge`)", crate)
	}
	cases := filepath.Join(crate, "cases.jsonl")
	if info, statErr := os.Stat(cases); statErr != nil || !info.Mode().IsRegular() {
		return HotpathReport{}, fmt.Errorf("no cases.jsonl in %s (run `golang-anything record %s` first)", crate, crate)
	}
	manifestPath := filepath.Join(crate, "Cargo.toml")
	manifestRaw, err := os.ReadFile(manifestPath)
	if err != nil {
		return HotpathReport{}, fmt.Errorf("reading %s: %w", manifestPath, err)
	}
	portRaw, err := os.ReadFile(portPath)
	if err != nil {
		return HotpathReport{}, fmt.Errorf("reading %s: %w", portPath, err)
	}
	libRaw, _ := os.ReadFile(filepath.Join(crate, "src", "lib.rs"))
	api := parseHotpathPort(string(portRaw))
	python, err := hotpathCratePython(crate)
	if err != nil {
		return HotpathReport{}, err
	}

	if err := ctx.Err(); err != nil {
		return HotpathReport{}, err
	}
	shadow := filepath.Join(crate, "target", "hotpath")
	if err := os.RemoveAll(shadow); err != nil {
		return HotpathReport{}, fmt.Errorf("clearing %s: %w", shadow, err)
	}
	if err := os.MkdirAll(filepath.Join(shadow, "src"), 0o755); err != nil {
		return HotpathReport{}, err
	}
	packageName, shadowManifest, err := hotpathShadowManifest(string(manifestRaw), crate)
	if err != nil {
		return HotpathReport{}, err
	}
	if err := os.WriteFile(filepath.Join(shadow, "Cargo.toml"), []byte(shadowManifest), 0o644); err != nil {
		return HotpathReport{}, err
	}
	if lock, readErr := os.ReadFile(filepath.Join(crate, "Cargo.lock")); readErr == nil {
		if err := os.WriteFile(filepath.Join(shadow, "Cargo.lock"), lock, 0o644); err != nil {
			return HotpathReport{}, err
		}
	}
	measured, err := hotpathCopySources(filepath.Join(crate, "src"), filepath.Join(shadow, "src"))
	if err != nil {
		return HotpathReport{}, err
	}
	modules := hotpathLibModules(string(libRaw), filepath.Join(crate, "src"))
	uses := hotpathTopLevelUses(string(portRaw))
	target, err := cache.TargetFor(shadow)
	if err != nil {
		return HotpathReport{}, err
	}
	build := func(shadow, target string) ([]hotpathBuildError, error) {
		return hotpathCargoBuildContext(ctx, shadow, target)
	}
	state, err := hotpathBuildReplay(shadow, target.Dir, api, modules, uses, python, measured, build)
	if err != nil {
		return HotpathReport{}, err
	}
	if err := ctx.Err(); err != nil {
		return HotpathReport{}, err
	}
	binary := filepath.Join(target.Dir, "release", packageName+hotpathExecutableSuffix())
	if info, statErr := os.Stat(binary); statErr != nil || !info.Mode().IsRegular() {
		return HotpathReport{}, fmt.Errorf("the hotpath replay binary was not built at %s", binary)
	}
	ident := strings.ReplaceAll(packageName, "-", "_")
	report, err := hotpathRunReplayContext(ctx, shadow, binary, cases, crate, ident)
	if err != nil {
		return HotpathReport{}, err
	}

	// The report knows which cases ran, but only the port's signatures know which functions the
	// harness could not call synchronously. Dropped arms come from the bounded compile loop above.
	for _, f := range api.Functions {
		if f.Async {
			report.NotReplayed = append(report.NotReplayed, HotpathLeft{
				Name: f.RustName,
				Why:  "async: the replay calls the port synchronously",
			})
		}
	}
	for _, class := range api.Classes {
		if class.Constructor.Async {
			report.NotReplayed = append(report.NotReplayed, HotpathLeft{
				Name: class.RustName + "::" + class.Constructor.RustName,
				Why:  "async: the replay calls the port synchronously",
			})
		}
		for _, method := range class.Methods {
			if method.Async {
				report.NotReplayed = append(report.NotReplayed, HotpathLeft{
					Name: class.RustName + "::" + method.RustName,
					Why:  "async: the replay calls the port synchronously",
				})
			}
		}
	}
	type droppedName struct {
		key  hotpathKey
		name string
		why  string
	}
	var dropped []droppedName
	for key, why := range state.Dropped {
		var name string
		switch key.kind {
		case hotpathKeyFunction, hotpathKeyClass:
			name = key.name
		case hotpathKeyMethod:
			name = key.name + "::" + key.method
		default:
			continue
		}
		dropped = append(dropped, droppedName{key: key, name: name, why: why})
	}
	// Upstream keeps dropped pieces in a BTreeMap<Key, _>: functions, then classes, then
	// methods, each sorted by name. Stable output keeps two runs of the same crate comparable.
	sort.Slice(dropped, func(i, j int) bool {
		if dropped[i].key.kind != dropped[j].key.kind {
			return dropped[i].key.kind < dropped[j].key.kind
		}
		if dropped[i].key.name != dropped[j].key.name {
			return dropped[i].key.name < dropped[j].key.name
		}
		return dropped[i].key.method < dropped[j].key.method
	})
	for _, d := range dropped {
		report.NotReplayed = append(report.NotReplayed, HotpathLeft{
			Name: d.name,
			Why:  "does not compile in the replay: " + d.why,
		})
	}
	report.Unmeasured = append(report.Unmeasured, state.Unmeasured...)
	report.CrateDir = crate
	return report, nil
}

// hotpathCratePython reports whether the bridge manifest names Python. Python's recorded values
// carry markers that ordinary Serde decoding would silently misread, so the generated replay
// needs pyconv's custom-argument path. Both the upstream and this port's manifest names are read.
func hotpathCratePython(crateDir string) (bool, error) {
	for _, name := range []string{"rust-anything.json", "golang-anything.json"} {
		path := filepath.Join(crateDir, name)
		raw, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return false, fmt.Errorf("reading %s: %w", path, err)
		}
		var manifest struct {
			Language string `json:"language"`
		}
		if err := json.Unmarshal(raw, &manifest); err != nil {
			return false, fmt.Errorf("reading %s: %w", path, err)
		}
		language := strings.ToLower(strings.TrimSpace(manifest.Language))
		return language == "python" || language == "py", nil
	}
	return false, nil
}

func hotpathExecutableSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}
