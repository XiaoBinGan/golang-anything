package app

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/XiaoBinGan/golang-anything/internal/httpflow"
)

// captureCandidate is one scalar JSON value in a recorded response that a later
// request path may reuse. The name becomes a flow binding when it is first
// consumed; until then the fixture stays a plain capture.
type captureCandidate struct {
	name    string
	pointer string
	value   string
	used    bool
}

// captureRecord is everything needed to render, and later re-render, one saved
// capture fixture. originalBody keeps the response as received: the body on
// disk may be the marker-rewritten form a flow capture needs.
type captureRecord struct {
	name              string
	originalTarget    string
	path              string
	method            string
	requestHeaders    map[string]string
	requestBody       []byte
	hasRequestBody    bool
	requestBodyBase64 string
	hasRequestBase64  bool
	status            int
	responseHeaders   map[string]string
	binary            bool
	body              []byte
	originalBody      []byte
	flow              *httpflow.Flow
	candidates        []captureCandidate
}

func newCaptureRecord(req *wireRequest, resp *wireResponse) *captureRecord {
	record := &captureRecord{
		originalTarget:  req.Target,
		path:            req.Target,
		method:          req.Method,
		requestHeaders:  map[string]string{},
		requestBody:     append([]byte(nil), req.Body...),
		hasRequestBody:  req.HasBody,
		status:          resp.Code,
		responseHeaders: map[string]string{},
		binary:          hasWildcardText(string(resp.Body)) || !utf8.Valid(resp.Body),
		body:            append([]byte(nil), resp.Body...),
		originalBody:    append([]byte(nil), resp.Body...),
	}
	if req.HasBody && !utf8.Valid(req.Body) {
		record.requestBodyBase64 = base64.StdEncoding.EncodeToString(req.Body)
		record.hasRequestBase64 = true
		record.requestBody = nil
	}
	for _, header := range capturedRequestHeaders(req) {
		record.requestHeaders[strings.ToLower(header.Name)] = header.Value
	}
	for _, header := range capturedResponseHeaders(resp) {
		record.responseHeaders[strings.ToLower(header.Name)] = header.Value
	}
	record.candidates = captureResponseCandidates(resp.Body)
	return record
}

// fixture renders the record through the same formatter the hand-written and
// test fixtures use, so capture output and the generator cannot drift apart.
func (r *captureRecord) fixture() *httpReplayFixture {
	fixture := &httpReplayFixture{
		name:            r.name,
		method:          r.method,
		path:            r.path,
		hasBody:         r.hasRequestBody,
		requestBody:     r.requestBody,
		bodyBase64:      r.requestBodyBase64,
		hasBodyBase64:   r.hasRequestBase64,
		hasBodyFile:     false,
		requestHeaders:  r.requestHeaders,
		status:          r.status,
		responseHeaders: r.responseHeaders,
		optionalHeaders: map[string]bool{},
		literals:        map[string]bool{},
		binary:          r.binary,
		flow:            r.flow,
	}
	if r.hasRequestBody {
		fixture.hasBody = true
	}
	if r.flow != nil {
		fixture.recordedPath = r.originalTarget
	}
	return fixture
}

func (r *captureRecord) cloneFlow() *httpflow.Flow {
	if r.flow == nil {
		return &httpflow.Flow{ExpectStatus: uint16(r.status), Capture: map[string]string{}}
	}
	flow := &httpflow.Flow{
		ExpectStatus: r.flow.ExpectStatus,
		Capture:      map[string]string{},
		ResponseRefs: map[string]string{},
	}
	for name, pointer := range r.flow.Capture {
		flow.Capture[name] = pointer
	}
	for pointer, name := range r.flow.ResponseRefs {
		flow.ResponseRefs[pointer] = name
	}
	return flow
}

// captureResponseCandidates collects the nonempty string and integer scalars of
// a JSON response, in pointer order. A response that is not one JSON document
// yields no candidates.
func captureResponseCandidates(body []byte) []captureCandidate {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil
	}
	var trailing any
	if err := decoder.Decode(&trailing); err == nil {
		return nil
	}
	var candidates []captureCandidate
	collectCaptureCandidates(value, "", &candidates)
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].pointer < candidates[j].pointer
	})
	return candidates
}

func collectCaptureCandidates(value any, pointer string, out *[]captureCandidate) {
	switch typed := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			collectCaptureCandidates(typed[key], pointer+"/"+escapeCapturePointer(key), out)
		}
	case []any:
		for index, item := range typed {
			collectCaptureCandidates(item, pointer+"/"+strconv.Itoa(index), out)
		}
	case string:
		if typed == "" {
			return
		}
		if name := captureBindingName(pointer); name != "" {
			*out = append(*out, captureCandidate{name: name, pointer: pointer, value: typed})
		}
	case json.Number:
		text := typed.String()
		if strings.ContainsAny(text, ".eE") {
			return
		}
		if strings.HasPrefix(text, "-") {
			parsed, err := strconv.ParseInt(text, 10, 64)
			if err != nil {
				return
			}
			text = strconv.FormatInt(parsed, 10)
		} else {
			parsed, err := strconv.ParseUint(text, 10, 64)
			if err != nil {
				return
			}
			text = strconv.FormatUint(parsed, 10)
		}
		if name := captureBindingName(pointer); name != "" {
			*out = append(*out, captureCandidate{name: name, pointer: pointer, value: text})
		}
	}
}

