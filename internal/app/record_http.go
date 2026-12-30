package app

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/effects"
	"github.com/XiaoBinGan/golang-anything/internal/harness"
	"github.com/XiaoBinGan/golang-anything/internal/httpflow"
)

type httpRecordInput struct {
	Name       string            `json:"name"`
	Method     string            `json:"method"`
	Path       string            `json:"path"`
	Headers    map[string]string `json:"headers"`
	Body       *string           `json:"body"`
	BodyBase64 *string           `json:"body_base64"`
	BodyFile   *string           `json:"body_file"`
	Flow       *httpflow.Flow    `json:"flow"`
}

type httpRecordPlan struct {
	req  wireRequest
	flow *httpflow.Flow
	trap bool
}

type httpRecordAnswer struct {
	resp       *wireResponse
	expected   []byte
	effects    []byte
	hasEffects bool
	err        error
}

// recordHTTPMode records a server through the same request/response and
// capture machinery as Capture: docs inputs come from --inputs, generated traps
// come from httpTraps, and captureCases infers response flows. Every server
// start gets a private port, a fresh copy of its files, readiness probing and
// its own effect sinks.
func recordHTTPMode(repo string, config *Config, opts Options, effectConfig *effects.EffectsConfig, httpConfig *HTTPConfig, flags *HTTPRecordFlags) (Outcome, error) {
	if flags == nil {
		flags = &HTTPRecordFlags{}
	}
	if config == nil {
		fresh := NewConfig(filepath.Base(repo))
		config = &fresh
	}
	if opts.Command != "" {
		config.Run = append([]string{opts.Command}, opts.Args...)
	}
	if len(config.Run) == 0 {
		return Outcome{}, errors.New("no command: pass --command, the program to record")
	}
	if opts.Timeout > 0 {
		config.TimeoutSecs = captureConfigTimeoutSecs(opts.Timeout)
	}
	if opts.Stderr != "" {
		if _, err := ParseErrorText(opts.Stderr); err != nil {
			return Outcome{}, fmt.Errorf("stderr: %w", err)
		}
	}
	if opts.ErrorBodies != "" {
		if _, err := ParseErrorText(opts.ErrorBodies); err != nil {
			return Outcome{}, fmt.Errorf("error_bodies: %w", err)
		}
	}
	if opts.Effects != nil {
		if err := config.SetEffectSettings(effectConfig); err != nil {
			return Outcome{}, err
		}
	}
	if _, err := setHTTPConfig(config, httpConfig); err != nil {
		return Outcome{}, err
	}

	timeout := config.Timeout(opts.Timeout)
	normalizer, err := NewOutputNormalizer(config)
	if err != nil {
		return Outcome{}, err
	}
	dir := CasesDir(repo)
	httpDir := filepath.Join(dir, HTTPDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Outcome{}, err
	}
	oldRecorded := append([]string{}, config.Recorded...)
	config.Recorded = nil
	// Everything is written below a private staging directory. A failed start,
	// a failed db dump or a leaked environment secret leaves the previous
	// recording and its fresh snapshot byte for byte in place.
	stageDir, err := os.MkdirTemp(dir, ".record-*")
	if err != nil {
		return Outcome{}, err
	}
	defer os.RemoveAll(stageDir)
	stageHTTP := filepath.Join(stageDir, HTTPDir)
	pending := filepath.Join(stageDir, ".pending")
	if err := os.MkdirAll(stageHTTP, 0o700); err != nil {
		return Outcome{}, err
	}
	if err := os.MkdirAll(pending, 0o700); err != nil {
		return Outcome{}, err
	}
	cases := &captureCases{
		dir: stageDir, httpDir: stageHTTP, pending: pending, config: *config,
		captureNames: map[string]bool{},
	}

	filesStage := filepath.Join(stageHTTP, "files")
	filesRoot := ""
	if len(httpConfig.Fresh) > 0 {
		if err := snapshotHTTPFresh(repo, httpConfig.Fresh, filesStage); err != nil {
			return Outcome{}, err
		}
		filesRoot = filesStage
	}

	plans, err := planHTTPRecord(repo, opts.Inputs, flags.NoTraps)
	if err != nil {
		return Outcome{}, err
	}
	if len(plans) == 0 {
		return Outcome{}, errors.New("no HTTP cases to record")
	}

	var sandbox *appSandbox
	if opts.Sandbox {
		sandbox = &appSandbox{Repo: repo, Loopback: true}
	}
	first, err := runHTTPRecordPass(repo, config, httpConfig, effectConfig, plans, filesRoot, timeout, sandbox)
	if err != nil {
		return Outcome{}, err
	}
	second, err := runHTTPRecordPass(repo, config, httpConfig, effectConfig, plans, filesRoot, timeout, sandbox)
	if err != nil {
		return Outcome{}, err
	}
	if err := refuseHTTPRecordSecrets(plans, first, second); err != nil {
		return Outcome{}, err
	}

	out := Outcome{Dir: httpDir}
	nextIndex := 1
	trapsSaved, trapsDropped := 0, 0
	for i, plan := range plans {
		a, b := first[i], second[i]
		if a.err != nil || b.err != nil {
			out.Notes = append(out.Notes, fmt.Sprintf("HTTP case %d: timed out or did not answer; not recorded", i+1))
			continue
		}
		for _, answer := range []httpRecordAnswer{a, b} {
			if answer.hasEffects {
				if failure, failed := effects.DumpFailure(answer.effects); failed {
					return Outcome{}, fmt.Errorf("HTTP case %d: --db-dump failed while recording (%s): fix the command, since a failed dump would be recorded as the database state to match", i+1,
						strings.TrimSuffix(strings.TrimPrefix(failure, "(db dump failed: "), ")"))
				}
			}
		}
		if !httpRecordAnswersEqual(a, b, normalizer) {
			out.Notes = append(out.Notes, fmt.Sprintf("HTTP case %d differed between the two starts; not recorded", i+1))
			continue
		}
		name := fmt.Sprintf("capture-%010d", nextIndex)
		var savedName string
		switch {
		case plan.flow != nil:
			savedName, err = cases.saveWithFlow(nextIndex, &plan.req, a.resp, plan.flow, a.expected)
		case plan.trap:
			savedName, err = cases.saveWithoutFlow(nextIndex, &plan.req, a.resp)
		default:
			savedName, err = cases.save(nextIndex, &plan.req, a.resp)
		}
		if err != nil {
			return out, err
		}
		if savedName != name {
			return out, fmt.Errorf("internal HTTP recording name %q, want %q", savedName, name)
		}
		effectsPath := filepath.Join(stageHTTP, name+".effects")
		if a.hasEffects {
			if err := os.WriteFile(effectsPath, a.effects, 0o644); err != nil {
				return out, err
			}
		} else if err := os.Remove(effectsPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return out, err
		}
		if plan.trap {
			trapsSaved++
		}
		nextIndex++
	}
	if err := cases.validateCaptureFlows(); err != nil {
		return out, err
	}

	recorded := append([]string{}, cases.config.Recorded...)
	kept := map[string]bool{}
	for _, name := range recorded {
		kept[name] = true
	}
	if err := os.MkdirAll(httpDir, 0o755); err != nil {
		return out, err
	}
	for _, name := range recorded {
		for _, suffix := range []string{".body", ".toml", ".effects"} {
			source := filepath.Join(stageHTTP, name+suffix)
			if _, err := os.Stat(source); err != nil {
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				return out, err
			}
			destination := filepath.Join(httpDir, name+suffix)
			if err := os.Remove(destination); err != nil && !errors.Is(err, os.ErrNotExist) {
				return out, err
			}
			if err := os.Rename(source, destination); err != nil {
				return out, err
			}
		}
	}
	for _, name := range oldRecorded {
		if kept[name] {
			continue
		}
		for _, suffix := range []string{".toml", ".body", ".effects"} {
			if err := os.Remove(filepath.Join(httpDir, filepath.Base(name)+suffix)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return out, err
			}
		}
	}

	// Publish the fresh snapshot only after the recording succeeded, so a
	// failed start keeps the previous snapshot replay depends on.
	filesDir := filepath.Join(httpDir, "files")
	if err := os.RemoveAll(filesDir); err != nil {
		return out, err
	}
	if filesRoot != "" {
		if err := os.Rename(filesStage, filesDir); err != nil {
			return out, err
		}
	}
	caseConfig := cases.config
	caseConfig.Run = append([]string{}, config.Run...)
	caseConfig.HTTP = config.HTTP
	caseConfig.Recorded = recorded
	errorText, err := applyRecordErrorText(&caseConfig, opts.Stderr, opts.ErrorBodies, true)
	if err != nil {
		return out, err
	}
	if err := caseConfig.Save(dir); err != nil {
		return out, err
	}
	out.Cases = len(recorded)
	out.Passed = len(recorded)
	out.ErrorText = errorText
	out.Notes = append(out.Notes, fmt.Sprintf("HTTP: %d saved, %d trap fixture(s), %d trap(s) dropped", len(recorded), trapsSaved, trapsDropped))
	return out, nil
}

