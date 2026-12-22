package app

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

// DefaultCaptureLimit is the row count a CLI can use for the default inspect view. A
// CaptureFilter with Limit 0 intentionally shows totals only, like --limit 0.
const DefaultCaptureLimit = 20

// CaptureFilter narrows an offline capture report. Method is a category such as GET or OTHER;
// empty means every method. MinMS is inclusive. ShowCase is a 1-based exchange index; zero
// means no payload is requested.
type CaptureFilter struct {
	Method   string
	Status   *int
	MinMS    int64
	Limit    int
	ShowCase int
}

// CapturePayload is the plaintext fixture and response body for one saved exchange.
type CapturePayload struct {
	FixtureTOML  string `json:"fixture_toml"`
	ResponseBody string `json:"response_body"`
}

// CaptureReport summarizes a trace and holds the selected rows. Counts cover every selected
// exchange even when Limit omits rows from the list.
type CaptureReport struct {
	Total     int               `json:"total"`
	Selected  int               `json:"selected"`
	Statuses  map[int]int       `json:"statuses"`
	Outcomes  map[string]int    `json:"outcomes"`
	SlowestMS *int64            `json:"slowest_ms"`
	Rows      []CaptureExchange `json:"rows"`
	Payload   *CapturePayload   `json:"payload,omitempty"`
}

const maxCaptureFixtureSize = 100 * 1024 * 1024

// openCaptureFile refuses symlinks on the path below root and requires a regular file. The
// trace and fixtures are data; names read from them are never used as paths.
func openCaptureFile(root string, parts ...string) (*os.File, error) {
	path := root
	for _, part := range parts {
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("unexpected link in capture")
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular capture file")
	}
	return os.Open(path)
}

func readCaptureText(root string, parts ...string) (string, error) {
	f, err := openCaptureFile(root, parts...)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if info.Size() > maxCaptureFixtureSize {
		return "", errors.New("capture file too large")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxCaptureFixtureSize+1))
	if err != nil {
		return "", err
	}
	if len(raw) > maxCaptureFixtureSize {
		return "", errors.New("capture file too large")
	}
	if !utf8.Valid(raw) {
		return "", errors.New("saved capture is not UTF-8")
	}
	return string(raw), nil
}

func isCaptureMethodCategory(method string) bool {
	switch method {
	case "GET", "POST", "PATCH", "PUT", "DELETE", "OPTIONS", "HEAD", "OTHER":
		return true
	}
	return false
}

func isCaptureResult(result string) bool {
	switch result {
	case "metadata", "upstream_error", "saved", "sensitive", "unsupported_method",
		"ambiguous_header", "opaque_payload":
		return true
	}
	return false
}

var captureTraceRequiredFields = []string{"index", "method", "elapsed_ms", "request_bytes", "result"}

func decodeCaptureTraceRow(line []byte) (CaptureExchange, error) {
	dec := json.NewDecoder(bytes.NewReader(line))
	tok, err := dec.Token()
	if err != nil {
		return CaptureExchange{}, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return CaptureExchange{}, errors.New("trace row is not an object")
	}
	fields := map[string]bool{}
	for dec.More() {
		keyToken, err := dec.Token()
		if err != nil {
			return CaptureExchange{}, err
		}
		key, ok := keyToken.(string)
		if !ok {
			return CaptureExchange{}, errors.New("trace row key is not a string")
		}
		if fields[key] {
			return CaptureExchange{}, fmt.Errorf("duplicate field %q", key)
		}
		fields[key] = true
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return CaptureExchange{}, err
		}
	}
	if _, err := dec.Token(); err != nil {
		return CaptureExchange{}, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return CaptureExchange{}, errors.New("trailing JSON")
	}
	for _, field := range captureTraceRequiredFields {
		if !fields[field] {
			return CaptureExchange{}, fmt.Errorf("missing field %q", field)
		}
	}

	strict := json.NewDecoder(bytes.NewReader(line))
	strict.DisallowUnknownFields()
	var row CaptureExchange
	if err := strict.Decode(&row); err != nil {
		return CaptureExchange{}, err
	}
	if err := strict.Decode(&extra); err != io.EOF {
		return CaptureExchange{}, errors.New("trailing JSON")
	}
	return row, nil
}

