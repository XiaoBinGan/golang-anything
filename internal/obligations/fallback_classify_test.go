package obligations

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

type fakeFallbackLens struct {
	cliRecorded   func(args []string, stdin *FallbackDigest) bool
	httpRecorded  func(method, target string, body *FallbackDigest) bool
	cliExplained  func(args []string) error
	httpExplained func(method, target string) (string, error)
	gains         func(ledger *Ledger, uncovered map[string]bool, clis []FallbackCLIProbe, https []FallbackHTTPProbe) map[string][]string
	asked         int
}

func (f *fakeFallbackLens) CLIRecorded(args []string, stdin *FallbackDigest) bool {
	f.asked++
	if f.cliRecorded == nil {
		return false
	}
	return f.cliRecorded(args, stdin)
}

func (f *fakeFallbackLens) HTTPRecorded(method, target string, body *FallbackDigest) bool {
	f.asked++
	if f.httpRecorded == nil {
		return false
	}
	return f.httpRecorded(method, target, body)
}

func (f *fakeFallbackLens) CLIExplained(args []string) error {
	f.asked++
	if f.cliExplained == nil {
		return errors.New("no CLI rule")
	}
	return f.cliExplained(args)
}

func (f *fakeFallbackLens) HTTPExplained(method, target string) (string, error) {
	f.asked++
	if f.httpExplained == nil {
		return "", errors.New("no route")
	}
	return f.httpExplained(method, target)
}

func (f *fakeFallbackLens) Gains(ledger *Ledger, uncovered map[string]bool, clis []FallbackCLIProbe, https []FallbackHTTPProbe) map[string][]string {
	if f.gains == nil {
		return nil
	}
	return f.gains(ledger, uncovered, clis, https)
}

func faultEntry(kind string, status *uint16) FallbackEntry {
	e := FallbackEntry{Identity: FallbackIdentity{Kind: kind, Bytes: 33, FNV: "0123456789abcdef"}, Status: status}
	if entryKind := kind; entryKind == "truncated" {
		e.Identity.Bytes = 4096
	}
	return e
}

func cliFallbackEntry(args ...string) FallbackEntry {
	return FallbackEntry{Identity: FallbackIdentity{Kind: "cli", Args: args}}
}

func httpFallbackEntry(method, path string) FallbackEntry {
	return FallbackEntry{Identity: FallbackIdentity{Kind: "http", Method: method, Path: path}}
}

func u16(v uint16) *uint16 { return &v }

func TestClassifyFallbackRefusalComesFirst(t *testing.T) {
	lens := &fakeFallbackLens{}
	refused := cliFallbackEntry("status")
	refused.Status = u16(2)
	judged := JudgeFallbacks(lens, nil, nil, []FallbackEntry{refused}, true)
	if len(judged) != 1 || judged[0].Class.Class != FallbackRefused {
		t.Fatalf("judged=%+v", judged)
	}
	if judged[0].Blocks() {
		t.Fatal("a refused entry must not block")
	}
	if lens.asked != 0 {
		t.Fatalf("refusal asked the lens %d times", lens.asked)
	}

	// The stored file never goes through the journal's refusal: a hand may have written any
	// status there. The served check is irrelevant to classification in that case.
	stored := JudgeFallbacks(lens, nil, nil, []FallbackEntry{refused}, false)
	if stored[0].Class.Class != FallbackOutside || !strings.Contains(stored[0].Class.Why, "no CLI rule") {
		t.Fatalf("stored=%+v", stored[0].Class)
	}
}

func TestClassifyFallbackUnreadableEntriesStayOutside(t *testing.T) {
	for _, tc := range []struct {
		kind string
		want string
	}{
		{"skipped", "too long to be journaled"},
		{"truncated", "journal reached its bound"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			lens := &fakeFallbackLens{}
			entry := faultEntry(tc.kind, u16(0))
			judged := JudgeFallbacks(lens, nil, nil, []FallbackEntry{entry}, true)
			class := judged[0].Class
			if class.Class != FallbackOutside || !strings.Contains(class.Why, tc.want) {
				t.Fatalf("class=%+v", class)
			}
			if lens.asked != 0 {
				t.Fatalf("unread entry asked the lens %d times", lens.asked)
			}
		})
	}
}