// refuseHTTPRecordSecrets keeps values of secret-looking environment
// variables out of committable fixtures. Only variable names are reported.
func refuseHTTPRecordSecrets(plans []httpRecordPlan, passes ...[]httpRecordAnswer) error {
	var corpus strings.Builder
	for _, plan := range plans {
		corpus.WriteString(plan.req.Target)
		corpus.WriteByte(0)
		corpus.Write(plan.req.Body)
		for _, header := range plan.req.Headers {
			corpus.WriteString(header.Name)
			corpus.WriteByte(':')
			corpus.WriteString(header.Value)
			corpus.WriteByte(0)
		}
	}
	for _, pass := range passes {
		for _, answer := range pass {
			if answer.resp == nil {
				continue
			}
			corpus.Write(answer.resp.Body)
			corpus.WriteByte(0)
			for _, header := range answer.resp.Headers {
				corpus.WriteString(header.Value)
				corpus.WriteByte(0)
			}
			corpus.Write(answer.effects)
			corpus.WriteByte(0)
		}
	}
	for _, found := range harness.RecordedSecrets(corpus.String(), harness.UnicodeEnv()) {
		return fmt.Errorf("the HTTP recording would hold the value of environment variable %s; record with env -u %s or change the inputs; nothing was written", found.Name, found.Name)
	}
	return nil
}