// validateCaptureRow checks the trace's self-consistency before any row reaches a report or its
// fields are echoed. A malformed trace fails as a whole.
func validateCaptureRow(row CaptureExchange, index int) error {
	if row.Index != index || !isCaptureMethodCategory(row.Method) || !isCaptureResult(row.Result) {
		return errors.New("inconsistent trace")
	}
	if row.RequestBytes < 0 || row.ElapsedMS < 0 {
		return errors.New("inconsistent trace")
	}
	if row.Status != nil && (*row.Status < 0 || *row.Status > 65535) {
		return errors.New("inconsistent trace")
	}
	if row.ResponseBytes != nil && *row.ResponseBytes < 0 {
		return errors.New("inconsistent trace")
	}
	saved := row.Result == "saved"
	failed := row.Result == "upstream_error"
	wantCase := ""
	if saved {
		wantCase = fmt.Sprintf("capture-%010d", index)
	}
	if row.Case != wantCase {
		return errors.New("inconsistent trace")
	}
	if (row.Status == nil) != failed || (row.ResponseBytes == nil) != failed {
		return errors.New("inconsistent trace")
	}
	return nil
}

// readCaptureTraceLine reads at most 4096 bytes including its newline. EOF with a partial final
// line still yields that line, matching a line-oriented trace reader.
func readCaptureTraceLine(br *bufio.Reader) ([]byte, bool, error) {
	var line []byte
	for {
		b, err := br.ReadByte()
		if err == io.EOF {
			if len(line) == 0 {
				return nil, false, nil
			}
			return line, true, nil
		}
		if err != nil {
			return nil, false, err
		}
		line = append(line, b)
		if len(line) > 4096 {
			return nil, false, errTraceTooLong
		}
		if b == '\n' {
			return line, true, nil
		}
	}
}

