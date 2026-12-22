package frontdoor

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type upstreamObservation struct {
	method string
	target string
	host   string
	header http.Header
	body   string
}

func proxyTestClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{Proxy: nil},
		Timeout:   5 * time.Second,
	}
}

func TestHTTPProxyForwardsAndFiltersHopHeaders(t *testing.T) {
	observed := make(chan upstreamObservation, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		observed <- upstreamObservation{
			method: r.Method,
			target: r.RequestURI,
			host:   r.Host,
			header: r.Header.Clone(),
			body:   string(body),
		}
		w.Header().Set("X-Upstream", "yes")
		w.Header().Add("Set-Cookie", "a=1")
		w.Header().Add("Set-Cookie", "b=2")
		w.Header().Set("Connection", "X-Upstream-Hop")
		w.Header().Set("X-Upstream-Hop", "drop")
		w.Header().Set("Keep-Alive", "timeout=5")
		w.Header().Set("Proxy-Authenticate", "Basic")
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, "original answer")
	}))
	defer upstream.Close()

	upstreamURL, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(t.TempDir(), "fallback.jsonl")
	fallbackLog := filepath.Join(t.TempDir(), "fallbacks.log")
	t.Setenv(FallbackJournalEnv, journal)
	t.Setenv(FallbackLogEnv, fallbackLog)

	proxy := NewHTTPProxy(upstreamURL)
	if proxy.JournalPath != journal || proxy.FallbackLogPath != fallbackLog {
		t.Fatalf("proxy paths = %q, %q; want %q, %q", proxy.JournalPath, proxy.FallbackLogPath, journal, fallbackLog)
	}
	front := httptest.NewServer(proxy)
	defer front.Close()

	client := proxyTestClient()
	defer client.CloseIdleConnections()
	target := "/api/a%20b?q=%2F&x=1"
	request, err := http.NewRequest(http.MethodPost, front.URL+target, strings.NewReader("payload"))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("X-Keep", "yes")
	request.Header.Set("Connection", "X-Request-Hop")
	request.Header.Set("X-Request-Hop", "drop")
	request.Header.Set("Keep-Alive", "timeout=5")
	request.Header.Set("Proxy-Authorization", "Basic secret")
	request.Header.Set("TE", "trailers")
	request.Header.Set("Trailer", "X-Trailer")
	request.Header.Set("Upgrade", "websocket")
	request.Header.Set("Content-Type", "text/plain")

	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusCreated || string(body) != "original answer" {
		t.Fatalf("response = %d %q, want 201 original answer", response.StatusCode, body)
	}
	if got := response.Header.Get("X-Upstream"); got != "yes" {
		t.Fatalf("X-Upstream = %q", got)
	}
	if cookies := response.Header.Values("Set-Cookie"); len(cookies) != 2 || cookies[0] != "a=1" || cookies[1] != "b=2" {
		t.Fatalf("Set-Cookie = %q", cookies)
	}
	if contentType := response.Header.Get("Content-Type"); contentType != "text/plain" {
		t.Fatalf("Content-Type = %q", contentType)
	}
	for _, name := range []string{"Connection", "Keep-Alive", "Proxy-Authenticate", "X-Upstream-Hop"} {
		if values := response.Header.Values(name); len(values) != 0 {
			t.Fatalf("response kept hop-by-hop header %s: %q", name, values)
		}
	}

	var got upstreamObservation
	select {
	case got = <-observed:
	case <-time.After(2 * time.Second):
		t.Fatal("the original server did not receive the request")
	}
	if got.method != http.MethodPost || got.target != target || got.body != "payload" {
		t.Fatalf("original received method=%q target=%q body=%q", got.method, got.target, got.body)
	}
	if got.host != upstreamURL.Host {
		t.Fatalf("original received Host %q, want %q", got.host, upstreamURL.Host)
	}
	if got.header.Get("X-Keep") != "yes" || got.header.Get("Content-Type") != "text/plain" {
		t.Fatalf("original lost end-to-end headers: %v", got.header)
	}
	for _, name := range []string{
		"Connection", "Keep-Alive", "Proxy-Authorization", "Te", "Trailer",
		"Transfer-Encoding", "Upgrade", "X-Request-Hop",
	} {
		if values := got.header.Values(name); len(values) != 0 {
			t.Fatalf("original received hop-by-hop header %s: %q", name, values)
		}
	}

	journalData, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	if want := HTTPJournalLine("POST", target, []byte("payload"), http.StatusCreated) + "\n"; string(journalData) != want {
		t.Fatalf("journal = %q, want %q", journalData, want)
	}
	logData, err := os.ReadFile(fallbackLog)
	if err != nil {
		t.Fatal(err)
	}
	if want := "POST " + target + "\n"; string(logData) != want {
		t.Fatalf("fallback log = %q, want %q", logData, want)
	}
}

