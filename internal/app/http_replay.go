package app

// HTTP capture replay starts a local server build, sends the saved HTTP/1.x
// exchanges to it in order, and compares status, headers and body. Fixtures use
// the layout written by Capture: <cases>/http/capture-*.toml with a sibling
// .body file. The optional <cases>/golang-anything.json manifest lists fixture
// names, and may also provide the build command and timeouts.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"mime"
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
}

type httpReplayManifest struct {
	build        string
	timeout      time.Duration
	readyTimeout time.Duration
	errorBodies  ErrorText
	fixtures     []string
	hasFixtures  bool
	// recorded is the capture's own case list. It takes precedence over scanning
	// the directory when no explicit fixtures list was supplied.
	recorded []string
}

type httpReplayFixture struct {
	name            string
	method          string
	path            string
	hasBody         bool
	requestBody     []byte
	responseBody    []byte
	requestHeaders  map[string]string
	status          int
	responseHeaders map[string]string
	optionalHeaders map[string]bool
	flow            *httpflow.Flow
	recordedPath    string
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
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = repoAbs
	cmd.Env = withHTTPReplayJournal(withHTTPReplayPort(os.Environ(), port), journalPath)
	proc, err := startHTTPReplayProcess(cmd)
	if err != nil {
		return outcome, fmt.Errorf("start --build command: %w", err)
	}
	defer proc.stop()

	if err := waitForHTTPReplayReady(ctx, proc, port, readyTimeout); err != nil {
		return outcome, err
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
		var why string
		var flowErr error
		if fixture.flow != nil {
			why, flowErr = replayHTTPFlowFixture(ctx, client, baseURL, fixture, bindings, timeout, manifest.errorBodies)
		} else {
			why = replayHTTPFixture(ctx, client, baseURL, fixture, timeout, manifest.errorBodies)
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
		if why != "" {
			outcome.Failed = append(outcome.Failed, fixtureFailureName(fixture.name)+": "+why)
			continue
		}
		outcome.Passed++
	}
	outcome.Seconds = time.Since(started).Seconds()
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
	if raw, ok := root["recorded"]; ok {
		recorded, err := parseHTTPReplayRecorded(raw)
		if err != nil {
			return manifest, fmt.Errorf("HTTP replay manifest: recorded: %w", err)
		}
		manifest.recorded = recorded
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

func applyHTTPReplaySettings(settings map[string]json.RawMessage, manifest *httpReplayManifest) error {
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
	bodyName := strings.TrimSuffix(name, ".toml") + ".body"
	body, err := readCaptureText(casesDir, HTTPDir, bodyName)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("missing body %s", bodyName)
		}
		return nil, fmt.Errorf("read body %s: %w", bodyName, err)
	}
	fixture, err := parseHTTPReplayFixture(name, doc)
	if err != nil {
		return nil, fmt.Errorf("invalid fixture %s: %w", name, err)
	}
	fixture.responseBody = []byte(body)
	return fixture, nil
}

func parseHTTPReplayFixture(name, doc string) (*httpReplayFixture, error) {
	fixture := &httpReplayFixture{
		name:            name,
		requestHeaders:  map[string]string{},
		responseHeaders: map[string]string{},
		optionalHeaders: map[string]bool{},
	}
	section := ""
	seen := map[string]bool{}
	seenMethod, seenPath, seenStatus := false, false, false
	seenFlowStatus, seenRecordedPath := false, false
	for lineIndex, raw := range strings.Split(doc, "\n") {
		lineNo := lineIndex + 1
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			if !strings.HasSuffix(line, "]") {
				return nil, fmt.Errorf("line %d: invalid section", lineNo)
			}
			section = strings.TrimSpace(line[1 : len(line)-1])
			switch section {
			case "request", "request.headers", "response", "response.headers",
				"flow", "flow.capture", "flow.response_refs":
			default:
				return nil, fmt.Errorf("line %d: unknown section %q", lineNo, section)
			}
			if strings.HasPrefix(section, "flow") && fixture.flow == nil {
				fixture.flow = &httpflow.Flow{
					Capture:      map[string]string{},
					ResponseRefs: map[string]string{},
				}
			}
			continue
		}
		keyRaw, valueRaw, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("line %d: expected key = value", lineNo)
		}
		keyRaw = strings.TrimSpace(keyRaw)
		valueRaw = strings.TrimSpace(valueRaw)
		if !validTOMLKey(keyRaw) || valueRaw == "" {
			return nil, fmt.Errorf("line %d: invalid TOML field", lineNo)
		}
		key := keyRaw
		if len(keyRaw) >= 2 && (keyRaw[0] == '"' || keyRaw[0] == '\'') {
			decoded, err := parseTOMLString(keyRaw)
			if err != nil {
				return nil, fmt.Errorf("line %d: invalid field name", lineNo)
			}
			key = decoded
		}
		identity := section + "\x00" + key
		if section == "request.headers" || section == "response.headers" {
			identity = strings.ToLower(identity)
		}
		if seen[identity] {
			return nil, fmt.Errorf("line %d: duplicate field %q", lineNo, key)
		}
		seen[identity] = true
		switch section {
		case "request":
			switch key {
			case "method":
				value, err := parseHTTPReplayTOMLString(valueRaw)
				if err != nil || !isHTTPToken(value) {
					return nil, fmt.Errorf("line %d: invalid method", lineNo)
				}
				fixture.method = value
				seenMethod = true
			case "path":
				value, err := parseHTTPReplayTOMLString(valueRaw)
				if err != nil {
					return nil, fmt.Errorf("line %d: path must be a string", lineNo)
				}
				fixture.path = value
				seenPath = true
			case "body":
				value, err := parseTOMLString(valueRaw)
				if err != nil {
					return nil, fmt.Errorf("line %d: body must be a string", lineNo)
				}
				fixture.hasBody = true
				fixture.requestBody = []byte(value)
			default:
				return nil, fmt.Errorf("line %d: unknown request field %q", lineNo, key)
			}
		case "request.headers":
			if err := addHTTPReplayHeader(fixture.requestHeaders, key, valueRaw); err != nil {
				return nil, fmt.Errorf("line %d: %w", lineNo, err)
			}
		case "response":
			switch key {
			case "status":
				value, err := strconv.Atoi(strings.ReplaceAll(valueRaw, "_", ""))
				if err != nil || value < 100 || value > 999 {
					return nil, fmt.Errorf("line %d: invalid status", lineNo)
				}
				fixture.status = value
				seenStatus = true
			case "binary":
				if valueRaw != "true" && valueRaw != "false" {
					return nil, fmt.Errorf("line %d: binary must be true or false", lineNo)
				}
			case "optional_headers":
				names, err := parseHTTPReplayStringArray(valueRaw)
				if err != nil {
					return nil, fmt.Errorf("line %d: invalid optional_headers", lineNo)
				}
				for _, header := range names {
					if !isHTTPToken(header) {
						return nil, fmt.Errorf("line %d: invalid optional header name", lineNo)
					}
					fixture.optionalHeaders[strings.ToLower(header)] = true
				}
			default:
				return nil, fmt.Errorf("line %d: unknown response field %q", lineNo, key)
			}
		case "response.headers":
			if err := addHTTPReplayHeader(fixture.responseHeaders, key, valueRaw); err != nil {
				return nil, fmt.Errorf("line %d: %w", lineNo, err)
			}
		case "":
			if key != "recorded_path" {
				return nil, fmt.Errorf("line %d: field outside a section", lineNo)
			}
			value, err := parseHTTPReplayTOMLString(valueRaw)
			if err != nil {
				return nil, fmt.Errorf("line %d: recorded_path must be a string", lineNo)
			}
			fixture.recordedPath = value
			seenRecordedPath = true
		case "flow":
			if key != "expect_status" {
				return nil, fmt.Errorf("line %d: unknown flow field %q", lineNo, key)
			}
			value, err := strconv.Atoi(strings.ReplaceAll(valueRaw, "_", ""))
			if err != nil || value < 0 || value > 65535 {
				return nil, fmt.Errorf("line %d: flow.expect_status must be an integer", lineNo)
			}
			fixture.flow.ExpectStatus = uint16(value)
			seenFlowStatus = true
		case "flow.capture":
			value, err := parseTOMLString(valueRaw)
			if err != nil {
				return nil, fmt.Errorf("line %d: flow.capture values must be strings", lineNo)
			}
			fixture.flow.Capture[key] = value
		case "flow.response_refs":
			value, err := parseTOMLString(valueRaw)
			if err != nil {
				return nil, fmt.Errorf("line %d: flow.response_refs values must be strings", lineNo)
			}
			fixture.flow.ResponseRefs[key] = value
		default:
			return nil, fmt.Errorf("line %d: field outside a section", lineNo)
		}
	}
	if fixture.flow != nil {
		if !seenFlowStatus {
			return nil, errors.New("missing flow.expect_status")
		}
		if !seenRecordedPath {
			return nil, errors.New("a flow case must include its recorded_path")
		}
	}
	if !seenMethod || fixture.method == "" {
		return nil, errors.New("missing request.method")
	}
	if !seenPath || !lastHTTPPathValid(fixture.path) {
		return nil, errors.New("missing or invalid request.path")
	}
	if !seenStatus {
		return nil, errors.New("missing response.status")
	}
	return fixture, nil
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
	req, err := http.NewRequestWithContext(requestCtx, fixture.method, baseURL+path, body)
	if err != nil {
		return nil, "invalid request: " + err.Error()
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
	response, why := performHTTPReplayRequest(ctx, client, baseURL, fixture.path, fixture, timeout)
	if why != "" {
		return why
	}
	return compareHTTPReplayResponse(fixture, response.status, response.header, response.body, modes...)
}

