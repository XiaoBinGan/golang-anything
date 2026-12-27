package obligations

import "testing"

// CheckFor already built the ledger to decide whether the folder has anything to list. The
// standing read must use that ledger instead of analyzing every source file a second time. The
// distinct pointer makes a rebuilt ledger visible even when its contents are identical.
func TestStandingWorldUsesTheLedgerBuiltByCheck(t *testing.T) {
	ledger := &Ledger{}
	world, err := loadStandingWorldWithLedger(t.TempDir(), ledger)
	if err != nil {
		t.Fatalf("loadStandingWorldWithLedger: %v", err)
	}
	if world.Ledger != ledger {
		t.Fatal("the standing world rebuilt or copied the ledger it was given")
	}
}
