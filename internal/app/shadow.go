package app

// Live shadow proxy: every valid request goes to the original and its answer is relayed to the
// client. Selected read-only requests are then sent to the build and the two answers are compared
// as shapes. Only redacted differences reach the log; --keep writes the replayable request with
// credential headers removed.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// ShadowDir is where a live shadow keeps its mismatch log and kept inputs.
	ShadowDir = "shadow"
	// ShadowMismatchesFile is the redacted JSONL mismatch log below ShadowDir.
	ShadowMismatchesFile = "mismatches.jsonl"
	// ShadowInputsFile is the replayable JSONL request log below ShadowDir.
	ShadowInputsFile = "inputs.jsonl"
	// ShadowDefaultTimeout bounds one upstream or build exchange and process startup.
	ShadowDefaultTimeout = 30 * time.Second
)

// ShadowCLI is the parsed command line for `app shadow`. Repo defaults to ".".
// RequestsSet, SampleEverySet and PathPrefixSet distinguish an omitted flag from an explicit
// zero or empty value, which the upstream command rejects.
type ShadowCLI struct {
	Repo           string
	Build          string
	Upstream       string
	Listen         int
	PathPrefix     string
	SampleEvery    int
	SampleEverySet bool
	Requests       int
	RequestsSet    bool
	Timeout        time.Duration
	TimeoutSet     bool
	Keep           bool
	JSON           bool

	PathPrefixSet bool
	UpstreamSet   bool
}

// ShadowOptions configures one live shadow run. Upstream is an already running HOST:PORT; when
// empty, the original is started from the command saved in <repo>/golang-anything-cases/meta.json.
// Build is split with SplitShadowCommand and receives PORT in its environment.
type ShadowOptions struct {
	Repo       string
	Build      string
	Upstream   string
	Listen     int
	PathPrefix string
	// SampleEvery enables read-only sampling when positive. A path prefix by itself also enables
	// sampling and selects every eligible request.
	SampleEvery int
	// Requests stops after this many parsed requests. Zero means until Context ends.
	Requests int
	// Timeout bounds one exchange and process startup. Zero uses the saved recording's
	// timeout_secs when available and ShadowDefaultTimeout otherwise.
	Timeout time.Duration
	// Keep appends mismatching requests to shadow/inputs.jsonl with credential headers removed.
	Keep bool
	// Context stops the listener. A cancelled context returns the partial outcome.
	Context context.Context
}

// ShadowProblem is one redacted difference. Values, header values and body text are never kept:
// only a field name, a shape, an optional redacted JSON path and likely cause, and lengths or the
// first differing byte.
type ShadowProblem struct {
	Field              string `json:"field"`
	Shape              string `json:"shape"`
	Path               string `json:"path,omitempty"`
	Cause              string `json:"cause,omitempty"`
	FirstDifferentByte *int   `json:"first_different_byte,omitempty"`
	OriginalLength     *int   `json:"original_length,omitempty"`
	BuildLength        *int   `json:"build_length,omitempty"`

	pathRedacted bool
}

// ShadowFailure is one mismatch. Case and Args use a hash of the raw request target, so the
// client's path and query do not enter the log. Function is optional: live app failures name no
// port function, while callers comparing library calls can keep the upstream function attribution.
type ShadowFailure struct {
	Function string          `json:"fn,omitempty"`
	Case     string          `json:"case"`
	Args     []string        `json:"args"`
	Problems []ShadowProblem `json:"problems"`
}

// ShadowOutcome summarizes one live shadow run. Eligible counts requests in the selected method
// and path scope; Selected counts the sampled subset, including requests whose original or build
// failed. Compared counts response pairs actually read from both sides.
type ShadowOutcome struct {
	Requests       int             `json:"requests"`
	Eligible       int             `json:"eligible"`
	Selected       int             `json:"selected"`
	Compared       int             `json:"compared"`
	Matched        int             `json:"matched"`
	OriginalErrors int             `json:"original_errors"`
	BuildErrors    int             `json:"build_errors"`
	Mismatches     []ShadowFailure `json:"mismatches"`
	Groups         []ShadowGroup   `json:"groups,omitempty"`
	Log            string          `json:"log"`
	Inputs         string          `json:"inputs,omitempty"`
}

