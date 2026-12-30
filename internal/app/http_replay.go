package app

// HTTP capture replay starts a local server build, sends the saved HTTP/1.x
// exchanges to it in order, and compares status, headers and body. Fixtures use
// the layout written by Capture: <cases>/http/capture-*.toml with a sibling
// .body file. The optional <cases>/golang-anything.json manifest lists fixture
// names, and may also provide the build command and timeouts.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/effects"
	"github.com/XiaoBinGan/golang-anything/internal/httpflow"
)

const (
	// HTTPReplayDefaultTimeout is used when neither the options nor the manifest
	// supply a timeout.
	HTTPReplayDefaultTimeout = 30 * time.Second

	httpReplayPollInterval = 20 * time.Millisecond
	httpReplayDialTimeout  = 100 * time.Millisecond
	httpReplayOutputLimit  = 64 * 1024
	httpReplayErrorSnippet = 2048
)

// HTTPReplayOptions configures ReplayHTTP. Config is an optional path to the
// JSON manifest; relative paths are resolved from repo. Build overrides the
// manifest's build command. Timeout bounds each individual request (zero uses
// the manifest value, then 30s). ReadyTimeout bounds process start and readiness
// polling (zero reuses Timeout). The build receives the selected loopback port
// in PORT; {PORT}, ${PORT} and $PORT in its arguments are replaced as well.
//
// Port fixes the loopback port instead of picking a free one; it must be free.
// Case replays only the named capture fixture (without the .toml suffix); the
// empty value replays every fixture in order.
type HTTPReplayOptions struct {
	Config       string
	Build        string
	Timeout      time.Duration
	ReadyTimeout time.Duration
	Context      context.Context
	Port         uint16
	Case         string
	// Redact writes and returns failures as shapes only: fixture names are
	// hashed and the reason keeps only its category, never a path or value.
	Redact bool
}

type httpReplayManifest struct {
	build        string
	run          []string
	args         []string
	fresh        []string
	readyRequest string
	pace         time.Duration
	timeout      time.Duration
	readyTimeout time.Duration
	errorBodies  ErrorText
	fixtures     []string
	hasFixtures  bool
	// recorded is the capture's own case list. It takes precedence over scanning
	// the directory when no explicit fixtures list was supplied.
	recorded []string
	// effects configures the outbound-effect sinks for every server start, so a
	// recorded <case>.effects file can be compared with what the build produced.
	effects *effects.EffectsConfig
	// normalize applies the recording's configured normalization steps to the
	// response and effects values before they are compared. The HTTP manifest
	// carries the same normalize/normalizers fields as the app configuration.
	normalize *OutputNormalizer
}

type httpReplayFixture struct {
	name                   string
	method                 string
	path                   string
	hasBody                bool
	requestBody            []byte
	bodyBase64             string
	hasBodyBase64          bool
	bodyFile               string
	hasBodyFile            bool
	responseBody           []byte
	bodyMissing            bool
	requestHeaders         map[string]string
	status                 int
	responseHeaders        map[string]string
	optionalHeaders        map[string]bool
	optionalHeadersKnown   bool
	checkUnexpectedHeaders bool
	literals               map[string]bool
	binary                 bool
	expectedEffects        []byte
	hasEffects             bool
	flow                   *httpflow.Flow
	recordedPath           string
}

type httpReplayProcess struct {
	cmd     *exec.Cmd
	done    chan struct{}
	waitErr error
	stdout  httpReplayLog
	stderr  httpReplayLog
}

type httpReplayLog struct {
	buf bytes.Buffer
}

func (w *httpReplayLog) Write(p []byte) (int, error) {
	remaining := httpReplayOutputLimit - w.buf.Len()
	if remaining > 0 {
		if len(p) > remaining {
			_, _ = w.buf.Write(p[:remaining])
		} else {
			_, _ = w.buf.Write(p)
		}
	}
	return len(p), nil
}

func (w *httpReplayLog) String() string {
	return w.buf.String()
}

