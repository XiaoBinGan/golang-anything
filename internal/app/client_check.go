package app

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"time"
)

// ClientSuite names one offline SDK conformance scenario family.
type ClientSuite string

const (
	ClientSuiteSSE         ClientSuite = "sse"
	ClientSuiteRetry       ClientSuite = "retry"
	ClientSuiteCancel      ClientSuite = "cancel"
	ClientSuiteSchema      ClientSuite = "schema"
	ClientSuiteCredentials ClientSuite = "credentials"
	ClientSuiteMemory      ClientSuite = "memory"
	ClientSuiteTransport   ClientSuite = "transport"
)

var clientSuiteOrder = []ClientSuite{
	ClientSuiteSSE,
	ClientSuiteRetry,
	ClientSuiteCancel,
	ClientSuiteSchema,
	ClientSuiteCredentials,
	ClientSuiteMemory,
	ClientSuiteTransport,
}

// MaxClientEvidenceBytes bounds an evidence file, matching the upstream 1 MiB limit.
const MaxClientEvidenceBytes = 1 << 20

// ClientCase is one generated conformance case. Input and Expect hold JSON values decoded with
// json.Number; callers compare them with ValidateClientEvidence rather than by Go equality.
type ClientCase struct {
	Input  any
	Expect any
}

// ClientCheckResult is the report printed when two evidence captures are checked.
type ClientCheckResult struct {
	Cases           int   `json:"cases"`
	OriginalFailed  []int `json:"original_failed"`
	CandidateFailed []int `json:"candidate_failed"`
	Passed          bool  `json:"passed"`
}

// ClientSuites returns the suite table in display order.
func ClientSuites() []ClientSuite {
	return append([]ClientSuite(nil), clientSuiteOrder...)
}

// ParseClientSuite resolves a CLI suite name.
func ParseClientSuite(name string) (ClientSuite, error) {
	for _, suite := range clientSuiteOrder {
		if string(suite) == name {
			return suite, nil
		}
	}
	return "", fmt.Errorf("unknown client-check suite %q (expected sse, retry, cancel, schema, credentials, memory or transport)", name)
}

// clientCase is one generated conformance case before JSON normalisation.
type clientCase struct {
	input  any
	expect any
}