func validTOMLKey(key string) bool {
	if key == "" {
		return false
	}
	if len(key) >= 2 && (key[0] == '"' || key[0] == '\'') {
		_, err := parseTOMLString(key)
		return err == nil
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

func validTOMLValue(value string) bool {
	if value == "" {
		return false
	}
	if _, err := parseTOMLString(value); err == nil {
		return true
	}
	if value == "true" || value == "false" {
		return true
	}
	if _, err := strconv.ParseInt(strings.ReplaceAll(value, "_", ""), 10, 64); err == nil {
		return true
	}
	if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") {
		return true
	}
	return false
}

// parseSavedFixture validates the simple TOML documents capture writes and extracts the two
// fields an inspect payload must agree with. The fixture is never evaluated as code.
func parseSavedFixture(doc string) (method string, status int, ok bool) {
	section := ""
	seen := map[string]bool{}
	seenMethod, seenStatus := false, false
	for _, raw := range strings.Split(doc, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			if !strings.HasSuffix(line, "]") || len(line) < 3 {
				return "", 0, false
			}
			section = strings.TrimSpace(line[1 : len(line)-1])
			if section == "" {
				return "", 0, false
			}
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found {
			return "", 0, false
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if !validTOMLKey(key) || !validTOMLValue(value) {
			return "", 0, false
		}
		canonicalKey := key
		if len(key) >= 2 && (key[0] == '"' || key[0] == '\'') {
			decoded, err := parseTOMLString(key)
			if err != nil {
				return "", 0, false
			}
			canonicalKey = decoded
		}
		identity := section + "\x00" + canonicalKey
		if seen[identity] {
			return "", 0, false
		}
		seen[identity] = true
		switch {
		case section == "request" && canonicalKey == "method":
			text, err := parseTOMLString(value)
			if err != nil || seenMethod {
				return "", 0, false
			}
			method = text
			seenMethod = true
		case section == "response" && canonicalKey == "status":
			n, err := strconv.Atoi(strings.ReplaceAll(value, "_", ""))
			if err != nil || seenStatus {
				return "", 0, false
			}
			status = n
			seenStatus = true
		}
	}
	return method, status, seenMethod && seenStatus && method != ""
}

func parseTOMLString(value string) (string, error) {
	if len(value) >= 2 && value[0] == '\'' && value[len(value)-1] == '\'' {
		return value[1 : len(value)-1], nil
	}
	if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
		return strconv.Unquote(value)
	}
	return "", errors.New("not a TOML string")
}

func capturePayload(root string, row CaptureExchange) (CapturePayload, error) {
	if row.Result != "saved" {
		return CapturePayload{}, fmt.Errorf("exchange %d has no saved case. Only --save-cases writes plaintext fixtures", row.Index)
	}
	name := row.Case
	fixture, err := readCaptureText(root, Dir, HTTPDir, name+".toml")
	if err != nil {
		return CapturePayload{}, err
	}
	body, err := readCaptureText(root, Dir, HTTPDir, name+".body")
	if err != nil {
		return CapturePayload{}, err
	}
	method, status, ok := parseSavedFixture(fixture)
	if !ok {
		return CapturePayload{}, errors.New("invalid saved TOML")
	}
	if method != row.Method || row.Status == nil || status != *row.Status ||
		row.ResponseBytes == nil || len(body) != *row.ResponseBytes {
		return CapturePayload{}, errors.New("saved case disagrees with the trace")
	}
	return CapturePayload{FixtureTOML: fixture, ResponseBody: body}, nil
}

// InspectCapture reads <root>/trace.jsonl without contacting any server. It validates every row,
// counts all selected exchanges, and prints only the first Limit rows. Requesting ShowCase also
// reads and cross-checks the one plaintext fixture from an opted-in --save-cases capture.
func InspectCapture(root string, filter CaptureFilter) (CaptureReport, error) {
	report := CaptureReport{
		Statuses: map[int]int{},
		Outcomes: map[string]int{},
		Rows:     []CaptureExchange{},
	}
	if filter.MinMS < 0 {
		return report, errors.New("--min-ms must not be negative")
	}
	if filter.Limit < 0 {
		return report, errors.New("--limit must not be negative")
	}
	if filter.ShowCase < 0 {
		return report, errors.New("--show-case must not be negative")
	}
	if filter.Status != nil && (*filter.Status < 0 || *filter.Status > 65535) {
		return report, errors.New("--status must be between 0 and 65535")
	}
	method := ""
	if filter.Method != "" {
		method = strings.ToUpper(filter.Method)
		if !isCaptureMethodCategory(method) {
			return report, errors.New("unknown method category")
		}
	}

	traceFile, err := openCaptureFile(root, "trace.jsonl")
	if err != nil {
		return report, err
	}
	defer traceFile.Close()
	br := bufio.NewReaderSize(traceFile, 8192)
	for {
		line, hadLine, err := readCaptureTraceLine(br)
		if err != nil {
			if errors.Is(err, errTraceTooLong) {
				return report, fmt.Errorf("trace line %d is too long", report.Total+1)
			}
			return report, err
		}
		if !hadLine {
			break
		}
		index := report.Total + 1
		row, err := decodeCaptureTraceRow(line)
		if err != nil {
			return report, fmt.Errorf("invalid trace at line %d", index)
		}
		if err := validateCaptureRow(row, index); err != nil {
			return report, fmt.Errorf("inconsistent trace at line %d", index)
		}
		report.Total++
		if method != "" && row.Method != method {
			continue
		}
		if filter.Status != nil && (row.Status == nil || *row.Status != *filter.Status) {
			continue
		}
		if row.ElapsedMS < filter.MinMS {
			continue
		}
		if filter.ShowCase != 0 && row.Index != filter.ShowCase {
			continue
		}
		report.Selected++
		if row.Status != nil {
			report.Statuses[*row.Status]++
		}
		report.Outcomes[row.Result]++
		if report.SlowestMS == nil || row.ElapsedMS > *report.SlowestMS {
			slowest := row.ElapsedMS
			report.SlowestMS = &slowest
		}
		if filter.ShowCase != 0 {
			payload, err := capturePayload(root, row)
			if err != nil {
				return report, err
			}
			report.Payload = &payload
		}
		if len(report.Rows) < filter.Limit {
			report.Rows = append(report.Rows, row)
		}
	}
	if filter.ShowCase != 0 && report.Selected != 1 {
		return report, errors.New("no matching saved exchange")
	}
	return report, nil
}

var errTraceTooLong = errors.New("trace line too long")
