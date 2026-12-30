package frontdoor

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// MaxHTTPRequestBody is the largest request body forwarded by an HTTPProxy.
	// A larger body is answered with 413 and never reaches the original server.
	MaxHTTPRequestBody int64 = 64 * 1024 * 1024
	// HTTPProxyConnectTimeout bounds connecting to the original server.
	HTTPProxyConnectTimeout = 10 * time.Second
	// HTTPProxyReadTimeout bounds waiting for the original server's response
	// headers. The response body remains streamed without a total deadline.
	HTTPProxyReadTimeout = 60 * time.Second
)

// errorString keeps these errors static values; the front door package gains no init task.
type errorString string

func (e errorString) Error() string { return string(e) }

var errHTTPBodyTooLarge error = errorString("front door: request body too large")

// HTTPProxy forwards every request to an original HTTP server and streams its
// response back. It is the serving core of the HTTP front door: the original is
// the fallback for requests no wired unit answers.
type HTTPProxy struct {
	// Upstream is the absolute http(s) base URL of the original server.
	Upstream *url.URL
	// Client sends requests to Upstream. Nil uses a client that ignores proxy
	// environment variables, never follows redirects and streams responses.
	Client *http.Client
	// JournalPath enables the bounded JSON fallback journal when non-empty.
	JournalPath string
	// FallbackLogPath enables the one-line-per-request text log when non-empty.
	FallbackLogPath string
	// MaxBodyBytes bounds a forwarded request body. Zero uses
	// MaxHTTPRequestBody; a negative value leaves the body unbounded.
	MaxBodyBytes int64
}

// NewHTTPProxy builds a proxy for upstream using the journal and fallback-log
// paths named by FallbackJournalEnv and FallbackLogEnv, when set.
func NewHTTPProxy(upstream *url.URL) *HTTPProxy {
	return &HTTPProxy{
		Upstream:        upstream,
		Client:          defaultHTTPProxyClient(),
		JournalPath:     os.Getenv(FallbackJournalEnv),
		FallbackLogPath: os.Getenv(FallbackLogEnv),
	}
}

var fallbackHTTPProxyClientOnce sync.Once
var fallbackHTTPProxyClientValue *http.Client

// fallbackHTTPProxyClient serves literals constructed with a nil Client. It is
// shared so those requests reuse connections rather than building a transport
// (and leaking its idle pool) for every call.
func fallbackHTTPProxyClient() *http.Client {
	fallbackHTTPProxyClientOnce.Do(func() { fallbackHTTPProxyClientValue = defaultHTTPProxyClient() })
	return fallbackHTTPProxyClientValue
}