// planHTTPRecord reads HTTP inputs, adds the root fallback when there are no
// inputs, and generates bounded traps. Inputs keep their order and duplicates;
// generated traps are plain fixtures so they never become flow producers.
func planHTTPRecord(repo, inputs string, noTraps bool) ([]httpRecordPlan, error) {
	var plans []httpRecordPlan
	var bases []wireRequest
	seenExamples := map[string]bool{}
	for _, req := range scanHTTPRecordExamples(repo) {
		key := httpRecordRequestKey(req)
		if seenExamples[key] {
			continue
		}
		seenExamples[key] = true
		plans = append(plans, httpRecordPlan{req: req})
		bases = append(bases, cloneWireRequest(req))
	}
	if inputs != "" {
		read, err := readHTTPRecordInputs(inputs, repo)
		if err != nil {
			return nil, err
		}
		for i := range read {
			req := read[i].req
			plans = append(plans, httpRecordPlan{req: req, flow: read[i].flow})
			if read[i].flow == nil {
				bases = append(bases, cloneWireRequest(req))
			}
		}
	}
	if len(plans) == 0 {
		root := wireRequest{Method: "GET", Target: "/", Version: "HTTP/1.1"}
		plans = append(plans, httpRecordPlan{req: root})
		bases = append(bases, cloneWireRequest(root))
	}
	if !noTraps {
		traps, _ := httpTraps(bases)
		for i := range traps {
			plans = append(plans, httpRecordPlan{req: traps[i], trap: true})
		}
	}
	return plans, nil
}

type httpRecordInputRequest struct {
	req  wireRequest
	flow *httpflow.Flow
}

func readHTTPRecordInputs(path, repo string) ([]httpRecordInputRequest, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	inputDir := filepath.Dir(path)
	var out []httpRecordInputRequest
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var input httpRecordInput
		if err := json.Unmarshal([]byte(line), &input); err != nil {
			return nil, fmt.Errorf("%s:%d: expected {\"method\", \"path\", \"headers\": {...}, \"body\"|\"body_base64\"|\"body_file\"}: %w", path, lineNo, err)
		}
		if input.Method == "" {
			input.Method = "GET"
		}
		if !isHTTPToken(input.Method) || !validHTTPRecordTarget(input.Method, input.Path) {
			return nil, fmt.Errorf("%s:%d: `path` must start with / or be * for OPTIONS", path, lineNo)
		}
		forms := 0
		if input.Body != nil {
			forms++
		}
		if input.BodyBase64 != nil {
			forms++
		}
		if input.BodyFile != nil {
			forms++
		}
		if forms > 1 {
			return nil, fmt.Errorf("%s:%d: specify at most one of `body`, `body_base64`, or `body_file`", path, lineNo)
		}
		req := wireRequest{Method: input.Method, Target: input.Path, Version: "HTTP/1.1"}
		var body []byte
		if input.Body != nil {
			body = []byte(*input.Body)
			req.HasBody = true
		} else if input.BodyBase64 != nil {
			body, err = decodeHTTPReplayBase64Strict(*input.BodyBase64)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: invalid `body_base64`: %w", path, lineNo, err)
			}
			req.HasBody = true
		} else if input.BodyFile != nil {
			body, err = readHTTPRecordBodyFile(*input.BodyFile, inputDir, repo)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: reading `body_file` `%s`: %w", path, lineNo, *input.BodyFile, err)
			}
			req.HasBody = true
		}
		req.Body = body
		for name, value := range input.Headers {
			if !isHTTPToken(name) || strings.ContainsAny(value, "\r\n") {
				return nil, fmt.Errorf("%s:%d: invalid HTTP header %q", path, lineNo, name)
			}
			req.Headers = append(req.Headers, httpHeader{Name: name, Value: value})
		}
		out = append(out, httpRecordInputRequest{req: req, flow: input.Flow})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func validHTTPRecordTarget(method, target string) bool {
	if method == "OPTIONS" && target == "*" {
		return true
	}
	return lastHTTPPathValid(target)
}

