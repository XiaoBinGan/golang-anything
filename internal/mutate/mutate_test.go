package mutate

import "testing"

func TestMutantsChangesInteger(t *testing.T) {
	rs := Mutants("package port\nfunc F() int { return 2 }\n", 1)
	if len(rs) != 1 || rs[0] == "package port\nfunc F() int { return 2 }\n" {
		t.Fatalf("mutants = %v", rs)
	}
}
