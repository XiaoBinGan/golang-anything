package app

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

// TestShadowReplayHelper is both a normal test and the adapter process used by
// the replay tests. The parent invokes this test binary with:
//
//	-test.run=^TestShadowReplayHelper$ -- <mode> [extra]
func TestShadowReplayHelper(t *testing.T) {
	sep := -1
	for i, arg := range os.Args {
		if arg == "--" {
			sep = i
			break
		}
	}
	if sep < 0 || sep+1 >= len(os.Args) {
		return
	}
	mode := os.Args[sep+1]
	extra := os.Args[sep+2:]
	switch mode {
	case "missing":
		_ = readHelperInput()
		os.Exit(0)
	case "badjson":
		_ = readHelperInput()
		_, _ = io.WriteString(os.Stdout, "{not json}\n")
		os.Exit(0)
	case "dup":
		_ = readHelperInput()
		_, _ = io.WriteString(os.Stdout, "{\"check\":\"normalize\",\"value\":\"x\",\"value\":\"y\"}\n")
		os.Exit(0)
	case "badfields":
		_ = readHelperInput()
		_, _ = io.WriteString(os.Stdout, "{\"check\":\"normalize\",\"value\":\"x\",\"extra\":\"y\"}\n")
		os.Exit(0)
	case "badtype":
		_ = readHelperInput()
		_, _ = io.WriteString(os.Stdout, "{\"check\":\"normalize\",\"value\":123}\n")
		os.Exit(0)
	case "partial":
		_ = readHelperInput()
		_, _ = io.WriteString(os.Stdout, "{\"check\":\"normalize\"}")
		os.Exit(0)
	case "hang":
		time.Sleep(10 * time.Second)
		os.Exit(0)
	case "env":
		_ = readHelperInput()
		present := []string{}
		for _, key := range []string{"PATH", "SystemRoot", "WINDIR"} {
			if _, ok := os.LookupEnv(key); ok {
				present = append(present, key)
			}
		}
		allowed := map[string]bool{"PATH": true, "SystemRoot": true, "WINDIR": true}
		extras := []string{}
		for _, entry := range os.Environ() {
			key := strings.SplitN(entry, "=", 2)[0]
			if !allowed[key] {
				extras = append(extras, key)
			}
		}
		value := strings.Join(present, ",") + "|" + strings.Join(extras, ",")
		writeHelper(struct {
			Check string `json:"check"`
			Value string `json:"value"`
		}{"env", value})
		writeHelper(struct {
			Call    string `json:"call"`
			Request string `json:"request"`
		}{"model", ""})
		_ = readHelperReply()
		writeHelper(struct {
			Output string `json:"output"`
		}{""})
		os.Exit(0)
	case "fresh":
		// The marker exists for the lifetime of this adapter process. A reused
		// process would see it on the second case; a fresh process starts clean.
		if len(extra) == 0 {
			os.Exit(2)
		}
		marker, err := os.OpenFile(extra[0], os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			os.Exit(4)
		}
		_ = marker.Close()
		_ = readHelperInput()
		writeHelper(struct {
			Check string `json:"check"`
			Value string `json:"value"`
		}{"c", "1"})
		writeHelper(struct {
			Call    string `json:"call"`
			Request string `json:"request"`
		}{"api", "i"})
		_ = readHelperReply()
		writeHelper(struct {
			Output string `json:"output"`
		}{"r"})
		_ = os.Remove(extra[0])
		os.Exit(0)
	}

	input := readHelperInput()
	trimmed := strings.TrimSpace(input)
	switch mode {
	case "driftcall", "driftoutput", "extra", "exitfail", "afteroutput":
		writeHelper(struct {
			Check string `json:"check"`
			Value string `json:"value"`
		}{"normalize", trimmed})
		request := trimmed
		if mode == "driftcall" {
			request = trimmed + "-WRONG"
		}
		writeHelper(struct {
			Call    string `json:"call"`
			Request string `json:"request"`
		}{"model", request})
		reply := readHelperReply()
		writeHelper(struct {
			Output string `json:"output"`
		}{reply})
		switch mode {
		case "driftcall":
			os.Exit(0)
		case "driftoutput":
			os.Exit(0)
		case "extra":
			_, _ = io.WriteString(os.Stdout, "x")
			os.Exit(0)
		case "exitfail":
			os.Exit(3)
		case "afteroutput":
			time.Sleep(10 * time.Second)
			os.Exit(0)
		}
	case "driftoutputvalue":
		writeHelper(struct {
			Check string `json:"check"`
			Value string `json:"value"`
		}{"normalize", trimmed})
		writeHelper(struct {
			Call    string `json:"call"`
			Request string `json:"request"`
		}{"model", trimmed})
		reply := readHelperReply()
		writeHelper(struct {
			Output string `json:"output"`
		}{reply + "-WRONG"})
		os.Exit(0)
	default: // "ok": check, call, wait for reply, output the reply.
		writeHelper(struct {
			Check string `json:"check"`
			Value string `json:"value"`
		}{"normalize", trimmed})
		writeHelper(struct {
			Call    string `json:"call"`
			Request string `json:"request"`
		}{"model", trimmed})
		reply := readHelperReply()
		writeHelper(struct {
			Output string `json:"output"`
		}{reply})
		os.Exit(0)
	}
}