func readHTTPRecordBodyFile(name, inputDir, repo string) ([]byte, error) {
	if filepath.IsAbs(name) {
		return os.ReadFile(name)
	}
	for _, root := range []string{inputDir, repo} {
		path := filepath.Join(root, name)
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return os.ReadFile(path)
		}
	}
	return os.ReadFile(filepath.Join(repo, name))
}

func httpRecordAnswersEqual(a, b httpRecordAnswer, normalizer *OutputNormalizer) bool {
	if a.err != nil || b.err != nil {
		return false
	}
	if a.resp.Code != b.resp.Code {
		return false
	}
	if normalizer.Apply(string(a.resp.Body)) != normalizer.Apply(string(b.resp.Body)) {
		return false
	}
	if !httpRecordHeadersEqual(a.resp, b.resp, normalizer) {
		return false
	}
	wa, wb := "", ""
	if a.hasEffects {
		wa = string(a.effects)
	}
	if b.hasEffects {
		wb = string(b.effects)
	}
	return normalizer.Apply(wa) == normalizer.Apply(wb)
}

func httpRecordHeadersEqual(a, b *wireResponse, normalizer *OutputNormalizer) bool {
	left := map[string]string{}
	right := map[string]string{}
	for _, h := range capturedResponseHeaders(a) {
		key := strings.ToLower(h.Name)
		value := normalizer.Apply(h.Value)
		if old, ok := left[key]; ok {
			left[key] = old + ", " + value
		} else {
			left[key] = value
		}
	}
	for _, h := range capturedResponseHeaders(b) {
		key := strings.ToLower(h.Name)
		value := normalizer.Apply(h.Value)
		if old, ok := right[key]; ok {
			right[key] = old + ", " + value
		} else {
			right[key] = value
		}
	}
	if len(left) != len(right) {
		return false
	}
	for key, value := range left {
		if right[key] != value {
			return false
		}
	}
	return true
}

func runHTTPRecordPass(repo string, config *Config, httpConfig *HTTPConfig, effectConfig *effects.EffectsConfig, plans []httpRecordPlan, filesRoot string, timeout time.Duration, sandbox *appSandbox) ([]httpRecordAnswer, error) {
	server, err := startHTTPRecordServer(repo, config.Run, httpConfig, effectConfig, filesRoot, sandbox)
	if err != nil {
		return nil, err
	}
	defer server.stop()

	answers := make([]httpRecordAnswer, len(plans))
	bindings := httpflow.NewBindings()
	for i, plan := range plans {
		req := cloneWireRequest(plan.req)
		var expected []byte
		if plan.flow != nil {
			resolved, resolveErr := bindings.RequestPath(req.Target)
			if resolveErr != nil {
				return nil, fmt.Errorf("flow case %d: %w", i+1, resolveErr)
			}
			req.Target = resolved
		}
		resp, exchangeErr := exchangeUpstream(server.addr, &req, timeout)
		if exchangeErr != nil {
			answers[i] = httpRecordAnswer{err: exchangeErr}
			continue
		}
		if plan.flow != nil {
			rewritten, bindErr := bindings.Response(*plan.flow, resp.Code, resp.Body)
			if bindErr != nil {
				return nil, fmt.Errorf("flow case %d: %w", i+1, bindErr)
			}
			expected = rewritten
		}
		answer := httpRecordAnswer{resp: resp, expected: expected}
		if server.sinks != nil {
			answer.effects = server.sinks.Take(server.cwd, repo)
			answer.hasEffects = true
		}
		if httpConfig.PaceMS != nil && *httpConfig.PaceMS > 0 {
			time.Sleep(time.Duration(*httpConfig.PaceMS) * time.Millisecond)
		}
		answers[i] = answer
	}
	return answers, nil
}

