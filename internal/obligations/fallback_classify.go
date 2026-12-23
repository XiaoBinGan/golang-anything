// This file ports the classification step of upstream
// src/obligations/standing/fallbacks/classify.rs. A journal entry is refused by the original,
// already recorded, explained by the registry, or outside the registry. Refusal comes first, and
// anything uncertain stays outside: a rule that refuses, an unread site, or an unknown registry.
// Upstream asks an evidence Lens; the index-building and replay logic of that lens lives outside
// this port, so the Go form takes the same questions through FallbackLens.

package obligations

import (
	"encoding/json"
	"fmt"
	"sort"
)

// FallbackClassKind is one of the four conclusions about a fallback entry.
type FallbackClassKind string

// The fallback conclusions, in upstream Class order.
const (
	// FallbackRefused means the original refused the entry (non-zero exit, or a response outside
	// 2xx or absent): it says nothing about what the program must do.
	FallbackRefused FallbackClassKind = "refused"
	// FallbackRecorded means a recorded case has the same entry.
	FallbackRecorded FallbackClassKind = "recorded"
	// FallbackExplained means the registry reads it: a command or route the original declares.
	FallbackExplained FallbackClassKind = "explained"
	// FallbackOutside means neither recorded nor explained: served by the original, with nothing
	// that was read covering it.
	FallbackOutside FallbackClassKind = "outside"
)

// FallbackClass is what was concluded about one fallback entry. Class is the discriminant. By
// and Gains belong to FallbackExplained; Why belongs to FallbackOutside. The JSON shape matches
// upstream's internally tagged enum (`class` is kebab-case, and an explained entry keeps an
// empty `gains` array).
type FallbackClass struct {
	Class FallbackClassKind
	By    string
	Gains []string
	Why   string
}

// MarshalJSON writes the same tagged object as upstream serde Serialize.
func (c FallbackClass) MarshalJSON() ([]byte, error) {
	switch c.Class {
	case FallbackRefused, FallbackRecorded:
		return json.Marshal(struct {
			Class FallbackClassKind `json:"class"`
		}{c.Class})
	case FallbackExplained:
		gains := c.Gains
		if gains == nil {
			gains = []string{}
		}
		return json.Marshal(struct {
			Class FallbackClassKind `json:"class"`
			By    string            `json:"by"`
			Gains []string          `json:"gains"`
		}{c.Class, c.By, gains})
	case FallbackOutside:
		return json.Marshal(struct {
			Class FallbackClassKind `json:"class"`
			Why   string            `json:"why"`
		}{c.Class, c.Why})
	default:
		return nil, fmt.Errorf("unknown fallback class %q", c.Class)
	}
}

// JudgedFallback is a journal entry and what was concluded about it.
type JudgedFallback struct {
	ID    string
	Entry FallbackEntry
	Class FallbackClass
}

// Blocks reports whether the entry blocks while no waiver covers it: only an entry outside the
// registry blocks, as upstream Judged::blocks.
func (j JudgedFallback) Blocks() bool {
	return j.Class.Class == FallbackOutside
}

// CaseName is the name that `--inputs` gives this entry: fallback-<digest>.
func (j JudgedFallback) CaseName() string {
	return "fallback-" + j.Entry.Digest()
}

// FallbackCLIProbe is a command line the registry explains, under its in-memory case name.
type FallbackCLIProbe struct {
	Name string
	Args []string
}

// FallbackHTTPProbe is a request the registry explains, under its in-memory case name.
type FallbackHTTPProbe struct {
	Name   string
	Method string
	Target string
}

// FallbackLens answers the evidence questions classification needs. Upstream's concrete Lens
// reads recorded CLI/HTTP cases and the judgment indexes of commands, flags and routes; those
// readers live outside this port. Implementations must keep upstream's refusal-first contract:
// CLIExplained and HTTPExplained return an error explaining why the registry does not cover the
// line, and Gains returns only lines that would move at least one uncovered obligation.
type FallbackLens interface {
	// CLIRecorded reports a recorded CLI case with exactly these arguments, exit 0 and, when
	// stdin is non-nil, the same stdin length and digest.
	CLIRecorded(args []string, stdin *FallbackDigest) bool
	// HTTPRecorded reports a recorded HTTP case with this method, path (query included), a 2xx
	// response and the same body (no body matches no digest).
	HTTPRecorded(method, target string, body *FallbackDigest) bool
	// CLIExplained reports whether the registry explains the command line.
	CLIExplained(args []string) error
	// HTTPExplained returns the route when the registry explains the request, or an error why not.
	HTTPExplained(method, target string) (string, error)
	// Gains maps a probe name to the uncovered obligation ids that a case of that line would move
	// to matched. Lines that move none are absent.
	Gains(ledger *Ledger, uncovered map[string]bool, clis []FallbackCLIProbe, https []FallbackHTTPProbe) map[string][]string
}

