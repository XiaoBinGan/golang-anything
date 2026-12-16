package profile

import (
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

func TestKotlinFacadeUnitMapsKtClassBackToFile(t *testing.T) {
	byKt := map[string]analyze.Unit{"M": {ID: "src/M.kt"}}
	u, ok := kotlinFacadeUnit(byKt, "MKt.java")
	if !ok || u.ID != "src/M.kt" {
		t.Fatalf("kotlinFacadeUnit(MKt.java) = (%+v, %v), want src/M.kt", u, ok)
	}
	if _, ok := kotlinFacadeUnit(byKt, "MKt.kt"); ok {
		t.Error("only a Kt.java class frame from JFR should map")
	}
	if _, ok := kotlinFacadeUnit(byKt, "OtherKt.java"); ok {
		t.Error("an unrelated facade must not map")
	}
}