type httpRecordServer struct {
	proc  *httpReplayProcess
	addr  string
	port  int
	cwd   string
	dir   string
	sinks *effects.Sinks
	repo  string
}

func (s *httpRecordServer) stop() {
	if s == nil {
		return
	}
	if s.proc != nil {
		s.proc.stop()
	}
	if s.sinks != nil {
		s.sinks.Close()
	}
	if s.dir != "" {
		_ = os.RemoveAll(s.dir)
	}
}

type httpRecordPortInUse struct{ port int }

func (e httpRecordPortInUse) Error() string {
	return fmt.Sprintf("port %d is already in use", e.port)
}

func startHTTPRecordServer(repo string, run []string, config *HTTPConfig, effectConfig *effects.EffectsConfig, filesRoot string, sandbox *appSandbox) (*httpRecordServer, error) {
	if len(run) == 0 {
		return nil, errors.New("the HTTP recording has no run command")
	}
	ready := time.Duration(config.ReadyTimeout()) * time.Second
	for attempt := 0; attempt < 5; attempt++ {
		port := 0
		if config.Port != nil {
			port = int(*config.Port)
			if err := checkHTTPRecordPortFree(port); err != nil {
				return nil, err
			}
		} else {
			var err error
			port, err = freeHTTPReplayPort()
			if err != nil {
				return nil, err
			}
		}
		server, err := startHTTPRecordServerAt(repo, run, config, effectConfig, filesRoot, port, ready, sandbox)
		if err != nil {
			if _, busy := err.(httpRecordPortInUse); busy && config.Port == nil && attempt < 4 {
				continue
			}
			return nil, err
		}
		return server, nil
	}
	return nil, errors.New("could not allocate a free HTTP port")
}

func checkHTTPRecordPortFree(port int) error {
	if port <= 0 || port > 65535 {
		return fmt.Errorf("port %d is not a valid loopback port", port)
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return httpRecordPortInUse{port: port}
	}
	_ = listener.Close()
	if listener6, err6 := net.Listen("tcp6", net.JoinHostPort("::1", strconv.Itoa(port))); err6 == nil {
		_ = listener6.Close()
	}
	return nil
}