func TestClassifyFallbackCLIAndHTTP(t *testing.T) {
	servedCLI := cliFallbackEntry("serve", "--port", "0")
	servedCLI.Status = u16(0)
	lossy := servedCLI
	lossy.Identity.Lossy = true
	servedHTTP := httpFallbackEntry("GET", "/items?page=2")
	servedHTTP.Status = u16(200)

	var cliRecordedArgs, httpRecordedTarget string
	lens := &fakeFallbackLens{
		cliRecorded: func(args []string, stdin *FallbackDigest) bool {
			if cliRecordedArgs == "" {
				cliRecordedArgs = strings.Join(args, " ")
			}
			return reflect.DeepEqual(args, []string{"serve", "--port", "0"}) && stdin == nil
		},
		httpRecorded: func(method, target string, body *FallbackDigest) bool {
			if httpRecordedTarget == "" {
				httpRecordedTarget = method + " " + target
			}
			return method == "GET" && target == "/items?page=2" && body == nil
		},
		cliExplained: func(args []string) error {
			if reflect.DeepEqual(args, []string{"explain"}) {
				return nil
			}
			return errors.New("not a declared command: " + strings.Join(args, " "))
		},
		httpExplained: func(method, target string) (string, error) {
			if method == "POST" && target == "/items" {
				return "/items", nil
			}
			return "", errors.New("not a declared route: " + method + " " + target)
		},
	}
	entries := []FallbackEntry{
		servedCLI,
		func() FallbackEntry { e := cliFallbackEntry("explain"); e.Status = u16(0); return e }(),
		func() FallbackEntry { e := cliFallbackEntry("unknown"); e.Status = u16(0); return e }(),
		lossy,
		servedHTTP,
		func() FallbackEntry { e := httpFallbackEntry("POST", "/items"); e.Status = u16(201); return e }(),
		func() FallbackEntry { e := httpFallbackEntry("GET", "/gone"); e.Status = u16(200); return e }(),
	}
	judged := JudgeFallbacks(lens, nil, nil, entries, true)
	want := []FallbackClassKind{
		FallbackRecorded,
		FallbackExplained,
		FallbackOutside,
		FallbackOutside,
		FallbackRecorded,
		FallbackExplained,
		FallbackOutside,
	}
	for i, class := range want {
		if judged[i].Class.Class != class {
			t.Fatalf("entry %d: class=%+v want %s", i, judged[i].Class, class)
		}
	}
	if judged[0].Entry.ID() != judged[0].ID || judged[0].CaseName() != "fallback-"+judged[0].Entry.Digest() {
		t.Fatalf("id=%s case=%s entry=%s", judged[0].ID, judged[0].CaseName(), judged[0].Entry.ID())
	}
	if judged[1].Class.By != "a command line the registry reads" {
		t.Fatalf("cli explained by=%q", judged[1].Class.By)
	}
	if judged[2].Class.Why != "not a declared command: unknown" {
		t.Fatalf("cli outside why=%q", judged[2].Class.Why)
	}
	if !strings.Contains(judged[3].Class.Why, "not UTF-8") {
		t.Fatalf("lossy why=%q", judged[3].Class.Why)
	}
	if judged[5].Class.By != "route /items" {
		t.Fatalf("http explained by=%q", judged[5].Class.By)
	}
	if judged[6].Class.Why != "not a declared route: GET /gone" {
		t.Fatalf("http outside why=%q", judged[6].Class.Why)
	}
	if cliRecordedArgs != "serve --port 0" || httpRecordedTarget != "GET /items?page=2" {
		t.Fatalf("lens saw cli=%q http=%q", cliRecordedArgs, httpRecordedTarget)
	}
	for i, j := range judged {
		if j.Blocks() != (want[i] == FallbackOutside) {
			t.Fatalf("entry %d blocks=%v", i, j.Blocks())
		}
	}
}

