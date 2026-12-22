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