// ReplayHTTP reads the HTTP capture manifest and fixtures under repo, launches
// the build command with PORT injected, polls the port until it accepts
// connections, and then replays every fixture sequentially. Request differences
// are reported in Outcome.Failed and do not stop later fixtures. Invalid
// options, a missing or malformed manifest, no fixtures, or a build process
// that fails to start or become ready are returned as errors.
func ReplayHTTP(repo string, opts HTTPReplayOptions) (Outcome, error) {
	if opts.Timeout < 0 {
		return Outcome{}, errors.New("HTTP replay timeout must not be negative")
	}
	if opts.ReadyTimeout < 0 {
		return Outcome{}, errors.New("HTTP replay ready timeout must not be negative")
	}
	repoAbs, err := filepath.Abs(repo)
	if err != nil {
		return Outcome{}, err
	}
	configPath := opts.Config
	if configPath == "" {
		configPath = ConfigPath(repoAbs)
	} else if !filepath.IsAbs(configPath) {
		configPath = filepath.Join(repoAbs, configPath)
	}
	configPath, err = filepath.Abs(configPath)
	if err != nil {
		return Outcome{}, err
	}
	casesDir := filepath.Dir(configPath)
	outcome := Outcome{Dir: casesDir}
	started := time.Now()

	manifest, err := loadHTTPReplayManifest(configPath)
	if err != nil {
		return outcome, err
	}
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = manifest.timeout
	}
	if timeout == 0 {
		timeout = HTTPReplayDefaultTimeout
	}
	readyTimeout := opts.ReadyTimeout
	if readyTimeout == 0 {
		readyTimeout = manifest.readyTimeout
	}
	if readyTimeout == 0 {
		readyTimeout = timeout
	}
	build := opts.Build
	if strings.TrimSpace(build) == "" {
		build = manifest.build
	}
	if strings.TrimSpace(build) == "" && len(manifest.run) > 0 {
		run := append([]string{}, manifest.run...)
		for i := range run {
			if resolved, changed := resolveHTTPRecordWord(repoAbs, run[i]); changed {
				run[i] = resolved
			}
		}
		words := append(run, manifest.args...)
		for i := range words {
			words[i] = ShellQuote(words[i])
		}
		build = strings.Join(words, " ")
	}
	if strings.TrimSpace(build) == "" {
		return outcome, errors.New("no --build command: pass a command that starts the server")
	}
	argv, err := SplitShadowCommand(build)
	if err != nil {
		return outcome, fmt.Errorf("invalid --build command: %w", err)
	}

	names, err := httpReplayFixtureNames(casesDir, manifest)
	if err != nil {
		return outcome, err
	}
	if len(names) == 0 {
		return outcome, fmt.Errorf("no HTTP capture fixtures in %s", filepath.Join(casesDir, HTTPDir))
	}
	if opts.Case != "" {
		selected, selectErr := selectHTTPReplayCase(names, opts.Case)
		if selectErr != nil {
			return outcome, selectErr
		}
		// A flow case depends on earlier captures. Selecting it replays the
		// prefix through that case, never the flow step in isolation.
		if target, loadErr := loadHTTPReplayFixture(casesDir, selected[0]); loadErr == nil && target.flow != nil {
			for i, name := range names {
				if name == selected[0] {
					selected = names[:i+1]
					break
				}
			}
		}
		names = selected
	}
	outcome.Cases = len(names)

	fixtures := make([]*httpReplayFixture, 0, len(names))
	for _, name := range names {
		fixture, loadErr := loadHTTPReplayFixture(casesDir, name)
		if loadErr != nil {
			outcome.Failed = append(outcome.Failed, fixtureFailureName(name)+": "+loadErr.Error())
			continue
		}
		fixtures = append(fixtures, fixture)
	}
	if len(fixtures) == 0 {
		outcome.Seconds = time.Since(started).Seconds()
		if opts.Redact {
			redactOutcomeFailures(&outcome)
		}
		return writeReplayReportAndReturn(outcome)
	}
	steps := make([]httpflow.Step, 0, len(fixtures))
	for _, fixture := range fixtures {
		steps = append(steps, httpflow.Step{
			Name: strings.TrimSuffix(fixture.name, ".toml"),
			Path: fixture.path,
			Flow: fixture.flow,
		})
	}
	if _, err := httpflow.BuildGraph(steps); err != nil {
		outcome.Seconds = time.Since(started).Seconds()
		return outcome, fmt.Errorf("invalid HTTP flow: %w", err)
	}

	ctx := opts.Context
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return outcome, err
	}
	port := int(opts.Port)
	if port == 0 {
		port, err = freeHTTPReplayPort()
		if err != nil {
			return outcome, err
		}
	} else if err := checkHTTPReplayPortFree(port); err != nil {
		return outcome, err
	}
	for i := range argv {
		argv[i] = substituteHTTPReplayPort(argv[i], port)
	}
	journalFile, err := os.CreateTemp("", "golang-anything-http-fallback-*.log")
	if err != nil {
		return outcome, err
	}
	journalPath := journalFile.Name()
	_ = journalFile.Close()
	_ = os.Remove(journalPath)
	defer os.Remove(journalPath)
	var sinks *effects.Sinks
	if manifest.effects != nil {
		sinks, err = effects.Start(manifest.effects)
		if err != nil {
			return outcome, err
		}
		defer sinks.Close()
		if err := sinks.Reset(repoAbs, repoAbs); err != nil {
			return outcome, err
		}
	}
	env := os.Environ()
	if sinks != nil {
		for _, pair := range sinks.Env() {
			env = append(env, pair.Name+"="+pair.Value)
		}
	}
	commandDir := repoAbs
	if len(manifest.fresh) > 0 {
		freshDir := filepath.Join(casesDir, HTTPDir, "files")
		if info, statErr := os.Stat(freshDir); statErr != nil || !info.IsDir() {
			return outcome, fmt.Errorf("no %s: record again to snapshot the fresh files", freshDir)
		}
		scratch, tempErr := os.MkdirTemp("", "golang-anything-http-replay-*")
		if tempErr != nil {
			return outcome, tempErr
		}
		defer os.RemoveAll(scratch)
		commandDir = filepath.Join(scratch, "cwd")
		if err := copyHTTPRecordTree(freshDir, commandDir, 0); err != nil {
			return outcome, err
		}
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = commandDir
	cmd.Env = withHTTPReplayJournal(withHTTPReplayPort(env, port), journalPath)
	proc, err := startHTTPReplayProcess(cmd)
	if err != nil {
		return outcome, fmt.Errorf("start --build command: %w", err)
	}
	defer proc.stop()

	if err := waitForHTTPReplayReady(ctx, proc, port, readyTimeout); err != nil {
		return outcome, err
	}
	if manifest.readyRequest != "" {
		if err := waitForHTTPReplayReadyRequest(ctx, proc, port, manifest.readyRequest, readyTimeout); err != nil {
			return outcome, err
		}
	}

	transport := &http.Transport{
		Proxy:              nil,
		DisableCompression: true,
		DisableKeepAlives:  true,
	}
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	defer transport.CloseIdleConnections()
	baseURL := "http://127.0.0.1:" + strconv.Itoa(port)
	bindings := httpflow.NewBindings()
	for _, fixture := range fixtures {
		if err := ctx.Err(); err != nil {
			outcome.Seconds = time.Since(started).Seconds()
			return outcome, err
		}
		before, beforeKnown := httpFallbackLines(journalPath)
		fixture.checkUnexpectedHeaders = httpReplayRecordedContains(manifest.recorded, fixture.name)
		var why string
		var flowErr error
		if fixture.flow != nil {
			why, flowErr = replayHTTPFlowFixtureNormalized(ctx, client, baseURL, fixture, bindings, timeout, manifest.normalize, manifest.errorBodies)
		} else {
			why = replayHTTPFixtureNormalized(ctx, client, baseURL, fixture, timeout, manifest.normalize, manifest.errorBodies)
		}
		if manifest.pace > 0 {
			timer := time.NewTimer(manifest.pace)
			select {
			case <-ctx.Done():
				timer.Stop()
				outcome.Seconds = time.Since(started).Seconds()
				return outcome, ctx.Err()
			case <-timer.C:
			}
		}
		actualEffects := ""
		if sinks != nil {
			actualEffects = string(sinks.Take(repoAbs, repoAbs))
		}
		after, afterKnown := httpFallbackLines(journalPath)
		switch {
		case beforeKnown && afterKnown && after > before:
			outcome.Notes = append(outcome.Notes, fixtureFailureName(fixture.name)+": fell back to the original")
		case beforeKnown && (!afterKnown || after < before):
			outcome.Notes = append(outcome.Notes, fixtureFailureName(fixture.name)+": fallback journal was truncated or disappeared")
		case !beforeKnown && afterKnown:
			outcome.Notes = append(outcome.Notes, fixtureFailureName(fixture.name)+": fallback evidence began mid-run")
		}
		if err := ctx.Err(); err != nil {
			outcome.Seconds = time.Since(started).Seconds()
			return outcome, err
		}
		if flowErr != nil {
			outcome.Seconds = time.Since(started).Seconds()
			return outcome, fmt.Errorf("flow case %s: %w", strings.TrimSuffix(fixture.name, ".toml"), flowErr)
		}
		if fixture.bodyMissing && httpReplayRecordedContains(manifest.recorded, fixture.name) {
			problem := fmt.Sprintf("recording: the recording wrote http/%s.body and it is gone, so the response body was not compared", strings.TrimSuffix(fixture.name, ".toml"))
			if why != "" {
				why += "; "
			}
			why += problem
		}
		if fixture.hasEffects {
			if !httpReplayFieldMatches(fixture, "effects", fixture.expectedEffects, []byte(actualEffects), manifest.normalize) {
				if why != "" {
					why += "; "
				}
				why += "effects differs"
			}
		}
		if why != "" {
			outcome.Failed = append(outcome.Failed, fixtureFailureName(fixture.name)+": "+why)
			continue
		}
		outcome.Passed++
	}
	outcome.Seconds = time.Since(started).Seconds()
	if opts.Redact {
		redactOutcomeFailures(&outcome)
	}
	return writeReplayReportAndReturn(outcome)
}

// withHTTPReplayJournal replaces any inherited journal path so a shell export
// cannot add fallback lines to this replay's evidence.
func withHTTPReplayJournal(env []string, path string) []string {
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if strings.HasPrefix(entry, "GOLANG_ANYTHING_FALLBACK_JOURNAL=") {
			continue
		}
		out = append(out, entry)
	}
	return append(out, "GOLANG_ANYTHING_FALLBACK_JOURNAL="+path)
}

// httpFallbackLines counts the append-only journal. Missing means the build did
// not report fallbacks, which is different from a journal reporting zero.
func httpFallbackLines(path string) (int, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	return bytes.Count(raw, []byte{'\n'}), true
}

func fixtureFailureName(name string) string {
	return HTTPDir + "/" + name
}

