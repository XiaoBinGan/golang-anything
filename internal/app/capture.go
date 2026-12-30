package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/XiaoBinGan/golang-anything/internal/httpflow"
)

// HTTPDir is where saved HTTP capture fixtures live below Dir.
const HTTPDir = "http"

// CaptureOptions is one HTTP capture session. It forwards each request once to Upstream and
// records bounded metadata about the exchange.
type CaptureOptions struct {
	// Upstream is a numeric loopback address with a nonzero port, e.g. "127.0.0.1:3000".
	Upstream string
	// Out is a new capture directory. An existing path is rejected.
	Out string
	// Listen is the IPv4 loopback port. Zero picks an ephemeral port.
	Listen int
	// Requests stops after this many well-formed requests. Zero means until Context ends.
	Requests int
	// Timeout bounds each read phase and the upstream exchange. Zero means 30 seconds.
	Timeout time.Duration
	// SaveCases writes plaintext replay fixtures for exchanges that pass the skip rules.
	SaveCases bool
	// Traps generates bounded boundary probes from the saved requests after the
	// live exchanges finish and records their answers as additional fixtures.
	// It only applies when SaveCases is set.
	Traps bool
	// Context can stop the listener. A cancelled context returns the partial outcome.
	Context context.Context
}

// CaptureExchange is one trace row. Only fixed categories and counts are recorded; URLs,
// header values and payloads never enter the trace.
type CaptureExchange struct {
	Index         int    `json:"index"`
	Method        string `json:"method"`
	Status        *int   `json:"status"`
	RequestBytes  int    `json:"request_bytes"`
	ResponseBytes *int   `json:"response_bytes"`
	ElapsedMS     int64  `json:"elapsed_ms"`
	Result        string `json:"result"`
	Case          string `json:"case,omitempty"`
}

// CaptureOutcome summarizes a capture session.
type CaptureOutcome struct {
	Requests       int `json:"requests"`
	Responses      int `json:"responses"`
	Saved          int `json:"saved"`
	Skipped        int `json:"skipped"`
	UpstreamErrors int `json:"upstream_errors"`
	// Traps is how many generated boundary probes were saved as fixtures.
	Traps int `json:"traps,omitempty"`
	// TrapsDropped is how many generated probes were beyond the trap bound or
	// duplicates of an earlier request.
	TrapsDropped int `json:"traps_dropped,omitempty"`
	// TrapErrors is how many generated probes the upstream failed to answer.
	TrapErrors int    `json:"trap_errors,omitempty"`
	Trace      string `json:"trace"`
}

// CaptureEvent reports progress: either the bound listener address or a completed exchange.
// The pointer in Recorded is owned by the capture and must be treated as read-only.
type CaptureEvent struct {
	Listening string
	Recorded  *CaptureExchange
}

func captureMethodCategory(method string) string {
	switch method {
	case "GET", "POST", "PUT", "DELETE", "PATCH", "HEAD", "OPTIONS":
		return method
	default:
		return "OTHER"
	}
}

func hexValue(b byte) (byte, bool) {
	switch {
	case '0' <= b && b <= '9':
		return b - '0', true
	case 'a' <= b && b <= 'f':
		return b - 'a' + 10, true
	case 'A' <= b && b <= 'F':
		return b - 'A' + 10, true
	}
	return 0, false
}

// decodeForSensitive percent-decodes valid escapes and leaves malformed ones literal. This
// catches encoded credential markers without depending on the whole string being valid escapes.
func decodeForSensitive(text string) string {
	out := make([]byte, 0, len(text))
	for i := 0; i < len(text); {
		if text[i] == '%' && i+2 < len(text) {
			hi, okHi := hexValue(text[i+1])
			lo, okLo := hexValue(text[i+2])
			if okHi && okLo {
				out = append(out, hi<<4|lo)
				i += 3
				continue
			}
		}
		out = append(out, text[i])
		i++
	}
	return strings.ToLower(strings.ToValidUTF8(string(out), "\uFFFD"))
}

// sensitiveText guards opt-in plaintext capture against the common credential markers.
func sensitiveText(text string) bool {
	text = decodeForSensitive(text)
	for _, part := range []string{
		"authorization",
		"x-auth",
		"auth-token",
		"token",
		"bearer ",
		"secret",
		"api-key",
		"api_key",
		"apikey",
		"access_key",
		"access-key",
		"password",
		"passwd",
		"session",
		"cookie",
		"csrf",
		"signature",
		"private_key",
	} {
		if strings.Contains(text, part) {
			return true
		}
	}
	return false
}

