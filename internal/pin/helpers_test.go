package pin

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func referenceMulberry32(seed uint32, n int) []uint32 {
	out := make([]uint32, 0, n)
	state := seed
	for i := 0; i < n; i++ {
		state += 0x6D2B79F5
		t := (state ^ (state >> 15)) * (state | 1)
		t ^= t + (t^t>>7)*(t|61)
		out = append(out, t^t>>14)
	}
	return out
}

func helperEnv(nowMS, seed, caseID string) []string {
	env := make([]string, 0, len(os.Environ())+4)
	for _, item := range os.Environ() {
		name, _, _ := strings.Cut(item, "=")
		if name == NowMS || name == Seed || name == Case || name == "TZ" {
			continue
		}
		env = append(env, item)
	}
	return append(env, NowMS+"="+nowMS, Seed+"="+seed, Case+"="+caseID, "TZ=UTC")
}

func TestJSHelperPinsClockAndRestartsGenerator(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on PATH")
	}
	script := InjectJS(`
pinCase(0)
const a = [Math.random(), Math.random(), Math.random()]
pinCase(1)
const b = Math.random()
console.log(JSON.stringify({
  a: a.map(x => x * 4294967296), b: b * 4294967296,
  now: Date.now(), date: new Date().getTime(), iso: new Date(0).toISOString(),
  called: typeof Date(), instance: new Date() instanceof Date,
  caseID: process.env.RUST_ANYTHING_CASE,
}))
`)
	cmd := exec.Command("node", "--input-type=module", "-e", script)
	cmd.Env = helperEnv("1700000000000", "7", "9")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node helper failed: %v\n%s", err, out)
	}
	var got struct {
		A        []float64 `json:"a"`
		B        float64   `json:"b"`
		Now      int64     `json:"now"`
		Date     int64     `json:"date"`
		ISO      string    `json:"iso"`
		Called   string    `json:"called"`
		Instance bool      `json:"instance"`
		CaseID   string    `json:"caseID"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("helper output: %v\n%s", err, out)
	}
	want := referenceMulberry32(7, 3)
	for i, value := range got.A {
		if uint32(value) != want[i] {
			t.Errorf("draw %d = %d, want %d", i, uint32(value), want[i])
		}
	}
	if uint32(got.B) != want[0] {
		t.Errorf("draw after pinCase(1) = %d, want the first draw %d", uint32(got.B), want[0])
	}
	if got.Now != 1_700_000_000_000 || got.Date != 1_700_000_000_000 {
		t.Errorf("clock = now %d, date %d; want 1700000000000", got.Now, got.Date)
	}
	if got.ISO != "1970-01-01T00:00:00.000Z" || got.Called != "string" || !got.Instance {
		t.Errorf("Date behaviour changed: iso=%q Date()=%s instanceof=%v", got.ISO, got.Called, got.Instance)
	}
	if got.CaseID != "1" {
		t.Errorf("RUST_ANYTHING_CASE = %q, want 1", got.CaseID)
	}
}

func TestPythonHelperPinsClockAndRestartsGenerator(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	script := InjectPython(`import datetime, json, random, time
random.seed(999)
a = [random.random(), random.random()]
random.seed(123)
bits = random.getrandbits(40)
random.seed(456)
c = random.random()
PIN_CASE(1)
d = random.random()
print(json.dumps({
  "a": a, "bits": bits, "c": c, "d": d,
  "seconds": time.time(), "nanos": time.time_ns(),
  "now": datetime.datetime.now().isoformat(),
  "utc": datetime.datetime.utcnow().isoformat(),
  "today": datetime.date.today().isoformat(),
  "caseID": os.environ["RUST_ANYTHING_CASE"],
}))
`)
	cmd := exec.Command("python3", "-c", script)
	cmd.Env = helperEnv("1700000000000", "7", "9")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("python helper failed: %v\n%s", err, out)
	}
	var got struct {
		A       []float64 `json:"a"`
		Bits    uint64    `json:"bits"`
		C       float64   `json:"c"`
		D       float64   `json:"d"`
		Seconds float64   `json:"seconds"`
		Nanos   int64     `json:"nanos"`
		Now     string    `json:"now"`
		UTC     string    `json:"utc"`
		Today   string    `json:"today"`
		CaseID  string    `json:"caseID"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("helper output: %v\n%s", err, out)
	}
	ref := referenceMulberry32(7, 5)
	wantBits := uint64(ref[2]) | uint64(ref[3]>>24)<<32
	for i, value := range got.A {
		want := float64(ref[i]) / 4294967296
		if value != want {
			t.Errorf("draw %d = %v, want %v", i, value, want)
		}
	}
	if got.Bits != wantBits {
		t.Errorf("getrandbits(40) = %d, want %d", got.Bits, wantBits)
	}
	if want := float64(ref[4]) / 4294967296; got.C != want {
		t.Errorf("random.seed reset the stream: draw = %v, want %v", got.C, want)
	}
	if want := float64(ref[0]) / 4294967296; got.D != want {
		t.Errorf("draw after PIN_CASE(1) = %v, want the first draw %v", got.D, want)
	}
	if got.Seconds != 1_700_000_000 || got.Nanos != 1_700_000_000_000_000_000 {
		t.Errorf("time = %v s, %d ns; want 1700000000 s", got.Seconds, got.Nanos)
	}
	wantTime := "2023-11-14T22:13:20"
	if got.Now != wantTime || got.UTC != wantTime || got.Today != "2023-11-14" {
		t.Errorf("datetime = %q, utc %q, today %q; want %q", got.Now, got.UTC, got.Today, wantTime)
	}
	if got.CaseID != "1" {
		t.Errorf("RUST_ANYTHING_CASE = %q, want 1", got.CaseID)
	}
}
