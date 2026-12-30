package frontdoor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

// ServerOptions configures an HTTP front door served by the current process. The original
// server is started through StartOriginalProcess on a private loopback port and every
// request is forwarded through HTTPProxy.
type ServerOptions struct {
	// FrontDoor is the front door folder. When it has a state file, a lifted front
	// door and a front door with wired units are refused: this server only proxies
	// the original and does not run unit handlers.
	FrontDoor string
	// Command is the original server and its fixed argv. Every "{port}" is
	// replaced by the private loopback port selected for the original.
	Command []string
	// Dir is the original's working directory. Empty uses the current directory.
	Dir    string
	Env    []string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer

	// Listen is the public TCP address. Empty uses "127.0.0.1:0". Only loopback
	// addresses are accepted: the proxy has no authentication or TLS.
	Listen string
	// ReadyRequest, ReadyTimeout, ProbeTimeout and PollInterval configure the
	// original server's readiness probe, as in OriginalProcessOptions.
	ReadyRequest string
	ReadyTimeout time.Duration
	ProbeTimeout time.Duration
	PollInterval time.Duration
	// Drain bounds graceful shutdown of the public HTTP server.
	Drain time.Duration
	// JournalPath and FallbackLogPath add fallback records for proxied requests.
	JournalPath     string
	FallbackLogPath string
	// MaxBodyBytes bounds forwarded request bodies; zero uses MaxHTTPRequestBody.
	MaxBodyBytes int64
	// Routes registers handlers for wired HTTP routes. With an HTTP state, every
	// wired route must have one and a route not wired in the state is refused;
	// unmatched requests and routes whose unit is switched off still go to the
	// original. Empty keeps the fallback-only behavior of front-door serve.
	Routes []HTTPRoute
}

// Server is a running HTTP front door. Close cancels the public server, waits for
// its bounded drain, and stops the original's process group before returning.
type Server struct {
	listener net.Listener
	process  *OriginalProcess
	cancel   context.CancelFunc
	done     chan struct{}

	mu  sync.Mutex
	err error
}

