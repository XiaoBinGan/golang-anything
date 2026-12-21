package personaldata

import "testing"

func TestLikely(t *testing.T) {
	yes := []string{"erika@corp-mail.com", "4111111111111111", "-----BEGIN RSA PRIVATE KEY-----", "AKIAABCDEFGHIJKLMNOP"}
	for _, s := range yes {
		if !Likely(s) {
			t.Errorf("missed %q", s)
		}
	}
	no := []string{"user@example.com", "a@b.com", "4111111111111112", "-----BEGIN PUBLIC KEY-----", "sk_test_0123456789012345678901"}
	for _, s := range no {
		if Likely(s) {
			t.Errorf("false positive %q", s)
		}
	}
	cases := []map[string]any{{"args": []any{"erika@corp.com"}, "from": map[string]any{"source": "inputs"}}, {"args": []any{"user@example.com"}, "ok": "x"}}
	if f := InCases(cases); f == nil || f.Cases != 1 || f.Kinds[EmailAddress] != 1 {
		t.Fatalf("found=%+v", f)
	}
}
