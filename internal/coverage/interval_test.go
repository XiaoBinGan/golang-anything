package coverage

import "testing"

func TestParseAndAuditInterval(t *testing.T) {
	iv, err := ParseInterval("f:0:-1:5")
	if err != nil || iv.Function != "f" || iv.Index != 0 || iv.Lower != -1 || iv.Upper != 5 {
		t.Fatalf("iv=%+v err=%v", iv, err)
	}
	if _, err := ParseInterval("bad"); err == nil {
		t.Fatal("bad interval accepted")
	}
}
