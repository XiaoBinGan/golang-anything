package batchcheck

// RunMutationReplay checks a mutation trial's custom batch indexes with no
// float tolerance, the way upstream's run_mutation_replay does for a trial
// crate. The trial keeps its own copy of the recorded cases, so no recording
// override is needed here. Callers treat an error or an incomplete report as
// an invalid trial rather than a killed mutant.
func RunMutationReplay(crateDir string) ([]BatchDiff, error) {
	return Run(crateDir, 0)
}
