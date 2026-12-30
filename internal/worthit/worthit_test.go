package worthit

import (
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/profile"
)

func TestChoosePicksPortableHotUnit(t *testing.T) {
	r := Choose("/repo", profile.Report{Hot: []profile.Hot{{Function: "hot", Unit: "a.ts", Portable: true, Share: 80}}}, 1.5)
	if r.Verdict != "candidate" || r.Hottest == nil || r.Hottest.Unit != "a.ts" {
		t.Fatalf("result = %+v", r)
	}
	r = Choose("/repo", profile.Report{Hot: []profile.Hot{{Function: "hot", Unit: "a.ts", Portable: true, PortableReason: "state"}}}, 1.5)
	if r.Verdict != "skip" {
		t.Fatalf("blocked result = %+v", r)
	}
}
