package app

// Shadow replay: replay recorded dependency calls through a fresh, line-oriented
// adapter process. The protocol is intentionally small: one JSON trace per input
// line, one JSON frame per handshake turn, and no recorded value ever appears in
// a failure report.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const (
	// ShadowReplayLimit is the maximum size of one JSONL trace/frame line,
	// including its trailing newline.
	ShadowReplayLimit = 1 << 20
	// ShadowReplayMaxEvents is the maximum number of events in one trace.
	ShadowReplayMaxEvents = 1024
	// ShadowReplayDefaultTimeout is the per-case timeout used by the CLI parser.
	ShadowReplayDefaultTimeout = 30 * time.Second
)

// ReplayEventKind distinguishes the two event shapes in a trace.
type ReplayEventKind string

const (
	ReplayCall  ReplayEventKind = "call"
	ReplayCheck ReplayEventKind = "check"
)

// ReplayEvent is one recorded dependency call or checkpoint.
//
// A call event carries Name (the call name), Request and Reply. A check event
// carries Name (the checkpoint name) and Value. JSON uses the upstream wire
// names: call/request/reply or check/value. Unknown or mixed fields are rejected.
type ReplayEvent struct {
	Kind    ReplayEventKind
	Name    string
	Request string
	Reply   string
	Value   string
}

// ReplayTrace is one completed request recorded as input, ordered events and output.
type ReplayTrace struct {
	Input  string        `json:"input"`
	Events []ReplayEvent `json:"events"`
	Output string        `json:"output"`
}

// ReplayFailure is a structured comparison failure. It deliberately omits every
// recorded value; FirstDifferentByte is a zero-based byte offset when relevant.
type ReplayFailure struct {
	Case               int    `json:"case"`
	Step               int    `json:"step"`
	Reason             string `json:"reason"`
	FirstDifferentByte *int   `json:"first_different_byte,omitempty"`
}

func (f ReplayFailure) Error() string {
	if f.FirstDifferentByte != nil {
		return fmt.Sprintf("case %d step %d: %s at byte %d", f.Case, f.Step, f.Reason, *f.FirstDifferentByte)
	}
	return fmt.Sprintf("case %d step %d: %s", f.Case, f.Step, f.Reason)
}

// ReplayReport is the outcome of one replay run.
type ReplayReport struct {
	Cases       int             `json:"cases"`
	Matched     int             `json:"matched"`
	RepliesSent int             `json:"replies_sent"`
	Failures    []ReplayFailure `json:"failures"`
}

// ShadowReplayOptions configures ShadowReplay. Expected is nil when the count is not fixed.
// A supplied Expected must be positive.
type ShadowReplayOptions struct {
	Build    string
	Inputs   io.Reader
	Timeout  time.Duration
	Expected *int
}

// ShadowReplayCLI is the parsed command line for `app shadow-replay`.
type ShadowReplayCLI struct {
	Build    string
	Inputs   string
	Timeout  time.Duration
	Expected *int
}

