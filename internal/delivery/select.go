package delivery

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/result"
)

// Match requires one field of a list item to equal Value. Values are JSON scalars: strings,
// numbers, booleans or null.
type Match struct {
	Field string
	Value any
}

// Select asks for one part of a retained result. Pointer is empty for the whole result. Matches
// filter a list by fields, Offset skips matching items, and Limit caps the page when non-nil.
type Select struct {
	ID      string
	Pointer string
	Matches []Match
	Offset  int
	Limit   *int
}

// ParseMatch parses a CLI `field=value` filter. A value that reads as a JSON number, boolean,
// null or quoted string is that JSON value; anything else stays the literal string.
func ParseMatch(text string) (Match, error) {
	key, value, ok := strings.Cut(text, "=")
	if !ok {
		return Match{}, fmt.Errorf("`match` must be `field=value`, not `%s`", text)
	}
	parsed, err := decodeScalar([]byte(value))
	if err != nil {
		return Match{Field: key, Value: value}, nil
	}
	return Match{Field: key, Value: parsed}, nil
}

// MatchValue validates and canonicalizes a filter value supplied as a decoded JSON value. Maps
// and arrays are not scalar field values.
func MatchValue(value any) (any, error) {
	switch value.(type) {
	case map[string]any, []any:
		return nil, fmt.Errorf("`match` must map each field to a string, a number, a boolean or null, not %v", value)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	parsed, err := decodeScalar(raw)
	if err != nil {
		return nil, err
	}
	return parsed, nil
}

func decodeScalar(raw []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("not one JSON scalar")
	}
	switch value.(type) {
	case map[string]any, []any:
		return nil, fmt.Errorf("not a JSON scalar")
	}
	return value, nil
}

// SelectCached reads a part of a kept result from the private per-user results folder.
func SelectCached(sel Select, budget Budget) (any, error) {
	dir, err := ResultsDir()
	if err != nil {
		return nil, err
	}
	return SelectFrom(dir, sel, budget)
}

// SelectFrom reads a part of a kept result from dir. A list gives the matching items that fit
// from Offset with next_offset; an object too large to return whole gives an outline of its keys;
// a scalar is returned whole. The complete value stays in the retained file.
func SelectFrom(dir string, sel Select, budget Budget) (any, error) {
	id := strings.TrimSpace(sel.ID)
	if len(id) != 64 || strings.IndexFunc(id, func(r rune) bool {
		return !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f'))
	}) >= 0 {
		return nil, fmt.Errorf("`id` must be the 64 hexadecimal digits `delivery.result_id` gives, not `%s`", id)
	}
	if sel.Offset < 0 {
		return nil, fmt.Errorf("`offset` must not be negative: %d", sel.Offset)
	}
	if sel.Limit != nil && *sel.Limit < 1 {
		return nil, fmt.Errorf("`limit` must be at least 1, not %d", *sel.Limit)
	}
	path := filepath.Join(dir, id+".json")
	info, err := os.Lstat(path)
	var raw []byte
	switch {
	case err == nil && !info.Mode().IsRegular():
		// A link or folder in place of the result is not a kept result.
	case err == nil:
		raw, err = os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("reading the kept result %s: %w", path, err)
		}
	case os.IsNotExist(err):
	default:
		return nil, fmt.Errorf("reading the kept result %s: %w", path, err)
	}
	if raw == nil {
		return nil, fmt.Errorf("no kept result `%s`: results are kept for 7 days and up to 256 MiB in all; run the tool that gave it again", id)
	}
	if sha256Hex(raw) != id {
		return nil, fmt.Errorf("the kept result `%s` was changed after it was written (%s); run the tool that gave it again", id, path)
	}
	touch(path)
	whole, err := decodeJSON(raw)
	if err != nil {
		return nil, fmt.Errorf("reading the kept result %s: %w", path, err)
	}
	pointer := sel.Pointer
	if pointer != "" && !strings.HasPrefix(pointer, "/") {
		return nil, fmt.Errorf("`pointer` must be empty or start with `/`, not `%s`", pointer)
	}
	part, err := result.Pointer(whole, pointer)
	if err != nil {
		return nil, fmt.Errorf("`pointer` %s is not in the result%s", pointer, nearest(whole, pointer))
	}
	answer := map[string]any{"id": id, "pointer": pointer}
	switch node := part.(type) {
	case []any:
		if err := selectList(answer, node, pointer, sel, budget); err != nil {
			return nil, err
		}
	case map[string]any:
		if err := selectObject(answer, node, pointer, sel, budget); err != nil {
			return nil, err
		}
	default:
		if len(sel.Matches) > 0 || sel.Offset > 0 || sel.Limit != nil {
			return nil, fmt.Errorf("`match`, `offset` and `limit` read a list, and %s is not one: select a list with `pointer`", selectorName(pointer))
		}
		answer["value"] = part
	}
	return answer, nil
}

