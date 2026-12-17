package record

import (
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

func TestCSharpClassForUnitUsesTheReceiver(t *testing.T) {
	exports := []analyze.Export{{Name: "A", Receiver: "CodedOutputStream"}, {Name: "B", Receiver: "CodedOutputStream"}}
	if got := csharpClassForUnit([]string{"CodedOutputStream.ComputeSize.cs"}, exports); got != "CodedOutputStream" {
		t.Errorf("class = %q, want CodedOutputStream", got)
	}
	if got := csharpClassForUnit([]string{"Plain.cs"}, []analyze.Export{{Name: "A"}}); got != "Plain" {
		t.Errorf("no receiver: class = %q, want Plain", got)
	}
}
