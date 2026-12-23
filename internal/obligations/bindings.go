// This file ports the strict reader of upstream src/obligations/evidence/bindings.rs:
// rust/obligations-bindings.toml, where a person binds recorded cases to obligations that no
// automatic evidence rule can match. A faulty file is refused as a whole and lists every fault:
// a wrong binding would make an obligation look covered. The automatic rule indexes that supply
// case references and coverage stay outside this bounded port.

package obligations

import (
	"fmt"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cache"
)

// BindingsFile is the file of declared bindings, from the repository root.
const BindingsFile = "rust/obligations-bindings.toml"

var bindingsKeys = map[string]bool{"obligation": true, "cases": true, "reason": true}

// ReadBindings reads the declared bindings under root. ids are the obligations and class aliases
// a binding may name; references are the recorded case references a binding may cite; skipped
// are references that cannot exercise anything and therefore cannot be bound. A missing file
// declares nothing. The returned cases are sorted and deduplicated for each obligation.
//
// The root and the bindings file follow the same link guard as the other decision files. A
// refused link, a malformed TOML document, or any invalid binding is an error, and no partial
// map is returned.
func ReadBindings(root string, ids, references, skipped []string) (map[string][]string, error) {
	canonical, err := canonicalRepositoryRoot(root)
	if err != nil {
		return nil, err
	}
	file, err := openRepositoryFile(canonical, BindingsFile)
	if err != nil {
		return nil, err
	}
	if file.absent {
		return map[string][]string{}, nil
	}
	if file.refusal != "" {
		return nil, fmt.Errorf("%s is not opened: %s", BindingsFile, file.refusal)
	}
	bound, err := parseBindings(file.text, ids, references, skipped)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]string, len(bound))
	for id, cases := range bound {
		list := make([]string, 0, len(cases))
		for reference := range cases {
			list = append(list, reference)
		}
		sort.Strings(list)
		out[id] = list
	}
	return out, nil
}

func parseBindings(text string, ids, references, skipped []string) (map[string]map[string]bool, error) {
	document, err := cache.ParseTOMLDocument([]byte(text))
	if err != nil {
		return nil, fmt.Errorf("invalid %s: %w", BindingsFile, err)
	}
	knownIDs := stringSet(ids)
	knownCases := stringSet(references)
	skippedCases := stringSet(skipped)

	faults := []string{}
	unknown := make([]string, 0, len(document.Values))
	for key := range document.Values {
		if key != "bind" {
			unknown = append(unknown, key)
		}
	}
	sort.Strings(unknown)
	for _, key := range unknown {
		faults = append(faults, fmt.Sprintf("unknown key `%s` (the only table is `[[bind]]`)", key))
	}

	bound := map[string]map[string]bool{}
	if raw, present := document.Values["bind"]; present {
		tables, ok := raw.([]any)
		if !ok || !document.ArrayTables["bind"] {
			faults = append(faults, "`bind` must be written as `[[bind]]` tables")
		} else {
			for i, rawTable := range tables {
				table, ok := rawTable.(map[string]any)
				if !ok {
					faults = append(faults, fmt.Sprintf("[[bind]] #%d: not a table", i+1))
					continue
				}
				bindTable(i+1, table, knownIDs, knownCases, skippedCases, bound, &faults)
			}
		}
	}
	if len(faults) > 0 {
		return nil, fmt.Errorf("invalid %s:\n  - %s", BindingsFile, strings.Join(faults, "\n  - "))
	}
	return bound, nil
}

func bindTable(n int, table map[string]any, ids, references, skipped map[string]bool, bound map[string]map[string]bool, faults *[]string) {
	fault := func(format string, args ...any) {
		*faults = append(*faults, fmt.Sprintf("[[bind]] #%d: %s", n, fmt.Sprintf(format, args...)))
	}

	keys := make([]string, 0, len(table))
	for key := range table {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if !bindingsKeys[key] {
			fault("unknown key `%s`", key)
		}
	}

	obligation, _ := table["obligation"].(string)
	switch {
	case strings.TrimSpace(obligation) == "":
		fault("`obligation` is missing or empty")
	case !ids[obligation]:
		fault("obligation `%s` is not in the ledger", obligation)
	}

	reason, _ := table["reason"].(string)
	if strings.TrimSpace(reason) == "" {
		fault("`reason` is missing or empty: say why the cases exercise the obligation")
	}

	cases := map[string]bool{}
	rawCases, isArray := table["cases"].([]any)
	switch {
	case !isArray:
		fault("`cases` must be a non-empty array of case references")
	case len(rawCases) == 0:
		fault("`cases` is empty")
	default:
		for _, rawCase := range rawCases {
			reference, ok := rawCase.(string)
			if !ok {
				fault("`cases` holds something that is not a string")
				continue
			}
			switch {
			case skipped[reference]:
				fault("case `%s` is skipped: it exercises nothing, so it cannot be bound", reference)
			case !references[reference]:
				fault("case `%s` does not exist", reference)
			default:
				cases[reference] = true
			}
		}
	}

	if ids[obligation] {
		if bound[obligation] != nil {
			fault("obligation `%s` is bound twice", obligation)
		} else if len(cases) > 0 {
			bound[obligation] = cases
		}
	}
}

func stringSet(values []string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, value := range values {
		out[value] = true
	}
	return out
}