func escapeCapturePointer(token string) string {
	token = strings.ReplaceAll(token, "~", "~0")
	return strings.ReplaceAll(token, "/", "~1")
}

func unescapeCapturePointer(token string) string {
	token = strings.ReplaceAll(token, "~1", "/")
	return strings.ReplaceAll(token, "~0", "~")
}

// captureBindingName derives a flow binding identifier from the pointer. The
// last non-index token names the value, so /items/0/id becomes id.
func captureBindingName(pointer string) string {
	parts := strings.Split(pointer, "/")
	for i := len(parts) - 1; i >= 0; i-- {
		if parts[i] == "" {
			continue
		}
		token := unescapeCapturePointer(parts[i])
		if _, err := strconv.ParseUint(token, 10, 64); err == nil {
			continue
		}
		var b strings.Builder
		for j := 0; j < len(token); j++ {
			c := token[j]
			if c == '_' || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || (j > 0 && '0' <= c && c <= '9') {
				b.WriteByte(c)
			} else {
				b.WriteByte('_')
			}
		}
		name := b.String()
		if name == "" {
			return ""
		}
		return name
	}
	return ""
}

// inferCaptureFlow rewrites the current request's complete path segments into
// {{name}} placeholders for values captured by earlier responses, activating a
// capture on the producing fixture the first time a value is consumed. It is
// deterministic: producers are visited in recording order and candidates in
// pointer order. A status outside the flow range stays a plain capture.
func (c *captureCases) inferCaptureFlow(record *captureRecord) error {
	if record.status < 100 || record.status > 599 || len(c.records) == 0 {
		return nil
	}
	path, query, hasQuery := strings.Cut(record.path, "?")
	segments := strings.Split(path, "/")
	changed := false
	for i := 1; i < len(segments); i++ {
		if segments[i] == "" {
			continue
		}
		decoded := httpPercentDecode(segments[i])
		found := false
		for _, producer := range c.records {
			for index := range producer.candidates {
				candidate := &producer.candidates[index]
				if candidate.value != decoded {
					continue
				}
				if candidate.used {
					segments[i] = "{{" + candidate.name + "}}"
					changed, found = true, true
					break
				}
				if c.captureNames[candidate.name] || producer.status < 100 || producer.status > 599 {
					continue
				}
				updated := producer.cloneFlow()
				if _, exists := updated.Capture[candidate.name]; exists {
					continue
				}
				updated.Capture[candidate.name] = candidate.pointer
				rewritten, err := (&httpflow.Bindings{}).Response(*updated, producer.status, producer.originalBody)
				if err != nil {
					// Not a usable flow scalar (invalid response JSON, bad
					// pointer, or marker overlap): keep the capture plain.
					continue
				}
				producer.flow = updated
				producer.body = rewritten
				if err := c.writeRecord(producer); err != nil {
					return err
				}
				candidate.used = true
				c.captureNames[candidate.name] = true
				segments[i] = "{{" + candidate.name + "}}"
				changed, found = true, true
				break
			}
			if found {
				break
			}
		}
	}
	if !changed {
		return nil
	}
	rebuilt := strings.Join(segments, "/")
	if hasQuery {
		rebuilt += "?" + query
	}
	record.path = rebuilt
	record.flow = record.cloneFlow()
	return nil
}

// writeRecord atomically replaces one capture's fixture and body. A flow
// activation rewrites an earlier fixture, so the body is published before the
// document that points at its markers.
func (c *captureCases) writeRecord(record *captureRecord) error {
	doc, err := formatHTTPReplayFixture(record.fixture())
	if err != nil {
		return fmt.Errorf("format capture %s: %w", record.name, err)
	}
	pendingBody := filepath.Join(c.pending, record.name+".body.tmp")
	pendingDoc := filepath.Join(c.pending, record.name+".toml.tmp")
	_ = os.Remove(pendingBody)
	_ = os.Remove(pendingDoc)
	if err := writeNewCaptureFile(pendingBody, record.body); err != nil {
		return err
	}
	defer os.Remove(pendingBody)
	if err := os.Rename(pendingBody, filepath.Join(c.httpDir, record.name+".body")); err != nil {
		return err
	}
	if err := writeNewCaptureFile(pendingDoc, []byte(doc)); err != nil {
		return err
	}
	defer os.Remove(pendingDoc)
	if err := os.Rename(pendingDoc, filepath.Join(c.httpDir, record.name+".toml")); err != nil {
		return err
	}
	return nil
}

// addRecord remembers a saved capture so later requests can bind its values.
func (c *captureCases) addRecord(record *captureRecord) {
	c.records = append(c.records, record)
}

// validateCaptureFlows checks the recorded sequence with the same graph
// validator replay uses, so a capture never writes a flow it cannot replay.
func (c *captureCases) validateCaptureFlows() error {
	if c == nil || len(c.records) == 0 {
		return nil
	}
	steps := make([]httpflow.Step, 0, len(c.records))
	for _, record := range c.records {
		steps = append(steps, httpflow.Step{
			Name: record.name,
			Path: record.path,
			Flow: record.flow,
		})
	}
	if _, err := httpflow.BuildGraph(steps); err != nil {
		return fmt.Errorf("invalid generated HTTP flow: %w", err)
	}
	return nil
}
