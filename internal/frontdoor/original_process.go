package frontdoor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	// DefaultOriginalReadyTimeout is how long StartOriginalProcess waits for
	// the original to answer its readiness probe.
	DefaultOriginalReadyTimeout = 60 * time.Second
	// DefaultOriginalProbeTimeout bounds one loopback probe. Each address gets
	// at most this much time, and never more than the readiness budget left.
	DefaultOriginalProbeTimeout = 5 * time.Second
	// DefaultOriginalPollInterval is the pause between failed readiness probes.
	DefaultOriginalPollInterval = 50 * time.Millisecond

	maxOriginalStartAttempts = 3
	maxLoopbackPortAttempts  = 16
	originalProbeReadLimit   = 4 * 1024
)

var (
	// ErrOriginalReadyTimeout reports that a live original never answered its
	// readiness probe within the configured budget.
	ErrOriginalReadyTimeout error = errorString("front door: the original did not become ready")
	// ErrOriginalExited reports that the original process ended before it
	// answered a readiness probe. A start is retried only when that attempt's
	// loopback port was taken by something else, up to three attempts.
	ErrOriginalExited error = errorString("front door: the original exited before becoming ready")
)

var originalLoopbackHosts = [...]string{"127.0.0.1", "::1"}

// OriginalProcessOptions describes the original server StartOriginalProcess
// launches on a free loopback port.
type OriginalProcessOptions struct {
	// Command is the original program and its fixed argv. The first word is
	// the program; every "{port}" is replaced by the selected port. Relative
	// path words that exist below Dir are made absolute, so the original is
	// found regardless of the working directory it changes to.
	Command []string
	// Args are appended unchanged after Command, as the front door received
	// them. Their "{port}" placeholders are not replaced.
	Args []string
	// Dir is the original's working directory and the root used to resolve
	// relative path words in Command. Empty uses the current directory.
	Dir string
	// Env is the original's base environment. Nil inherits the current
	// environment. PORT is always set to the selected port, and the fallback
	// log and journal variables are removed so the original cannot write the
	// front door's own fallback records.
	Env []string
	// ReadyRequest is an optional HTTP readiness request: "GET /health" or an
	// origin-form path, which defaults to GET. A request is ready only for a
	// 2xx response. Empty probes by opening a TCP connection instead.
	ReadyRequest string
	// ReadyTimeout bounds the whole readiness wait. Zero uses
	// DefaultOriginalReadyTimeout.
	ReadyTimeout time.Duration
	// ProbeTimeout bounds one loopback probe. Zero uses
	// DefaultOriginalProbeTimeout.
	ProbeTimeout time.Duration
	// PollInterval is the pause between failed readiness probes. Zero uses
	// DefaultOriginalPollInterval.
	PollInterval time.Duration
	// Stdin is connected to the original. Nil gives it the null device.
	Stdin io.Reader
	// Stdout and Stderr receive the original's output. Nil inherits the
	// process's corresponding standard stream.
	Stdout io.Writer
	Stderr io.Writer
}

// OriginalProcess is an original server listening on a loopback port selected
// by StartOriginalProcess. Its process group owns the original and every
// descendant it starts; Stop terminates that group.
type OriginalProcess struct {
	upstream *url.URL
	port     int
	process  *os.Process
	done     chan struct{}

	mu      sync.RWMutex
	waitErr error

	stopOnce sync.Once
}