// ShadowEvent reports progress: the bound listener address or a completed mismatch.
// The pointer in Mismatch is owned by the shadow and must be treated as read-only.
type ShadowEvent struct {
	Listening string
	Mismatch  *ShadowFailure
}

// ShadowInputHeader is a kept request header.
type ShadowInputHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// ShadowInput is a mismatching request kept by --keep. Credential headers are absent.
type ShadowInput struct {
	Name       string              `json:"name"`
	Method     string              `json:"method"`
	Path       string              `json:"path"`
	Headers    []ShadowInputHeader `json:"headers,omitempty"`
	Body       string              `json:"body,omitempty"`
	BodyBase64 string              `json:"body_base64,omitempty"`
}

// JSON formats an outcome for `app shadow --json`. It is indented so the result is readable and
// stable across runs.
func (o ShadowOutcome) JSON() ([]byte, error) {
	raw, err := json.MarshalIndent(o, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

// ParseShadowFlags parses the arguments after `app shadow`; flags and the optional repository
// position may be interleaved. A repository defaults to ".".
func ParseShadowFlags(args []string) (ShadowCLI, error) {
	cli := ShadowCLI{Repo: ".", Timeout: ShadowDefaultTimeout}
	positionals := []string{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positionals = append(positionals, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			positionals = append(positionals, arg)
			continue
		}
		name, inline, hasInline := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		value := func() (string, error) {
			if hasInline {
				return inline, nil
			}
			if i+1 >= len(args) {
				return "", fmt.Errorf("missing value for --%s", name)
			}
			i++
			return args[i], nil
		}
		boolean := func() (bool, error) {
			if !hasInline {
				return true, nil
			}
			parsed, err := strconv.ParseBool(inline)
			if err != nil {
				return false, fmt.Errorf("invalid boolean for --%s", name)
			}
			return parsed, nil
		}
		switch name {
		case "build":
			v, err := value()
			if err != nil {
				return ShadowCLI{}, err
			}
			cli.Build = v
		case "upstream":
			v, err := value()
			if err != nil {
				return ShadowCLI{}, err
			}
			cli.Upstream, cli.UpstreamSet = v, true
		case "listen":
			v, err := value()
			if err != nil {
				return ShadowCLI{}, err
			}
			n, err := strconv.Atoi(v)
			if err != nil {
				return ShadowCLI{}, errors.New("listen must be a port between 0 and 65535")
			}
			cli.Listen = n
		case "path-prefix":
			v, err := value()
			if err != nil {
				return ShadowCLI{}, err
			}
			cli.PathPrefix, cli.PathPrefixSet = v, true
		case "sample-every":
			v, err := value()
			if err != nil {
				return ShadowCLI{}, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return ShadowCLI{}, errors.New("sample-every must be at least 1")
			}
			cli.SampleEvery, cli.SampleEverySet = n, true
		case "requests":
			v, err := value()
			if err != nil {
				return ShadowCLI{}, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return ShadowCLI{}, errors.New("requests must be at least 1")
			}
			cli.Requests, cli.RequestsSet = n, true
		case "timeout":
			v, err := value()
			if err != nil {
				return ShadowCLI{}, err
			}
			timeout := timeoutFlag{value: ShadowDefaultTimeout}
			if err := timeout.Set(v); err != nil {
				return ShadowCLI{}, err
			}
			cli.Timeout, cli.TimeoutSet = timeout.value, true
		case "keep":
			v, err := boolean()
			if err != nil {
				return ShadowCLI{}, err
			}
			cli.Keep = v
		case "json":
			v, err := boolean()
			if err != nil {
				return ShadowCLI{}, err
			}
			cli.JSON = v
		default:
			return ShadowCLI{}, fmt.Errorf("unknown shadow flag --%s", name)
		}
	}
	if len(positionals) > 1 {
		return ShadowCLI{}, errors.New("shadow takes at most one repository path")
	}
	if len(positionals) == 1 {
		cli.Repo = positionals[0]
	}
	if strings.TrimSpace(cli.Build) == "" {
		return ShadowCLI{}, errors.New("missing --build command")
	}
	if cli.UpstreamSet && strings.TrimSpace(cli.Upstream) == "" {
		return ShadowCLI{}, errors.New("missing --upstream value")
	}
	if cli.UpstreamSet && !validShadowUpstreamSyntax(cli.Upstream) {
		return ShadowCLI{}, fmt.Errorf("--upstream %q: give HOST:PORT", cli.Upstream)
	}
	if cli.Listen < 0 || cli.Listen > 65535 {
		return ShadowCLI{}, errors.New("--listen must be a port between 0 and 65535")
	}
	if cli.PathPrefixSet {
		if err := validateShadowPrefix(cli.PathPrefix); err != nil {
			return ShadowCLI{}, err
		}
	}
	if cli.Timeout <= 0 {
		return ShadowCLI{}, errors.New("--timeout must be positive")
	}
	return cli, nil
}

// shadowOptions converts parsed flags to backend options. An omitted --timeout stays zero so
// Shadow can apply the recording's timeout_secs, as the upstream command does.
func (cli ShadowCLI) shadowOptions() ShadowOptions {
	timeout := cli.Timeout
	if !cli.TimeoutSet {
		timeout = 0
	}
	return ShadowOptions{
		Repo:        cli.Repo,
		Build:       cli.Build,
		Upstream:    cli.Upstream,
		Listen:      cli.Listen,
		PathPrefix:  cli.PathPrefix,
		SampleEvery: cli.SampleEvery,
		Requests:    cli.Requests,
		Timeout:     timeout,
		Keep:        cli.Keep,
	}
}

// RunShadowCLI parses flags and runs Shadow. The caller uses ShadowCLI.JSON (via
// ParseShadowFlags) to choose JSON output; the backend itself never writes to stdout.
func RunShadowCLI(args []string) (ShadowOutcome, error) {
	cli, err := ParseShadowFlags(args)
	if err != nil {
		return ShadowOutcome{}, err
	}
	return Shadow(cli.shadowOptions(), nil)
}

type shadowProcess struct {
	cmd  *exec.Cmd
	done chan error
	addr string
}

// shadowPort reserves a loopback port, then releases it for the child to bind.
func shadowPort() (int, error) {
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

func shadowChildEnv(port int) []string {
	env := make([]string, 0, len(os.Environ())+1)
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "PORT=") {
			continue
		}
		env = append(env, entry)
	}
	return append(env, "PORT="+strconv.Itoa(port))
}

// startShadowProcess starts argv in dir with PORT set, then polls its TCP listener until ready.
func startShadowProcess(argv []string, dir string, timeout time.Duration, label string) (*shadowProcess, error) {
	port, err := shadowPort()
	if err != nil {
		return nil, fmt.Errorf("starting %s: %w", label, err)
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = shadowChildEnv(port)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("starting %s: %w", label, err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	proc := &shadowProcess{cmd: cmd, done: done, addr: addr}
	deadline := time.Now().Add(timeout)
	for {
		conn, dialErr := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			return proc, nil
		}
		select {
		case waitErr := <-done:
			return nil, fmt.Errorf("%s exited before listening: %v", label, waitErr)
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			proc.stop()
			return nil, fmt.Errorf("%s did not listen on %s within %s", label, addr, timeout)
		}
	}
}

func (p *shadowProcess) stop() {
	if p == nil {
		return
	}
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
	select {
	case <-p.done:
	case <-time.After(2 * time.Second):
	}
}

// savedShadowOriginal reads the command recorded by `app record`. The legacy meta.json saves
// command and args; a recording made by the current config keeps run as a command array. When
// meta.json is absent, run is the saved original so a recording made without the legacy metadata
// can still start its server.
func savedShadowOriginal(repo string) ([]string, error) {
	path := filepath.Join(CasesDir(repo), "meta.json")
	raw, metaErr := os.ReadFile(path)
	if metaErr == nil {
		var meta struct {
			Command string          `json:"command"`
			Args    []string        `json:"args"`
			Run     json.RawMessage `json:"run"`
		}
		if err := json.Unmarshal(raw, &meta); err != nil {
			return nil, fmt.Errorf("reading saved original %s: %w", path, err)
		}
		if len(meta.Run) > 0 && string(meta.Run) != "null" {
			var line string
			if json.Unmarshal(meta.Run, &line) == nil {
				argv, err := SplitShadowCommand(line)
				if err != nil {
					return nil, err
				}
				return argv, nil
			}
			var argv []string
			if json.Unmarshal(meta.Run, &argv) == nil && len(argv) > 0 {
				return argv, nil
			}
			return nil, fmt.Errorf("saved original %s has an invalid run command", path)
		}
		if meta.Command != "" {
			return append([]string{meta.Command}, meta.Args...), nil
		}
	} else if !errors.Is(metaErr, os.ErrNotExist) {
		return nil, fmt.Errorf("no --upstream and no saved original at %s: %w", path, metaErr)
	}

	config, err := LoadConfig(repo)
	if err != nil {
		return nil, err
	}
	if config != nil && len(config.Run) > 0 {
		return append([]string(nil), config.Run...), nil
	}
	if metaErr != nil {
		return nil, fmt.Errorf("no --upstream and no saved original at %s: %w", path, metaErr)
	}
	return nil, fmt.Errorf("saved original %s has no command", path)
}

func validShadowUpstreamSyntax(text string) bool {
	host, portText, err := net.SplitHostPort(text)
	if err != nil || strings.TrimSpace(host) == "" {
		return false
	}
	port, err := strconv.Atoi(portText)
	return err == nil && port > 0 && port <= 65535
}

// shadowUpstreamAddr accepts any HOST:PORT that resolves to an address with a
// nonzero port, as upstream's ToSocketAddrs does. The original may be on
// another host or already running behind a hostname; the proxy itself still
// listens on loopback.
func shadowUpstreamAddr(text string) (string, error) {
	if !validShadowUpstreamSyntax(text) {
		return "", fmt.Errorf("--upstream %q: give HOST:PORT", text)
	}
	addr, err := net.ResolveTCPAddr("tcp", text)
	if err != nil || addr.Port == 0 {
		return "", fmt.Errorf("--upstream %q: no address", text)
	}
	return addr.String(), nil
}

func validateShadowPrefix(prefix string) error {
	if prefix == "" || !strings.HasPrefix(prefix, "/") ||
		strings.ContainsAny(prefix, "?#") || strings.ContainsAny(prefix, " \t\r\n") {
		return errors.New("--path-prefix must be a path beginning with / without query, fragment or whitespace")
	}
	return nil
}

// shadowEligible applies the sampling contract: sampling limits the build to read methods, and a
// prefix matches whole path segments on the raw path without the query.
func shadowEligible(req *wireRequest, prefix string, sampling bool) bool {
	if !sampling {
		return true
	}
	switch req.Method {
	case "GET", "HEAD", "OPTIONS":
	default:
		return false
	}
	if prefix == "" {
		return true
	}
	path, _, _ := strings.Cut(req.Target, "?")
	prefix = strings.TrimRight(prefix, "/")
	if prefix == "" {
		return strings.HasPrefix(path, "/")
	}
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

func shadowHash(text string) string {
	// FNV-1a, 64 bits, rendered as hex. The target never appears in the log.
	var h uint64 = 0xcbf29ce484222325
	for i := 0; i < len(text); i++ {
		h ^= uint64(text[i])
		h *= 0x100000001b3
	}
	return fmt.Sprintf("%016x", h)
}

func shadowFailure(req *wireRequest, problems []ShadowProblem) ShadowFailure {
	pathHash := shadowHash(req.Target)
	return ShadowFailure{
		Case:     req.Method + " " + pathHash,
		Args:     []string{req.Method, pathHash},
		Problems: problems,
	}
}

func shadowIntPtr(value int) *int { return &value }

func shadowHeaderSet(headers []httpHeader) map[string][]string {
	out := make(map[string][]string, len(headers))
	for _, h := range headers {
		lower := strings.ToLower(h.Name)
		out[lower] = append(out[lower], h.Value)
	}
	return out
}

// splitShadowMediaSegments splits a media type at semicolons outside quoted values, as
// upstream split_form_segments does. It is deliberately only a splitter: parsing rules live
// in sameShadowMediaType so an ambiguous value can be reported as unequal instead of reused.
func splitShadowMediaSegments(text string) []string {
	var out []string
	start := 0
	inQuotes := false
	for i := 0; i < len(text); {
		switch text[i] {
		case '\\':
			if inQuotes && i+1 < len(text) {
				i += 2
				continue
			}
			i++
		case '"':
			inQuotes = !inQuotes
			i++
		case ';':
			if !inQuotes {
				out = append(out, text[start:i])
				i++
				start = i
				continue
			}
			i++
		default:
			i++
		}
	}
	return append(out, text[start:])
}

// unquoteShadowMediaValue reads one RFC 9110 quoted parameter value, or keeps the text as
// written when it is not exactly one quoted value. A quoted-pair stands for its second byte.
func unquoteShadowMediaValue(text string) string {
	if !strings.HasPrefix(text, "\"") {
		return text
	}
	rest := text[1:]
	out := make([]byte, 0, len(rest))
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case '\\':
			i++
			if i >= len(rest) {
				return text
			}
			out = append(out, rest[i])
		case '"':
			if i == len(rest)-1 {
				return string(out)
			}
			return text
		default:
			out = append(out, rest[i])
		}
	}
	return text
}

// parseShadowMediaType reads a media type the way upstream's same_media_type does: type,
// subtype and parameter names are case-insensitive, parameter order is irrelevant, a charset
// value is case-insensitive, repeated parameter names are ambiguous, and charset=utf-8 on
// JSON (including +json types) is the same as no charset. Other parameter values stay
// case-sensitive.
func parseShadowMediaType(text string) (string, map[string]string, bool) {
	parts := splitShadowMediaSegments(text)
	essence := strings.ToLower(strings.TrimSpace(parts[0]))
	params := make(map[string]string, len(parts)-1)
	for _, part := range parts[1:] {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, value, _ := strings.Cut(part, "=")
		name = strings.ToLower(strings.TrimSpace(name))
		value = unquoteShadowMediaValue(strings.TrimSpace(value))
		if name == "charset" {
			value = strings.ToLower(value)
		}
		if _, exists := params[name]; exists {
			return "", nil, false
		}
		params[name] = value
	}
	if essence == "application/json" || strings.HasSuffix(essence, "+json") {
		if params["charset"] == "utf-8" {
			delete(params, "charset")
		}
	}
	return essence, params, true
}

// sameShadowMediaType follows upstream's media-type equivalence rather than Go's MIME parser:
// non-JSON Content-Type parameters are compared, while JSON charset=utf-8 is optional. Two
// identical strings always match; a value whose parameters repeat a name does not.
func sameShadowMediaType(a, b string) bool {
	if a == b {
		return true
	}
	ae, ap, aok := parseShadowMediaType(a)
	be, bp, bok := parseShadowMediaType(b)
	if !aok || !bok {
		return false
	}
	return ae == be && maps.Equal(ap, bp)
}

func shadowJoinedHeader(values []string) string {
	return strings.Join(values, "\n")
}

// compareShadowResponses follows the recording's comparison rules without configured
// normalizers: per-response and framing headers are ignored, ETag and Last-Modified are
// presence-only, Content-Type is compared by media type, and the body must be byte-identical.
// Problems contain no response values.
func compareShadowResponses(original, build *wireResponse) []ShadowProblem {
	return compareShadowResponsesWithNormalizer(original, build, nil)
}

// compareShadowResponsesWithNormalizer applies the recording's configured normalization steps
// to header values and body before comparing them. This mirrors upstream shadow: a configured
// timestamp or id normalizer keeps a live answer from differing only by that value. Matching is
// still literal after normalization, with no wildcard semantics.
func compareShadowResponsesWithNormalizer(original, build *wireResponse, normalize *OutputNormalizer) []ShadowProblem {
	return compareShadowResponsesWithNormalizerAndRules(original, build, normalize, shadowHeaderRules{})
}

func compareShadowResponsesWithNormalizerAndRules(original, build *wireResponse, normalize *OutputNormalizer, rules shadowHeaderRules) []ShadowProblem {
	normalizeText := func(text string) string {
		if normalize == nil {
			return text
		}
		return normalize.Apply(text)
	}
	var problems []ShadowProblem
	if original.Code != build.Code {
		problems = append(problems, ShadowProblem{
			Field: "status",
			Shape: fmt.Sprintf("%d→%d", original.Code, build.Code),
		})
	}
	oh := shadowHeaderSet(original.Headers)
	bh := shadowHeaderSet(build.Headers)
	names := make([]string, 0, len(oh)+len(bh))
	seen := map[string]bool{}
	for name := range oh {
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	for name := range bh {
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		if captureNeverComparedHeaders[name] || rules.optional[name] {
			continue
		}
		ov, ook := oh[name]
		bv, bok := bh[name]
		field := "header " + name
		switch {
		case ook && !bok:
			// A noisy or presence-only header still has to be present when the original sent it.
			problems = append(problems, ShadowProblem{Field: field, Shape: "missing"})
		case !ook && bok:
			// Optional is handled above. A noisy header the original did not send is still an
			// extra header, as in upstream compare.
			problems = append(problems, ShadowProblem{Field: field, Shape: "extra"})
		case name == "etag" || name == "last-modified" || rules.noisy[name]:
			// Present on both sides; the value varies by design.
		case name == "content-type":
			if !sameShadowMediaType(normalizeText(shadowJoinedHeader(ov)), normalizeText(shadowJoinedHeader(bv))) {
				problems = append(problems, ShadowProblem{Field: field, Shape: "differs"})
			}
		default:
			if normalizeText(shadowJoinedHeader(ov)) != normalizeText(shadowJoinedHeader(bv)) {
				problems = append(problems, ShadowProblem{Field: field, Shape: "differs"})
			}
		}
	}
	originalBody := []byte(normalizeText(string(original.Body)))
	buildBody := []byte(normalizeText(string(build.Body)))
	if !bytes.Equal(originalBody, buildBody) {
		first := 0
		for first < len(originalBody) && first < len(buildBody) && originalBody[first] == buildBody[first] {
			first++
		}
		problem := ShadowProblem{
			Field:              "body",
			Shape:              "differs",
			FirstDifferentByte: shadowIntPtr(first),
			OriginalLength:     shadowIntPtr(len(originalBody)),
			BuildLength:        shadowIntPtr(len(buildBody)),
		}
		if location, ok := locateShadowJSONBody(original.Body, build.Body); ok {
			problem.Shape = location.Kind
			if location.Path != "" {
				problem.Path = shadowRedactPath(location.Path)
				problem.pathRedacted = true
			}
			problem.Cause = location.Cause
		}
		problems = append(problems, problem)
	}
	return problems
}

// shadowCredentialHeader reports headers omitted from --keep: the host and anything naming who
// made the request. The kept file is meant to be handed to another person or process.
func shadowCredentialHeader(name string) bool {
	lower := strings.ToLower(name)
	switch lower {
	case "host", "authorization", "proxy-authorization", "cookie", "set-cookie",
		"x-auth", "x-signature":
		return true
	}
	for _, word := range []string{
		"token", "secret", "api-key", "apikey", "session", "csrf", "password", "passwd",
	} {
		if strings.Contains(lower, word) {
			return true
		}
	}
	return false
}

func shadowKeptInput(req *wireRequest) ShadowInput {
	input := ShadowInput{
		Name:   req.Method + " " + shadowHash(req.Target),
		Method: req.Method,
		Path:   req.Target,
	}
	for _, h := range req.Headers {
		if shadowCredentialHeader(h.Name) {
			continue
		}
		input.Headers = append(input.Headers, ShadowInputHeader{Name: h.Name, Value: h.Value})
	}
	if len(req.Body) > 0 {
		if utf8.Valid(req.Body) {
			input.Body = string(req.Body)
		} else {
			input.BodyBase64 = base64.StdEncoding.EncodeToString(req.Body)
		}
	}
	return input
}

func appendShadowJSONL(path string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := file.Write(append(raw, '\n')); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

type shadowRun struct {
	opts        ShadowOptions
	timeout     time.Duration
	normalize   *OutputNormalizer
	headerRules shadowHeaderRuleIndex
	upstream    string
	buildAddr   string
	sampling    bool
	every       int
	progress    func(ShadowEvent)
	outcome     *ShadowOutcome
	log         string
	inputs      string
}

func (r *shadowRun) emit(event ShadowEvent) {
	if r.progress != nil {
		r.progress(event)
	}
}

func (r *shadowRun) record(failure ShadowFailure, req *wireRequest) error {
	if err := appendShadowJSONL(r.log, failure); err != nil {
		return err
	}
	if r.inputs != "" {
		if err := appendShadowJSONL(r.inputs, shadowKeptInput(req)); err != nil {
			return err
		}
	}
	return nil
}

func (r *shadowRun) addMismatch(failure ShadowFailure, req *wireRequest) error {
	if err := r.record(failure, req); err != nil {
		return err
	}
	r.outcome.Mismatches = append(r.outcome.Mismatches, failure)
	f := failure
	r.emit(ShadowEvent{Mismatch: &f})
	return nil
}

func (r *shadowRun) handle(client net.Conn) error {
	_ = client.SetReadDeadline(time.Now().Add(r.timeout))
	_ = client.SetWriteDeadline(time.Now().Add(r.timeout))
	limited := &httpLimitReader{r: client, remaining: httpCaptureLimit}
	br := bufio.NewReaderSize(limited, 32*1024)
	req, err := readWireRequest(br, client)
	if err != nil {
		_ = client.SetWriteDeadline(time.Now().Add(r.timeout))
		writeHTTPErrorResponse(client, err)
		return nil
	}
	r.outcome.Requests++
	selected := false
	if shadowEligible(req, r.opts.PathPrefix, r.sampling) {
		r.outcome.Eligible++
		selected = r.outcome.Eligible%r.every == 0
	}
	if selected {
		r.outcome.Selected++
	}

	resp, originalErr := exchangeUpstream(r.upstream, req, r.timeout)
	if originalErr != nil {
		_ = client.SetWriteDeadline(time.Now().Add(r.timeout))
		_, _ = io.WriteString(client, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		r.outcome.OriginalErrors++
		failure := shadowFailure(req, []ShadowProblem{{Field: "original", Shape: "no response"}})
		return r.addMismatch(failure, req)
	}

	_ = client.SetWriteDeadline(time.Now().Add(r.timeout))
	_, _ = client.Write(encodedResponse(resp, req.Method))
	// The original has answered; close its client before the build runs so a slow build does not
	// keep the relayed response open.
	_ = client.Close()
	if !selected {
		return nil
	}

	built, buildErr := exchangeUpstream(r.buildAddr, req, r.timeout)
	var problems []ShadowProblem
	if buildErr != nil {
		r.outcome.BuildErrors++
		problems = []ShadowProblem{{Field: "response", Shape: "no response"}}
	} else {
		r.outcome.Compared++
		rules := r.headerRules.forRequest(req.Method, req.Target)
		problems = compareShadowResponsesWithNormalizerAndRules(resp, built, r.normalize, rules)
	}
	if len(problems) == 0 {
		r.outcome.Matched++
		return nil
	}
	failure := shadowFailure(req, problems)
	return r.addMismatch(failure, req)
}

// shadowEffectiveTimeout chooses the exchange timeout. An explicit backend option wins; a zero
// option uses the saved recording's timeout_secs, and a repository without a recording keeps the
// package default. An explicit saved zero is invalid, matching upstream's 1-second minimum.
func shadowEffectiveTimeout(option time.Duration, config *Config) (time.Duration, error) {
	if option < 0 {
		return 0, errors.New("--timeout must not be negative")
	}
	if option > 0 {
		return option, nil
	}
	if config == nil {
		return ShadowDefaultTimeout, nil
	}
	if config.TimeoutSecs == 0 {
		return 0, errors.New("--timeout must be at least 1 second (saved timeout_secs in golang-anything.json is 0)")
	}
	const maxSeconds = uint64((1<<63 - 1) / int64(time.Second))
	if config.TimeoutSecs > maxSeconds {
		return 0, fmt.Errorf("saved timeout_secs %d is too large", config.TimeoutSecs)
	}
	return time.Duration(config.TimeoutSecs) * time.Second, nil
}

// Shadow runs a serial HTTP/1.x shadow proxy on 127.0.0.1. It returns when the request limit is
// reached, the context is cancelled, or a startup/recording error occurs.
func Shadow(opts ShadowOptions, progress func(ShadowEvent)) (ShadowOutcome, error) {
	outcome := ShadowOutcome{Mismatches: []ShadowFailure{}}
	if strings.TrimSpace(opts.Build) == "" {
		return outcome, errors.New("missing --build command")
	}
	buildArgv, err := SplitShadowCommand(opts.Build)
	if err != nil {
		return outcome, err
	}
	if opts.Listen < 0 || opts.Listen > 65535 {
		return outcome, errors.New("--listen must be a port between 0 and 65535")
	}
	if opts.Requests < 0 {
		return outcome, errors.New("--requests must not be negative")
	}
	if opts.SampleEvery < 0 {
		return outcome, errors.New("--sample-every must be at least 1")
	}
	if opts.PathPrefix != "" {
		if err := validateShadowPrefix(opts.PathPrefix); err != nil {
			return outcome, err
		}
	}
	repo := opts.Repo
	if repo == "" {
		repo = "."
	}
	repo, err = filepath.Abs(repo)
	if err != nil {
		return outcome, err
	}
	if info, statErr := os.Stat(repo); statErr != nil || !info.IsDir() {
		return outcome, fmt.Errorf("repository %s is not a directory", repo)
	}
	// An existing recording's normalizers apply before shadow compares values, as upstream
	// does. A repository with only an external upstream and no recording keeps literal
	// comparison, so ShadowOptions remains usable without saved cases.
	config, err := LoadConfig(repo)
	if err != nil {
		return outcome, err
	}
	normalize, err := NewOutputNormalizer(config)
	if err != nil {
		return outcome, err
	}
	timeout, err := shadowEffectiveTimeout(opts.Timeout, config)
	if err != nil {
		return outcome, err
	}

	upstream := ""
	var originalArgv []string
	if opts.Upstream != "" {
		upstream, err = shadowUpstreamAddr(opts.Upstream)
		if err != nil {
			return outcome, err
		}
	} else {
		originalArgv, err = savedShadowOriginal(repo)
		if err != nil {
			return outcome, err
		}
	}

	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(opts.Listen)))
	if err != nil {
		return outcome, err
	}
	defer listener.Close()
	if upstream != "" && listener.Addr().String() == upstream {
		return outcome, errors.New("shadow cannot forward to its own listener")
	}

	var original *shadowProcess
	if len(originalArgv) > 0 {
		original, err = startShadowProcess(originalArgv, repo, timeout, "original")
		if err != nil {
			return outcome, err
		}
		defer original.stop()
		upstream = original.addr
	}
	build, err := startShadowProcess(buildArgv, repo, timeout, "build")
	if err != nil {
		return outcome, err
	}
	defer build.stop()

	shadowRoot := filepath.Join(CasesDir(repo), ShadowDir)
	if err := os.MkdirAll(shadowRoot, 0o700); err != nil {
		return outcome, err
	}
	logPath := filepath.Join(shadowRoot, ShadowMismatchesFile)
	outcome.Log = logPath
	inputsPath := ""
	if opts.Keep {
		inputsPath = filepath.Join(shadowRoot, ShadowInputsFile)
		outcome.Inputs = inputsPath
	}
	sampling := opts.PathPrefix != "" || opts.SampleEvery > 0
	every := opts.SampleEvery
	if every == 0 {
		every = 1
	}
	run := &shadowRun{
		opts:        opts,
		timeout:     timeout,
		normalize:   normalize,
		headerRules: loadShadowHeaderRules(repo),
		upstream:    upstream,
		buildAddr:   build.addr,
		sampling:    sampling,
		every:       every,
		progress:    progress,
		outcome:     &outcome,
		log:         logPath,
		inputs:      inputsPath,
	}

	ctx := opts.Context
	if ctx == nil {
		ctx = context.Background()
	}
	finished := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = listener.Close()
		case <-finished:
		}
	}()
	defer close(finished)

	run.emit(ShadowEvent{Listening: listener.Addr().String()})
	for {
		client, acceptErr := listener.Accept()
		if acceptErr != nil {
			if ctx.Err() != nil || errors.Is(acceptErr, net.ErrClosed) {
				break
			}
			return outcome, acceptErr
		}
		_ = client.SetDeadline(time.Now().Add(timeout))
		handleErr := run.handle(client)
		_ = client.Close()
		if handleErr != nil {
			return outcome, handleErr
		}
		if opts.Requests > 0 && outcome.Requests >= opts.Requests {
			break
		}
	}
	outcome.Groups = groupShadowMismatches(outcome.Mismatches)
	return outcome, nil
}