// httpReplayRecordedContains reports whether manifest.recorded names this
// fixture. Recorded names may be stems or include the .toml suffix.
func httpReplayRecordedContains(recorded []string, name string) bool {
	stem := strings.TrimSuffix(name, ".toml")
	for _, raw := range recorded {
		if strings.TrimSuffix(raw, ".toml") == stem {
			return true
		}
	}
	return false
}

// loadHTTPReplayManifest accepts both a flat manifest and the grouped
// {"http": {...}} form. Unknown fields are ignored so the file can be shared
// with other manifest consumers.
func loadHTTPReplayManifest(path string) (httpReplayManifest, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return httpReplayManifest{}, fmt.Errorf("read HTTP replay manifest %s: %w", path, err)
	}
	var manifest httpReplayManifest
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return manifest, errors.New("HTTP replay manifest is empty")
	}
	if trimmed[0] == '[' {
		fixtures, err := parseHTTPReplayFixtureList(trimmed)
		if err != nil {
			return manifest, fmt.Errorf("HTTP replay manifest: %w", err)
		}
		manifest.fixtures = fixtures
		manifest.hasFixtures = true
		return manifest, nil
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &root); err != nil {
		return manifest, fmt.Errorf("HTTP replay manifest is not a JSON object: %w", err)
	}
	if root == nil {
		return manifest, errors.New("HTTP replay manifest must be a JSON object")
	}
	if err := applyHTTPReplaySettings(root, &manifest); err != nil {
		return manifest, fmt.Errorf("HTTP replay manifest: %w", err)
	}
	if err := applyHTTPReplayNormalization(root, &manifest); err != nil {
		return manifest, fmt.Errorf("HTTP replay manifest: %w", err)
	}
	if raw, ok := root["recorded"]; ok {
		recorded, err := parseHTTPReplayRecorded(raw)
		if err != nil {
			return manifest, fmt.Errorf("HTTP replay manifest: recorded: %w", err)
		}
		manifest.recorded = recorded
	}
	if raw, ok := root["effects"]; ok && !isJSONNull(raw) {
		var settings effects.EffectsConfig
		if err := json.Unmarshal(raw, &settings); err != nil {
			return manifest, fmt.Errorf("HTTP replay manifest: effects: %w", err)
		}
		manifest.effects = &settings
	}
	if nested, ok := root["http"]; ok {
		nested = bytes.TrimSpace(nested)
		if len(nested) == 0 {
			return manifest, errors.New("HTTP replay manifest has an empty http field")
		}
		switch nested[0] {
		case '{':
			var settings map[string]json.RawMessage
			if err := json.Unmarshal(nested, &settings); err != nil {
				return manifest, fmt.Errorf("HTTP replay manifest http field is not an object: %w", err)
			}
			if settings == nil {
				return manifest, errors.New("HTTP replay manifest http field must be an object")
			}
			if err := applyHTTPReplaySettings(settings, &manifest); err != nil {
				return manifest, fmt.Errorf("HTTP replay manifest http field: %w", err)
			}
			if err := applyHTTPReplayLaunch(settings, &manifest); err != nil {
				return manifest, fmt.Errorf("HTTP replay manifest http field: %w", err)
			}
		case '[':
			fixtures, err := parseHTTPReplayFixtureList(nested)
			if err != nil {
				return manifest, fmt.Errorf("HTTP replay manifest http field: %w", err)
			}
			manifest.fixtures = fixtures
			manifest.hasFixtures = true
		default:
			return manifest, errors.New("HTTP replay manifest http field must be an object or list")
		}
	}
	return manifest, nil
}

// applyHTTPReplayNormalization reads the same normalize/normalizers fields the
// app configuration uses. A flat HTTP manifest keeps working; only a field that
// is present is parsed, and an unknown or malformed normalizer is an error
// before any server starts.
func applyHTTPReplayNormalization(settings map[string]json.RawMessage, manifest *httpReplayManifest) error {
	var config Config
	for _, key := range []string{"normalize", "normalizers"} {
		raw, ok := settings[key]
		if !ok {
			continue
		}
		if isJSONNull(raw) {
			return fmt.Errorf("%s must not be null", key)
		}
		var target any
		if key == "normalize" {
			target = &config.Normalize
		} else {
			target = &config.Normalizers
		}
		if err := json.Unmarshal(raw, target); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
	}
	normalizer, err := NewOutputNormalizer(&config)
	if err != nil {
		return err
	}
	manifest.normalize = normalizer
	return nil
}

// applyHTTPReplayLaunch reads the nested server launch settings written by
// `app record --http`. They stay separate from CLI `fresh` at the top level.
func applyHTTPReplayLaunch(settings map[string]json.RawMessage, manifest *httpReplayManifest) error {
	for _, key := range []string{"args", "fresh"} {
		raw, ok := settings[key]
		if !ok {
			continue
		}
		if isJSONNull(raw) {
			return fmt.Errorf("%s must not be null", key)
		}
		var values []string
		if err := json.Unmarshal(raw, &values); err != nil {
			return fmt.Errorf("%s must be an array of strings: %w", key, err)
		}
		if key == "args" {
			manifest.args = values
		} else {
			manifest.fresh = values
		}
	}
	if raw, ok := settings["ready_secs"]; ok {
		ready, err := parseHTTPReplayTimeoutSecs(raw)
		if err != nil {
			return fmt.Errorf("ready_secs: %w", err)
		}
		manifest.readyTimeout = ready
	}
	if raw, ok := settings["ready_request"]; ok && !isJSONNull(raw) {
		var request string
		if err := json.Unmarshal(raw, &request); err != nil {
			return fmt.Errorf("ready_request must be a string: %w", err)
		}
		if err := CheckReadyRequest(request); err != nil {
			return err
		}
		manifest.readyRequest = request
	}
	if raw, ok := settings["pace_ms"]; ok && !isJSONNull(raw) {
		var milliseconds uint64
		if err := json.Unmarshal(raw, &milliseconds); err != nil {
			return fmt.Errorf("pace_ms must be a non-negative whole number: %w", err)
		}
		manifest.pace = time.Duration(milliseconds) * time.Millisecond
	}
	return nil
}

func applyHTTPReplaySettings(settings map[string]json.RawMessage, manifest *httpReplayManifest) error {
	if raw, ok := settings["run"]; ok {
		if isJSONNull(raw) {
			return fmt.Errorf("run must not be null")
		}
		if err := json.Unmarshal(raw, &manifest.run); err != nil {
			return fmt.Errorf("run must be an array of strings: %w", err)
		}
	}
	if raw, ok := settings["timeout_secs"]; ok {
		timeout, err := parseHTTPReplayTimeoutSecs(raw)
		if err != nil {
			return fmt.Errorf("timeout_secs: %w", err)
		}
		manifest.timeout = timeout
	}
	for _, key := range []string{"build", "command"} {
		raw, ok := settings[key]
		if !ok {
			continue
		}
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return fmt.Errorf("%s must be a string", key)
		}
		if strings.TrimSpace(value) != "" {
			manifest.build = value
		}
	}
	for _, key := range []string{"timeout", "ready_timeout"} {
		raw, ok := settings[key]
		if !ok {
			continue
		}
		value, err := parseHTTPReplayDuration(raw)
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		if key == "timeout" {
			manifest.timeout = value
		} else {
			manifest.readyTimeout = value
		}
	}
	if raw, ok := settings["error_bodies"]; ok {
		if isJSONNull(raw) {
			return fmt.Errorf("error_bodies must not be null")
		}
		var mode ErrorText
		if err := json.Unmarshal(raw, &mode); err != nil {
			return fmt.Errorf("error_bodies: %w", err)
		}
		manifest.errorBodies = mode
	}
	for _, key := range []string{"fixtures", "cases"} {
		raw, ok := settings[key]
		if !ok {
			continue
		}
		fixtures, err := parseHTTPReplayFixtureList(raw)
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		manifest.fixtures = fixtures
		manifest.hasFixtures = true
		break
	}
	return nil
}

