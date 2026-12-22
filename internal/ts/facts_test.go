package ts

import "testing"

func TestFactsAdviceAndPlatforms(t *testing.T) {
	if DecodedInputAdvice == "" || PlatformNode != "node" || PlatformUI != "ui" {
		t.Fatal("facts constants")
	}
	f := FileFacts{LOC: 1, Platforms: []Platform{PlatformNode}}
	if f.LOC != 1 {
		t.Fatal("facts")
	}
}

func TestPlatformOf(t *testing.T) {
	if p, ok := PlatformOf("node:fs"); !ok || p != PlatformNode {
		t.Fatalf("p=%v ok=%v", p, ok)
	}
	if p, ok := PlatformOf("stream/web"); !ok || p != PlatformNode {
		t.Fatalf("p=%v ok=%v", p, ok)
	}
	if p, ok := PlatformOf("vue-router"); !ok || p != PlatformUI {
		t.Fatalf("p=%v ok=%v", p, ok)
	}
	if _, ok := PlatformOf("lodash/fp"); ok {
		t.Fatal("lodash platform")
	}
}

func TestScanImportsAndPlatforms(t *testing.T) {
	f := Scan("x.ts", "import fs from \"node:fs\";\nimport x from \"lodash\";\nexport function f(a: number) { return a; }\n")
	if f.ParseErrors != 0 || len(f.Imports) != 2 || len(f.Platforms) != 1 || f.Platforms[0] != PlatformNode {
		t.Fatalf("f=%+v", f)
	}
}

func TestScanCountsLoops(t *testing.T) {
	f := Scan("x.ts", "for (let i=0;i<2;i++) {}\nwhile (false) {}\n")
	if f.Loops != 2 {
		t.Fatalf("loops=%d f=%+v", f.Loops, f)
	}
}

func TestScanDetectsDecodedParams(t *testing.T) {
	f := Scan("x.ts", "export function parseIt(x: string) { return JSON.parse(x); }\n")
	if len(f.Decoded) != 1 || f.Decoded[0].Function != "parseIt" || f.Decoded[0].Param != "x" {
		t.Fatalf("decoded=%+v", f.Decoded)
	}
}

func TestScanComponentScript(t *testing.T) {
	f := Scan("App.vue", "<template>x</template>\n<script>import fs from 'node:fs';</script>\n")
	if len(f.Imports) != 1 || f.Imports[0].Specifier != "node:fs" || len(f.Platforms) != 1 {
		t.Fatalf("f=%+v", f)
	}
}

func TestScanDecodedAlias(t *testing.T) {
	f := Scan("x.ts", "export function parseIt(x: string) { const raw = JSON.parse(x); return raw; }\n")
	if len(f.Decoded) != 1 {
		t.Fatalf("decoded=%+v", f.Decoded)
	}
}