func defaultHTTPProxyClient() *http.Client {
	transport := &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   HTTPProxyConnectTimeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
		ResponseHeaderTimeout: HTTPProxyReadTimeout,
		// Do not add Accept-Encoding: gzip or transparently decompress the
		// original's response; its headers and bytes pass through unchanged.
		DisableCompression: true,
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// ServeHTTP forwards one request to the original server. Connection-nominated
// and standard hop-by-hop headers are removed in both directions. The response
// is streamed after its status has been journaled, so a body that breaks off
// later still reaches the client under the original's status.
func (p *HTTPProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	target := "/"
	if r.URL != nil {
		if requestTarget := r.URL.RequestURI(); requestTarget != "" {
			target = requestTarget
		}
	}
	p.logFallback(r.Method, target)

	body, err := readProxyRequestBody(r.Body, p.MaxBodyBytes)
	if err != nil {
		writeProxyText(w, http.StatusRequestEntityTooLarge, "front door: request body too large or unreadable")
		return
	}

	destination, err := upstreamRequestURL(p.Upstream, target)
	if err != nil {
		p.record(r.Method, target, body, 0)
		writeProxyFailure(w, err)
		return
	}
	request, err := http.NewRequestWithContext(r.Context(), r.Method, destination.String(), bytes.NewReader(body))
	if err != nil {
		p.record(r.Method, target, body, 0)
		writeProxyFailure(w, err)
		return
	}
	request.Header = sanitizedHeaders(r.Header, true)
	request.Host = ""

	client := p.Client
	if client == nil {
		client = fallbackHTTPProxyClient()
	}
	answer, err := client.Do(request)
	if err != nil {
		p.record(r.Method, target, body, 0)
		writeProxyFailure(w, err)
		return
	}
	defer answer.Body.Close()

	for name, values := range sanitizedHeaders(answer.Header, false) {
		w.Header()[name] = append([]string(nil), values...)
	}
	// Journal before handing the response body to the client: the line records
	// the status the original announced, even if streaming breaks off later.
	p.record(r.Method, target, body, answer.StatusCode)
	w.WriteHeader(answer.StatusCode)
	streamProxyResponse(w, answer.Body)
}

func (p *HTTPProxy) record(method, target string, body []byte, status int) {
	if p.JournalPath == "" {
		return
	}
	RecordHTTPFallback(p.JournalPath, method, target, body, status)
}

func (p *HTTPProxy) logFallback(method, target string) {
	if p.FallbackLogPath == "" {
		return
	}
	file, err := os.OpenFile(p.FallbackLogPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer file.Close()
	_, _ = file.WriteString(method + " " + target + "\n")
}

func readProxyRequestBody(body io.Reader, limit int64) ([]byte, error) {
	if body == nil {
		return nil, nil
	}
	if limit == 0 {
		limit = MaxHTTPRequestBody
	}
	if limit < 0 || limit == math.MaxInt64 {
		return io.ReadAll(body)
	}
	data, err := io.ReadAll(&io.LimitedReader{R: body, N: limit + 1})
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errHTTPBodyTooLarge
	}
	return data, nil
}

// upstreamRequestURL appends an origin-form request target to the original's
// base URL. The base's path prefix is kept; its query and fragment are ignored.
func upstreamRequestURL(upstream *url.URL, target string) (*url.URL, error) {
	if upstream == nil {
		return nil, errors.New("no upstream server URL")
	}
	if (upstream.Scheme != "http" && upstream.Scheme != "https") || upstream.Host == "" {
		return nil, fmt.Errorf("upstream server URL %q is not an absolute http(s) URL", upstream.String())
	}
	if upstream.Opaque != "" {
		return nil, fmt.Errorf("upstream server URL %q has no hierarchical path", upstream.String())
	}
	if !strings.HasPrefix(target, "/") {
		return nil, fmt.Errorf("request target %q is not an origin-form path", target)
	}
	base := *upstream
	prefix := strings.TrimRight(base.EscapedPath(), "/")
	base.Path = ""
	base.RawPath = ""
	base.RawQuery = ""
	base.ForceQuery = false
	base.Fragment = ""
	base.RawFragment = ""
	base.Opaque = ""

	destination, err := url.Parse(strings.TrimRight(base.String(), "/") + prefix + target)
	if err != nil {
		return nil, err
	}
	if destination.Scheme != upstream.Scheme || destination.Host != upstream.Host {
		return nil, fmt.Errorf("request target %q would change the upstream host", target)
	}
	return destination, nil
}

// streamProxyResponse sends headers before waiting for the first body chunk and
// flushes each chunk as it arrives, so an original that streams (SSE, long
// downloads) is not held in a response buffer until its handler finishes.
func streamProxyResponse(w http.ResponseWriter, body io.Reader) {
	controller := http.NewResponseController(w)
	_ = controller.Flush()
	_, _ = io.Copy(flushWriter{w: w, controller: controller}, body)
}

type flushWriter struct {
	w          io.Writer
	controller *http.ResponseController
}

func (f flushWriter) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	if err == nil {
		_ = f.controller.Flush()
	}
	return n, err
}

func writeProxyFailure(w http.ResponseWriter, err error) {
	writeProxyText(w, http.StatusBadGateway, "front door: the original did not answer: "+err.Error())
}

func writeProxyText(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(text)))
	w.WriteHeader(status)
	_, _ = io.WriteString(w, text)
}

// sanitizedHeaders copies headers without hop-by-hop fields or fields nominated
// by Connection. Requests also drop Host and Content-Length, which net/http
// derives from the destination URL and the buffered body.
func sanitizedHeaders(source http.Header, request bool) http.Header {
	nominated := connectionNominatedHeaders(source)
	out := make(http.Header, len(source))
	for name, values := range source {
		lower := strings.ToLower(name)
		if isHopByHopHeader(lower) || nominated[lower] {
			continue
		}
		if request && (lower == "host" || lower == "content-length") {
			continue
		}
		out[name] = append([]string(nil), values...)
	}
	return out
}

func connectionNominatedHeaders(headers http.Header) map[string]bool {
	nominated := map[string]bool{}
	for name, values := range headers {
		if !strings.EqualFold(name, "Connection") {
			continue
		}
		for _, value := range values {
			for _, field := range strings.Split(value, ",") {
				if field = strings.ToLower(strings.TrimSpace(field)); field != "" {
					nominated[field] = true
				}
			}
		}
	}
	return nominated
}

func isHopByHopHeader(lower string) bool {
	switch lower {
	case "connection",
		"keep-alive",
		"proxy-connection",
		"proxy-authenticate",
		"proxy-authorization",
		"te",
		"trailer",
		"transfer-encoding",
		"upgrade":
		return true
	}
	return false
}
