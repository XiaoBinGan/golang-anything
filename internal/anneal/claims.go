package anneal

// This file ports the bounded part of upstream evidence::Claim that Anneal's gate check
// attaches. A claim records what the check established, the strength of that evidence, what it
// was compared against, and what the proof rests on. Other evidence producers have richer
// claim kinds; Anneal only needs a verified proof and the three unknown outcomes.

// Level is the strength of a claim. Anneal either proves its statement or leaves it unknown.
type Level string

const (
	LevelUnknown Level = "unknown"
	LevelProven  Level = "proven"
)

func (l Level) String() string { return string(l) }

// Against names what a claim was checked against. Anneal checks the code against its spec.
type Against string

const AgainstSpec Against = "spec"

func (a Against) String() string { return string(a) }

// ClaimOutcome is what a claim says happened. It is distinct from Outcome, which is the
// verifier's classified run result: a failed run, for example, is a warning claim in report
// mode.
type ClaimOutcome string

const (
	ClaimPassed      ClaimOutcome = "passed"
	ClaimFailed      ClaimOutcome = "failed"
	ClaimUnsupported ClaimOutcome = "unsupported"
	ClaimWarning     ClaimOutcome = "warning"
	ClaimNotRun      ClaimOutcome = "not_run"
)

func (o ClaimOutcome) String() string { return string(o) }

// Claim is the evidence a gate check attaches to its result. Its fields are private so a
// caller reads the same outcome, level, scope, reason and assumptions the check built.
type Claim struct {
	id          string
	against     Against
	outcome     ClaimOutcome
	level       Level
	scope       string
	reason      string
	tool        string
	assumptions []string
}

func (c Claim) ID() string            { return c.id }
func (c Claim) Against() Against      { return c.against }
func (c Claim) Outcome() ClaimOutcome { return c.outcome }
func (c Claim) Level() Level          { return c.level }
func (c Claim) Scope() string         { return c.scope }
func (c Claim) Reason() string        { return c.reason }
func (c Claim) Tool() string          { return c.tool }
func (c Claim) Assumptions() []string { return append([]string(nil), c.assumptions...) }

// ProvenClaim is the claim attached to a verified Anneal result. It names the verifier and
// carries the proof's scope and assumptions.
func ProvenClaim(id string, proof *Proof) Claim {
	claim := Claim{
		id:      id,
		against: AgainstSpec,
		outcome: ClaimPassed,
		level:   LevelProven,
	}
	if proof == nil {
		return claim
	}
	claim.scope = proof.Scope()
	claim.tool = proof.Tool()
	claim.assumptions = proof.RestsOn()
	return claim
}

// UnsupportedClaim records that Anneal refused the code rather than judging it.
func UnsupportedClaim(id string, against Against, scope, reason string) Claim {
	return unknownClaim(id, against, ClaimUnsupported, scope, reason)
}

// WarningClaim records a failed proof in report mode, where the gate warns but passes.
func WarningClaim(id string, against Against, scope, reason string) Claim {
	return unknownClaim(id, against, ClaimWarning, scope, reason)
}

// NotRunClaim records that Anneal could not establish anything for this run.
func NotRunClaim(id string, against Against, scope, reason string) Claim {
	return unknownClaim(id, against, ClaimNotRun, scope, reason)
}

func unknownClaim(id string, against Against, outcome ClaimOutcome, scope, reason string) Claim {
	return Claim{
		id:      id,
		against: against,
		outcome: outcome,
		level:   LevelUnknown,
		scope:   scope,
		reason:  reason,
	}
}