// StartOriginalProcess starts an original server on a free port that is unused
// on both loopback addresses, then waits until it answers ReadyRequest (or,
// when no request is set, accepts a TCP connection). The wait, each probe, and
// accidental retries are bounded.
//
// When an attempt's process exits, its port is checked before the process
// group is cleaned up. If something else took the port, the start is retried
// on a fresh port, up to three attempts; otherwise the exit is returned with
// ErrOriginalExited. Context cancellation and a readiness timeout stop the
// attempted process group before returning.
func StartOriginalProcess(ctx context.Context, opts OriginalProcessOptions) (*OriginalProcess, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(opts.Command) == 0 || opts.Command[0] == "" {
		return nil, errors.New("front door: original command is empty")
	}
	method, target, hasReadyRequest, err := parseOriginalReadyRequest(opts.ReadyRequest)
	if err != nil {
		return nil, err
	}
	if opts.ReadyTimeout < 0 {
		return nil, errors.New("front door: original readiness timeout must not be negative")
	}
	if opts.ProbeTimeout < 0 {
		return nil, errors.New("front door: original probe timeout must not be negative")
	}
	if opts.PollInterval < 0 {
		return nil, errors.New("front door: original poll interval must not be negative")
	}
	readyTimeout := opts.ReadyTimeout
	if readyTimeout == 0 {
		readyTimeout = DefaultOriginalReadyTimeout
	}
	probeTimeout := opts.ProbeTimeout
	if probeTimeout == 0 {
		probeTimeout = DefaultOriginalProbeTimeout
	}
	pollInterval := opts.PollInterval
	if pollInterval == 0 {
		pollInterval = DefaultOriginalPollInterval
	}
	root, err := originalWorkingRoot(opts.Dir)
	if err != nil {
		return nil, err
	}

	client := newOriginalReadinessClient()
	defer client.CloseIdleConnections()

	var lastErr error
	for attempt := 1; attempt <= maxOriginalStartAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("front door: stopped before starting the original: %w", err)
		}
		port, err := FreeLoopbackPort()
		if err != nil {
			return nil, fmt.Errorf("front door: %w", err)
		}
		cmd := originalCommand(opts, root, port)
		if err := cmd.Start(); err != nil {
			return nil, fmt.Errorf("front door: starting the original: %w", err)
		}

		process := &OriginalProcess{
			port:    port,
			process: cmd.Process,
			done:    make(chan struct{}),
		}
		go func() {
			waitErr := cmd.Wait()
			process.mu.Lock()
			process.waitErr = waitErr
			process.mu.Unlock()
			close(process.done)
		}()

		deadline := time.Now().Add(readyTimeout)
		err = process.waitUntilReady(ctx, client, deadline, method, target, hasReadyRequest, probeTimeout, pollInterval)
		if err == nil {
			return process, nil
		}

		if ctxErr := ctx.Err(); ctxErr != nil {
			_ = killOriginalProcessGroup(process.process)
			<-process.done
			return nil, fmt.Errorf("front door: stopped before the original listened on port %d: %w", port, ctxErr)
		}
		if errors.Is(err, ErrOriginalExited) {
			// Check the port before killing descendants: a descendant holding
			// the port is exactly what justifies retrying on a fresh port.
			taken := originalPortTaken(port, probeTimeout)
			_ = killOriginalProcessGroup(process.process)
			<-process.done
			waitErr := process.Wait()
			if waitErr == nil {
				waitErr = errors.New("exit status 0")
			}
			lastErr = fmt.Errorf("%w (%v) on port %d", ErrOriginalExited, waitErr, port)
			if taken && attempt < maxOriginalStartAttempts {
				continue
			}
			return nil, lastErr
		}

		_ = killOriginalProcessGroup(process.process)
		<-process.done
		if errors.Is(err, ErrOriginalReadyTimeout) {
			return nil, fmt.Errorf("%w on port %d within %s", ErrOriginalReadyTimeout, port, readyTimeout)
		}
		return nil, err
	}
	return nil, lastErr
}

// BaseURL is the original's loopback HTTP base URL, without a trailing slash.
func (p *OriginalProcess) BaseURL() string {
	if p == nil || p.upstream == nil {
		return ""
	}
	return p.upstream.String()
}

// URL returns a copy of the original's loopback HTTP base URL, suitable for
// NewHTTPProxy.
func (p *OriginalProcess) URL() *url.URL {
	if p == nil || p.upstream == nil {
		return nil
	}
	copied := *p.upstream
	return &copied
}

// Port is the loopback port the original was started on.
func (p *OriginalProcess) Port() int {
	if p == nil {
		return 0
	}
	return p.port
}

// Wait waits for the original process to exit and returns its wait error. It
// does not stop descendants that survived the original.
func (p *OriginalProcess) Wait() error {
	<-p.done
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.waitErr
}