var helperStdin = bufio.NewReader(os.Stdin)

func readHelperLine() string {
	line, err := helperStdin.ReadString('\n')
	if err != nil && line == "" {
		os.Exit(2)
	}
	return line
}

func readHelperInput() string {
	var frame struct {
		Input string `json:"input"`
	}
	if err := json.Unmarshal([]byte(readHelperLine()), &frame); err != nil {
		os.Exit(2)
	}
	return frame.Input
}

func readHelperReply() string {
	var frame struct {
		Reply string `json:"reply"`
	}
	if err := json.Unmarshal([]byte(readHelperLine()), &frame); err != nil {
		os.Exit(2)
	}
	return frame.Reply
}

func writeHelper(v any) {
	if err := writeReplayFrame(os.Stdout, v); err != nil {
		os.Exit(2)
	}
}

func shellQuoteTest(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t'\"\\|&;<>$`#") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func helperBuild(t *testing.T, mode string, extra ...string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	parts := []string{shellQuoteTest(exe), "-test.run=^TestShadowReplayHelper$", "--", mode}
	for _, arg := range extra {
		parts = append(parts, shellQuoteTest(arg))
	}
	return strings.Join(parts, " ")
}

func traceJSON(t *testing.T, trace ReplayTrace) string {
	t.Helper()
	if err := trace.Validate(); err != nil {
		t.Fatalf("test trace invalid: %v", err)
	}
	raw, err := json.Marshal(trace)
	if err != nil {
		t.Fatalf("marshal trace: %v", err)
	}
	return string(raw)
}

func echoTrace(input, reply string) ReplayTrace {
	trimmed := strings.TrimSpace(input)
	return ReplayTrace{
		Input: input,
		Events: []ReplayEvent{
			{Kind: ReplayCheck, Name: "normalize", Value: trimmed},
			{Kind: ReplayCall, Name: "model", Request: trimmed, Reply: reply},
		},
		Output: reply,
	}
}

func TestSplitShadowCommand(t *testing.T) {
	positive := []struct {
		line string
		want []string
	}{
		{`python3 -I adapter.py`, []string{"python3", "-I", "adapter.py"}},
		{`python3 -I "a b"`, []string{"python3", "-I", "a b"}},
		{`cmd 'single quoted' "double quoted"`, []string{"cmd", "single quoted", "double quoted"}},
		{"cmd \"a \\\"b\\\" \\\\c \\$d \\`e\"", []string{"cmd", "a \"b\" \\c $d `e"}},
		{`cmd a\ b`, []string{"cmd", "a b"}},
		{`cmd '' ""`, []string{"cmd", "", ""}},
		{`cmd 'literal $(no) | >'`, []string{"cmd", "literal $(no) | >"}},
		{`cmd arg # trailing comment`, []string{"cmd", "arg"}},
		{`cmd "unterminated $x allowed"`, []string{"cmd", "unterminated $x allowed"}},
	}
	for _, tc := range positive {
		got, err := SplitShadowCommand(tc.line)
		if err != nil {
			t.Fatalf("SplitShadowCommand(%q) error: %v", tc.line, err)
		}
		if fmt.Sprintf("%q", got) != fmt.Sprintf("%q", tc.want) {
			t.Fatalf("SplitShadowCommand(%q) = %q, want %q", tc.line, got, tc.want)
		}
	}
	negative := []string{
		``, `   `, `cmd "unterminated`, `cmd 'unterminated`, `cmd a | b`, `cmd a; b`,
		`cmd > out`, `cmd < in`, `cmd a & b`, `cmd $(evil)`, `cmd ` + "`evil`",
		`cmd "$(evil)"`, "cmd \"`evil`\"",
	}
	for _, line := range negative {
		if args, err := SplitShadowCommand(line); err == nil {
			t.Errorf("SplitShadowCommand(%q) = %q, want error", line, args)
		}
	}
}

