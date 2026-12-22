package frontdoor

import (
	"context"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"
)

func TestServeHTTPDrainsOpenRequest(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseHandler := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseHandler()

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusNoContent)
	})
	served := make(chan error, 1)
	go func() {
		served <- ServeHTTP(ctx, listener, handler, time.Second)
	}()

	type outcome struct {
		response *http.Response
		err      error
	}
	answered := make(chan outcome, 1)
	client := proxyTestClient()
	defer client.CloseIdleConnections()
	go func() {
		response, getErr := client.Get("http://" + listener.Addr().String() + "/open")
		answered <- outcome{response: response, err: getErr}
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("the request did not reach the handler")
	}
	cancel()
	releaseHandler()

	select {
	case got := <-answered:
		if got.err != nil {
			t.Fatalf("open request failed during graceful drain: %v", got.err)
		}
		defer got.response.Body.Close()
		if got.response.StatusCode != http.StatusNoContent {
			t.Fatalf("status = %d, want 204", got.response.StatusCode)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the open request did not finish during the grace period")
	}
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("ServeHTTP: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ServeHTTP did not return after the request drained")
	}
}

func TestServeHTTPBoundsDrain(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseHandler := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseHandler()

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusNoContent)
	})
	served := make(chan error, 1)
	go func() {
		served <- ServeHTTP(ctx, listener, handler, 50*time.Millisecond)
	}()

	type outcome struct {
		response *http.Response
		err      error
	}
	answered := make(chan outcome, 1)
	client := proxyTestClient()
	defer client.CloseIdleConnections()
	go func() {
		response, getErr := client.Get("http://" + listener.Addr().String() + "/stuck")
		answered <- outcome{response: response, err: getErr}
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("the request did not reach the handler")
	}
	cancel()
	started := time.Now()
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("ServeHTTP: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ServeHTTP waited past its drain bound")
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("ServeHTTP returned after %v despite a 50ms drain", elapsed)
	}

	// The handler is still blocked by the test, but the forced close must have
	// released the client's request rather than leaving it hanging.
	releaseHandler()
	select {
	case got := <-answered:
		if got.response != nil {
			got.response.Body.Close()
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the client request stayed open after the drain was forced closed")
	}
}

func TestServeHTTPReturnsOnServeErrorAndNormalShutdown(t *testing.T) {
	if err := ServeHTTP(context.Background(), nil, http.NotFoundHandler(), time.Second); err == nil {
		t.Fatal("a nil listener must be an error")
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() {
		served <- ServeHTTP(context.Background(), listener, http.NotFoundHandler(), time.Second)
	}()
	select {
	case err := <-served:
		if err == nil {
			t.Fatal("serving a closed listener must return its error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ServeHTTP did not return a listener error")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	listener, err = net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served = make(chan error, 1)
	go func() {
		served <- ServeHTTP(ctx, listener, http.NotFoundHandler(), time.Second)
	}()
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("normal shutdown: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ServeHTTP did not stop for an already-cancelled context")
	}
	if _, err := listener.Accept(); err == nil {
		t.Fatal("ServeHTTP left its listener open")
	}
}