func TestHTTPProxyKeepsUpstreamPathPrefixAndDoesNotFollowRedirects(t *testing.T) {
	requests := make(chan string, 4)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.RequestURI
		switch r.RequestURI {
		case "/base/from?x=1":
			w.Header().Set("Location", "/next")
			w.WriteHeader(http.StatusFound)
		case "/base/next":
			_, _ = io.WriteString(w, "followed")
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	upstreamURL, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	upstreamURL.Path = "/base/"
	proxy := &HTTPProxy{Upstream: upstreamURL}
	front := httptest.NewServer(proxy)
	defer front.Close()

	client := proxyTestClient()
	defer client.CloseIdleConnections()
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	response, err := client.Get(front.URL + "/from?x=1")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusFound || response.Header.Get("Location") != "/next" || len(body) != 0 {
		t.Fatalf("redirect response = %d Location=%q body=%q", response.StatusCode, response.Header.Get("Location"), body)
	}
	select {
	case got := <-requests:
		if got != "/base/from?x=1" {
			t.Fatalf("original received %q, want /base/from?x=1", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("original did not receive the request")
	}
	if len(requests) != 0 {
		t.Fatal("the proxy followed the original's redirect")
	}
}

func TestHTTPProxyJournalsStatusBeforeStreamingFinishes(t *testing.T) {
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseUpstream := func() { releaseOnce.Do(func() { close(release) }) }

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "first")
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		<-release
		_, _ = io.WriteString(w, "last")
	}))
	defer upstream.Close()

	upstreamURL, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(t.TempDir(), "fallback.jsonl")
	t.Setenv(FallbackJournalEnv, journal)
	proxy := NewHTTPProxy(upstreamURL)
	front := httptest.NewServer(proxy)
	defer front.Close()
	defer releaseUpstream()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := proxyTestClient()
	defer client.CloseIdleConnections()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, front.URL+"/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()

	first := make([]byte, len("first"))
	if _, err := io.ReadFull(response.Body, first); err != nil {
		t.Fatal(err)
	}
	if string(first) != "first" {
		t.Fatalf("first streamed bytes = %q", first)
	}
	data, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	if want := HTTPJournalLine("GET", "/stream", nil, http.StatusOK) + "\n"; string(data) != want {
		t.Fatalf("journal while streaming = %q, want %q", data, want)
	}

	// The response is still open. Canceling it and releasing the original must
	// not remove or change the status line already written.
	cancel()
	releaseUpstream()
}

func TestHTTPProxyRecordsUpstreamFailureWithoutStatus(t *testing.T) {
	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	upstreamURL, err := url.Parse(closed.URL)
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()

	journal := filepath.Join(t.TempDir(), "fallback.jsonl")
	t.Setenv(FallbackJournalEnv, journal)
	proxy := NewHTTPProxy(upstreamURL)
	front := httptest.NewServer(proxy)
	defer front.Close()

	client := proxyTestClient()
	defer client.CloseIdleConnections()
	target := "/missing?x=1"
	response, err := client.Get(front.URL + target)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", response.StatusCode)
	}
	if !strings.HasPrefix(string(body), "front door: the original did not answer: ") {
		t.Fatalf("502 body = %q", body)
	}
	data, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	if want := HTTPJournalLine("GET", target, nil, 0) + "\n"; string(data) != want {
		t.Fatalf("journal = %q, want %q", data, want)
	}
}