func buildClientCaseList(suite ClientSuite) ([]clientCase, error) {
	var cases []clientCase
	add := func(input, expect any) {
		cases = append(cases, clientCase{input: input, expect: expect})
	}
	switch suite {
	case ClientSuiteSSE:
		// All byte boundaries, including UTF-8, CRLF, comments and an unterminated event.
		for _, wire := range []struct {
			wire   string
			events any
		}{
			{
				"\ufeff: ping\r\nevent: delta\r\ndata: 🦀\r\ndata: two\r\n\r\ndata: lost",
				[]any{[]any{"delta", "🦀\ntwo"}},
			},
			{
				"data: a\r\rdata:\n\ndata:  b\n\n",
				[]any{[]any{"message", "a"}, []any{"message", ""}, []any{"message", " b"}},
			},
		} {
			for split := 1; split < len(wire.wire); split++ {
				add(
					map[string]any{"wire": wire.wire, "split": split},
					map[string]any{"events": wire.events},
				)
			}
		}
	case ClientSuiteRetry:
		for _, tc := range []struct {
			statuses   []int
			retryAfter any
			at         []int
		}{
			{[]int{429, 503, 200}, 2, []int{0, 2000, 2200}},
			{[]int{503, 503, 503, 200}, nil, []int{0, 100, 300}},
			{[]int{400, 200}, nil, []int{0}},
			{[]int{429, 200}, 5, []int{0}},
		} {
			add(
				map[string]any{
					"statuses":      tc.statuses,
					"retry_after_s": tc.retryAfter,
					"deadline_ms":   3000,
					"max_attempts":  3,
					"base_ms":       100,
				},
				map[string]any{
					"status":      tc.statuses[len(tc.at)-1],
					"attempts_ms": tc.at,
				},
			)
		}
	case ClientSuiteCancel:
		for _, tc := range []struct {
			cancel, limit, attempts, stop int
			reason                        string
		}{
			{0, 500, 0, 0, "cancel"},
			{50, 500, 1, 50, "cancel"},
			{150, 500, 1, 150, "cancel"},
			{250, 500, 2, 250, "cancel"},
			{600, 240, 2, 240, "timeout"},
			{200, 200, 1, 200, "cancel"},
		} {
			add(
				map[string]any{
					"cancel_ms":       tc.cancel,
					"deadline_ms":     tc.limit,
					"first_503_ms":    100,
					"backoff_ms":      100,
					"late_success_ms": 700,
				},
				map[string]any{
					"attempts":   tc.attempts,
					"stop_ms":    tc.stop,
					"reason":     tc.reason,
					"live_tasks": 0,
					"commits":    0,
				},
			)
		}
	case ClientSuiteSchema:
		for _, value := range []any{
			map[string]any{"id": "1", "mode": "new", "future": map[string]any{"items": []any{nil, 42}}},
			map[string]any{"id": "2", "note": nil},
			map[string]any{"id": "3", "note": "", "future": false},
		} {
			v := value
			add(
				map[string]any{"document": v},
				map[string]any{"forwarded": v},
			)
		}
		for _, invalid := range []any{
			map[string]any{"id": nil},
			map[string]any{"note": "missing"},
			map[string]any{"id": 3},
		} {
			v := invalid
			add(
				map[string]any{"document": v},
				map[string]any{"error": "invalid_id"},
			)
		}
	case ClientSuiteCredentials:
		for _, tc := range []struct {
			redirect string
			expected any
		}{
			{"https://a.invalid/next", []any{"A", "A"}},
			{"https://b.invalid/next", []any{"A", nil}},
			{"https://a.invalid:8443/next", []any{"A", nil}},
			{"http://a.invalid/next", []any{"A"}},
		} {
			add(
				map[string]any{
					"origin":      "https://a.invalid/start",
					"redirect":    tc.redirect,
					"credential":  "A",
					"next_client": "B",
				},
				map[string]any{
					"markers":        tc.expected,
					"next_client":    "B",
					"logged_markers": []any{},
				},
			)
		}
	case ClientSuiteMemory:
		for _, chunks := range []int{64, 1024, 8192} {
			add(
				map[string]any{
					"chunks":       chunks,
					"chunk_bytes":  4096,
					"budget_bytes": 262144,
				},
				map[string]any{
					"bytes":       chunks * 4096,
					"outstanding": 0,
				},
			)
		}
	case ClientSuiteTransport:
		for _, osName := range []string{"linux", "macos", "windows"} {
			for _, tc := range []struct {
				wire   string
				expect any
			}{
				{
					"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nX-ID: abc\r\n\r\n2\r\nok\r\n0\r\n\r\n",
					map[string]any{"status": 200, "body": "ok", "id": "abc"},
				},
				{
					"HTTP/1.1 200 OK\r\nContent-Length: 4\r\n\r\nok",
					map[string]any{"error": "incomplete"},
				},
				{
					"HTTP/1.1 429 Slow\r\nContent-Length: 0\r\nx-id: xyz\r\n\r\n",
					map[string]any{"status": 429, "body": "", "id": "xyz"},
				},
			} {
				add(
					map[string]any{"os": osName, "wire": tc.wire},
					tc.expect,
				)
			}
		}
	default:
		return nil, fmt.Errorf("unknown client-check suite %q", suite)
	}
	return cases, nil
}

// ClientCaseList returns the suite's cases normalised to JSON values (json.Number for numbers).
// The returned values are fresh copies, so callers may mutate them.
func ClientCaseList(suite ClientSuite) ([]ClientCase, error) {
	raw, err := buildClientCaseList(suite)
	if err != nil {
		return nil, err
	}
	out := make([]ClientCase, len(raw))
	for i, c := range raw {
		input, err := normalizeClientJSON(c.input)
		if err != nil {
			return nil, err
		}
		expect, err := normalizeClientJSON(c.expect)
		if err != nil {
			return nil, err
		}
		out[i] = ClientCase{Input: input, Expect: expect}
	}
	return out, nil
}

// normalizeClientJSON round-trips a generated case through JSON so it uses the same value types
// (json.Number, map[string]any, []any) as parsed evidence.
func normalizeClientJSON(v any) (any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return decodeClientJSON(raw)
}

func decodeClientJSON(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("trailing data")
	}
	return v, nil
}