func TestJudgeFallbacksGainsOnlyExplainedLines(t *testing.T) {
	ledger := &Ledger{}
	cli := cliFallbackEntry("serve")
	cli.Status = u16(0)
	http := httpFallbackEntry("POST", "/items")
	http.Status = u16(201)
	outside := cliFallbackEntry("other")
	outside.Status = u16(0)

	var gotCLIs []FallbackCLIProbe
	var gotHTTPs []FallbackHTTPProbe
	var gotLedger *Ledger
	var gotUncovered map[string]bool
	lens := &fakeFallbackLens{
		cliExplained: func(args []string) error {
			if reflect.DeepEqual(args, []string{"serve"}) {
				return nil
			}
			return errors.New("no rule")
		},
		httpExplained: func(method, target string) (string, error) {
			return "/items", nil
		},
		gains: func(l *Ledger, uncovered map[string]bool, clis []FallbackCLIProbe, https []FallbackHTTPProbe) map[string][]string {
			gotLedger = l
			gotUncovered = uncovered
			gotCLIs = clis
			gotHTTPs = https
			return map[string][]string{
				clis[0].Name:             {"command:z", "command:a", "command:a"},
				https[0].Name:            {"route:/items"},
				"fallback-not-explained": {"route:ignored"},
			}
		},
	}
	uncovered := map[string]bool{"command:a": true, "command:z": true, "route:/items": true}
	judged := JudgeFallbacks(lens, ledger, uncovered, []FallbackEntry{cli, outside, http}, true)
	if len(judged) != 3 {
		t.Fatalf("judged=%d", len(judged))
	}
	if gotLedger != ledger || !reflect.DeepEqual(gotUncovered, uncovered) {
		t.Fatal("gains received the wrong ledger or uncovered set")
	}
	if len(gotCLIs) != 1 || gotCLIs[0].Name != judged[0].CaseName() || !reflect.DeepEqual(gotCLIs[0].Args, []string{"serve"}) {
		t.Fatalf("cli probes=%+v", gotCLIs)
	}
	if len(gotHTTPs) != 1 || gotHTTPs[0].Name != judged[2].CaseName() || gotHTTPs[0].Method != "POST" || gotHTTPs[0].Target != "/items" {
		t.Fatalf("http probes=%+v", gotHTTPs)
	}
	if want := []string{"command:a", "command:z"}; !reflect.DeepEqual(judged[0].Class.Gains, want) {
		t.Fatalf("cli gains=%v want %v", judged[0].Class.Gains, want)
	}
	if want := []string{"route:/items"}; !reflect.DeepEqual(judged[2].Class.Gains, want) {
		t.Fatalf("http gains=%v want %v", judged[2].Class.Gains, want)
	}
	if judged[1].Class.Class != FallbackOutside || len(judged[1].Class.Gains) != 0 {
		t.Fatalf("outside class=%+v", judged[1].Class)
	}

	// No uncovered obligations: the lens is not asked at all.
	called := false
	lens.gains = func(*Ledger, map[string]bool, []FallbackCLIProbe, []FallbackHTTPProbe) map[string][]string {
		called = true
		return nil
	}
	judged = JudgeFallbacks(lens, ledger, map[string]bool{}, []FallbackEntry{cli, http}, true)
	if called {
		t.Fatal("gains computed with nothing uncovered")
	}
	if len(judged[0].Class.Gains) != 0 || len(judged[1].Class.Gains) != 0 {
		t.Fatalf("empty uncovered set produced gains: %+v %+v", judged[0].Class, judged[1].Class)
	}
}

func TestFallbackClassJSONMatchesTaggedEnum(t *testing.T) {
	cases := []struct {
		class FallbackClass
		want  string
	}{
		{FallbackClass{Class: FallbackRefused}, `{"class":"refused"}`},
		{FallbackClass{Class: FallbackRecorded}, `{"class":"recorded"}`},
		{FallbackClass{Class: FallbackExplained, By: "route /items"}, `{"class":"explained","by":"route /items","gains":[]}`},
		{FallbackClass{Class: FallbackExplained, By: "a command line the registry reads", Gains: []string{"command:a"}}, `{"class":"explained","by":"a command line the registry reads","gains":["command:a"]}`},
		{FallbackClass{Class: FallbackOutside, Why: "no rule"}, `{"class":"outside","why":"no rule"}`},
	}
	for _, tc := range cases {
		raw, err := json.Marshal(tc.class)
		if err != nil {
			t.Fatal(err)
		}
		if string(raw) != tc.want {
			t.Fatalf("json=%s want %s", raw, tc.want)
		}
	}
	if _, err := json.Marshal(FallbackClass{Class: "bogus"}); err == nil {
		t.Fatal("unknown class marshalled without an error")
	}
}