// replayHTTPFlowFixture resolves path bindings before the request and captures
// or checks response bindings after it. Any binding failure is fatal to the
// whole replay; only ordinary response comparison differences are deferred to
// the failure list, so later writes still see a valid dependency chain.
func replayHTTPFlowFixture(ctx context.Context, client *http.Client, baseURL string, fixture *httpReplayFixture, bindings *httpflow.Bindings, timeout time.Duration, modes ...ErrorText) (string, error) {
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
	return compareHTTPReplayResponse(fixture, response.status, response.header, rewritten, modes...), nil
}

var httpReplayVolatileHeaders = map[string]bool{
	"date":              true,
	"host":              true,
	"server":            true,
	"connection":        true,
	"keep-alive":        true,
	"proxy-connection":  true,
	"transfer-encoding": true,
	"content-length":    true,
	"x-powered-by":      true,
	"age":               true,
	"via":               true,
	"server-timing":     true,
	"x-request-id":      true,
	"x-trace-id":        true,
	"traceparent":       true,
	"tracestate":        true,
}

func compareHTTPReplayResponse(fixture *httpReplayFixture, status int, header http.Header, body []byte, modes ...ErrorText) string {
	errorBodies := ErrorTextExact
	if len(modes) > 0 && modes[0] != "" {
		errorBodies = modes[0]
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
		expected[name] = strings.TrimSpace(value)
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
		actual[lower] = strings.Join(trimmed, ", ")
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
			if !equivalentHTTPContentType(want, got) {
				differences = append(differences, `header "content-type" differs`)
			}
			continue
		}
		if want != got {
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
		differences = append(differences, fmt.Sprintf("unexpected header %q", name))
	}

	bodyMatches := bytes.Equal(body, fixture.responseBody)
	if !bodyMatches && fixture.status >= 400 && !errorBodies.IsExact() {
		bodyMatches = (len(body) == 0) == (len(fixture.responseBody) == 0)
	}
	if !bodyMatches {
		differentAt := 0
		for differentAt < len(body) && differentAt < len(fixture.responseBody) && body[differentAt] == fixture.responseBody[differentAt] {
			differentAt++
		}
		differences = append(differences, fmt.Sprintf("body differs at byte %d (got %d bytes, want %d bytes)", differentAt, len(body), len(fixture.responseBody)))
	}
	return strings.Join(differences, "; ")
}

func equivalentHTTPContentType(want, got string) bool {
	wantType, wantParams, wantErr := mime.ParseMediaType(strings.TrimSpace(want))
	gotType, gotParams, gotErr := mime.ParseMediaType(strings.TrimSpace(got))
	if wantErr != nil || gotErr != nil {
		return strings.EqualFold(strings.TrimSpace(want), strings.TrimSpace(got))
	}
	if !strings.EqualFold(wantType, gotType) {
		return false
	}
	// Charset declarations can be omitted or spelled with different case while
	// representing the same content type. Other parameters, such as multipart
	// boundaries, remain significant. Body bytes are still compared exactly.
	delete(wantParams, "charset")
	delete(gotParams, "charset")
	if len(wantParams) != len(gotParams) {
		return false
	}
	for key, wantValue := range wantParams {
		gotValue, ok := gotParams[strings.ToLower(key)]
		if !ok || wantValue != gotValue {
			return false
		}
	}
	return true
}