// parseHTTPReplayTimeoutSecs reads the app manifest's timeout_secs, which capture writes
// alongside its recorded fixtures. It is a whole number of seconds, unlike the flexible
// HTTP-specific timeout field; an explicit timeout still wins when both are present.
func parseHTTPReplayTimeoutSecs(raw json.RawMessage) (time.Duration, error) {
	if isJSONNull(raw) {
		return 0, errors.New("timeout_secs must not be null")
	}
	var seconds uint64
	if err := json.Unmarshal(raw, &seconds); err != nil {
		return 0, errors.New("timeout_secs must be a non-negative whole number of seconds")
	}
	if seconds > uint64(math.MaxInt64)/uint64(time.Second) {
		return 0, errors.New("timeout_secs is too large")
	}
	return time.Duration(seconds) * time.Second, nil
}

func parseHTTPReplayRecorded(raw json.RawMessage) ([]string, error) {
	if isJSONNull(raw) {
		return nil, errors.New("recorded must not be null")
	}
	var items []string
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, errors.New("recorded must be a list of capture names")
	}
	if len(items) == 0 {
		return nil, nil
	}
	names := make([]string, 0, len(items))
	for index, rawName := range items {
		name := strings.TrimSpace(filepath.ToSlash(rawName))
		if !strings.HasSuffix(name, ".toml") {
			name += ".toml"
		}
		name, err := normalizeHTTPReplayFixtureName(name)
		if err != nil {
			return nil, fmt.Errorf("case %d: %w", index+1, err)
		}
		names = append(names, name)
	}
	return names, nil
}

func parseHTTPReplayDuration(raw json.RawMessage) (time.Duration, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return 0, errors.New("duration is empty")
	}
	if raw[0] == '"' {
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return 0, errors.New("duration must be a string or number of seconds")
		}
		text = strings.TrimSpace(text)
		if value, err := time.ParseDuration(text); err == nil {
			if value < 0 {
				return 0, errors.New("duration must not be negative")
			}
			return value, nil
		}
		seconds, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return 0, errors.New("duration must be a duration or number of seconds")
		}
		return httpReplaySeconds(seconds)
	}
	var seconds float64
	if err := json.Unmarshal(raw, &seconds); err != nil {
		return 0, errors.New("duration must be a string or number of seconds")
	}
	return httpReplaySeconds(seconds)
}

func httpReplaySeconds(seconds float64) (time.Duration, error) {
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 ||
		seconds > float64(math.MaxInt64)/float64(time.Second) {
		return 0, errors.New("duration must be a non-negative number of seconds")
	}
	return time.Duration(seconds * float64(time.Second)), nil
}

func parseHTTPReplayFixtureList(raw json.RawMessage) ([]string, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, errors.New("fixtures must be a list")
	}
	fixtures := make([]string, 0, len(items))
	for index, item := range items {
		item = bytes.TrimSpace(item)
		if len(item) == 0 {
			return nil, fmt.Errorf("fixture %d is empty", index+1)
		}
		if item[0] == '"' {
			var value string
			if err := json.Unmarshal(item, &value); err != nil {
				return nil, fmt.Errorf("fixture %d must be a string", index+1)
			}
			fixtures = append(fixtures, value)
			continue
		}
		if item[0] == '{' {
			var object map[string]json.RawMessage
			if err := json.Unmarshal(item, &object); err != nil {
				return nil, fmt.Errorf("fixture %d is not a valid object", index+1)
			}
			found := false
			for _, key := range []string{"fixture", "path", "toml"} {
				raw, ok := object[key]
				if !ok {
					continue
				}
				var value string
				if err := json.Unmarshal(raw, &value); err != nil {
					return nil, fmt.Errorf("fixture %d %s must be a string", index+1, key)
				}
				fixtures = append(fixtures, value)
				found = true
				break
			}
			if !found {
				if raw, ok := object["name"]; ok {
					var value string
					if err := json.Unmarshal(raw, &value); err != nil {
						return nil, fmt.Errorf("fixture %d name must be a string", index+1)
					}
					fixtures = append(fixtures, value)
					found = true
				}
			}
			if !found {
				return nil, fmt.Errorf("fixture %d has no fixture path", index+1)
			}
			continue
		}
		return nil, fmt.Errorf("fixture %d must be a string or object", index+1)
	}
	return fixtures, nil
}

func httpReplayFixtureNames(casesDir string, manifest httpReplayManifest) ([]string, error) {
	if manifest.hasFixtures {
		names := make([]string, 0, len(manifest.fixtures))
		for index, raw := range manifest.fixtures {
			name, err := normalizeHTTPReplayFixtureName(raw)
			if err != nil {
				return nil, fmt.Errorf("fixture %d: %w", index+1, err)
			}
			names = append(names, name)
		}
		return names, nil
	}
	if len(manifest.recorded) > 0 {
		return append([]string{}, manifest.recorded...), nil
	}
	httpDir := filepath.Join(casesDir, HTTPDir)
	entries, err := os.ReadDir(httpDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !strings.HasPrefix(name, "capture-") || !strings.HasSuffix(name, ".toml") {
			continue
		}
		normalized, err := normalizeHTTPReplayFixtureName(name)
		if err != nil {
			continue
		}
		names = append(names, normalized)
	}
	sort.Strings(names)
	return names, nil
}

func normalizeHTTPReplayFixtureName(raw string) (string, error) {
	name := filepath.ToSlash(strings.TrimSpace(raw))
	name = strings.TrimPrefix(name, "./")
	if strings.HasPrefix(name, HTTPDir+"/") {
		name = strings.TrimPrefix(name, HTTPDir+"/")
	}
	if name == "" || strings.Contains(name, "/") || strings.Contains(name, "\\") {
		return "", fmt.Errorf("fixture %q must name one file below %s/", raw, HTTPDir)
	}
	if filepath.Base(name) != name || !strings.HasPrefix(name, "capture-") || !strings.HasSuffix(name, ".toml") {
		return "", fmt.Errorf("fixture %q must be named capture-*.toml", raw)
	}
	if len(name) <= len("capture-.toml") {
		return "", fmt.Errorf("fixture %q has an empty capture number", raw)
	}
	return name, nil
}

