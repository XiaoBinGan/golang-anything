package harness

import "github.com/XiaoBinGan/golang-anything/internal/ts"

// SplitKeywordOnly moves Python keyword-only parameters (those after `*`) out
// of a case's positional args and into kwargs, by parameter name. An omitted
// (undefined) keyword-only argument is left out. Cases without keyword-only
// parameters, and cases without an args array, are unchanged.
func SplitKeywordOnly(params []ts.Param, record map[string]any) {
	hasKeywordOnly := false
	for _, p := range params {
		if p.KeywordOnly {
			hasKeywordOnly = true
			break
		}
	}
	if !hasKeywordOnly {
		return
	}
	args, ok := record["args"].([]any)
	if !ok {
		return
	}
	positional := make([]any, 0, len(args))
	kwargs := map[string]any{}
	for i, value := range args {
		if i < len(params) && params[i].KeywordOnly {
			if !isUndefinedMarker(value) {
				kwargs[params[i].Name] = value
			}
			continue
		}
		positional = append(positional, value)
	}
	record["args"] = positional
	record["kwargs"] = kwargs
}

// isUndefinedMarker reports whether value is the wire marker for undefined:
// an object with the "$undefined" key, whatever its value.
func isUndefinedMarker(value any) bool {
	object, ok := value.(map[string]any)
	if !ok {
		return false
	}
	_, present := object["$undefined"]
	return present
}