// SplitShadowCommand splits a command line into argv like the upstream shell
// splitter: single quotes are literal, double quotes accept \\ \" \$ \` escapes,
// backslash escapes outside quotes, and unquoted shell operators, backticks and
// command substitutions are rejected. It does not invoke a shell.
func SplitShadowCommand(line string) ([]string, error) {
	runes := []rune(line)
	var args []string
	var cur strings.Builder
	inToken := false
	flush := func() {
		if inToken {
			args = append(args, cur.String())
			cur.Reset()
			inToken = false
		}
	}
	for i := 0; i < len(runes); i++ {
		c := runes[i]
		switch c {
		case ' ', '\t':
			flush()
		case '\'':
			inToken = true
			i++
			for {
				if i >= len(runes) {
					return nil, errors.New("unterminated single quote in build command")
				}
				if runes[i] == '\'' {
					break
				}
				cur.WriteRune(runes[i])
				i++
			}
		case '"':
			inToken = true
			i++
			for {
				if i >= len(runes) {
					return nil, errors.New("unterminated double quote in build command")
				}
				ch := runes[i]
				if ch == '"' {
					break
				}
				if ch == '\\' {
					i++
					if i >= len(runes) {
						return nil, errors.New("unterminated escape in build command")
					}
					switch runes[i] {
					case '"', '\\', '$', '`':
						cur.WriteRune(runes[i])
					default:
						cur.WriteRune('\\')
						cur.WriteRune(runes[i])
					}
					i++
					continue
				}
				if ch == '`' {
					return nil, errors.New("shell substitution is not allowed in build command")
				}
				if ch == '$' && i+1 < len(runes) && runes[i+1] == '(' {
					return nil, errors.New("shell substitution is not allowed in build command")
				}
				cur.WriteRune(ch)
				i++
			}
		case '\\':
			inToken = true
			if i+1 < len(runes) {
				i++
				cur.WriteRune(runes[i])
			}
		case '|', '<', '>', ';', '&':
			flush()
			return nil, errors.New("shell operators are not allowed in build command")
		case '#':
			if !inToken {
				i = len(runes)
			} else {
				cur.WriteRune(c)
			}
		case '`':
			return nil, errors.New("shell substitution is not allowed in build command")
		case '$':
			if i+1 < len(runes) && runes[i+1] == '(' {
				return nil, errors.New("shell substitution is not allowed in build command")
			}
			inToken = true
			cur.WriteRune(c)
		default:
			inToken = true
			cur.WriteRune(c)
		}
	}
	flush()
	if len(args) == 0 {
		return nil, errors.New("build command is empty")
	}
	return args, nil
}

// validateStrictJSON rejects invalid UTF-8, duplicate object keys, deep nesting
// and trailing data. encoding/json silently accepts the first two, which would
// make frame validation weaker than the upstream serde-based protocol.
func validateStrictJSON(data []byte) error {
	if !utf8.Valid(data) {
		return errors.New("invalid UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := walkStrictJSON(dec, 0); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("trailing JSON data")
	}
	return nil
}

func walkStrictJSON(dec *json.Decoder, depth int) error {
	if depth > 64 {
		return errors.New("JSON nesting too deep")
	}
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := make(map[string]bool)
		for dec.More() {
			keyTok, err := dec.Token()
			if err != nil {
				return err
			}
			key, ok := keyTok.(string)
			if !ok {
				return errors.New("object key is not a string")
			}
			if seen[key] {
				return errors.New("duplicate object key")
			}
			seen[key] = true
			if err := walkStrictJSON(dec, depth+1); err != nil {
				return err
			}
		}
		end, err := dec.Token()
		if err != nil || end != json.Delim('}') {
			return errors.New("unterminated object")
		}
	case '[':
		for dec.More() {
			if err := walkStrictJSON(dec, depth+1); err != nil {
				return err
			}
		}
		end, err := dec.Token()
		if err != nil || end != json.Delim(']') {
			return errors.New("unterminated array")
		}
	default:
		return errors.New("unexpected JSON delimiter")
	}
	return nil
}

func decodeStrictString(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || raw[0] != '"' {
		return "", errors.New("expected a JSON string")
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", errors.New("expected a JSON string")
	}
	return s, nil
}