func clientPlanBytes(cases []ClientCase) (json.RawMessage, error) {
	rows := make([]map[string]any, len(cases))
	for i, c := range cases {
		rows[i] = map[string]any{"case": i + 1, "input": c.Input}
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}

// ClientPlan returns the public plan: [{"case":1,"input":...}, ...] and nothing about expected
// observations.
func ClientPlan(suite ClientSuite) (json.RawMessage, error) {
	cases, err := ClientCaseList(suite)
	if err != nil {
		return nil, err
	}
	return clientPlanBytes(cases)
}

// ValidateClientEvidence checks a raw evidence file (max 1 MiB) and returns the failed case numbers.
// Evidence covers every case in order, with exactly the keys case, input and observed.
func ValidateClientEvidence(suite ClientSuite, evidence []byte) ([]int, error) {
	cases, err := ClientCaseList(suite)
	if err != nil {
		return nil, err
	}
	return validateClientEvidenceBytes(cases, evidence)
}

func validateClientEvidenceBytes(cases []ClientCase, evidence []byte) ([]int, error) {
	if len(evidence) > MaxClientEvidenceBytes {
		return nil, errors.New("evidence exceeds 1 MiB")
	}
	value, err := decodeClientJSON(evidence)
	if err != nil {
		return nil, errors.New("invalid evidence JSON")
	}
	return validateClientEvidenceValue(cases, value)
}

func validateClientEvidenceValue(cases []ClientCase, evidence any) ([]int, error) {
	rows, ok := evidence.([]any)
	if !ok {
		return nil, errors.New("expected an array of observations")
	}
	if len(rows) != len(cases) {
		return nil, errors.New("incomplete or extra observations")
	}
	failed := make([]int, 0)
	for index, c := range cases {
		n := index + 1
		row, ok := rows[index].(map[string]any)
		if !ok || len(row) != 3 {
			return nil, fmt.Errorf("missing, reordered or changed case %d", n)
		}
		if _, ok := row["observed"]; !ok ||
			!clientJSONEqual(row["case"], json.Number(strconv.Itoa(n))) ||
			!clientJSONEqual(row["input"], c.Input) {
			return nil, fmt.Errorf("missing, reordered or changed case %d", n)
		}
		observed := row["observed"]
		valid := true
		if input, ok := c.Input.(map[string]any); ok {
			if budget, ok := input["budget_bytes"]; ok {
				if limit, ok := clientJSONUint64(budget); ok {
					if object, ok := observed.(map[string]any); ok {
						peak, present := object["peak_bytes"]
						delete(object, "peak_bytes")
						valid = false
						if present {
							if value, ok := clientJSONUint64(peak); ok && value >= 4096 && value <= limit {
								valid = true
							}
						}
					} else {
						valid = false
					}
				}
			}
		}
		if !valid || !clientJSONEqual(observed, c.Expect) {
			failed = append(failed, n)
		}
	}
	return failed, nil
}

// clientJSONUint64 mirrors serde_json's Value::as_u64: only a non-negative JSON integer qualifies.
func clientJSONUint64(v any) (uint64, bool) {
	number, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	s := number.String()
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	u, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return u, true
}

func clientJSONEqual(a, b any) bool {
	return reflect.DeepEqual(a, b)
}

// CheckClientEvidence reads both captures, validates them against the suite and reports failures.
// Both paths are required and must resolve to different files.
func CheckClientEvidence(suite ClientSuite, original, candidate string) (ClientCheckResult, error) {
	cases, err := ClientCaseList(suite)
	if err != nil {
		return ClientCheckResult{}, err
	}
	return checkClientEvidenceFiles(cases, original, candidate)
}

func checkClientEvidenceFiles(cases []ClientCase, original, candidate string) (ClientCheckResult, error) {
	if original == "" || candidate == "" {
		return ClientCheckResult{}, errors.New("supply both --original and --candidate, or neither to print a plan")
	}
	a, err := canonicalClientPath(original)
	if err != nil {
		return ClientCheckResult{}, err
	}
	b, err := canonicalClientPath(candidate)
	if err != nil {
		return ClientCheckResult{}, err
	}
	if a == b {
		return ClientCheckResult{}, errors.New("provide separate captures")
	}
	leftRaw, err := readClientEvidenceFile(original)
	if err != nil {
		return ClientCheckResult{}, err
	}
	left, err := validateClientEvidenceBytes(cases, leftRaw)
	if err != nil {
		return ClientCheckResult{}, err
	}
	rightRaw, err := readClientEvidenceFile(candidate)
	if err != nil {
		return ClientCheckResult{}, err
	}
	right, err := validateClientEvidenceBytes(cases, rightRaw)
	if err != nil {
		return ClientCheckResult{}, err
	}
	passed := len(left) == 0 && len(right) == 0
	return ClientCheckResult{
		Cases:           len(cases),
		OriginalFailed:  left,
		CandidateFailed: right,
		Passed:          passed,
	}, nil
}

func canonicalClientPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

func readClientEvidenceFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, MaxClientEvidenceBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxClientEvidenceBytes {
		return nil, errors.New("evidence exceeds 1 MiB")
	}
	return raw, nil
}