func loadHTTPReplayFixture(casesDir, name string) (*httpReplayFixture, error) {
	doc, err := readCaptureText(casesDir, HTTPDir, name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("missing fixture %s", name)
		}
		return nil, fmt.Errorf("read fixture %s: %w", name, err)
	}
	fixture, err := parseHTTPReplayFixture(name, doc)
	if err != nil {
		return nil, fmt.Errorf("invalid fixture %s: %w", name, err)
	}
	stem := strings.TrimSuffix(name, ".toml")
	bodyName := stem + ".body"
	body, err := readCaptureText(casesDir, HTTPDir, bodyName)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("read body %s: %w", bodyName, err)
		}
		// A hand-written case may compare only status and headers. A recording
		// made with app record always writes its body, and replay refuses a
		// missing one after loading (see ReplayHTTP).
		fixture.bodyMissing = true
	} else {
		fixture.responseBody = []byte(body)
	}
	effectsName := stem + "." + "effects"
	expectedEffects, err := readCaptureText(casesDir, HTTPDir, effectsName)
	if err == nil {
		fixture.expectedEffects = []byte(expectedEffects)
		fixture.hasEffects = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read effects %s: %w", effectsName, err)
	}
	if fixture.hasBodyBase64 {
		decoded, err := decodeHTTPReplayBase64Strict(fixture.bodyBase64)
		if err != nil {
			return nil, fmt.Errorf("invalid request.body_base64: %w", err)
		}
		fixture.requestBody = decoded
	}
	if fixture.hasBodyFile {
		decoded, err := readHTTPReplayBodyFile(casesDir, fixture.bodyFile)
		if err != nil {
			return nil, fmt.Errorf("request.body_file %q: %w", fixture.bodyFile, err)
		}
		fixture.requestBody = decoded
	}
	return fixture, nil
}

// decodeHTTPReplayBase64Strict matches upstream's decoder: ASCII whitespace is
// ignored, the remaining length must be a multiple of four, only the last
// quartet may carry padding, and the padding must be in its canonical place.
func decodeHTTPReplayBase64Strict(text string) ([]byte, error) {
	cleaned := make([]byte, 0, len(text))
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case ' ', '\t', '\n', '\r', '\v', '\f':
			continue
		default:
			cleaned = append(cleaned, text[i])
		}
	}
	if len(cleaned) == 0 {
		return []byte{}, nil
	}
	if len(cleaned)%4 != 0 {
		return nil, errors.New("base64 length must be a multiple of 4")
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(string(cleaned))
	if err != nil {
		return nil, errors.New("invalid base64")
	}
	return decoded, nil
}

// readHTTPReplayBodyFile reads request.body_file. The path is relative to the
// http/ case directory and, after resolving links, must stay inside it.
func readHTTPReplayBodyFile(casesDir, relative string) ([]byte, error) {
	if relative == "" || filepath.IsAbs(relative) || filepath.VolumeName(relative) != "" {
		return nil, errors.New("must be a relative path under http/")
	}
	for _, part := range strings.FieldsFunc(relative, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return nil, errors.New("must not contain ..")
		}
	}
	root, err := filepath.EvalSymlinks(filepath.Join(casesDir, HTTPDir))
	if err != nil {
		return nil, err
	}
	candidate, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(relative)))
	if err != nil {
		return nil, err
	}
	inside, err := filepath.Rel(root, candidate)
	if err != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) || filepath.IsAbs(inside) {
		return nil, errors.New("escapes http/")
	}
	info, err := os.Stat(candidate)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("is not a regular file")
	}
	return os.ReadFile(candidate)
}

func parseHTTPReplayFixture(name, doc string) (*httpReplayFixture, error) {
	fixture := &httpReplayFixture{
		name:            name,
		method:          "GET",
		requestHeaders:  map[string]string{},
		responseHeaders: map[string]string{},
		optionalHeaders: map[string]bool{},
		literals:        map[string]bool{},
	}
	root, err := parseTOMLDocumentMap(doc)
	if err != nil {
		message := err.Error()
		if strings.Contains(message, "duplicate key") {
			message = strings.Replace(message, "duplicate key", "duplicate field", 1)
		}
		return nil, fmt.Errorf("invalid TOML: %s", message)
	}
	requestValue, hasRequest := root["request"]
	responseValue, hasResponse := root["response"]
	if !hasRequest {
		return nil, errors.New("missing [request]")
	}
	if !hasResponse {
		return nil, errors.New("missing [response]")
	}
	request, ok := requestValue.(map[string]any)
	if !ok {
		return nil, errors.New("[request] must be a table")
	}
	response, ok := responseValue.(map[string]any)
	if !ok {
		return nil, errors.New("[response] must be a table")
	}

	if value, ok := request["method"]; ok {
		method, isString := value.(string)
		if !isString || !isHTTPToken(method) {
			return nil, errors.New("invalid request.method")
		}
		fixture.method = method
	}
	path, ok := request["path"].(string)
	if !ok || !validHTTPRecordTarget(fixture.method, path) {
		return nil, errors.New("missing or invalid request.path")
	}
	fixture.path = path

	bodyForms := 0
	if value, ok := request["body"]; ok {
		bodyForms++
		text, isString := value.(string)
		if !isString {
			return nil, errors.New("request.body must be a string")
		}
		fixture.hasBody = true
		fixture.requestBody = []byte(text)
	}
	if value, ok := request["body_base64"]; ok {
		bodyForms++
		text, isString := value.(string)
		if !isString {
			return nil, errors.New("request.body_base64 must be a string")
		}
		fixture.hasBody = true
		fixture.hasBodyBase64 = true
		fixture.bodyBase64 = text
	}
	if value, ok := request["body_file"]; ok {
		bodyForms++
		text, isString := value.(string)
		if !isString {
			return nil, errors.New("request.body_file must be a string")
		}
		fixture.hasBody = true
		fixture.hasBodyFile = true
		fixture.bodyFile = text
	}
	if bodyForms > 1 {
		return nil, errors.New("[request] may specify at most one of body, body_base64, or body_file")
	}
	if value, ok := request["headers"]; ok {
		if err := parseHTTPReplayHeaderTable(value, fixture.requestHeaders); err != nil {
			return nil, fmt.Errorf("request.headers: %w", err)
		}
	}

	statusValue, ok := response["status"].(int64)
	if !ok || statusValue < 0 || statusValue > 65535 {
		return nil, errors.New("missing or invalid response.status")
	}
	fixture.status = int(statusValue)
	if value, ok := response["binary"].(bool); ok {
		fixture.binary = value
	}
	if value, ok := response["optional_headers"]; ok {
		fixture.optionalHeadersKnown = true
		names, err := httpReplayStringList(value, "optional_headers")
		if err != nil {
			return nil, err
		}
		for _, header := range names {
			if !isHTTPToken(header) {
				return nil, fmt.Errorf("invalid optional header name %q", header)
			}
			fixture.optionalHeaders[strings.ToLower(header)] = true
		}
	}
	if value, ok := response["literal"]; ok {
		fields, err := httpReplayStringList(value, "literal")
		if err != nil {
			return nil, err
		}
		for _, field := range fields {
			lower := strings.ToLower(field)
			if lower != "body" && lower != "effects" &&
				!(strings.HasPrefix(lower, "header ") && len(lower) > len("header ")) {
				return nil, fmt.Errorf("unknown literal response field %q", field)
			}
			fixture.literals[lower] = true
		}
	}
	if value, ok := response["headers"]; ok {
		if err := parseHTTPReplayHeaderTable(value, fixture.responseHeaders); err != nil {
			return nil, fmt.Errorf("response.headers: %w", err)
		}
	}

	if value, ok := root["recorded_path"]; ok {
		text, isString := value.(string)
		if !isString {
			return nil, errors.New("recorded_path must be a string")
		}
		fixture.recordedPath = text
	}
	if value, ok := root["flow"]; ok {
		flow, err := parseHTTPReplayFlow(value)
		if err != nil {
			return nil, err
		}
		fixture.flow = flow
		if fixture.recordedPath == "" {
			return nil, errors.New("a flow case must include its recorded_path")
		}
	}
	return fixture, nil
}

