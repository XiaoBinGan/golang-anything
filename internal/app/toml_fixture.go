package app

import "github.com/XiaoBinGan/golang-anything/internal/cache"

// parseTOMLDocumentMap parses a complete TOML document with the repository's
// shared reader. App fixtures use only a small set of tables, but a valid TOML
// file may use comments, multiline arrays or strings, quoted keys and dotted
// table names; all of those are accepted here instead of by a line scanner.
func parseTOMLDocumentMap(doc string) (map[string]any, error) {
	parsed, err := cache.ParseTOMLDocument([]byte(doc))
	if err != nil {
		return nil, err
	}
	return parsed.Values, nil
}

// tomlTable returns a table member. A missing or non-table value is nil, which
// callers report with a field-specific error.
func tomlTable(root map[string]any, key string) map[string]any {
	table, _ := root[key].(map[string]any)
	return table
}

// tomlString returns a string member and whether it was present with that type.
func tomlString(root map[string]any, key string) (string, bool) {
	value, ok := root[key].(string)
	return value, ok
}
