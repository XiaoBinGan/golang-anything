package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// HTTPConfig is the recorded server configuration under the `http` key of
// golang-anything.json. It is intentionally separate from Config.HTTP, which
// remains raw for callers that already inspect or preserve the manifest.
type HTTPConfig struct {
	// Port fixes the port every server start listens on. Nil allocates a free
	// loopback port for every start through PORT and {port}.
	Port *uint16 `json:"port,omitempty"`
	// Args are appended to the original command and to every replayed build.
	Args []string `json:"args,omitempty"`
	// Fresh lists repository files or folders copied from the saved snapshot
	// into a private working directory for every server start.
	Fresh []string `json:"fresh,omitempty"`
	// PaceMS waits this many milliseconds after each response before the next
	// request, so writes a server performs after answering are not lost.
	PaceMS *uint64 `json:"pace_ms,omitempty"`
	// ReadySecs bounds process startup and readiness. Nil uses 60 seconds.
	ReadySecs *uint64 `json:"ready_secs,omitempty"`
	// ReadyRequest is an HTTP request such as "GET /health" that must answer
	// with a status below 300 before recording or replay sends a case.
	ReadyRequest *string `json:"ready_request,omitempty"`
}

// HTTPRecordFlags carries the record flags that select or change server mode.
// A nil Options.HTTP leaves an existing recording's mode and values untouched.
type HTTPRecordFlags struct {
	HTTP      bool
	NoHTTP    bool
	Port      *int
	Args      []string
	NoArgs    bool
	Fresh     []string
	NoFresh   bool
	PaceMS    *uint64
	ReadySecs *uint64
	Ready     *string
	NoTraps   bool
}

// ReadyTimeout returns the saved readiness bound or the 60-second default.
func (c *HTTPConfig) ReadyTimeout() uint64 {
	if c == nil || c.ReadySecs == nil || *c.ReadySecs == 0 {
		return 60
	}
	return *c.ReadySecs
}

// CheckReadyRequest accepts `/path` (a GET) or `METHOD /path`. A value a
// server can never answer to, such as `health` or lowercase `get /health`, is
// refused before any process starts.
func CheckReadyRequest(request string) error {
	method, path := "GET", request
	if before, after, ok := strings.Cut(request, " "); ok {
		method, path = before, after
	}
	validMethod := method != ""
	for i := 0; i < len(method); i++ {
		if method[i] < 'A' || method[i] > 'Z' {
			validMethod = false
			break
		}
	}
	if !validMethod || !strings.HasPrefix(path, "/") || strings.ContainsAny(path, " \t\r\n") {
		return fmt.Errorf("--ready takes `METHOD /path`, e.g. `GET /health`, not `%s`", request)
	}
	return nil
}

// decodeHTTPConfig reads the raw `http` member strictly enough to reject
// values a replay cannot use, while accepting an empty object.
func decodeHTTPConfig(raw json.RawMessage) (*HTTPConfig, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || isJSONNull(raw) {
		return nil, nil
	}
	var config HTTPConfig
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(&config); err != nil {
		return nil, fmt.Errorf("http: %w", err)
	}
	if config.ReadyRequest != nil {
		if err := CheckReadyRequest(*config.ReadyRequest); err != nil {
			return nil, err
		}
	}
	return &config, nil
}

// mergeHTTPRecordConfig applies record flags to the saved server mode. It
// returns nil for a CLI recording. Fresh alone keeps the current mode; the
// other server-only flags imply server mode, matching upstream's merge_config.
func mergeHTTPRecordConfig(saved *Config, flags *HTTPRecordFlags) (*HTTPConfig, error) {
	if flags == nil {
		flags = &HTTPRecordFlags{}
	}
	asked := flags.HTTP || flags.Port != nil || len(flags.Args) > 0 ||
		flags.PaceMS != nil || flags.ReadySecs != nil || flags.Ready != nil
	if flags.NoHTTP {
		if asked {
			return nil, errors.New("--no-http cannot be combined with --http, --port, --arg, --pace, --ready-timeout or --ready")
		}
		return nil, nil
	}
	if flags.NoArgs && len(flags.Args) > 0 {
		return nil, errors.New("--arg and --no-args cannot be used together")
	}
	if flags.NoFresh && len(flags.Fresh) > 0 {
		return nil, errors.New("--fresh and --no-fresh cannot be used together")
	}
	var config *HTTPConfig
	if saved != nil && len(saved.HTTP) > 0 {
		var err error
		config, err = decodeHTTPConfig(saved.HTTP)
		if err != nil {
			return nil, err
		}
	}
	if config == nil {
		if !asked {
			return nil, nil
		}
		config = &HTTPConfig{}
	}
	if flags.Port != nil {
		if *flags.Port < 0 || *flags.Port > 65535 {
			return nil, errors.New("--port must be between 0 and 65535")
		}
		if *flags.Port == 0 {
			config.Port = nil
		} else {
			port := uint16(*flags.Port)
			config.Port = &port
		}
	}
	if flags.NoArgs {
		config.Args = nil
	} else if flags.Args != nil {
		config.Args = append([]string{}, flags.Args...)
	}
	if flags.NoFresh {
		config.Fresh = nil
	} else if flags.Fresh != nil {
		config.Fresh = append([]string{}, flags.Fresh...)
	}
	if flags.PaceMS != nil {
		if *flags.PaceMS == 0 {
			config.PaceMS = nil
		} else {
			value := *flags.PaceMS
			config.PaceMS = &value
		}
	}
	if flags.ReadySecs != nil {
		if *flags.ReadySecs == 0 {
			config.ReadySecs = nil
		} else {
			value := *flags.ReadySecs
			config.ReadySecs = &value
		}
	}
	if flags.Ready != nil {
		if err := CheckReadyRequest(*flags.Ready); err != nil {
			return nil, err
		}
		value := *flags.Ready
		config.ReadyRequest = &value
	}
	return config, nil
}

// setHTTPConfig stores the typed server configuration in the manifest's raw
// member and returns the marshaled bytes, or nil to remove the member.
func setHTTPConfig(config *Config, httpConfig *HTTPConfig) (json.RawMessage, error) {
	if httpConfig == nil {
		config.HTTP = nil
		return nil, nil
	}
	raw, err := marshalWithoutHTMLEscaping(httpConfig)
	if err != nil {
		return nil, err
	}
	config.HTTP = raw
	return raw, nil
}