func selectorName(pointer string) string {
	if pointer == "" {
		return "the result"
	}
	return pointer
}

func selectList(answer map[string]any, items []any, pointer string, sel Select, budget Budget) error {
	chosen := make([]int, 0, len(items))
	for i, item := range items {
		if itemMatches(item, sel.Matches) {
			chosen = append(chosen, i)
		}
	}
	total := len(chosen)
	if len(sel.Matches) == 0 {
		total = len(items)
	}
	if sel.Offset > total {
		return fmt.Errorf("`offset` must be at most %d (the items that match), not %d", total, sel.Offset)
	}
	remaining := total - sel.Offset
	capCount := remaining
	if sel.Limit != nil && *sel.Limit < capCount {
		capCount = *sel.Limit
	}
	if len(sel.Matches) > 0 {
		filter := map[string]any{}
		for _, match := range sel.Matches {
			filter[match.Field] = match.Value
		}
		answer["match"] = filter
	}
	answer["total"] = total
	answer["offset"] = sel.Offset
	// Long pointers and filters are repeated on every page. Reserve their encoded bytes and the
	// widest counters before choosing any items.
	answer["listed"] = capCount
	answer["next_offset"] = int(^uint(0) >> 1)
	answer["items"] = []any{}
	limit, bounded := budget.limit()
	used := 0
	if bounded {
		envelope, err := json.Marshal(answer)
		if err != nil {
			return err
		}
		used = max(Envelope, len(envelope))
	}
	var listed []any
	var firstOver *pageEntry
	for position := sel.Offset; position < sel.Offset+capCount; position++ {
		index := chosen[position]
		at := pointer + "/" + strconv.Itoa(index)
		entry := pageEntry{at: at, value: items[index]}
		if bounded {
			encoded, err := json.Marshal(map[string]any{"at": entry.at, "value": entry.value})
			if err != nil {
				return err
			}
			used += len(encoded)
			if len(listed) > 0 {
				used++
			}
			if used > limit {
				if len(listed) == 0 {
					entry.size = len(encoded)
					copy := entry
					firstOver = &copy
				}
				break
			}
		}
		listed = append(listed, map[string]any{"at": at, "value": entry.value})
	}
	count := len(listed)
	if firstOver != nil {
		count++
	}
	next := sel.Offset + count
	answer["listed"] = count
	if next < total {
		answer["next_offset"] = next
	} else {
		answer["next_offset"] = nil
	}
	if firstOver != nil {
		entry, err := firstItemWithBudget(answer, *firstOver, budget)
		if err != nil {
			return err
		}
		listed = append(listed, entry)
	}
	if listed == nil {
		listed = []any{}
	}
	answer["items"] = listed
	return nil
}

type pageEntry struct {
	at    string
	value any
	size  int
}

// firstItemWithBudget handles the first item that alone is over the remaining room: the entry
// itself when it fits the total budget with the actual envelope, otherwise its outline, and only
// when that outline serializes smaller than the entry.
func firstItemWithBudget(metadata map[string]any, entry pageEntry, budget Budget) (any, error) {
	limit, bounded := budget.limit()
	envelope, err := json.Marshal(metadata)
	if err != nil {
		return nil, err
	}
	full := map[string]any{"at": entry.at, "value": entry.value}
	if !bounded || int64(len(envelope))+int64(entry.size) <= int64(limit) {
		return full, nil
	}
	outlined := map[string]any{"at": entry.at, "outline": outline(entry.value, entry.at)}
	encoded, err := json.Marshal(outlined)
	if err != nil {
		return nil, err
	}
	if len(encoded) < entry.size {
		return outlined, nil
	}
	return full, nil
}