// Stop terminates the original's process group and waits for the original
// itself to be reaped. It is safe to call more than once or concurrently.
func (p *OriginalProcess) Stop() {
	if p == nil || p.process == nil {
		return
	}
	p.stopOnce.Do(func() {
		_ = killOriginalProcessGroup(p.process)
		<-p.done
	})
}

func originalCommand(opts OriginalProcessOptions, root string, port int) *exec.Cmd {
	program := resolveOriginalWord(opts.Command[0], root, port)
	args := make([]string, 0, len(opts.Command)-1+len(opts.Args))
	for _, word := range opts.Command[1:] {
		args = append(args, resolveOriginalWord(word, root, port))
	}
	args = append(args, opts.Args...)

	cmd := exec.Command(program, args...)
	if opts.Dir != "" {
		cmd.Dir = root
	}
	cmd.Env = originalProcessEnvironment(opts.Env, port)
	cmd.Stdin = opts.Stdin
	cmd.Stdout = opts.Stdout
	if cmd.Stdout == nil {
		cmd.Stdout = os.Stdout
	}
	cmd.Stderr = opts.Stderr
	if cmd.Stderr == nil {
		cmd.Stderr = os.Stderr
	}
	configureOriginalProcessGroup(cmd)
	return cmd
}

func originalWorkingRoot(dir string) (string, error) {
	if dir == "" {
		root, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("front door: locating the original's working directory: %w", err)
		}
		return root, nil
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("front door: resolving the original's working directory %q: %w", dir, err)
	}
	return root, nil
}

// resolveOriginalWord mirrors the generated front door's command resolution:
// substitute the port, leave flags alone, and make an existing relative path
// absolute against the original's working root.
func resolveOriginalWord(word, root string, port int) string {
	word = strings.ReplaceAll(word, "{port}", strconv.Itoa(port))
	if word == "" || strings.HasPrefix(word, "-") || filepath.IsAbs(word) {
		return word
	}
	path := filepath.Join(root, word)
	looksLikePath := strings.ContainsAny(word, `/\`)
	if !looksLikePath {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			looksLikePath = true
		}
	}
	if !looksLikePath {
		return word
	}
	if _, err := os.Stat(path); err != nil {
		return word
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return absolute
}

func originalProcessEnvironment(base []string, port int) []string {
	if base == nil {
		base = os.Environ()
	}
	env := make([]string, 0, len(base)+1)
	for _, entry := range base {
		name, _, _ := strings.Cut(entry, "=")
		if strings.EqualFold(name, "PORT") ||
			strings.EqualFold(name, FallbackLogEnv) ||
			strings.EqualFold(name, FallbackJournalEnv) {
			continue
		}
		env = append(env, entry)
	}
	return append(env, "PORT="+strconv.Itoa(port))
}

func newOriginalReadinessClient() *http.Client {
	transport := &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			KeepAlive: 30 * time.Second,
		}).DialContext,
		DisableKeepAlives:  true,
		DisableCompression: true,
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func parseOriginalReadyRequest(raw string) (method, target string, ok bool, err error) {
	if raw == "" {
		return "", "", false, nil
	}
	method, target = http.MethodGet, raw
	if before, after, found := strings.Cut(raw, " "); found {
		method, target = before, after
	}
	if !validHTTPMethod(method) {
		// Upstream treats an unparseable method as GET rather than as a
		// reason to reject an otherwise usable readiness path.
		method = http.MethodGet
	}
	if !strings.HasPrefix(target, "/") {
		return "", "", false, fmt.Errorf("front door: readiness request %q must have an origin-form path", raw)
	}
	if strings.ContainsAny(target, " \t\r\n") {
		return "", "", false, fmt.Errorf("front door: readiness request %q has whitespace in its request target", raw)
	}
	if _, err := url.ParseRequestURI(target); err != nil {
		return "", "", false, fmt.Errorf("front door: readiness request %q is not a valid request target: %w", raw, err)
	}
	return method, target, true, nil
}

func validHTTPMethod(method string) bool {
	if method == "" {
		return false
	}
	for i := 0; i < len(method); i++ {
		c := method[i]
		if ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9') {
			continue
		}
		if strings.ContainsRune("!#$%&'*+-.^_`|~", rune(c)) {
			continue
		}
		return false
	}
	return true
}

