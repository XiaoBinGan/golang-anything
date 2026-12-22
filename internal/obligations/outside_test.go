package obligations

import (
	"reflect"
	"testing"
)

func TestEffectWords(t *testing.T) {
	for _, tc := range []struct {
		effect Effect
		calls  int
		want   string
	}{
		{EffectFile, 1, "changes a file"},
		{EffectFile, 2, "change files"},
		{EffectNetwork, 1, "uses the network"},
		{EffectNetwork, 4, "use the network"},
		{EffectProcess, 1, "starts or signals a program"},
		{EffectProcess, 0, "start or signal programs"},
		{Effect(99), 1, ""},
	} {
		if got := tc.effect.Words(tc.calls); got != tc.want {
			t.Fatalf("Effect(%d).Words(%d) = %q, want %q", tc.effect, tc.calls, got, tc.want)
		}
	}
}

func TestCallModeWrites(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode CallMode
		want bool
	}{
		{"absent", CallMode{}, false},
		{"read", CallMode{Kind: CallModeWritten, Written: "r"}, false},
		{"read binary", CallMode{Kind: CallModeWritten, Written: "rb"}, false},
		{"empty literal", CallMode{Kind: CallModeWritten}, false},
		{"write", CallMode{Kind: CallModeWritten, Written: "w"}, true},
		{"append", CallMode{Kind: CallModeWritten, Written: "a"}, true},
		{"exclusive", CallMode{Kind: CallModeWritten, Written: "x"}, true},
		{"read write", CallMode{Kind: CallModeWritten, Written: "r+"}, true},
		{"computed", CallMode{Kind: CallModeComputed}, true},
		// Written only carries a literal; a stray value under another kind must not write.
		{"absent with text", CallMode{Written: "w"}, false},
	} {
		if got := tc.mode.Writes(); got != tc.want {
			t.Fatalf("%s: Writes() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestReachedFollowsHelperNamesFromTheStartingOwners(t *testing.T) {
	calls := []Call{
		{Owner: "f", Names: []string{"middle", "Box"}},
		{Owner: "middle", Names: []string{"gone"}},
		{Owner: "gone", Names: []string{"f"}}, // a cycle must terminate
		{Owner: "Box", Names: []string{"Box.drop"}},
		{Owner: "Box.drop"},
		{Owner: "unused", Names: []string{"gone"}},
	}
	got := Reached(calls, []string{"f", "f"})
	for _, owner := range []string{"f", "middle", "gone", "Box", "Box.drop"} {
		if !got[owner] {
			t.Errorf("%q should be reachable: %v", owner, got)
		}
	}
	if got["unused"] {
		t.Errorf("unused helper was reached: %v", got)
	}
	if len(got) != 5 {
		t.Fatalf("Reached returned %d owners, want 5: %v", len(got), got)
	}

	if got := Reached(calls, []string{"Box"}); got["middle"] || got["unused"] {
		t.Fatalf("reachability leaked outside Box's helpers: %v", got)
	}
	if got := Reached(calls, nil); len(got) != 0 {
		t.Fatalf("Reached without starts = %v, want empty", got)
	}
}

func TestReachedUsesCallNamesOnEveryCallOfAnOwner(t *testing.T) {
	calls := []Call{
		{Owner: "f", Names: []string{"a"}},
		{Owner: "f", Names: []string{"b"}},
		{Owner: "a", Names: []string{"c"}},
	}
	got := Reached(calls, []string{"f"})
	for _, owner := range []string{"f", "a", "b", "c"} {
		if !got[owner] {
			t.Fatalf("%q should be reachable: %v", owner, got)
		}
	}
}

func ptrTarget(target string) *string { return &target }

func TestOutsideEffectsKeepsOnlyReachedCallsAndDeduplicates(t *testing.T) {
	calls := []Call{
		{Owner: "f", Line: 2, Names: []string{"middle"}},
		{Owner: "middle", Line: 3, Names: []string{"gone"}},
		{Owner: "gone", Line: 4, Target: ptrTarget("fs.rmSync")},
		{Owner: "gone", Line: 4, Target: ptrTarget("fs.rmSync")}, // the same finding twice
		{Owner: "gone", Line: 5, Target: ptrTarget("fs.rmSync")},
		{Owner: "unused", Line: 1, Target: ptrTarget("fs.rmSync")},
	}
	reached := Reached(calls, []string{"f"})
	got := OutsideEffects(calls, reached, TSEffect)
	want := []Outside{
		{Owner: "gone", Line: 4, Effect: EffectFile, Call: "fs.rmSync"},
		{Owner: "gone", Line: 5, Effect: EffectFile, Call: "fs.rmSync"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("OutsideEffects = %+v, want %+v", got, want)
	}

	if got := OutsideEffects(calls, map[string]bool{}, TSEffect); len(got) != 0 {
		t.Fatalf("OutsideEffects included a call when nothing was reachable: %+v", got)
	}
	if got := OutsideEffects(calls, Reached(calls, []string{"unused"}), TSEffect); len(got) != 1 || got[0].Owner != "unused" {
		t.Fatalf("OutsideEffects with only unused reachable = %+v, want its one call", got)
	}
	if got := OutsideEffects(nil, nil, TSEffect); len(got) != 0 {
		t.Fatalf("OutsideEffects with no calls = %+v", got)
	}
}

func TestOutsideEffectsOrdersByOwnerLineEffectAndCall(t *testing.T) {
	calls := []Call{
		{Owner: "z", Line: 1, Target: ptrTarget("fs.rmSync")},
		{Owner: "a", Line: 3, Target: ptrTarget("fs.rmSync")},
		{Owner: "a", Line: 2, Target: ptrTarget("https.get")},
		{Owner: "a", Line: 2, Target: ptrTarget("child_process.spawn")},
		{Owner: "a", Line: 2, Target: ptrTarget("fs.rmSync")},
	}
	reached := map[string]bool{"a": true, "z": true}
	got := OutsideEffects(calls, reached, TSEffect)
	want := []Outside{
		{Owner: "a", Line: 2, Effect: EffectFile, Call: "fs.rmSync"},
		{Owner: "a", Line: 2, Effect: EffectNetwork, Call: "https.get"},
		{Owner: "a", Line: 2, Effect: EffectProcess, Call: "child_process.spawn"},
		{Owner: "a", Line: 3, Effect: EffectFile, Call: "fs.rmSync"},
		{Owner: "z", Line: 1, Effect: EffectFile, Call: "fs.rmSync"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("OutsideEffects order = %+v, want %+v", got, want)
	}
}

func TestTSEffectClassifiesCallsAndWriteModes(t *testing.T) {
	read := CallMode{Kind: CallModeWritten, Written: "r"}
	appendMode := CallMode{Kind: CallModeWritten, Written: "a"}
	writeMode := CallMode{Kind: CallModeWritten, Written: "w"}
	computed := CallMode{Kind: CallModeComputed}
	for _, tc := range []struct {
		target string
		mode   CallMode
		effect Effect
		want   bool
	}{
		{"fs.appendFileSync", CallMode{}, EffectFile, true},
		{"fs/promises.writeFile", CallMode{}, EffectFile, true},
		{"fs.promises.writeFile", CallMode{}, EffectFile, true},
		{"fs.promises.default.writeFile", CallMode{}, EffectFile, true},
		{"fs.default.writeFileSync", CallMode{}, EffectFile, true},
		{"fs.rmSync", CallMode{}, EffectFile, true},
		{"fs-extra.copy", CallMode{}, EffectFile, true},
		{"fs.copySync", CallMode{}, EffectFile, true},
		{"graceful-fs.createWriteStream", CallMode{}, EffectFile, true},
		{"fs.mkdtempSync", CallMode{}, EffectFile, true},
		{"fs.openSync", appendMode, EffectFile, true},
		{"fs.open", writeMode, EffectFile, true},
		{"fs.openSync", computed, EffectFile, true},
		{"fs.openSync", CallMode{}, 0, false},
		{"fs.openSync", read, 0, false},
		{"fs.readFileSync", CallMode{}, 0, false},
		{"fs.existsSync", CallMode{}, 0, false},
		{"child_process.execFileSync", CallMode{}, EffectProcess, true},
		{"child_process.spawn", CallMode{}, EffectProcess, true},
		{"child_process.fork", CallMode{}, EffectProcess, true},
		{"child_process.execFile", CallMode{}, EffectProcess, true},
		{"execa", CallMode{}, EffectProcess, true},
		{"cross-spawn.sync", CallMode{}, EffectProcess, true},
		{"https.get", CallMode{}, EffectNetwork, true},
		{"http.request", CallMode{}, EffectNetwork, true},
		{"http2.connect", CallMode{}, EffectNetwork, true},
		{"http.createServer", CallMode{}, EffectNetwork, true},
		{"net.connect", CallMode{}, EffectNetwork, true},
		{"net.createConnection", CallMode{}, EffectNetwork, true},
		{"tls.createServer", CallMode{}, EffectNetwork, true},
		{"dgram.createSocket", CallMode{}, EffectNetwork, true},
		{"axios.post", CallMode{}, EffectNetwork, true},
		{"node-fetch", CallMode{}, EffectNetwork, true},
		{"got.get", CallMode{}, EffectNetwork, true},
		{"undici.request", CallMode{}, EffectNetwork, true},
		{"fetch", CallMode{}, EffectNetwork, true},
		{"XMLHttpRequest", CallMode{}, EffectNetwork, true},
		{"WebSocket", CallMode{}, EffectNetwork, true},
		{"EventSource", CallMode{}, EffectNetwork, true},
		{"navigator.sendBeacon", CallMode{}, EffectNetwork, true},
		{"Bun.write", CallMode{}, EffectFile, true},
		{"Bun.spawn", CallMode{}, EffectProcess, true},
		{"Deno.writeTextFile", CallMode{}, EffectFile, true},
		{"Deno.remove", CallMode{}, EffectFile, true},
		{"Deno.open", appendMode, EffectFile, true},
		{"Deno.openSync", CallMode{}, 0, false},
		{"Deno.open", computed, EffectFile, true},
		{"Deno.readFile", CallMode{}, 0, false},
		{"Deno.connect", CallMode{}, EffectNetwork, true},
		{"Deno.serve", CallMode{}, EffectNetwork, true},
		{"Deno.listen", CallMode{}, EffectNetwork, true},
		{"Deno.Command", CallMode{}, EffectProcess, true},
		{"Deno.run", CallMode{}, EffectProcess, true},
		{"Deno.kill", CallMode{}, EffectProcess, true},
		{"process.kill", CallMode{}, EffectProcess, true},
		{"process.exit", CallMode{}, 0, false},
		{"unknown.writeFile", CallMode{}, 0, false},
		{"https.read", CallMode{}, 0, false},
	} {
		call := Call{Owner: "f", Target: ptrTarget(tc.target), Mode: tc.mode}
		got, ok := TSEffect(call)
		if ok != tc.want || (ok && got != tc.effect) {
			t.Errorf("TSEffect(%q, %+v) = (%v, %v), want (%v, %v)", tc.target, tc.mode, got, ok, tc.effect, tc.want)
		}
	}
	if got, ok := TSEffect(Call{}); ok {
		t.Fatalf("TSEffect without target = (%v, %v), want no effect", got, ok)
	}
}

func TestPythonEffectClassifiesCallsAndWriteModes(t *testing.T) {
	read := CallMode{Kind: CallModeWritten, Written: "rb"}
	appendMode := CallMode{Kind: CallModeWritten, Written: "a"}
	writeMode := CallMode{Kind: CallModeWritten, Written: "w"}
	computed := CallMode{Kind: CallModeComputed}
	for _, tc := range []struct {
		target string
		mode   CallMode
		effect Effect
		want   bool
	}{
		{"open", appendMode, EffectFile, true},
		{"open", writeMode, EffectFile, true},
		{"open", computed, EffectFile, true},
		{"open", CallMode{}, 0, false},
		{"open", read, 0, false},
		{"io.open", writeMode, EffectFile, true},
		{"gzip.open", appendMode, EffectFile, true},
		{"codecs.open", writeMode, EffectFile, true},
		{"pathlib.write_text", CallMode{}, EffectFile, true},
		{"pathlib.write_bytes", CallMode{}, EffectFile, true},
		{"pathlib.touch", CallMode{}, EffectFile, true},
		{"pathlib.open", writeMode, EffectFile, true},
		{"pathlib.open", read, 0, false},
		{"os.remove", CallMode{}, EffectFile, true},
		{"os.renames", CallMode{}, EffectFile, true},
		{"os.makedirs", CallMode{}, EffectFile, true},
		{"os.utime", CallMode{}, EffectFile, true},
		{"os.mkfifo", CallMode{}, EffectFile, true},
		{"os.path.join", CallMode{}, 0, false},
		{"os.system", CallMode{}, EffectProcess, true},
		{"os.popen", CallMode{}, EffectProcess, true},
		{"os.fork", CallMode{}, EffectProcess, true},
		{"os.kill", CallMode{}, EffectProcess, true},
		{"os.killpg", CallMode{}, EffectProcess, true},
		{"os.execv", CallMode{}, EffectProcess, true},
		{"os.spawnl", CallMode{}, EffectProcess, true},
		{"os.posix_spawn", CallMode{}, EffectProcess, true},
		{"shutil.copy", CallMode{}, EffectFile, true},
		{"shutil.copytree", CallMode{}, EffectFile, true},
		{"shutil.move", CallMode{}, EffectFile, true},
		{"shutil.rmtree", CallMode{}, EffectFile, true},
		{"shutil.make_archive", CallMode{}, EffectFile, true},
		{"shutil.unpack_archive", CallMode{}, EffectFile, true},
		{"shutil.which", CallMode{}, 0, false},
		{"tempfile.NamedTemporaryFile", CallMode{}, EffectFile, true},
		{"tempfile.mkstemp", CallMode{}, EffectFile, true},
		{"tempfile.mkdtemp", CallMode{}, EffectFile, true},
		{"tempfile.TemporaryDirectory", CallMode{}, EffectFile, true},
		{"tempfile.gettempdir", CallMode{}, 0, false},
		{"subprocess.run", CallMode{}, EffectProcess, true},
		{"subprocess.call", CallMode{}, EffectProcess, true},
		{"subprocess.check_call", CallMode{}, EffectProcess, true},
		{"subprocess.check_output", CallMode{}, EffectProcess, true},
		{"subprocess.Popen", CallMode{}, EffectProcess, true},
		{"subprocess.getoutput", CallMode{}, EffectProcess, true},
		{"subprocess.getstatusoutput", CallMode{}, EffectProcess, true},
		{"subprocess.list2cmdline", CallMode{}, 0, false},
		{"requests.get", CallMode{}, EffectNetwork, true},
		{"requests.post", CallMode{}, EffectNetwork, true},
		{"requests.Session", CallMode{}, EffectNetwork, true},
		{"requests.session", CallMode{}, EffectNetwork, true},
		{"httpx.Client", CallMode{}, EffectNetwork, true},
		{"httpx.AsyncClient", CallMode{}, EffectNetwork, true},
		{"aiohttp.get", CallMode{}, EffectNetwork, true},
		{"aiohttp.ClientSession", CallMode{}, EffectNetwork, true},
		{"urllib.request.urlopen", CallMode{}, EffectNetwork, true},
		{"urllib.request.urlretrieve", CallMode{}, EffectNetwork, true},
		{"urllib.parse.urlparse", CallMode{}, 0, false},
		{"urllib3.PoolManager", CallMode{}, EffectNetwork, true},
		{"urllib3.request", CallMode{}, EffectNetwork, true},
		{"http.client.HTTPConnection", CallMode{}, EffectNetwork, true},
		{"http.client.HTTPSConnection", CallMode{}, EffectNetwork, true},
		{"http.client.parse_headers", CallMode{}, 0, false},
		{"socket.socket", CallMode{}, EffectNetwork, true},
		{"socket.create_connection", CallMode{}, EffectNetwork, true},
		{"socket.create_server", CallMode{}, EffectNetwork, true},
		{"socket.getaddrinfo", CallMode{}, 0, false},
		{"smtplib.SMTP", CallMode{}, EffectNetwork, true},
		{"smtplib.SMTP_SSL", CallMode{}, EffectNetwork, true},
		{"ftplib.FTP", CallMode{}, EffectNetwork, true},
		{"ftplib.FTP_TLS", CallMode{}, EffectNetwork, true},
		{"unknown.write_text", CallMode{}, 0, false},
		{"remove", CallMode{}, 0, false},
	} {
		call := Call{Owner: "f", Target: ptrTarget(tc.target), Mode: tc.mode}
		got, ok := PythonEffect(call)
		if ok != tc.want || (ok && got != tc.effect) {
			t.Errorf("PythonEffect(%q, %+v) = (%v, %v), want (%v, %v)", tc.target, tc.mode, got, ok, tc.effect, tc.want)
		}
	}
	if got, ok := PythonEffect(Call{}); ok {
		t.Fatalf("PythonEffect without target = (%v, %v), want no effect", got, ok)
	}
}