// parseHTTPReplayFlow reads the optional dependency-capture table. Unknown
// fields are refused, as upstream's Flow reader does.
func parseHTTPReplayFlow(value any) (*httpflow.Flow, error) {
	table, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("flow must be a table")
	}
	flow := &httpflow.Flow{Capture: map[string]string{}, ResponseRefs: map[string]string{}}
	statusValue, present := table["expect_status"]
	if !present {
		return nil, errors.New("missing flow.expect_status")
	}
	status, isInteger := statusValue.(int64)
	if !isInteger {
		return nil, errors.New("flow.expect_status must be an integer")
	}
	if status < 0 || status > 65535 {
		return nil, errors.New("invalid flow.expect_status")
	}
	flow.ExpectStatus = uint16(status)
	for key, raw := range table {
		switch key {
		case "expect_status":
		case "capture", "response_refs":
			entries, ok := raw.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("flow.%s must be a table", key)
			}
			target := flow.Capture
			if key == "response_refs" {
				target = flow.ResponseRefs
			}
			for name, item := range entries {
				text, ok := item.(string)
				if !ok {
					return nil, fmt.Errorf("flow.%s values must be strings", key)
				}
				target[name] = text
			}
		default:
			if _, isTable := raw.(map[string]any); isTable {
				return nil, fmt.Errorf("unknown section %q", key)
			}
			return nil, fmt.Errorf("unknown flow field %q", key)
		}
	}
	return flow, nil
}

func parseHTTPReplayHeaderTable(value any, headers map[string]string) error {
	table, ok := value.(map[string]any)
	if !ok {
		return nil // upstream treats a non-table header value as no headers
	}
	names := make([]string, 0, len(table))
	for name := range table {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !isHTTPToken(name) {
			return fmt.Errorf("invalid header name %q", name)
		}
		// Upstream reads a non-string header value as the empty string.
		text, _ := table[name].(string)
		lower := strings.ToLower(name)
		if _, exists := headers[lower]; exists {
			return fmt.Errorf("duplicate header %q", name)
		}
		headers[lower] = text
	}
	return nil
}

func httpReplayStringList(value any, field string) ([]string, error) {
	items, ok := value.([]any)
	if !ok {
		return nil, fmt.Errorf("%s must be a list", field)
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("%s items must be strings", field)
		}
		out = append(out, text)
	}
	return out, nil
}

func parseHTTPReplayTOMLString(raw string) (string, error) {
	value, err := parseTOMLString(raw)
	if err != nil {
		return "", err
	}
	if strings.ContainsAny(value, "\r\n") {
		return "", errors.New("string must not contain a newline")
	}
	return value, nil
}

func addHTTPReplayHeader(headers map[string]string, name, rawValue string) error {
	if !isHTTPToken(name) {
		return fmt.Errorf("invalid header name %q", name)
	}
	value, err := parseHTTPReplayTOMLString(rawValue)
	if err != nil {
		return fmt.Errorf("header %q must be a string", name)
	}
	lower := strings.ToLower(name)
	if _, exists := headers[lower]; exists {
		return fmt.Errorf("duplicate header %q", name)
	}
	headers[lower] = value
	return nil
}

func parseHTTPReplayStringArray(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) < 2 || raw[0] != '[' || raw[len(raw)-1] != ']' {
		return nil, errors.New("expected a list")
	}
	inner := strings.TrimSpace(raw[1 : len(raw)-1])
	if inner == "" {
		return nil, nil
	}
	parts := strings.Split(inner, ",")
	values := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, errors.New("empty list item")
		}
		value, err := parseTOMLString(part)
		if err != nil {
			return nil, errors.New("list items must be strings")
		}
		values = append(values, value)
	}
	return values, nil
}

func lastHTTPPathValid(path string) bool {
	if path == "" || !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "\r\n") {
		return false
	}
	parsed, err := url.Parse(path)
	if err != nil || parsed.IsAbs() || parsed.Host != "" || parsed.Fragment != "" {
		return false
	}
	return true
}

func freeHTTPReplayPort() (int, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		return 0, err
	}
	return port, nil
}

// selectHTTPReplayCase keeps one recorded capture by its case name. The name is
// the fixture file stem, as HTTP capture listings show it; an unknown name is an
// error that lists what can be replayed.
func selectHTTPReplayCase(names []string, selected string) ([]string, error) {
	if selected == "" {
		return names, nil
	}
	for _, name := range names {
		if strings.TrimSuffix(name, ".toml") == selected {
			return []string{name}, nil
		}
	}
	available := make([]string, 0, len(names))
	for _, name := range names {
		available = append(available, strings.TrimSuffix(name, ".toml"))
	}
	return nil, fmt.Errorf("no HTTP replay case named %q; the cases are: %s", selected, strings.Join(available, ", "))
}

// checkHTTPReplayPortFree refuses a fixed port before the build starts. Without
// this check a server already listening on that port would answer readiness and
// the replay would send recorded requests to the wrong process.
func checkHTTPReplayPortFree(port int) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return fmt.Errorf("port %d is already in use on 127.0.0.1: %w", port, err)
	}
	if err := listener.Close(); err != nil {
		return fmt.Errorf("release port %d: %w", port, err)
	}
	return nil
}

func substituteHTTPReplayPort(arg string, port int) string {
	value := strconv.Itoa(port)
	arg = strings.ReplaceAll(arg, "${PORT}", value)
	arg = strings.ReplaceAll(arg, "$PORT", value)
	arg = strings.ReplaceAll(arg, "{PORT}", value)
	arg = strings.ReplaceAll(arg, "{port}", value)
	return arg
}

func withHTTPReplayPort(env []string, port int) []string {
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if strings.HasPrefix(entry, "PORT=") {
			continue
		}
		out = append(out, entry)
	}
	return append(out, "PORT="+strconv.Itoa(port))
}

func startHTTPReplayProcess(cmd *exec.Cmd) (*httpReplayProcess, error) {
	proc := &httpReplayProcess{cmd: cmd, done: make(chan struct{})}
	configureHTTPReplayProcess(cmd)
	cmd.Stdout = &proc.stdout
	cmd.Stderr = &proc.stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		proc.waitErr = cmd.Wait()
		close(proc.done)
	}()
	return proc, nil
}

func (p *httpReplayProcess) outputSuffix() string {
	if p == nil {
		return ""
	}
	output := strings.TrimSpace(p.stderr.String())
	if output == "" {
		output = strings.TrimSpace(p.stdout.String())
	}
	if output == "" {
		return ""
	}
	if len(output) > httpReplayErrorSnippet {
		output = output[len(output)-httpReplayErrorSnippet:]
	}
	return " (output: " + output + ")"
}

func (p *httpReplayProcess) stop() {
	if p == nil {
		return
	}
	select {
	case <-p.done:
		return
	default:
	}
	killHTTPReplayProcess(p.cmd.Process)
	<-p.done
}