func hasWildcardText(text string) bool {
	if strings.Contains(text, "[..]") {
		return true
	}
	for _, line := range strings.Split(text, "\n") {
		if line == "..." {
			return true
		}
	}
	return false
}

func hasHeader(headers []httpHeader, name string) bool {
	for _, h := range headers {
		if strings.EqualFold(h.Name, name) {
			return true
		}
	}
	return false
}

// captureSkippedRequestHeader reports request fields that never enter a saved
// fixture: Host is replaced on replay, and framing/connection fields are
// regenerated or dropped. Upstream removes these before its skip checks.
func captureSkippedRequestHeader(name string) bool {
	switch strings.ToLower(name) {
	case "host", "connection", "keep-alive", "content-length", "transfer-encoding", "expect":
		return true
	}
	return false
}

// captureSkipReason applies the deliberately conservative opt-in plaintext filters. These are a
// guard for synthetic fixtures, not a proof that a saved byte is free of personal data.
func captureSkipReason(req *wireRequest, resp *wireResponse) string {
	if captureMethodCategory(req.Method) == "OTHER" {
		return "unsupported_method"
	}
	for _, h := range req.Headers {
		// The saved fixture drops Host before the skip checks, as upstream does:
		// replay sets its own Host, so a hostname that happens to contain a
		// credential marker is not a reason to withhold the case. Connection and
		// framing fields are not fixture content either; Connection-nominated
		// fields still reach this check, as upstream keeps them in removed_headers.
		if captureSkippedRequestHeader(h.Name) {
			continue
		}
		if strings.EqualFold(h.Name, "content-encoding") || strings.EqualFold(h.Name, "upgrade") {
			return "opaque_payload"
		}
	}
	for _, h := range resp.Headers {
		if strings.EqualFold(h.Name, "content-encoding") || strings.EqualFold(h.Name, "upgrade") {
			return "opaque_payload"
		}
	}
	if !utf8.Valid(req.Body) || !utf8.Valid(resp.Body) {
		return "opaque_payload"
	}
	for _, h := range req.Headers {
		if captureSkippedRequestHeader(h.Name) {
			continue
		}
		if sensitiveText(h.Name) || sensitiveText(h.Value) {
			return "sensitive"
		}
	}
	for _, h := range resp.Headers {
		if sensitiveText(h.Name) || sensitiveText(h.Value) {
			return "sensitive"
		}
	}
	if sensitiveText(req.Target) || sensitiveText(string(req.Body)) || sensitiveText(string(resp.Body)) {
		return "sensitive"
	}
	for _, h := range resp.Headers {
		if hasWildcardText(h.Value) {
			return "ambiguous_header"
		}
	}
	return ""
}