func startHTTPRecordServerAt(repo string, run []string, config *HTTPConfig, effectConfig *effects.EffectsConfig, filesRoot string, port int, ready time.Duration, sandbox *appSandbox) (*httpRecordServer, error) {
	if err := checkHTTPRecordPortFree(port); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "golang-anything-http-record-*")
	if err != nil {
		return nil, err
	}
	server := &httpRecordServer{repo: repo, port: port, dir: dir, cwd: repo}
	ok := false
	defer func() {
		if !ok {
			server.stop()
		}
	}()
	if filesRoot != "" {
		cwd := filepath.Join(dir, "cwd")
		if err := copyHTTPRecordTree(filesRoot, cwd, 0); err != nil {
			return nil, err
		}
		server.cwd = cwd
	}
	if effectConfig != nil {
		sinks, err := effects.Start(effectConfig)
		if err != nil {
			return nil, err
		}
		server.sinks = sinks
		if err := sinks.Reset(server.cwd, repo); err != nil {
			return nil, err
		}
	}

	args := append(append([]string{}, run...), config.Args...)
	for i := range args {
		args[i] = substituteHTTPReplayPort(args[i], port)
	}
	// Only the command's own words are repository paths. Server arguments
	// such as `--config data/app.json` must stay relative to the fresh cwd.
	for i := 0; i < len(run) && i < len(args); i++ {
		if path, changed := resolveHTTPRecordWord(repo, args[i]); changed {
			args[i] = path
		}
	}
	env := os.Environ()
	for _, name := range []string{"PORT", "GOLANG_ANYTHING_FALLBACK_LOG", "GOLANG_ANYTHING_FALLBACK_JOURNAL"} {
		env = removeEnvEntry(env, name)
	}
	env = append(env, "PORT="+strconv.Itoa(port),
		"GOLANG_ANYTHING_FALLBACK_LOG="+filepath.Join(dir, "fallback.log"))
	if server.sinks != nil {
		for _, pair := range server.sinks.Env() {
			env = append(env, pair.Name+"="+pair.Value)
		}
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = server.cwd
	cmd.Env = env
	if sandbox != nil {
		// The server's own folder is its scratch space and is removed with it.
		wrapped := &appSandbox{Repo: repo, Loopback: true, Scratch: dir}
		cleanup, wrapErr := wrapped.wrap(cmd)
		if wrapErr != nil {
			return nil, wrapErr
		}
		defer cleanup()
	}
	proc, err := startHTTPReplayProcess(cmd)
	if err != nil {
		return nil, fmt.Errorf("start `%s`: %w", strings.Join(run, " "), err)
	}
	server.proc = proc
	deadline := time.Now().Add(ready)
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	for {
		select {
		case <-proc.done:
			return nil, fmt.Errorf("`%s` exited before listening on port %d%s", strings.Join(run, " "), port, proc.outputSuffix())
		default:
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, fmt.Errorf("`%s` did not listen on port %d within %s%s", strings.Join(run, " "), port, ready, proc.outputSuffix())
		}
		conn, dialErr := net.DialTimeout("tcp4", addr, minDuration(remaining, 200*time.Millisecond))
		if dialErr == nil {
			_ = conn.Close()
			break
		}
		time.Sleep(minDuration(remaining, 50*time.Millisecond))
	}
	server.addr = addr
	if config.ReadyRequest != nil {
		if err := waitHTTPRecordReady(server.addr, *config.ReadyRequest, deadline, proc); err != nil {
			return nil, err
		}
		// A readiness probe can hit the effect sinks; it belongs to no case.
		if server.sinks != nil {
			_ = server.sinks.Take(server.cwd, repo)
		}
	}
	ok = true
	return server, nil
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

func removeEnvEntry(env []string, name string) []string {
	prefix := name + "="
	out := env[:0]
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func resolveHTTPRecordWord(repo, word string) (string, bool) {
	if word == "" || filepath.IsAbs(word) || !strings.ContainsAny(word, `/\`) {
		return word, false
	}
	if _, err := os.Stat(filepath.Join(repo, word)); err != nil {
		return word, false
	}
	absolute, err := filepath.Abs(filepath.Join(repo, word))
	if err != nil {
		return word, false
	}
	return absolute, true
}

func waitHTTPRecordReady(addr, request string, deadline time.Time, proc *httpReplayProcess) error {
	method, path := "GET", request
	if before, after, found := strings.Cut(request, " "); found {
		method, path = before, after
	}
	last := "no answer"
	for {
		select {
		case <-proc.done:
			return fmt.Errorf("`%s` exited before answering %s%s", request, last, proc.outputSuffix())
		default:
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return fmt.Errorf("`%s` did not answer 2xx within the wait (%s)", request, last)
		}
		timeout := minDuration(remaining, 5*time.Second)
		req := wireRequest{Method: method, Target: path, Version: "HTTP/1.1"}
		resp, err := exchangeUpstream(addr, &req, timeout)
		if err == nil {
			if resp.Code < 300 {
				return nil
			}
			last = fmt.Sprintf("status %d", resp.Code)
		} else if !strings.HasPrefix(last, "status ") {
			last = err.Error()
		}
		time.Sleep(minDuration(time.Until(deadline), 50*time.Millisecond))
	}
}

func snapshotHTTPFresh(repo string, fresh []string, dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	for _, path := range fresh {
		rel := filepath.Clean(filepath.FromSlash(path))
		if rel == "." || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("--fresh `%s`: give a path inside the repository, relative to it", path)
		}
		from := filepath.Join(repo, rel)
		if _, err := os.Stat(from); err != nil {
			return fmt.Errorf("--fresh `%s`: no such file or folder", path)
		}
		to := filepath.Join(dir, rel)
		if strings.HasSuffix(path, "/") {
			if info, err := os.Stat(from); err == nil && info.IsDir() {
				to = dir
			}
		}
		if err := copyHTTPRecordTree(from, to, 0); err != nil {
			return err
		}
	}
	return nil
}

func copyHTTPRecordTree(from, to string, depth int) error {
	if depth > 64 {
		return fmt.Errorf("directory nesting too deep while copying %s", from)
	}
	info, err := os.Lstat(from)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	if info.IsDir() {
		if err := os.MkdirAll(to, 0o755); err != nil {
			return err
		}
		entries, err := os.ReadDir(from)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := copyHTTPRecordTree(filepath.Join(from, entry.Name()), filepath.Join(to, entry.Name()), depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