// UnmarshalJSON enforces the exact trace shape: input, events, output, with no
// unknown fields and no null substitutes for missing values.
func (t *ReplayTrace) UnmarshalJSON(data []byte) error {
	if err := validateStrictJSON(data); err != nil {
		return errors.New("invalid trace JSON")
	}
	var wire struct {
		Input  *string        `json:"input"`
		Events *[]ReplayEvent `json:"events"`
		Output *string        `json:"output"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wire); err != nil {
		return errors.New("invalid trace fields")
	}
	if wire.Input == nil || wire.Events == nil || wire.Output == nil {
		return errors.New("missing trace field")
	}
	t.Input = *wire.Input
	t.Events = *wire.Events
	t.Output = *wire.Output
	return nil
}

// MarshalJSON emits the upstream wire shape, keyed by event kind.
func (e ReplayEvent) MarshalJSON() ([]byte, error) {
	switch e.Kind {
	case ReplayCall:
		return json.Marshal(struct {
			Call    string `json:"call"`
			Request string `json:"request"`
			Reply   string `json:"reply"`
		}{e.Name, e.Request, e.Reply})
	case ReplayCheck:
		return json.Marshal(struct {
			Check string `json:"check"`
			Value string `json:"value"`
		}{e.Name, e.Value})
	default:
		return nil, errors.New("unknown event kind")
	}
}

// UnmarshalJSON accepts exactly one complete event shape and rejects mixed or
// unknown fields.
func (e *ReplayEvent) UnmarshalJSON(data []byte) error {
	if err := validateStrictJSON(data); err != nil {
		return errors.New("invalid event JSON")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return errors.New("invalid event object")
	}
	if len(fields) == 3 {
		call, okCall := fields["call"]
		request, okRequest := fields["request"]
		reply, okReply := fields["reply"]
		if !okCall || !okRequest || !okReply {
			return errors.New("unknown event fields")
		}
		name, err1 := decodeStrictString(call)
		req, err2 := decodeStrictString(request)
		rep, err3 := decodeStrictString(reply)
		if err1 != nil || err2 != nil || err3 != nil {
			return errors.New("event fields must be strings")
		}
		*e = ReplayEvent{Kind: ReplayCall, Name: name, Request: req, Reply: rep}
		return nil
	}
	if len(fields) == 2 {
		check, okCheck := fields["check"]
		value, okValue := fields["value"]
		if !okCheck || !okValue {
			return errors.New("unknown event fields")
		}
		name, err1 := decodeStrictString(check)
		val, err2 := decodeStrictString(value)
		if err1 != nil || err2 != nil {
			return errors.New("event fields must be strings")
		}
		*e = ReplayEvent{Kind: ReplayCheck, Name: name, Value: val}
		return nil
	}
	return errors.New("unknown event fields")
}

// Validate checks the trace limits and naming rules without exposing values in
// errors. It requires at most 1,024 events, at least one call, non-blank event
// names and a payload budget of at most 1 MiB.
func (t ReplayTrace) Validate() error {
	if len(t.Events) > ShadowReplayMaxEvents {
		return errors.New("too many events in trace")
	}
	if len(t.Events) == 0 {
		return errors.New("expected a dependency call")
	}
	total := len(t.Input) + len(t.Output)
	hasCall := false
	for _, ev := range t.Events {
		switch ev.Kind {
		case ReplayCall:
			hasCall = true
			total += len(ev.Name) + len(ev.Request) + len(ev.Reply)
		case ReplayCheck:
			total += len(ev.Name) + len(ev.Value)
		default:
			return errors.New("unknown event kind")
		}
		if strings.TrimSpace(ev.Name) == "" {
			return errors.New("missing event name")
		}
	}
	if !hasCall {
		return errors.New("expected a dependency call")
	}
	if total > ShadowReplayLimit {
		return errors.New("trace too large")
	}
	return nil
}

// ParseReplayTrace parses one JSONL trace line (newline optional) strictly.
func ParseReplayTrace(line []byte) (ReplayTrace, error) {
	var trace ReplayTrace
	if err := json.Unmarshal(line, &trace); err != nil {
		return ReplayTrace{}, errors.New("invalid trace")
	}
	if err := trace.Validate(); err != nil {
		return ReplayTrace{}, err
	}
	return trace, nil
}

var (
	errLineTooLong   = errors.New("line too long")
	errPartialLine   = errors.New("line is not newline-terminated")
	errInvalidFrames = errors.New("invalid frame")
)

func readLimitedLine(r *bufio.Reader) ([]byte, error) {
	line, err := r.ReadSlice('\n')
	if err == nil {
		return line, nil
	}
	if err == bufio.ErrBufferFull {
		return nil, errLineTooLong
	}
	if err == io.EOF {
		if len(line) == 0 {
			return nil, io.EOF
		}
		return nil, errPartialLine
	}
	return nil, err
}

func replyFailure(caseNo, step int, reason string) ReplayFailure {
	return ReplayFailure{Case: caseNo, Step: step, Reason: reason}
}

type frameData struct {
	fields map[string]json.RawMessage
}

func parseReplayFrame(line []byte) (frameData, string) {
	if err := validateStrictJSON(line); err != nil {
		return frameData{}, "invalid frame"
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(line, &obj); err != nil || obj == nil {
		return frameData{}, "protocol"
	}
	return frameData{fields: obj}, ""
}

func (f frameData) str(key string) (string, bool) {
	raw, ok := f.fields[key]
	if !ok {
		return "", false
	}
	s, err := decodeStrictString(raw)
	if err != nil {
		return "", false
	}
	return s, true
}

func compareReplay(caseNo, step int, reason, expected string, got string, present bool) *ReplayFailure {
	if !present {
		f := replyFailure(caseNo, step, "protocol")
		return &f
	}
	if expected == got {
		return nil
	}
	f := replyFailure(caseNo, step, reason)
	diff := 0
	for diff < len(expected) && diff < len(got) && expected[diff] == got[diff] {
		diff++
	}
	f.FirstDifferentByte = &diff
	return &f
}

func writeReplayFrame(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// replayDialog performs the line handshake for one case. It closes stdin when it
// returns, so the adapter sees EOF even on a mismatch.
func replayDialog(caseNo int, trace ReplayTrace, input io.WriteCloser, output *bufio.Reader, sent *atomic.Int64) *ReplayFailure {
	defer input.Close()
	if err := writeReplayFrame(input, struct {
		Input string `json:"input"`
	}{trace.Input}); err != nil {
		f := replyFailure(caseNo, 0, "input")
		return &f
	}
	for index := 0; index <= len(trace.Events); index++ {
		step := index + 1
		line, err := readLimitedLine(output)
		if err != nil {
			reason := "invalid frame"
			if err == io.EOF {
				reason = "missing frame"
			}
			f := replyFailure(caseNo, step, reason)
			return &f
		}
		frame, bad := parseReplayFrame(line)
		if bad != "" {
			f := replyFailure(caseNo, step, bad)
			return &f
		}
		wantFields := 2
		if index == len(trace.Events) {
			wantFields = 1
		}
		if len(frame.fields) != wantFields {
			f := replyFailure(caseNo, step, "unexpected fields")
			return &f
		}
		if index == len(trace.Events) {
			got, ok := frame.str("output")
			if fail := compareReplay(caseNo, step, "output", trace.Output, got, ok); fail != nil {
				return fail
			}
			break
		}
		event := trace.Events[index]
		switch event.Kind {
		case ReplayCall:
			gotCall, ok := frame.str("call")
			if fail := compareReplay(caseNo, step, "call", event.Name, gotCall, ok); fail != nil {
				return fail
			}
			gotRequest, ok := frame.str("request")
			if fail := compareReplay(caseNo, step, "request", event.Request, gotRequest, ok); fail != nil {
				return fail
			}
			if err := writeReplayFrame(input, struct {
				Reply string `json:"reply"`
			}{event.Reply}); err != nil {
				f := replyFailure(caseNo, step, "reply")
				return &f
			}
			sent.Add(1)
		case ReplayCheck:
			gotCheck, ok := frame.str("check")
			if fail := compareReplay(caseNo, step, "checkpoint", event.Name, gotCheck, ok); fail != nil {
				return fail
			}
			gotValue, ok := frame.str("value")
			if fail := compareReplay(caseNo, step, "value", event.Value, gotValue, ok); fail != nil {
				return fail
			}
		}
	}
	// The adapter must exit successfully with no extra stdout, even a byte that
	// is not newline-terminated.
	if _, err := output.Peek(1); err == nil {
		f := replyFailure(caseNo, len(trace.Events)+1, "extra output")
		return &f
	} else if err != io.EOF {
		f := replyFailure(caseNo, len(trace.Events)+1, "extra output")
		return &f
	}
	return nil
}

func minimalReplayEnv() []string {
	env := make([]string, 0, 3)
	for _, key := range []string{"PATH", "SystemRoot", "WINDIR"} {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	return env
}

func stopReplayProcess(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func runReplayCase(caseNo int, argv []string, trace ReplayTrace, timeout time.Duration) (int, *ReplayFailure) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = minimalReplayEnv()
	cmd.Stderr = io.Discard
	stdin, err := cmd.StdinPipe()
	if err != nil {
		f := replyFailure(caseNo, 0, "launch")
		return 0, &f
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		f := replyFailure(caseNo, 0, "launch")
		return 0, &f
	}
	started := time.Now()
	if err := cmd.Start(); err != nil {
		f := replyFailure(caseNo, 0, "launch")
		return 0, &f
	}
	var sent atomic.Int64
	type dialogResult struct {
		sent    int
		failure *ReplayFailure
	}
	done := make(chan dialogResult, 1)
	go func() {
		failure := replayDialog(caseNo, trace, stdin, bufio.NewReaderSize(stdout, ShadowReplayLimit), &sent)
		done <- dialogResult{sent: int(sent.Load()), failure: failure}
	}()
	timer := time.NewTimer(timeout - time.Since(started))
	defer timer.Stop()

	select {
	case result := <-done:
		if result.failure != nil {
			stopReplayProcess(cmd)
			_ = cmd.Wait()
			return result.sent, result.failure
		}
		waitCh := make(chan error, 1)
		go func() { waitCh <- cmd.Wait() }()
		select {
		case err := <-waitCh:
			if err != nil {
				f := replyFailure(caseNo, 0, "exit")
				return result.sent, &f
			}
			return result.sent, nil
		case <-timer.C:
			stopReplayProcess(cmd)
			<-waitCh
			f := replyFailure(caseNo, 0, "timeout")
			return int(sent.Load()), &f
		}
	case <-timer.C:
		stopReplayProcess(cmd)
		_ = cmd.Wait()
		f := replyFailure(caseNo, 0, "timeout")
		return int(sent.Load()), &f
	}
}

// Replay consumes JSONL traces, runs each case in a fresh process and stops at
// the first divergence. A divergence is returned in the report; malformed input,
// a wrong case count and invalid options are returned as errors.
func ShadowReplay(opts ShadowReplayOptions) (ReplayReport, error) {
	argv, err := SplitShadowCommand(opts.Build)
	if err != nil {
		return ReplayReport{}, err
	}
	if opts.Inputs == nil {
		return ReplayReport{}, errors.New("missing trace input")
	}
	if opts.Timeout <= 0 {
		return ReplayReport{}, errors.New("timeout must be positive")
	}
	if opts.Expected != nil && *opts.Expected <= 0 {
		return ReplayReport{}, errors.New("expected case count must be positive")
	}

	reader := bufio.NewReaderSize(opts.Inputs, ShadowReplayLimit)
	report := ReplayReport{}
	for {
		line, readErr := readLimitedLine(reader)
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return ReplayReport{}, errors.New("trace must be newline-terminated and at most 1 MiB")
		}
		report.Cases++
		if opts.Expected != nil && report.Cases > *opts.Expected {
			return ReplayReport{}, errors.New("extra trace")
		}
		trace, traceErr := ParseReplayTrace(line)
		if traceErr != nil {
			return ReplayReport{}, fmt.Errorf("invalid trace at case %d", report.Cases)
		}
		replies, failure := runReplayCase(report.Cases, argv, trace, opts.Timeout)
		report.RepliesSent += replies
		if failure != nil {
			report.Failures = append(report.Failures, *failure)
			return report, nil
		}
		report.Matched++
	}
	if report.Cases == 0 || (opts.Expected != nil && report.Cases != *opts.Expected) {
		return ReplayReport{}, errors.New("empty or incomplete trace set")
	}
	return report, nil
}

type expectedFlag struct {
	set   bool
	value int
}

func (e *expectedFlag) String() string {
	if !e.set {
		return ""
	}
	return strconv.Itoa(e.value)
}

func (e *expectedFlag) Set(s string) error {
	n, err := strconv.Atoi(s)
	if err != nil {
		return errors.New("expected must be an integer")
	}
	e.set = true
	e.value = n
	return nil
}

type timeoutFlag struct {
	value time.Duration
}

func (t *timeoutFlag) String() string { return t.value.String() }

func (t *timeoutFlag) Set(s string) error {
	value, err := strconv.ParseFloat(s, 64)
	if err == nil {
		if math.IsNaN(value) || math.IsInf(value, 0) || value <= 0 || value > float64(math.MaxInt64)/float64(time.Second) {
			return errors.New("timeout must be a positive number of seconds")
		}
		seconds := time.Duration(value * float64(time.Second))
		if seconds <= 0 {
			return errors.New("timeout must be a positive number of seconds")
		}
		t.value = seconds
		return nil
	}
	duration, durationErr := time.ParseDuration(s)
	if durationErr != nil || duration <= 0 {
		return errors.New("timeout must be positive seconds or a duration")
	}
	t.value = duration
	return nil
}

// ParseShadowReplayFlags parses the arguments after `app shadow-replay`.
// --build is required, --inputs defaults to "-" (stdin), --expected is optional
// and must be positive, and --timeout accepts seconds (the upstream CLI unit)
// or a Go duration such as 250ms.
func ParseShadowReplayFlags(args []string) (ShadowReplayCLI, error) {
	fs := flag.NewFlagSet("shadow-replay", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	build := fs.String("build", "", "quoted command line")
	inputs := fs.String("inputs", "-", "trace JSONL file or - for stdin")
	expected := &expectedFlag{}
	timeout := &timeoutFlag{value: ShadowReplayDefaultTimeout}
	fs.Var(expected, "expected", "exact number of traces")
	fs.Var(timeout, "timeout", "per-case timeout in seconds")
	if err := fs.Parse(args); err != nil {
		return ShadowReplayCLI{}, errors.New("invalid shadow-replay flags")
	}
	if fs.NArg() != 0 {
		return ShadowReplayCLI{}, errors.New("unexpected positional arguments")
	}
	if strings.TrimSpace(*build) == "" {
		return ShadowReplayCLI{}, errors.New("missing --build command")
	}
	if *inputs == "" {
		return ShadowReplayCLI{}, errors.New("missing --inputs value")
	}
	if timeout.value <= 0 {
		return ShadowReplayCLI{}, errors.New("timeout must be positive")
	}
	cli := ShadowReplayCLI{Build: *build, Inputs: *inputs, Timeout: timeout.value}
	if expected.set {
		if expected.value <= 0 {
			return ShadowReplayCLI{}, errors.New("expected case count must be positive")
		}
		value := expected.value
		cli.Expected = &value
	}
	return cli, nil
}

// RunShadowReplayCLI parses flags, opens --inputs (or reads stdin) and runs
// Replay. It is the wiring-free backend for the future `app shadow-replay` case.
func RunShadowReplayCLI(args []string, stdin io.Reader) (ReplayReport, error) {
	cli, err := ParseShadowReplayFlags(args)
	if err != nil {
		return ReplayReport{}, err
	}
	opts := ShadowReplayOptions{Build: cli.Build, Timeout: cli.Timeout, Expected: cli.Expected}
	if cli.Inputs == "-" {
		opts.Inputs = stdin
	} else {
		file, err := os.Open(cli.Inputs)
		if err != nil {
			return ReplayReport{}, errors.New("open trace input")
		}
		defer file.Close()
		opts.Inputs = file
	}
	return ShadowReplay(opts)
}