func combineHeaders(headers []httpHeader, skip func(lower string) bool) []httpHeader {
	type entry struct {
		name  string
		value string
	}
	index := map[string]int{}
	var out []httpHeader
	for _, h := range headers {
		lower := strings.ToLower(h.Name)
		if skip != nil && skip(lower) {
			continue
		}
		separator := ", "
		if lower == "cookie" {
			separator = "; "
		}
		if i, ok := index[lower]; ok {
			out[i].Value += separator + h.Value
		} else {
			index[lower] = len(out)
			out = append(out, httpHeader{Name: h.Name, Value: h.Value})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

func capturedRequestHeaders(req *wireRequest) []httpHeader {
	return combineHeaders(req.Headers, func(lower string) bool {
		switch lower {
		case "host", "connection", "keep-alive", "content-length", "transfer-encoding", "expect":
			return true
		}
		return req.nominated[lower]
	})
}

var captureNeverComparedHeaders = map[string]bool{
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

func capturedResponseHeaders(resp *wireResponse) []httpHeader {
	out := combineHeaders(resp.Headers, func(lower string) bool {
		return captureNeverComparedHeaders[lower]
	})
	for i := range out {
		lower := strings.ToLower(out[i].Name)
		if lower == "etag" || lower == "last-modified" {
			out[i].Value = "[..]"
		}
	}
	return out
}

// tomlQuote writes a TOML basic string. Control characters are escaped so a saved fixture stays
// one valid document even for tabs or NUL bytes in a body.
func tomlQuote(text string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range text {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func captureFixtureTOML(req *wireRequest, resp *wireResponse) string {
	var b strings.Builder
	b.WriteString("[request]\n")
	fmt.Fprintf(&b, "method = %s\n", tomlQuote(req.Method))
	fmt.Fprintf(&b, "path = %s\n", tomlQuote(req.Target))
	if req.HasBody {
		fmt.Fprintf(&b, "body = %s\n", tomlQuote(string(req.Body)))
	}
	if headers := capturedRequestHeaders(req); len(headers) > 0 {
		b.WriteString("\n[request.headers]\n")
		for _, h := range headers {
			fmt.Fprintf(&b, "%s = %s\n", tomlQuote(h.Name), tomlQuote(h.Value))
		}
	}
	b.WriteString("\n[response]\n")
	fmt.Fprintf(&b, "status = %d\n", resp.Code)
	if hasWildcardText(string(resp.Body)) {
		b.WriteString("binary = true\n")
	}
	b.WriteString("optional_headers = []\n")
	if headers := capturedResponseHeaders(resp); len(headers) > 0 {
		b.WriteString("\n[response.headers]\n")
		for _, h := range headers {
			fmt.Fprintf(&b, "%s = %s\n", tomlQuote(strings.ToLower(h.Name)), tomlQuote(h.Value))
		}
	}
	return b.String()
}

type captureCases struct {
	dir          string
	httpDir      string
	pending      string
	config       Config
	records      []*captureRecord
	captureNames map[string]bool
}

func captureConfigTimeoutSecs(timeout time.Duration) uint64 {
	if timeout <= 0 {
		return DefaultTimeoutSecs
	}
	seconds := uint64(timeout / time.Second)
	if timeout%time.Second != 0 {
		seconds++
	}
	return seconds
}

func newCaptureCases(out string, timeout time.Duration) (*captureCases, error) {
	dir := CasesDir(out)
	httpDir := filepath.Join(dir, HTTPDir)
	pending := filepath.Join(dir, ".pending")
	if err := os.MkdirAll(httpDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Mkdir(pending, 0o700); err != nil {
		return nil, err
	}
	config := NewConfig("capture")
	config.HTTP = json.RawMessage(`{}`)
	config.TimeoutSecs = captureConfigTimeoutSecs(timeout)
	return &captureCases{
		dir: dir, httpDir: httpDir, pending: pending, config: config,
		captureNames: map[string]bool{},
	}, nil
}

// writeConfig publishes the manifest through a sibling pending file, so replay never
// observes a partially written config. The caller updates the in-memory record first.
func (c *captureCases) writeConfig() error {
	data, err := json.Marshal(c.config)
	if err != nil {
		return err
	}
	pending := filepath.Join(c.dir, "config.pending")
	if err := writeNewCaptureFile(pending, data); err != nil {
		return err
	}
	if err := os.Rename(pending, filepath.Join(c.dir, ConfigFile)); err != nil {
		_ = os.Remove(pending)
		return err
	}
	return nil
}

func writeNewCaptureFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// save publishes a body file before its fixture. A failed publish removes any partial case, so a
// later inspect or replay never mistakes an interrupted save for a complete case. The request is
// first matched against values captured by earlier responses: a consumed value turns both
// fixtures into a flow step, using the same formatter replay reads.
func (c *captureCases) save(index int, req *wireRequest, resp *wireResponse) (string, error) {
	return c.saveRecord(index, req, resp, true)
}

// saveWithoutFlow records a generated trap. A probe is not live traffic, so its
// path never becomes a flow binding for the cases around it.
func (c *captureCases) saveWithoutFlow(index int, req *wireRequest, resp *wireResponse) (string, error) {
	return c.saveRecord(index, req, resp, false)
}

func (c *captureCases) saveRecord(index int, req *wireRequest, resp *wireResponse, inferFlow bool) (string, error) {
	name := fmt.Sprintf("capture-%010d", index)
	record := newCaptureRecord(req, resp)
	record.name = name
	if inferFlow {
		if err := c.inferCaptureFlow(record); err != nil {
			return "", err
		}
	}
	return c.publishRecord(record)
}

// saveWithFlow records an explicitly supplied flow without trying to infer a
// second one from earlier responses. Recording --http inputs use it so their
// ResponseRefs survive unchanged.
func (c *captureCases) saveWithFlow(index int, req *wireRequest, resp *wireResponse, flow *httpflow.Flow, expectedBody []byte) (string, error) {
	name := fmt.Sprintf("capture-%010d", index)
	record := newCaptureRecord(req, resp)
	record.name = name
	if flow != nil {
		record.flow = flow
		if expectedBody != nil {
			record.body = append([]byte(nil), expectedBody...)
		}
	}
	return c.publishRecord(record)
}

func (c *captureCases) publishRecord(record *captureRecord) (string, error) {
	name := record.name
	doc, err := formatHTTPReplayFixture(record.fixture())
	if err != nil {
		return "", fmt.Errorf("format capture %s: %w", name, err)
	}
	stagedTOML := filepath.Join(c.pending, name+".toml")
	stagedBody := filepath.Join(c.pending, name+".body")
	finalTOML := filepath.Join(c.httpDir, name+".toml")
	finalBody := filepath.Join(c.httpDir, name+".body")
	cleanupStaged := true
	defer func() {
		if cleanupStaged {
			_ = os.Remove(stagedTOML)
			_ = os.Remove(stagedBody)
		}
	}()
	if err := writeNewCaptureFile(stagedTOML, []byte(doc)); err != nil {
		return "", err
	}
	if err := writeNewCaptureFile(stagedBody, record.body); err != nil {
		return "", err
	}
	if err := os.Rename(stagedBody, finalBody); err != nil {
		return "", err
	}
	if err := os.Rename(stagedTOML, finalTOML); err != nil {
		_ = os.Remove(finalBody)
		return "", err
	}
	cleanupStaged = false
	c.config.Recorded = append(c.config.Recorded, name)
	if err := c.writeConfig(); err != nil {
		c.config.Recorded = c.config.Recorded[:len(c.config.Recorded)-1]
		return "", err
	}
	c.addRecord(record)
	return name, nil
}

type captureRun struct {
	opts     CaptureOptions
	upstream string
	timeout  time.Duration
	trace    *os.File
	progress func(CaptureEvent)
	cases    *captureCases
	saved    []wireRequest
}

func (r *captureRun) emit(event CaptureEvent) {
	if r.progress != nil {
		r.progress(event)
	}
}

func (r *captureRun) forward(client net.Conn, index int) (*CaptureExchange, bool, error) {
	_ = client.SetReadDeadline(time.Now().Add(r.timeout))
	_ = client.SetWriteDeadline(time.Now().Add(r.timeout))
	limited := &httpLimitReader{r: client, remaining: httpCaptureLimit}
	br := bufio.NewReaderSize(limited, 32*1024)
	req, err := readWireRequest(br, client)
	if err != nil {
		_ = client.SetWriteDeadline(time.Now().Add(r.timeout))
		writeHTTPErrorResponse(client, err)
		return nil, false, nil
	}

	started := time.Now()
	row := &CaptureExchange{
		Index:        index,
		Method:       captureMethodCategory(req.Method),
		RequestBytes: len(req.Body),
		Result:       "upstream_error",
	}
	resp, raw, exchangeErr := exchangeUpstreamRaw(r.upstream, req, r.timeout)
	row.ElapsedMS = time.Since(started).Milliseconds()
	if exchangeErr != nil {
		_ = client.SetWriteDeadline(time.Now().Add(r.timeout))
		_, _ = io.WriteString(client, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return row, true, nil
	}

	status := resp.Code
	responseBytes := len(resp.Body)
	row.Status = &status
	row.ResponseBytes = &responseBytes
	_ = client.SetWriteDeadline(time.Now().Add(r.timeout))
	// Relay the upstream bytes exactly as received, including chunked framing,
	// like upstream capture. Re-encoding would change what the client observes.
	_, _ = client.Write(raw)

	if !r.opts.SaveCases {
		row.Result = "metadata"
		return row, true, nil
	}
	if reason := captureSkipReason(req, resp); reason != "" {
		row.Result = reason
		return row, true, nil
	}
	name, err := r.cases.save(index, req, resp)
	if err != nil {
		return nil, false, err
	}
	r.saved = append(r.saved, cloneWireRequest(*req))
	row.Case = name
	row.Result = "saved"
	return row, true, nil
}

// recordTraps sends the generated boundary probes to the upstream once the live
// exchanges are over and records the answers as plain fixtures. Probe failures
// are counted; they never change the answer the client already received.
func (r *captureRun) recordTraps(startIndex int) (saved, dropped, failed int, err error) {
	if r.cases == nil || len(r.saved) == 0 {
		return 0, 0, 0, nil
	}
	probes, dropped := httpTraps(r.saved)
	index := startIndex
	for i := range probes {
		probe := probes[i]
		resp, exchangeErr := exchangeUpstream(r.upstream, &probe, r.timeout)
		if exchangeErr != nil {
			failed++
			continue
		}
		if reason := captureSkipReason(&probe, resp); reason != "" {
			continue
		}
		if _, saveErr := r.cases.saveWithoutFlow(index, &probe, resp); saveErr != nil {
			return saved, dropped, failed, saveErr
		}
		index++
		saved++
	}
	return saved, dropped, failed, nil
}

// Capture runs a one-server HTTP/1.x recorder that forwards each request exactly once. It never
// replays against the upstream to test stability. A nil progress callback is accepted.
func Capture(opts CaptureOptions, progress func(CaptureEvent)) (CaptureOutcome, error) {
	if opts.Out == "" {
		return CaptureOutcome{}, errors.New("no --out: give a new capture directory")
	}
	if opts.Listen < 0 || opts.Listen > 65535 {
		return CaptureOutcome{}, errors.New("--listen must be a port between 0 and 65535")
	}
	if opts.Requests < 0 {
		return CaptureOutcome{}, errors.New("--requests must not be negative")
	}
	if opts.Timeout < 0 {
		return CaptureOutcome{}, errors.New("--timeout must not be negative")
	}
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	upstream, err := netip.ParseAddrPort(opts.Upstream)
	if err != nil || !upstream.Addr().IsLoopback() || upstream.Port() == 0 {
		return CaptureOutcome{}, errors.New("--upstream must be a loopback address with a nonzero port, e.g. 127.0.0.1:3000")
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(opts.Listen)))
	if err != nil {
		return CaptureOutcome{}, err
	}
	defer listener.Close()
	bound := listener.Addr().(*net.TCPAddr)
	own := netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, 1}), uint16(bound.Port))
	if own == upstream {
		return CaptureOutcome{}, errors.New("capture cannot forward to its own listener")
	}

	if err := os.Mkdir(opts.Out, 0o700); err != nil {
		return CaptureOutcome{}, fmt.Errorf("create a new capture directory at %s (choose an unused --out path): %w", opts.Out, err)
	}
	if err := os.WriteFile(filepath.Join(opts.Out, ".gitignore"), []byte("*\n"), 0o644); err != nil {
		return CaptureOutcome{}, err
	}
	tracePath := filepath.Join(opts.Out, "trace.jsonl")
	trace, err := os.OpenFile(tracePath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return CaptureOutcome{}, err
	}
	defer trace.Close()
	outcome := CaptureOutcome{Trace: tracePath}
	run := &captureRun{
		opts:     opts,
		upstream: upstream.String(),
		timeout:  timeout,
		trace:    trace,
		progress: progress,
	}
	if opts.SaveCases {
		cases, err := newCaptureCases(opts.Out, timeout)
		if err != nil {
			return outcome, err
		}
		run.cases = cases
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

	run.emit(CaptureEvent{Listening: listener.Addr().String()})
	for {
		client, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				break
			}
			return outcome, err
		}
		row, counted, err := run.forward(client, outcome.Requests+1)
		_ = client.Close()
		if err != nil {
			return outcome, err
		}
		if !counted {
			continue
		}
		line, err := json.Marshal(row)
		if err != nil {
			return outcome, err
		}
		if _, err := trace.Write(append(line, '\n')); err != nil {
			return outcome, err
		}
		outcome.Requests++
		if row.Status != nil {
			outcome.Responses++
		} else {
			outcome.UpstreamErrors++
		}
		if row.Result == "saved" {
			outcome.Saved++
		} else if opts.SaveCases && row.Status != nil {
			outcome.Skipped++
		}
		run.emit(CaptureEvent{Recorded: row})
		if opts.Requests > 0 && outcome.Requests >= opts.Requests {
			break
		}
	}
	if run.cases != nil {
		if opts.Traps && ctx.Err() == nil {
			saved, dropped, failed, err := run.recordTraps(outcome.Requests + 1)
			if err != nil {
				return outcome, err
			}
			outcome.Traps = saved
			outcome.TrapsDropped = dropped
			outcome.TrapErrors = failed
		}
		if err := run.cases.validateCaptureFlows(); err != nil {
			return outcome, err
		}
	}
	return outcome, nil
}