func (p *OriginalProcess) waitUntilReady(
	ctx context.Context,
	client *http.Client,
	deadline time.Time,
	method, target string,
	hasReadyRequest bool,
	probeTimeout, pollInterval time.Duration,
) error {
	for {
		readyHost := ""
		for _, host := range originalLoopbackHosts {
			remaining := time.Until(deadline)
			if remaining <= 0 {
				break
			}
			budget := remaining
			if budget > probeTimeout {
				budget = probeTimeout
			}
			probeCtx, cancel := context.WithTimeout(ctx, budget)
			ready := originalAnswers(probeCtx, client, host, p.port, method, target, hasReadyRequest)
			cancel()
			if ready {
				readyHost = host
				break
			}
		}

		if err := ctx.Err(); err != nil {
			return err
		}
		// An exited original owns none of the port's answers. Check this
		// before accepting a ready probe so a foreign listener is never
		// mistaken for the original.
		if p.exited() {
			return ErrOriginalExited
		}
		if readyHost != "" {
			p.upstream = &url.URL{
				Scheme: "http",
				Host:   net.JoinHostPort(readyHost, strconv.Itoa(p.port)),
			}
			return nil
		}
		if !time.Now().Before(deadline) {
			return ErrOriginalReadyTimeout
		}
		if err := waitForOriginalRetry(ctx, p.done, pollInterval); err != nil {
			return err
		}
	}
}

func waitForOriginalRetry(ctx context.Context, done <-chan struct{}, interval time.Duration) error {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
		return ErrOriginalExited
	case <-timer.C:
		return nil
	}
}

func originalAnswers(
	ctx context.Context,
	client *http.Client,
	host string,
	port int,
	method, target string,
	hasReadyRequest bool,
) bool {
	address := net.JoinHostPort(host, strconv.Itoa(port))
	if !hasReadyRequest {
		var dialer net.Dialer
		conn, err := dialer.DialContext(ctx, "tcp", address)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}

	request, err := http.NewRequestWithContext(ctx, method, "http://"+address+target, nil)
	if err != nil {
		return false
	}
	response, err := client.Do(request)
	if err != nil {
		return false
	}
	// Drain only a bounded prefix and close: a large readiness body must not
	// turn startup into an unbounded read.
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, originalProbeReadLimit))
	_ = response.Body.Close()
	return response.StatusCode >= 200 && response.StatusCode < 300
}

func (p *OriginalProcess) exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

func originalPortTaken(port int, probeTimeout time.Duration) bool {
	budget := probeTimeout
	if budget > 250*time.Millisecond {
		budget = 250 * time.Millisecond
	}
	for _, host := range originalLoopbackHosts {
		ctx, cancel := context.WithTimeout(context.Background(), budget)
		var dialer net.Dialer
		conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		cancel()
		if err == nil {
			_ = conn.Close()
			return true
		}
	}
	return false
}

// FreeLoopbackPort returns a port that was free on both 127.0.0.1 and ::1.
// As in the upstream front door, an IPv6 bind error other than "in use" is
// ignored so hosts without IPv6 still get an IPv4 loopback port.
func FreeLoopbackPort() (int, error) {
	var lastErr error
	for attempt := 0; attempt < maxLoopbackPortAttempts; attempt++ {
		ipv4, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return 0, fmt.Errorf("binding IPv4 loopback: %w", err)
		}
		port := ipv4.Addr().(*net.TCPAddr).Port
		ipv6, err := net.Listen("tcp6", net.JoinHostPort("::1", strconv.Itoa(port)))
		if err != nil {
			_ = ipv4.Close()
			if errors.Is(err, syscall.EADDRINUSE) {
				lastErr = err
				continue
			}
			return port, nil
		}
		_ = ipv6.Close()
		_ = ipv4.Close()
		return port, nil
	}
	return 0, fmt.Errorf("no loopback port free on both IPv4 and IPv6 after %d attempts: %w", maxLoopbackPortAttempts, lastErr)
}