func selectObject(answer map[string]any, object map[string]any, pointer string, sel Select, budget Budget) error {
	if len(sel.Matches) > 0 {
		return fmt.Errorf("`match`, `offset` and `limit` read a list, and %s is not one: select a list with `pointer`", selectorName(pointer))
	}
	rawPart, err := json.Marshal(object)
	if err != nil {
		return err
	}
	envelope, err := json.Marshal(answer)
	if err != nil {
		return err
	}
	limit, bounded := budget.limit()
	if sel.Offset == 0 && sel.Limit == nil && (!bounded || int64(len(envelope))+9+int64(len(rawPart)) <= int64(limit)) {
		answer["value"] = object
		return nil
	}
	answer["bytes"] = len(rawPart)
	if sel.Offset > len(object) {
		return fmt.Errorf("object offset exceeds key count")
	}
	answer["note"] = "Select a key with pointer or continue with next_offset."
	answer["outline"] = []any{}
	answer["next_offset"] = int(^uint(0) >> 1)
	rawAnswer, err := json.Marshal(answer)
	if err != nil {
		return err
	}
	used := len(rawAnswer)
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	take := len(keys)
	if sel.Limit != nil && *sel.Limit < take-sel.Offset {
		take = sel.Offset + *sel.Limit
	}
	entries := []any{}
	for _, key := range keys[sel.Offset:take] {
		entry := outlineEntry(key, object[key], pointer)
		encoded, err := json.Marshal(entry)
		if err != nil {
			return err
		}
		used += len(encoded)
		if len(entries) > 0 {
			used++
		}
		if bounded && used > limit {
			if len(entries) == 0 {
				return fmt.Errorf("increase the result budget to fit this key")
			}
			break
		}
		entries = append(entries, entry)
	}
	next := sel.Offset + len(entries)
	if next < len(keys) {
		answer["next_offset"] = next
	} else {
		answer["next_offset"] = nil
	}
	answer["outline"] = entries
	return nil
}

func itemMatches(item any, matches []Match) bool {
	if len(matches) == 0 {
		return true
	}
	object, ok := item.(map[string]any)
	if !ok {
		return false
	}
	for _, match := range matches {
		value, present := object[match.Field]
		if !present || !jsonEqual(value, match.Value) {
			return false
		}
	}
	return true
}

func jsonEqual(a, b any) bool {
	left, leftErr := json.Marshal(a)
	right, rightErr := json.Marshal(b)
	if leftErr == nil && rightErr == nil {
		return bytes.Equal(left, right)
	}
	return reflect.DeepEqual(a, b)
}

// outlineEntry describes one object key, the size of its value, and its pointer in the result.
func outlineEntry(key string, value any, at string) map[string]any {
	encoded, _ := json.Marshal(value)
	entry := map[string]any{
		"key":   key,
		"at":    at + "/" + escapePointer(key),
		"bytes": len(encoded),
	}
	if items, ok := value.([]any); ok {
		entry["items"] = len(items)
	}
	return entry
}

// outline describes the parts of a value too large to return whole. An object gives its keys as
// outline entries; a list gives its item count and size; a scalar gives its size.
func outline(value any, at string) any {
	switch node := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(node))
		for key := range node {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		entries := make([]any, 0, len(keys))
		for _, key := range keys {
			entries = append(entries, outlineEntry(key, node[key], at))
		}
		return entries
	case []any:
		encoded, _ := json.Marshal(node)
		return map[string]any{"items": len(node), "bytes": len(encoded)}
	default:
		encoded, _ := json.Marshal(node)
		return map[string]any{"bytes": len(encoded)}
	}
}

// nearest says where a pointer that misses stops matching and what is there instead.
func nearest(whole any, pointer string) string {
	at := ""
	here := whole
	for _, token := range strings.Split(pointer, "/")[1:] {
		token = strings.ReplaceAll(strings.ReplaceAll(token, "~1", "/"), "~0", "~")
		var next any
		found := false
		switch node := here.(type) {
		case map[string]any:
			next, found = node[token]
		case []any:
			if index, err := strconv.Atoi(token); err == nil && index >= 0 && index < len(node) {
				next, found = node[index], true
			}
		}
		if !found {
			break
		}
		at += "/" + escapePointer(token)
		here = next
	}
	shown := at
	if shown == "" {
		shown = "the top"
	}
	switch node := here.(type) {
	case map[string]any:
		keys := make([]string, 0, len(node))
		for key := range node {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		if len(keys) > 40 {
			keys = keys[:40]
		}
		return fmt.Sprintf(": %s has the keys %s", shown, strings.Join(keys, ", "))
	case []any:
		return fmt.Sprintf(": %s is a list of %d items", shown, len(node))
	default:
		return fmt.Sprintf(": %s holds a value with no parts", shown)
	}
}