func TestReplayTraceStrictParsing(t *testing.T) {
	valid := traceJSON(t, echoTrace(" x ", " y "))
	if trace, err := ParseReplayTrace([]byte(valid)); err != nil {
		t.Fatalf("valid trace rejected: %v", err)
	} else if len(trace.Events) != 2 || trace.Events[1].Kind != ReplayCall {
		t.Fatalf("unexpected parsed trace: %#v", trace)
	}
	if trace, err := ParseReplayTrace([]byte(valid + "\n")); err != nil || trace.Output != " y " {
		t.Fatalf("newline-terminated trace rejected: %v", err)
	}
	roundTrip, err := json.Marshal(echoTrace(" x ", " y "))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(roundTrip) != `{"input":" x ","events":[{"check":"normalize","value":"x"},{"call":"model","request":"x","reply":" y "}],"output":" y "}` {
		t.Fatalf("unexpected wire JSON: %s", roundTrip)
	}

	negative := []struct {
		name string
		raw  string
	}{
		{"empty object", `{}`},
		{"missing input", `{"events":[{"call":"c","request":"r","reply":"p"}],"output":"o"}`},
		{"null input", `{"input":null,"events":[{"call":"c","request":"r","reply":"p"}],"output":"o"}`},
		{"unknown top field", `{"input":"a","events":[{"call":"c","request":"r","reply":"p"}],"output":"o","extra":1}`},
		{"events null", `{"input":"a","events":null,"output":"o"}`},
		{"events not array", `{"input":"a","events":{},"output":"o"}`},
		{"unknown event field", `{"input":"a","events":[{"call":"c","request":"r","reply":"p","extra":"x"}],"output":"o"}`},
		{"mixed event fields", `{"input":"a","events":[{"call":"c","request":"r","reply":"p","check":"n","value":"v"}],"output":"o"}`},
		{"short call", `{"input":"a","events":[{"call":"c","request":"r"}],"output":"o"}`},
		{"wrong check shape", `{"input":"a","events":[{"call":"c","value":"v"}],"output":"o"}`},
		{"call value not string", `{"input":"a","events":[{"call":"c","request":"r","reply":1}],"output":"o"}`},
		{"event not object", `{"input":"a","events":[["call","c"]],"output":"o"}`},
		{"trailing json", valid + ` {}`},
		{"invalid UTF-8", "{\"input\":\"a\xff\",\"events\":[{\"call\":\"c\",\"request\":\"r\",\"reply\":\"p\"}],\"output\":\"o\"}"},
		{"duplicate top key", `{"input":"a","input":"b","events":[{"call":"c","request":"r","reply":"p"}],"output":"o"}`},
		{"duplicate event key", `{"input":"a","events":[{"call":"c","request":"r","reply":"p","reply":"q"}],"output":"o"}`},
		{"no events", `{"input":"a","events":[],"output":"o"}`},
		{"no call", `{"input":"a","events":[{"check":"n","value":"v"}],"output":"o"}`},
		{"blank call name", `{"input":"a","events":[{"call":"  ","request":"r","reply":"p"}],"output":"o"}`},
		{"blank check name", `{"input":"a","events":[{"check":"\t","value":"v"},{"call":"c","request":"r","reply":"p"}],"output":"o"}`},
	}
	for _, tc := range negative {
		if _, err := ParseReplayTrace([]byte(tc.raw)); err == nil {
			t.Errorf("%s: accepted invalid trace", tc.name)
		}
	}

	many := make([]ReplayEvent, ShadowReplayMaxEvents+1)
	for i := range many {
		many[i] = ReplayEvent{Kind: ReplayCall, Name: "c", Request: "r", Reply: "p"}
	}
	overEvents := ReplayTrace{Input: "a", Events: many, Output: "o"}
	if err := overEvents.Validate(); err == nil {
		t.Fatalf("accepted %d events", len(many))
	}
	maxTrace := ReplayTrace{Input: "a", Events: many[:ShadowReplayMaxEvents], Output: "o"}
	if err := maxTrace.Validate(); err != nil {
		t.Fatalf("rejected %d events: %v", ShadowReplayMaxEvents, err)
	}
	tooBig := echoTrace("a", "b")
	tooBig.Input = strings.Repeat("x", ShadowReplayLimit)
	if err := tooBig.Validate(); err == nil {
		t.Fatalf("accepted an oversized payload")
	}
	empty := ReplayTrace{Input: "a", Events: nil, Output: "o"}
	if err := empty.Validate(); err == nil {
		t.Fatalf("accepted empty events")
	}
}

