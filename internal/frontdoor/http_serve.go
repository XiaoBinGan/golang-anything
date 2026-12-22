package frontdoor

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"
)

// DefaultHTTPDrain is how long an HTTP front door lets open responses finish
// after shutdown starts, before it closes the listener and stops the original.
const DefaultHTTPDrain = 10 * time.Second

// ServeHTTP serves handler on listener until ctx is done. Shutdown then waits
// up to drain for open requests to finish; when that deadline passes the
// remaining connections are closed. A normal shutdown returns nil. The listener
// is always closed before ServeHTTP returns.
func ServeHTTP(ctx context.Context, listener net.Listener, handler http.Handler, drain time.Duration) error {
	if listener == nil {
		return errors.New("front door HTTP listener is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if drain < 0 {
		drain = 0
	}

	server := &http.Server{Handler: handler}
	served := make(chan error, 1)
	go func() {
		served <- server.Serve(listener)
	}()

	select {
	case err := <-served:
		return normalizedServeError(err)
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), drain)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		// The drain is bounded. Close is what enforces that bound for a
		// response that is still streaming when the deadline arrives.
		_ = server.Close()
	}
	return normalizedServeError(<-served)
}

func normalizedServeError(err error) error {
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