// StartServer binds a loopback listener, starts the original server, and serves an
// HTTPProxy that forwards every request to it. The returned Server must be closed
// with Close. If ctx is cancelled, the listener drains and the original is stopped.
func StartServer(ctx context.Context, opts ServerOptions) (*Server, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.Drain < 0 {
		return nil, errors.New("front door: HTTP drain must not be negative")
	}
	routes := opts.Routes
	liftedOnly := false
	if opts.FrontDoor != "" {
		info, err := os.Stat(opts.FrontDoor)
		if err != nil {
			return nil, fmt.Errorf("front door: reading %s: %w", opts.FrontDoor, err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("front door: %s is not a front door folder", opts.FrontDoor)
		}
		state, hasState, err := loadOptionalState(opts.FrontDoor)
		if err != nil {
			return nil, err
		}
		if hasState {
			if state.Kind == AppLibrary {
				return nil, fmt.Errorf("the front door in %s is a library: serve proxies HTTP servers", opts.FrontDoor)
			}
			if state.Lifted {
				if state.Kind == AppHTTP && len(routes) > 0 {
					// A lifted front door has no original to proxy to. Supplied
					// handlers may still serve its wired routes alone; every
					// wired route needs one and there is no fallback.
					if !stateHasWiredRoutes(state) {
						return nil, fmt.Errorf("the front door in %s has no wired routes: wire a route before supplying its handler", opts.FrontDoor)
					}
					routes, err = bindStateHTTPRoutes(opts.FrontDoor, state, routes)
					if err != nil {
						return nil, err
					}
					liftedOnly = true
				} else {
					return nil, fmt.Errorf("the front door in %s is lifted: it no longer carries an original server to proxy to", opts.FrontDoor)
				}
			}
			if !liftedOnly && state.Kind == AppHTTP && stateHasWiredRoutes(state) {
				if len(routes) == 0 {
					// Keep the legacy serve refusal when no handlers are supplied.
					return nil, fmt.Errorf("the front door in %s has wired units: front-door serve only proxies the original and does not run unit handlers", opts.FrontDoor)
				}
				routes, err = bindStateHTTPRoutes(opts.FrontDoor, state, routes)
				if err != nil {
					return nil, err
				}
			} else if !liftedOnly && len(routes) > 0 {
				if state.Kind != AppHTTP {
					kind := state.Kind
					if kind == "" {
						kind = AppCLI
					}
					return nil, fmt.Errorf("the front door in %s is a %s app: HTTP routes apply only to http front doors", opts.FrontDoor, kind)
				}
				return nil, fmt.Errorf("the front door in %s has no wired routes: wire a route before supplying its handler", opts.FrontDoor)
			} else if !liftedOnly && len(state.Units) > 0 {
				return nil, fmt.Errorf("the front door in %s has wired units: front-door serve only proxies the original and does not run unit handlers", opts.FrontDoor)
			}
		}
	}
	if !liftedOnly && (len(opts.Command) == 0 || opts.Command[0] == "") {
		return nil, errors.New("front door: serve needs an original command")
	}
	if len(routes) > 0 {
		// Compile the registrations before binding a listener or starting the
		// original, so a bad route or nil handler fails without side effects.
		if _, err := NewHTTPMux(routes, http.NotFoundHandler()); err != nil {
			return nil, err
		}
	}

	listen := opts.Listen
	if listen == "" {
		listen = "127.0.0.1:0"
	}
	if err := checkLoopbackListen(listen); err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return nil, fmt.Errorf("front door: listening on %s: %w", listen, err)
	}

	var process *OriginalProcess
	var handler http.Handler
	if liftedOnly {
		mux, err := NewHTTPMux(routes, http.NotFoundHandler())
		if err != nil {
			_ = listener.Close()
			return nil, err
		}
		handler = mux
	} else {
		process, err = StartOriginalProcess(ctx, OriginalProcessOptions{
			Command:      opts.Command,
			Dir:          opts.Dir,
			Env:          opts.Env,
			ReadyRequest: opts.ReadyRequest,
			ReadyTimeout: opts.ReadyTimeout,
			ProbeTimeout: opts.ProbeTimeout,
			PollInterval: opts.PollInterval,
			Stdin:        opts.Stdin,
			Stdout:       opts.Stdout,
			Stderr:       opts.Stderr,
		})
		if err != nil {
			_ = listener.Close()
			return nil, err
		}

		proxy := NewHTTPProxy(process.URL())
		if opts.JournalPath != "" {
			proxy.JournalPath = opts.JournalPath
		}
		if opts.FallbackLogPath != "" {
			proxy.FallbackLogPath = opts.FallbackLogPath
		}
		proxy.MaxBodyBytes = opts.MaxBodyBytes
		handler = proxy
		if len(routes) > 0 {
			mux, err := NewHTTPMux(routes, proxy)
			if err != nil {
				process.Stop()
				_ = listener.Close()
				return nil, err
			}
			handler = mux
		}
	}

	serveCtx, cancel := context.WithCancel(ctx)
	server := &Server{
		listener: listener,
		process:  process,
		cancel:   cancel,
		done:     make(chan struct{}),
	}
	go func() {
		err := ServeHTTP(serveCtx, listener, handler, opts.Drain)
		if process != nil {
			process.Stop()
		}
		server.mu.Lock()
		server.err = err
		server.mu.Unlock()
		close(server.done)
	}()
	return server, nil
}

// checkLoopbackListen refuses wildcard and non-loopback addresses. Host names other
// than localhost are resolved only by the listener, so they are refused here rather
// than risking a public bind through a name that does not say what it resolves to.
func checkLoopbackListen(listen string) error {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return fmt.Errorf("front door: listen address %q: %w", listen, err)
	}
	if host == "localhost" {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("front door: listen address %q is not loopback: serve binds loopback only", listen)
	}
	return nil
}

// Addr is the public address the front door is listening on.
func (s *Server) Addr() string {
	if s == nil || s.listener == nil {
		return ""
	}
	return s.listener.Addr().String()
}

// Wait blocks until the public server has stopped and the original process group has
// been stopped. A normal context-triggered or Close-triggered shutdown returns nil.
func (s *Server) Wait() error {
	if s == nil {
		return nil
	}
	<-s.done
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// Close stops accepting requests, drains open responses for the configured bound,
// and stops the original. It is safe to call more than once and concurrently.
func (s *Server) Close() error {
	if s == nil {
		return nil
	}
	s.cancel()
	return s.Wait()
}