func TestShadowReplayPasses(t *testing.T) {
	trace := echoTrace(" x ", " y ")
	raw := traceJSON(t, trace) + "\n"
	expected := 1
	report, err := ShadowReplay(ShadowReplayOptions{
		Build: helperBuild(t, "ok"), Inputs: strings.NewReader(raw),
		Timeout: 5 * time.Second, Expected: &expected,
	})
	if err != nil {
		t.Fatalf("replay error: %v", err)
	}
	if report.Cases != 1 || report.Matched != 1 || report.RepliesSent != 1 || len(report.Failures) != 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
}

func TestShadowReplayFreshProcessPerCase(t *testing.T) {
	marker := t.TempDir() + "/process-marker"
	trace := ReplayTrace{
		Input: "secret-input",
		Events: []ReplayEvent{
			{Kind: ReplayCheck, Name: "c", Value: "1"},
			{Kind: ReplayCall, Name: "api", Request: "i", Reply: "r"},
		},
		Output: "r",
	}
	raw := traceJSON(t, trace) + "\n" + traceJSON(t, trace) + "\n"
	expected := 2
	report, err := ShadowReplay(ShadowReplayOptions{
		Build: helperBuild(t, "fresh", marker), Inputs: strings.NewReader(raw),
		Timeout: 5 * time.Second, Expected: &expected,
	})
	if err != nil {
		t.Fatalf("replay error: %v", err)
	}
	if report.Cases != 2 || report.Matched != 2 || report.RepliesSent != 2 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("process marker still exists after replay: %v", err)
	}
}