// JudgeFallbacks classifies each entry. journal says they come from a journal the original may
// have refused: such an entry is counted without blocking when the original refused it. Entries
// of the stored file (journal false) never go through that refusal, because a hand may have
// written any status there and nothing is waived in the person's place. uncovered holds the
// obligation ids without a case; JudgeFallbacks asks the lens what each explained line would
// gain and sorts and deduplicates those ids.
func JudgeFallbacks(lens FallbackLens, ledger *Ledger, uncovered map[string]bool, entries []FallbackEntry, journal bool) []JudgedFallback {
	out := make([]JudgedFallback, 0, len(entries))
	for _, entry := range entries {
		out = append(out, JudgedFallback{
			ID:    entry.ID(),
			Entry: entry,
			Class: classifyFallback(lens, entry, journal),
		})
	}
	var clis []FallbackCLIProbe
	var https []FallbackHTTPProbe
	for _, judged := range out {
		if judged.Class.Class != FallbackExplained {
			continue
		}
		name := judged.CaseName()
		switch judged.Entry.Identity.Kind {
		case "cli":
			args := append([]string(nil), judged.Entry.Identity.Args...)
			clis = append(clis, FallbackCLIProbe{Name: name, Args: args})
		case "http":
			id := judged.Entry.Identity
			https = append(https, FallbackHTTPProbe{Name: name, Method: id.Method, Target: id.Path})
		}
	}
	if len(uncovered) == 0 || lens == nil || (len(clis) == 0 && len(https) == 0) {
		return out
	}
	gained := lens.Gains(ledger, uncovered, clis, https)
	for i := range out {
		if out[i].Class.Class != FallbackExplained {
			continue
		}
		found, ok := gained[out[i].CaseName()]
		if !ok {
			continue
		}
		found = append([]string(nil), found...)
		sort.Strings(found)
		unique := found[:0]
		for _, id := range found {
			if len(unique) == 0 || unique[len(unique)-1] != id {
				unique = append(unique, id)
			}
		}
		out[i].Class.Gains = unique
	}
	return out
}

func classifyFallback(lens FallbackLens, entry FallbackEntry, journal bool) FallbackClass {
	identity := entry.Identity
	// What is known only by its size is neither refused by the original (what it answered is
	// unknown), nor recorded, nor explained: outside, and only a waiver covers it.
	switch identity.Kind {
	case "skipped":
		return FallbackClass{Class: FallbackOutside, Why: fmt.Sprintf(
			"a fallback of %d bytes was too long to be journaled: nothing is known of it but its size; run again with a fresh journal, or waive it",
			identity.Bytes)}
	case "truncated":
		return FallbackClass{Class: FallbackOutside, Why: fmt.Sprintf(
			"the journal reached its bound after %d bytes: later fallbacks were not written; run again with a fresh journal, or waive it",
			identity.Bytes)}
	}
	if journal && !entry.Served() {
		return FallbackClass{Class: FallbackRefused}
	}
	switch identity.Kind {
	case "cli":
		if identity.Lossy {
			return FallbackClass{Class: FallbackOutside, Why: "an argument is not UTF-8: the line shown is not the line that ran, so no case can be matched to it or recorded from it"}
		}
		if lens != nil && lens.CLIRecorded(identity.Args, identity.Stdin) {
			return FallbackClass{Class: FallbackRecorded}
		}
		if lens != nil {
			if err := lens.CLIExplained(identity.Args); err == nil {
				return FallbackClass{Class: FallbackExplained, By: "a command line the registry reads", Gains: []string{}}
			} else {
				return FallbackClass{Class: FallbackOutside, Why: err.Error()}
			}
		}
	case "http":
		if lens != nil && lens.HTTPRecorded(identity.Method, identity.Path, identity.Body) {
			return FallbackClass{Class: FallbackRecorded}
		}
		if lens != nil {
			if route, err := lens.HTTPExplained(identity.Method, identity.Path); err == nil {
				return FallbackClass{Class: FallbackExplained, By: "route " + route, Gains: []string{}}
			} else {
				return FallbackClass{Class: FallbackOutside, Why: err.Error()}
			}
		}
	}
	return FallbackClass{Class: FallbackOutside, Why: "nothing is known of it"}
}