func TestHTTPProxyBoundsRequestBody(t *testing.T) {
	t.Run("over limit is 413 and never forwarded", func(t *testing.T) {
		var hits atomic.Int32
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer upstream.Close()
		upstreamURL, err := url.Parse(upstream.URL)
		if err != nil {
			t.Fatal(err)
		}
		journal := filepath.Join(t.TempDir(), "fallback.jsonl")
		fallbackLog := filepath.Join(t.TempDir(), "fallbacks.log")
		t.Setenv(FallbackJournalEnv, journal)
		t.Setenv(FallbackLogEnv, fallbackLog)
		proxy := NewHTTPProxy(upstreamURL)
		proxy.MaxBodyBytes = 4
		front := httptest.NewServer(proxy)
		defer front.Close()

		client := proxyTestClient()
		defer client.CloseIdleConnections()
		response, err := client.Post(front.URL+"/big", "text/plain", strings.NewReader("12345"))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", response.StatusCode)
		}
		if got, want := string(body), "front door: request body too large or unreadable"; got != want {
			t.Fatalf("body = %q, want %q", got, want)
		}
		if hits.Load() != 0 {
			t.Fatalf("original was called %d times for an oversized body", hits.Load())
		}
		if _, err := os.Stat(journal); !os.IsNotExist(err) {
			t.Fatalf("oversized request was journaled: %v", err)
		}
		logData, err := os.ReadFile(fallbackLog)
		if err != nil {
			t.Fatal(err)
		}
		if want := "POST /big\n"; string(logData) != want {
			t.Fatalf("fallback log = %q, want %q", logData, want)
		}
	})

	t.Run("at limit is forwarded", func(t *testing.T) {
		var hits atomic.Int32
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			body, _ := io.ReadAll(r.Body)
			_, _ = w.Write(body)
		}))
		defer upstream.Close()
		upstreamURL, err := url.Parse(upstream.URL)
		if err != nil {
			t.Fatal(err)
		}
		journal := filepath.Join(t.TempDir(), "fallback.jsonl")
		t.Setenv(FallbackJournalEnv, journal)
		proxy := NewHTTPProxy(upstreamURL)
		proxy.MaxBodyBytes = 4
		front := httptest.NewServer(proxy)
		defer front.Close()

		client := proxyTestClient()
		defer client.CloseIdleConnections()
		response, err := client.Post(front.URL+"/exact", "text/plain", strings.NewReader("1234"))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != http.StatusOK || string(body) != "1234" || hits.Load() != 1 {
			t.Fatalf("response = %d %q hits=%d", response.StatusCode, body, hits.Load())
		}
		data, err := os.ReadFile(journal)
		if err != nil {
			t.Fatal(err)
		}
		if want := HTTPJournalLine("POST", "/exact", []byte("1234"), http.StatusOK) + "\n"; string(data) != want {
			t.Fatalf("journal = %q, want %q", data, want)
		}
	})

	t.Run("unreadable body is 413", func(t *testing.T) {
		var hits atomic.Int32
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer upstream.Close()
		upstreamURL, err := url.Parse(upstream.URL)
		if err != nil {
			t.Fatal(err)
		}
		proxy := NewHTTPProxy(upstreamURL)
		request := httptest.NewRequest(http.MethodPost, "http://front/broken", io.NopCloser(errorReader{}))
		recorder := httptest.NewRecorder()
		proxy.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", recorder.Code)
		}
		if got, want := recorder.Body.String(), "front door: request body too large or unreadable"; got != want {
			t.Fatalf("body = %q, want %q", got, want)
		}
		if hits.Load() != 0 {
			t.Fatalf("original was called %d times for an unreadable body", hits.Load())
		}
	})
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) {
	return 0, io.ErrUnexpectedEOF
}