func TestShadowReplayEnvironmentIsMinimal(t *testing.T) {
	t.Setenv("SHADOW_REPLAY_SECRET", "must-not-leak")
	present := []string{}
	for _, key := range []string{"PATH", "SystemRoot", "WINDIR"} {
		if _, ok := os.LookupEnv(key); ok {
			present = append(present, key)
		}
	}
	want := strings.Join(present, ",") + "|"
	trace := ReplayTrace{
		Input: "x",
		Events: []ReplayEvent{
			{Kind: ReplayCheck, Name: "env", Value: want},
			{Kind: ReplayCall, Name: "model", Request: "", Reply: ""},
		},
		Output: "",
	}
	report, err := ShadowReplay(ShadowReplayOptions{
		Build: helperBuild(t, "env"), Inputs: strings.NewReader(traceJSON(t, trace) + "\n"),
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("replay error: %v", err)
	}
	if report.Matched != 1 || len(report.Failures) != 0 {
		t.Fatalf("environment filter failed: %+v", report)
	}
}

func TestShadowReplayDivergenceOmitsValues(t *testing.T) {
	secretTrace := ReplayTrace{
		Input: "secret-input-value",
		Events: []ReplayEvent{
			{Kind: ReplayCheck, Name: "normalize", Value: "secret-input-value"},
			{Kind: ReplayCall, Name: "model", Request: "secret-input-value", Reply: "secret-reply-value"},
		},
		Output: "secret-reply-value",
	}
	rawTrace := traceJSON(t, secretTrace) + "\n"
	secrets := []string{"secret-input-value", "secret-reply-value"}

	cases := []struct {
		mode      string
		reason    string
		step      int
		replies   int
		firstDiff int
		hasByte   bool
	}{
		{"driftcall", "request", 2, 0, len("secret-input-value"), true},
		{"driftoutputvalue", "output", 3, 1, len("secret-reply-value"), true},
	}
	for _, tc := range cases {
		report, err := ShadowReplay(ShadowReplayOptions{
			Build: helperBuild(t, tc.mode), Inputs: strings.NewReader(rawTrace),
			Timeout: 5 * time.Second,
		})
		if err != nil {
			t.Fatalf("%s: replay error: %v", tc.mode, err)
		}
		if report.Cases != 1 || report.Matched != 0 || report.RepliesSent != tc.replies || len(report.Failures) != 1 {
			t.Fatalf("%s: unexpected report: %+v", tc.mode, report)
		}
		failure := report.Failures[0]
		if failure.Case != 1 || failure.Step != tc.step || failure.Reason != tc.reason {
			t.Fatalf("%s: unexpected failure: %+v", tc.mode, failure)
		}
		if !tc.hasByte || failure.FirstDifferentByte == nil || *failure.FirstDifferentByte != tc.firstDiff {
			t.Fatalf("%s: first differing byte = %v, want %d", tc.mode, failure.FirstDifferentByte, tc.firstDiff)
		}
		encoded, err := json.Marshal(report)
		if err != nil {
			t.Fatalf("marshal report: %v", err)
		}
		for _, secret := range secrets {
			if strings.Contains(string(encoded), secret) {
				t.Fatalf("%s: report leaked %q: %s", tc.mode, secret, encoded)
			}
		}
		if strings.Contains(failure.Error(), "secret") {
			t.Fatalf("%s: failure error leaked a value: %s", tc.mode, failure.Error())
		}
	}
}

func TestShadowReplayProtocolFailures(t *testing.T) {
	trace := echoTrace(" x ", " y ")
	raw := traceJSON(t, trace) + "\n"
	cases := []struct {
		mode    string
		reason  string
		step    int
		replies int
	}{
		{"missing", "missing frame", 1, 0},
		{"badjson", "invalid frame", 1, 0},
		{"dup", "invalid frame", 1, 0},
		{"partial", "invalid frame", 1, 0},
		{"badfields", "unexpected fields", 1, 0},
		{"badtype", "protocol", 1, 0},
		{"extra", "extra output", 3, 1},
		{"exitfail", "exit", 0, 1},
		{"hang", "timeout", 0, 0},
		{"afteroutput", "timeout", 0, 1},
	}
	for _, tc := range cases {
		timeout := 5 * time.Second
		if tc.mode == "hang" || tc.mode == "afteroutput" {
			timeout = 200 * time.Millisecond
		}
		report, err := ShadowReplay(ShadowReplayOptions{
			Build: helperBuild(t, tc.mode), Inputs: strings.NewReader(raw),
			Timeout: timeout,
		})
		if err != nil {
			t.Fatalf("%s: replay error: %v", tc.mode, err)
		}
		if report.Cases != 1 || report.Matched != 0 || report.RepliesSent != tc.replies || len(report.Failures) != 1 {
			t.Fatalf("%s: unexpected report: %+v", tc.mode, report)
		}
		failure := report.Failures[0]
		if failure.Case != 1 || failure.Step != tc.step || failure.Reason != tc.reason || failure.FirstDifferentByte != nil {
			t.Fatalf("%s: failure = %+v, want reason %q step %d", tc.mode, failure, tc.reason, tc.step)
		}
	}
}

func TestShadowReplayLaunchFailure(t *testing.T) {
	trace := echoTrace(" x ", " y ")
	report, err := ShadowReplay(ShadowReplayOptions{
		Build:  "/definitely/missing/shadow-replay-adapter",
		Inputs: strings.NewReader(traceJSON(t, trace) + "\n"), Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("replay error: %v", err)
	}
	if report.Cases != 1 || report.Matched != 0 || report.RepliesSent != 0 || len(report.Failures) != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	failure := report.Failures[0]
	if failure.Reason != "launch" || failure.Step != 0 || failure.FirstDifferentByte != nil {
		t.Fatalf("unexpected launch failure: %+v", failure)
	}
}

func TestShadowReplayInputAndCountErrors(t *testing.T) {
	valid := traceJSON(t, echoTrace(" x ", " y ")) + "\n"
	build := helperBuild(t, "ok")
	one, two := 1, 2
	cases := []struct {
		name     string
		build    string
		inputs   io.Reader
		timeout  time.Duration
		expected *int
	}{
		{"empty build", "  ", strings.NewReader(valid), 5 * time.Second, nil},
		{"bad timeout", build, strings.NewReader(valid), 0, nil},
		{"nil inputs", build, nil, 5 * time.Second, nil},
		{"zero expected", build, strings.NewReader(valid), 5 * time.Second, new(int)},
		{"negative expected", build, strings.NewReader(valid), 5 * time.Second, &[]int{-1}[0]},
		{"empty input", build, strings.NewReader(""), 5 * time.Second, nil},
		{"empty with expected", build, strings.NewReader(""), 5 * time.Second, &one},
		{"missing tail", build, strings.NewReader(valid), 5 * time.Second, &two},
		{"extra trace", build, strings.NewReader(valid + valid), 5 * time.Second, &one},
		{"no final newline", build, strings.NewReader(strings.TrimSuffix(valid, "\n")), 5 * time.Second, nil},
		{"invalid trace", build, strings.NewReader("{}\n"), 5 * time.Second, nil},
		{"overlong line", build, strings.NewReader(strings.Repeat("a", ShadowReplayLimit) + "\n"), 5 * time.Second, nil},
		{"overlong unterminated", build, strings.NewReader(strings.Repeat("a", ShadowReplayLimit+1)), 5 * time.Second, nil},
		{"truncated line after valid", build, strings.NewReader(valid + "{}"), 5 * time.Second, nil},
	}
	for _, tc := range cases {
		if _, err := ShadowReplay(ShadowReplayOptions{
			Build: tc.build, Inputs: tc.inputs, Timeout: tc.timeout, Expected: tc.expected,
		}); err == nil {
			t.Errorf("%s: expected an error", tc.name)
		}
	}
	// Invalid trace errors must not echo recorded values either.
	errInput := `{"input":"secret-parse-value","events":[],"output":"o"}` + "\n"
	_, err := ShadowReplay(ShadowReplayOptions{
		Build: build, Inputs: strings.NewReader(errInput), Timeout: 5 * time.Second,
	})
	if err == nil || strings.Contains(err.Error(), "secret-parse-value") {
		t.Fatalf("invalid trace error = %v", err)
	}
}

func TestParseShadowReplayFlags(t *testing.T) {
	cli, err := ParseShadowReplayFlags([]string{
		"--build", `python3 -I "adapter path.py"`, "--inputs", "traces.jsonl",
		"--expected", "2", "--timeout", "1.5",
	})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cli.Build != `python3 -I "adapter path.py"` || cli.Inputs != "traces.jsonl" ||
		cli.Timeout != 1500*time.Millisecond || cli.Expected == nil || *cli.Expected != 2 {
		t.Fatalf("unexpected cli: %+v", cli)
	}
	defaults, err := ParseShadowReplayFlags([]string{"--build", "adapter"})
	if err != nil {
		t.Fatalf("default parse: %v", err)
	}
	if defaults.Inputs != "-" || defaults.Timeout != ShadowReplayDefaultTimeout || defaults.Expected != nil {
		t.Fatalf("unexpected defaults: %+v", defaults)
	}
	withDuration, err := ParseShadowReplayFlags([]string{"--build", "adapter", "--timeout=250ms", "--expected=3"})
	if err != nil || withDuration.Timeout != 250*time.Millisecond || *withDuration.Expected != 3 {
		t.Fatalf("duration parse: %+v, %v", withDuration, err)
	}
	bad := [][]string{
		{}, {"--build"}, {"--build", ""}, {"--build", "a", "--expected", "0"},
		{"--build", "a", "--expected", "-1"}, {"--build", "a", "--timeout", "0"},
		{"--build", "a", "--timeout", "-1"}, {"--build", "a", "--timeout", "NaN"},
		{"--build", "a", "--timeout", "nope"}, {"--build", "a", "extra"},
		{"--build", "a", "--unknown", "x"}, {"--build", "a", "--inputs", ""},
	}
	for _, args := range bad {
		if _, err := ParseShadowReplayFlags(args); err == nil {
			t.Errorf("ParseShadowReplayFlags(%q) succeeded, want error", args)
		}
	}
}

func TestRunShadowReplayCLIReadsStdinAndFile(t *testing.T) {
	raw := traceJSON(t, echoTrace(" x ", " y ")) + "\n"
	args := []string{"--build", helperBuild(t, "ok"), "--expected", "1", "--timeout", "5"}
	report, err := RunShadowReplayCLI(args, strings.NewReader(raw))
	if err != nil {
		t.Fatalf("stdin run: %v", err)
	}
	if report.Cases != 1 || report.Matched != 1 || report.RepliesSent != 1 {
		t.Fatalf("unexpected stdin report: %+v", report)
	}
	path := t.TempDir() + "/traces.jsonl"
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("write trace file: %v", err)
	}
	report, err = RunShadowReplayCLI([]string{"--build", helperBuild(t, "ok"), "--inputs", path}, nil)
	if err != nil {
		t.Fatalf("file run: %v", err)
	}
	if report.Cases != 1 || report.Matched != 1 {
		t.Fatalf("unexpected file report: %+v", report)
	}
	if _, err := RunShadowReplayCLI([]string{"--build", helperBuild(t, "ok"), "--inputs", path + ".missing"}, nil); err == nil {
		t.Fatalf("missing trace file succeeded")
	}
}