func waitForHTTPReplayReadyRequest(ctx context.Context, proc *httpReplayProcess, port int, request string, timeout time.Duration) error {
	method, path := "GET", request
	if before, after, found := strings.Cut(request, " "); found {
		method, path = before, after
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	deadline := time.Now().Add(timeout)
	last := "no answer"
	for {
		select {
		case <-proc.done:
			return fmt.Errorf("server exited before answering %s%s", request, proc.outputSuffix())
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return fmt.Errorf("%s did not answer below status 300 within %s (%s)", request, timeout, last)
		}
		probe := wireRequest{Method: method, Target: path, Version: "HTTP/1.1"}
		resp, err := exchangeUpstream(addr, &probe, minDuration(remaining, 5*time.Second))
		if err == nil {
			if resp.Code < 300 {
				return nil
			}
			last = fmt.Sprintf("status %d", resp.Code)
		} else if !strings.HasPrefix(last, "status ") {
			last = err.Error()
		}
		timer := time.NewTimer(minDuration(time.Until(deadline), 50*time.Millisecond))
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-proc.done:
			timer.Stop()
			return fmt.Errorf("server exited before answering %s%s", request, proc.outputSuffix())
		case <-timer.C:
		}
	}
}

func waitForHTTPReplayReady(ctx context.Context, proc *httpReplayProcess, port int, timeout time.Duration) error {
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	deadline := time.Now().Add(timeout)
	for {
		select {
		case <-proc.done:
			if proc.waitErr != nil {
				return fmt.Errorf("build command exited before listening: %v%s", proc.waitErr, proc.outputSuffix())
			}
			return fmt.Errorf("build command exited before listening%s", proc.outputSuffix())
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return fmt.Errorf("build command did not listen on PORT %d within %s%s", port, timeout, proc.outputSuffix())
		}
		dialTimeout := httpReplayDialTimeout
		if remaining < dialTimeout {
			dialTimeout = remaining
		}
		conn, err := net.DialTimeout("tcp", address, dialTimeout)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		wait := httpReplayPollInterval
		if remaining < wait {
			wait = remaining
		}
		timer := time.NewTimer(wait)
		select {
		case <-proc.done:
			timer.Stop()
			if proc.waitErr != nil {
				return fmt.Errorf("build command exited before listening: %v%s", proc.waitErr, proc.outputSuffix())
			}
			return fmt.Errorf("build command exited before listening%s", proc.outputSuffix())
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

type httpReplayResponse struct {
	status int
	header http.Header
	body   []byte
}

// performHTTPReplayRequest sends one fixture request with an already-resolved
// path. The returned string is a transport-level failure, not a comparison
// difference, so flow replay can abort before recording another mutation.
func performHTTPReplayRequest(ctx context.Context, client *http.Client, baseURL, path string, fixture *httpReplayFixture, timeout time.Duration) (*httpReplayResponse, string) {
	requestCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var body io.Reader
	if fixture.hasBody {
		body = bytes.NewReader(fixture.requestBody)
	}
	requestURL := baseURL + path
	if fixture.method == "OPTIONS" && path == "*" {
		// net/http would turn a path of "*" into baseURL+"*" and reject it as
		// a host. Build the origin URL, then state the asterisk-form target so
		// the wire request is `OPTIONS *` as recorded.
		requestURL = baseURL + "/"
	}
	req, err := http.NewRequestWithContext(requestCtx, fixture.method, requestURL, body)
	if err != nil {
		return nil, "invalid request: " + err.Error()
	}
	if fixture.method == "OPTIONS" && path == "*" {
		req.URL.Path = "*"
		req.URL.RawPath = ""
		req.URL.RawQuery = ""
	}
	for name, value := range fixture.requestHeaders {
		switch name {
		case "host", "content-length", "transfer-encoding", "connection", "keep-alive", "proxy-connection", "upgrade", "te", "trailer":
			continue
		}
		req.Header.Set(name, value)
	}
	if _, ok := fixture.requestHeaders["user-agent"]; !ok {
		// An empty value stops net/http from inventing a default User-Agent.
		req.Header["User-Agent"] = []string{""}
	}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(requestCtx.Err(), context.DeadlineExceeded) {
			return nil, "timeout"
		}
		return nil, "request failed: " + err.Error()
	}
	defer resp.Body.Close()
	gotBody, err := io.ReadAll(io.LimitReader(resp.Body, httpCaptureLimit+1))
	if err != nil {
		if errors.Is(requestCtx.Err(), context.DeadlineExceeded) {
			return nil, "timeout"
		}
		return nil, "read body failed: " + err.Error()
	}
	if len(gotBody) > httpCaptureLimit {
		return nil, "body exceeds capture limit"
	}
	return &httpReplayResponse{status: resp.StatusCode, header: resp.Header, body: gotBody}, ""
}

func replayHTTPFixture(ctx context.Context, client *http.Client, baseURL string, fixture *httpReplayFixture, timeout time.Duration, modes ...ErrorText) string {
	return replayHTTPFixtureNormalized(ctx, client, baseURL, fixture, timeout, nil, modes...)
}

// replayHTTPFixtureNormalized is replayHTTPFixture with the recording's
// configured normalization steps applied before comparison.
func replayHTTPFixtureNormalized(ctx context.Context, client *http.Client, baseURL string, fixture *httpReplayFixture, timeout time.Duration, normalize *OutputNormalizer, modes ...ErrorText) string {
	response, why := performHTTPReplayRequest(ctx, client, baseURL, fixture.path, fixture, timeout)
	if why != "" {
		return why
	}
	return compareHTTPReplayResponseNormalized(fixture, response.status, response.header, response.body, normalize, modes...)
}

// replayHTTPFlowFixture resolves path bindings before the request and captures
// or checks response bindings after it. Any binding failure is fatal to the
// whole replay; only ordinary response comparison differences are deferred to
// the failure list, so later writes still see a valid dependency chain.
func replayHTTPFlowFixture(ctx context.Context, client *http.Client, baseURL string, fixture *httpReplayFixture, bindings *httpflow.Bindings, timeout time.Duration, modes ...ErrorText) (string, error) {
	return replayHTTPFlowFixtureNormalized(ctx, client, baseURL, fixture, bindings, timeout, nil, modes...)
}

// replayHTTPFlowFixtureNormalized is replayHTTPFlowFixture with the recording's
// configured normalization steps applied before comparison.
func replayHTTPFlowFixtureNormalized(ctx context.Context, client *http.Client, baseURL string, fixture *httpReplayFixture, bindings *httpflow.Bindings, timeout time.Duration, normalize *OutputNormalizer, modes ...ErrorText) (string, error) {
	path, err := bindings.RequestPath(fixture.path)
	if err != nil {
		return "", err
	}
	response, why := performHTTPReplayRequest(ctx, client, baseURL, path, fixture, timeout)
	if why != "" {
		return "", errors.New(why)
	}
	rewritten, err := bindings.Response(*fixture.flow, response.status, response.body)
	if err != nil {
		return "", err
	}
	return compareHTTPReplayResponseNormalized(fixture, response.status, response.header, rewritten, normalize, modes...), nil
}

// httpReplayVolatileHeaders are the headers whose value and presence upstream
// never compares: the clock, the connection, the framing and what names the
// server. ETag and Last-Modified are presence-only and are handled separately.
var httpReplayVolatileHeaders = map[string]bool{
	"date":              true,
	"host":              true,
	"server":            true,
	"connection":        true,
	"keep-alive":        true,
	"transfer-encoding": true,
	"content-length":    true,
	"x-powered-by":      true,
	"age":               true,
	"via":               true,
	"server-timing":     true,
}

// httpReplaySkipHeaders is upstream's SKIP_HEADERS list, used for a recording
// written before optional_headers was kept. Older recordings only skipped
// these extras; every other header a newer recording did not list is reported.
var httpReplaySkipHeaders = map[string]bool{
	"date":              true,
	"host":              true,
	"server":            true,
	"connection":        true,
	"keep-alive":        true,
	"transfer-encoding": true,
	"content-length":    true,
	"x-powered-by":      true,
	"etag":              true,
	"last-modified":     true,
	"age":               true,
	"via":               true,
}

func compareHTTPReplayResponse(fixture *httpReplayFixture, status int, header http.Header, body []byte, modes ...ErrorText) string {
	return compareHTTPReplayResponseNormalized(fixture, status, header, body, nil, modes...)
}

// httpReplayFieldMatches compares one recorded field. Without an active
// wildcard and without a configured normalizer this is a byte comparison, as
// before. "[..]" and a "..." line are wildcards unless the fixture lists the
// field in literal (and a binary body is always compared as bytes).
func httpReplayFieldMatches(fixture *httpReplayFixture, field string, expected, actual []byte, normalize *OutputNormalizer) bool {
	normalizeText := func(text string) string {
		if normalize == nil {
			return text
		}
		return normalize.Apply(text)
	}
	want := normalizeText(string(expected))
	got := normalizeText(string(actual))
	if fixture == nil {
		return want == got
	}
	literal := fixture.literals[strings.ToLower(field)]
	if field == "body" && fixture.binary {
		literal = true
	}
	if literal {
		return want == got
	}
	return httpWildcardMatch(want, got)
}

// compareHTTPReplayResponseNormalized compares status, headers, body and the
// error-body rule after applying the recording's normalization steps. Header
// values and the body may carry the recorder's wildcard shape, and literal
// fields are compared as recorded bytes. ETag and Last-Modified remain
// presence-only, and Content-Type keeps its media-type equivalence.
func compareHTTPReplayResponseNormalized(fixture *httpReplayFixture, status int, header http.Header, body []byte, normalize *OutputNormalizer, modes ...ErrorText) string {
	errorBodies := ErrorTextExact
	if len(modes) > 0 && modes[0] != "" {
		errorBodies = modes[0]
	}
	normalizeText := func(text string) string {
		if normalize == nil {
			return text
		}
		return normalize.Apply(text)
	}
	var differences []string
	if status != fixture.status {
		differences = append(differences, fmt.Sprintf("status: got %d, want %d", status, fixture.status))
	}

	expected := map[string]string{}
	for name, value := range fixture.responseHeaders {
		if httpReplayVolatileHeaders[name] || fixture.optionalHeaders[name] {
			continue
		}
		expected[name] = normalizeText(strings.TrimSpace(value))
	}
	actual := map[string]string{}
	for name, values := range header {
		lower := strings.ToLower(name)
		if httpReplayVolatileHeaders[lower] || fixture.optionalHeaders[lower] {
			continue
		}
		trimmed := make([]string, 0, len(values))
		for _, value := range values {
			trimmed = append(trimmed, strings.TrimSpace(value))
		}
		actual[lower] = normalizeText(strings.Join(trimmed, ", "))
	}

	expectedNames := make([]string, 0, len(expected))
	for name := range expected {
		expectedNames = append(expectedNames, name)
	}
	sort.Strings(expectedNames)
	for _, name := range expectedNames {
		want := expected[name]
		got, ok := actual[name]
		if name == "etag" || name == "last-modified" {
			if !ok || got == "" {
				differences = append(differences, fmt.Sprintf("missing header %q", name))
			}
			continue
		}
		if !ok {
			differences = append(differences, fmt.Sprintf("missing header %q", name))
			continue
		}
		if name == "content-type" {
			literal := fixture.literals["header "+name]
			if !literal && httpHasWildcard(want) {
				if !httpWildcardMatch(want, got) {
					differences = append(differences, `header "content-type" differs`)
				}
				continue
			}
			if !equivalentHTTPContentType(want, got) {
				differences = append(differences, `header "content-type" differs`)
			}
			continue
		}
		if fixture.literals["header "+name] {
			if want != got {
				differences = append(differences, fmt.Sprintf("header %q differs", name))
			}
			continue
		}
		if !httpWildcardMatch(want, got) {
			differences = append(differences, fmt.Sprintf("header %q differs", name))
		}
	}

	actualNames := make([]string, 0, len(actual))
	for name := range actual {
		actualNames = append(actualNames, name)
	}
	sort.Strings(actualNames)
	for _, name := range actualNames {
		if _, ok := expected[name]; ok {
			continue
		}
		// An extra response header is only a difference for a case app record
		// wrote; a hand-written case lists the headers it cares about. A
		// recording made before optional_headers was kept skipped the framing
		// and server headers it never listed.
		if !fixture.checkUnexpectedHeaders {
			continue
		}
		if !fixture.optionalHeadersKnown && httpReplaySkipHeaders[name] {
			continue
		}
		differences = append(differences, fmt.Sprintf("unexpected header %q", name))
	}

	expectedBody := []byte(normalizeText(string(fixture.responseBody)))
	actualBody := []byte(normalizeText(string(body)))
	bodyMatches := fixture.bodyMissing || httpReplayFieldMatches(fixture, "body", fixture.responseBody, body, normalize)
	if !bodyMatches && fixture.status >= 400 && !errorBodies.IsExact() {
		bodyMatches = (len(body) == 0) == (len(fixture.responseBody) == 0)
	}
	otherDifferencesMatch := len(differences) == 0 && status == fixture.status
	if !bodyMatches {
		differentAt := 0
		for differentAt < len(actualBody) && differentAt < len(expectedBody) && actualBody[differentAt] == expectedBody[differentAt] {
			differentAt++
		}
		reason := fmt.Sprintf("body differs at byte %d (got %d bytes, want %d bytes)", differentAt, len(actualBody), len(expectedBody))
		if otherDifferencesMatch && fixture.status >= 400 {
			if len(body) > 0 && len(fixture.responseBody) > 0 {
				reason += fmt.Sprintf(" (text, error message; status %d matches)", fixture.status)
			} else {
				reason += fmt.Sprintf(" (lines missing, error text on one side only; status %d matches)", fixture.status)
			}
		}
		differences = append(differences, reason)
	}
	return strings.Join(differences, "; ")
}

func equivalentHTTPContentType(want, got string) bool {
	if want == got {
		return true
	}
	// Match upstream same_media_type: media type and parameter names ignore
	// case, parameter order is irrelevant, charset values ignore case, and
	// charset=utf-8 is optional only for JSON. Other parameter values stay
	// case-sensitive, so text/plain charset=latin1 is not charset=utf-8.
	parse := func(value string) (string, map[string]string) {
		parts := splitShadowMediaSegments(value)
		essence := strings.ToLower(strings.TrimSpace(parts[0]))
		params := map[string]string{}
		for _, part := range parts[1:] {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			name, paramValue, _ := strings.Cut(part, "=")
			name = strings.ToLower(strings.TrimSpace(name))
			paramValue = unquoteShadowMediaValue(strings.TrimSpace(paramValue))
			if name == "charset" {
				paramValue = strings.ToLower(paramValue)
			}
			params[name] = paramValue
		}
		if essence == "application/json" || strings.HasSuffix(essence, "+json") {
			if params["charset"] == "utf-8" {
				delete(params, "charset")
			}
		}
		return essence, params
	}
	wantType, wantParams := parse(want)
	gotType, gotParams := parse(got)
	if wantType != gotType || len(wantParams) != len(gotParams) {
		return false
	}
	for key, wantValue := range wantParams {
		if gotValue, ok := gotParams[key]; !ok || wantValue != gotValue {
			return false
		}
	}
	return true
}
