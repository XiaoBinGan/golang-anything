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