// RunClientCheck is the command entry point: with neither path it returns the plan JSON, with both it
// returns the report JSON, and the bool is whether the command passes (always true for a plan).
func RunClientCheck(suite ClientSuite, original, candidate string) (json.RawMessage, bool, error) {
	cases, err := ClientCaseList(suite)
	if err != nil {
		return nil, false, err
	}
	if original == "" && candidate == "" {
		raw, err := clientPlanBytes(cases)
		if err != nil {
			return nil, false, err
		}
		return raw, true, nil
	}
	if original == "" || candidate == "" {
		return nil, false, errors.New("supply both --original and --candidate, or neither to print a plan")
	}
	result, err := checkClientEvidenceFiles(cases, original, candidate)
	if err != nil {
		return nil, false, err
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, false, err
	}
	return json.RawMessage(raw), result.Passed, nil
}

const localTransportTimeout = 5 * time.Second

// ClientLocalTransport exercises the built-in HTTP client on this host against local fixture
// servers. It emits the three transport observations for the running OS and fails if any differs.
func ClientLocalTransport() (json.RawMessage, error) {
	cases, err := ClientCaseList(ClientSuiteTransport)
	if err != nil {
		return nil, err
	}
	platform := runtime.GOOS
	if platform == "darwin" {
		platform = "macos"
	}
	rows := make([]any, 0, 3)
	for index, c := range cases {
		input, ok := c.Input.(map[string]any)
		if !ok {
			return nil, errors.New("missing transport input")
		}
		if osName, _ := input["os"].(string); osName != platform {
			continue
		}
		wire, ok := input["wire"].(string)
		if !ok {
			return nil, errors.New("missing wire")
		}
		observed, err := exchangeLocalTransport(wire)
		if err != nil {
			return nil, err
		}
		normalized, err := normalizeClientJSON(observed)
		if err != nil {
			return nil, err
		}
		if !clientJSONEqual(normalized, c.Expect) {
			return nil, fmt.Errorf("local transport differs in case %d", index+1)
		}
		rows = append(rows, map[string]any{"case": index + 1, "input": c.Input, "observed": normalized})
	}
	if len(rows) != 3 {
		return nil, errors.New("unsupported platform")
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}

// exchangeLocalTransport runs one raw HTTP exchange: send GET /, read the response body completely,
// and mirror the upstream's "incomplete" observation when the body is cut short.
func exchangeLocalTransport(wire string) (any, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	defer listener.Close()
	serverErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(localTransportTimeout))
		request, err := http.ReadRequest(bufio.NewReader(conn))
		if err != nil {
			serverErr <- err
			return
		}
		if request.Body != nil {
			_, _ = io.Copy(io.Discard, request.Body)
			_ = request.Body.Close()
		}
		if _, err := io.WriteString(conn, wire); err != nil {
			serverErr <- err
			return
		}
		serverErr <- nil
	}()

	observed, clientErr := func() (any, error) {
		conn, err := net.DialTimeout("tcp", listener.Addr().String(), localTransportTimeout)
		if err != nil {
			return nil, err
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(localTransportTimeout))
		if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: client-check\r\nConnection: close\r\n\r\n"); err != nil {
			return nil, err
		}
		response, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodGet})
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(response.Body)
		if err != nil {
			if errors.Is(err, io.ErrUnexpectedEOF) {
				return map[string]any{"error": "incomplete"}, nil
			}
			return nil, err
		}
		var id any
		if values, ok := response.Header[http.CanonicalHeaderKey("x-id")]; ok && len(values) > 0 {
			id = values[0]
		}
		return map[string]any{
			"status": response.StatusCode,
			"id":     id,
			"body":   string(body),
		}, nil
	}()

	if clientErr != nil {
		// Unblock accept if the client failed before connecting.
		if conn, err := net.DialTimeout("tcp", listener.Addr().String(), time.Second); err == nil {
			_ = conn.Close()
		}
	}
	if err := <-serverErr; err != nil {
		return nil, fmt.Errorf("fixture server failed: %w", err)
	}
	if clientErr != nil {
		return nil, clientErr
	}
	return observed, nil
}
