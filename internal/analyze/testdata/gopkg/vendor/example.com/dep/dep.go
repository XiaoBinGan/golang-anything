package dep

// VendorOnly lives in vendor and must not appear in the plan.
func VendorOnly(x int) int { return x }
