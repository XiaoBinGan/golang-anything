package cache

// TOMLDocument is a parsed TOML document. Values uses the same generic representation as the
// Cargo manifest reader: tables are map[string]any, arrays are []any, integers are int64,
// floats are float64, and strings and dates are strings. ArrayTables holds the dotted paths
// written with `[[table]]` headers, so they can be told apart from inline arrays and `[table]`.
type TOMLDocument struct {
	Values      map[string]any
	ArrayTables map[string]bool
}

// ParseTOMLDocument parses a TOML document with the bounded reader already used for repository
// manifests. It is exported for repository formats outside this package, such as obligations
// decisions, that need the same parser and the array-of-tables distinction.
func ParseTOMLDocument(data []byte) (TOMLDocument, error) {
	values, arrayTables, err := parseTOMLDocument(data)
	if err != nil {
		return TOMLDocument{}, err
	}
	return TOMLDocument{Values: values, ArrayTables: arrayTables}, nil
}
