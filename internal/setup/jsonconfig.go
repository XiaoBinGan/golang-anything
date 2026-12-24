package setup

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
)

// jsonObject is a JSON object that keeps the order its keys were read or inserted in. Agent
// settings files often carry unrelated keys; rewriting them with a Go map would reorder the whole
// file even when setup only touched one server entry.
type jsonObject struct {
	keys []string
	vals map[string]any
}

func newJSONObject() *jsonObject {
	return &jsonObject{vals: map[string]any{}}
}

func (o *jsonObject) Get(key string) (any, bool) {
	if o == nil {
		return nil, false
	}
	value, ok := o.vals[key]
	return value, ok
}

func (o *jsonObject) Has(key string) bool {
	if o == nil {
		return false
	}
	_, ok := o.vals[key]
	return ok
}

func (o *jsonObject) Set(key string, value any) {
	if _, ok := o.vals[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.vals[key] = value
}

func (o *jsonObject) Delete(key string) {
	if _, ok := o.vals[key]; !ok {
		return
	}
	delete(o.vals, key)
	for i, have := range o.keys {
		if have == key {
			o.keys = append(o.keys[:i], o.keys[i+1:]...)
			break
		}
	}
}

func (o *jsonObject) Len() int {
	if o == nil {
		return 0
	}
	return len(o.keys)
}

func cloneJSON(value any) any {
	switch v := value.(type) {
	case *jsonObject:
		out := newJSONObject()
		for _, key := range v.keys {
			out.Set(key, cloneJSON(v.vals[key]))
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = cloneJSON(v[i])
		}
		return out
	default:
		return v
	}
}

// parseJSONC accepts ordinary JSON plus the // and /* */ comments, trailing commas and
// single-quoted strings accepted by Gemini CLI and OpenCode. Comments are reported separately:
// rewriting a commented file as JSON would drop them, so setup leaves such a file alone when it
// would have to change it.
func parseJSONC(text string) (any, bool, error) {
	normalized, err := normalizeSingleQuotedStrings(text)
	if err != nil {
		return nil, false, err
	}
	clean, comments, err := stripJSONC(normalized)
	if err != nil {
		return nil, comments, err
	}
	value, err := decodeOrderedJSON([]byte(clean))
	if err != nil {
		return nil, comments, err
	}
	return value, comments, nil
}

// normalizeSingleQuotedStrings rewrites JSON5 single-quoted strings as double-quoted JSON
// strings. Comments and double-quoted strings are copied as they are, so a comment containing an
// apostrophe or a string containing // stays intact for stripJSONC.
func normalizeSingleQuotedStrings(text string) (string, error) {
	var out strings.Builder
	out.Grow(len(text))
	for i := 0; i < len(text); {
		switch {
		case text[i] == '"':
			start := i
			i++
			for i < len(text) {
				if text[i] == '\\' && i+1 < len(text) {
					i += 2
					continue
				}
				if text[i] == '"' {
					i++
					break
				}
				i++
			}
			out.WriteString(text[start:i])
		case text[i] == '\'':
			i++
			out.WriteByte('"')
			closed := false
			for i < len(text) {
				c := text[i]
				switch c {
				case '\'':
					i++
					closed = true
				case '"':
					out.WriteString(`\"`)
					i++
				case '\n', '\r':
					return "", fmt.Errorf("unterminated single-quoted string")
				case '\\':
					i++
					if i >= len(text) {
						return "", fmt.Errorf("unterminated single-quoted string")
					}
					e := text[i]
					i++
					switch e {
					case '\'':
						out.WriteByte('\'')
					case '"':
						out.WriteString(`\"`)
					case '\\':
						out.WriteString(`\\`)
					case '/':
						out.WriteString(`\/`)
					case 'b', 'f', 'n', 'r', 't':
						out.WriteByte('\\')
						out.WriteByte(e)
					case 'u':
						out.WriteString(`\u`)
						for n := 0; n < 4 && i < len(text); n++ {
							out.WriteByte(text[i])
							i++
						}
					case 'x':
						out.WriteString(`\u00`)
						for n := 0; n < 2 && i < len(text); n++ {
							out.WriteByte(text[i])
							i++
						}
					case 'v':
						out.WriteString(`\u000b`)
					case '0':
						out.WriteString(`\u0000`)
					case '\n':
						// A backslash-newline is a line continuation in JSON5.
					case '\r':
						if i < len(text) && text[i] == '\n' {
							i++
						}
					default:
						// JSON5 lets an escape stand for the character itself. JSON has no such
						// escape, so write the character directly.
						out.WriteByte(e)
					}
				default:
					if c < 0x20 {
						fmt.Fprintf(&out, `\u%04x`, c)
					} else {
						out.WriteByte(c)
					}
					i++
				}
				if closed {
					break
				}
			}
			if !closed {
				return "", fmt.Errorf("unterminated single-quoted string")
			}
			out.WriteByte('"')
		case text[i] == '/' && i+1 < len(text) && text[i+1] == '/':
			start := i
			for i < len(text) && text[i] != '\n' && text[i] != '\r' {
				i++
			}
			out.WriteString(text[start:i])
		case text[i] == '/' && i+1 < len(text) && text[i+1] == '*':
			start := i
			i += 2
			for i < len(text) {
				if text[i] == '*' && i+1 < len(text) && text[i+1] == '/' {
					i += 2
					break
				}
				i++
			}
			out.WriteString(text[start:i])
		default:
			out.WriteByte(text[i])
			i++
		}
	}
	return out.String(), nil
}

func stripJSONC(text string) (string, bool, error) {
	var withoutComments strings.Builder
	withoutComments.Grow(len(text))
	comments := false
	inString := false
	escaped := false
	for i := 0; i < len(text); {
		c := text[i]
		if inString {
			withoutComments.WriteByte(c)
			i++
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == '"' {
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
			withoutComments.WriteByte(c)
			i++
			continue
		}
		if c == '/' && i+1 < len(text) && text[i+1] == '/' {
			comments = true
			withoutComments.WriteString("  ")
			i += 2
			for i < len(text) && text[i] != '\n' && text[i] != '\r' {
				withoutComments.WriteByte(' ')
				i++
			}
			continue
		}
		if c == '/' && i+1 < len(text) && text[i+1] == '*' {
			comments = true
			withoutComments.WriteString("  ")
			i += 2
			closed := false
			for i < len(text) {
				if text[i] == '*' && i+1 < len(text) && text[i+1] == '/' {
					withoutComments.WriteString("  ")
					i += 2
					closed = true
					break
				}
				if text[i] == '\n' || text[i] == '\r' {
					withoutComments.WriteByte(text[i])
				} else {
					withoutComments.WriteByte(' ')
				}
				i++
			}
			if !closed {
				return "", true, fmt.Errorf("unterminated block comment")
			}
			continue
		}
		withoutComments.WriteByte(c)
		i++
	}
	// A comma followed only by whitespace and a closing bracket is a trailing comma. Remove it
	// outside strings so the strict JSON decoder accepts the document.
	raw := []byte(withoutComments.String())
	inString = false
	escaped = false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if inString {
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
			continue
		}
		if c != ',' {
			continue
		}
		j := i + 1
		for j < len(raw) && isJSONSpace(raw[j]) {
			j++
		}
		if j < len(raw) && (raw[j] == '}' || raw[j] == ']') {
			raw[i] = ' '
		}
	}
	return string(raw), comments, nil
}

func isJSONSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

func decodeOrderedJSON(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	value, err := decodeJSONValue(decoder)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("unexpected data after JSON value")
		}
		return nil, err
	}
	return value, nil
}

func decodeJSONValue(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return token, nil
	}
	switch delim {
	case '{':
		obj := newJSONObject()
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			key, ok := keyToken.(string)
			if !ok {
				return nil, fmt.Errorf("object key is not a string")
			}
			value, err := decodeJSONValue(decoder)
			if err != nil {
				return nil, err
			}
			obj.Set(key, value)
		}
		end, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		if end != json.Delim('}') {
			return nil, fmt.Errorf("object is not closed")
		}
		return obj, nil
	case '[':
		items := []any{}
		for decoder.More() {
			item, err := decodeJSONValue(decoder)
			if err != nil {
				return nil, err
			}
			items = append(items, item)
		}
		end, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		if end != json.Delim(']') {
			return nil, fmt.Errorf("array is not closed")
		}
		return items, nil
	default:
		return nil, fmt.Errorf("unexpected %q", delim)
	}
}

func appendJSONString(out *bytes.Buffer, text string) {
	var tmp bytes.Buffer
	encoder := json.NewEncoder(&tmp)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(text)
	raw := tmp.Bytes()
	if len(raw) > 0 && raw[len(raw)-1] == '\n' {
		raw = raw[:len(raw)-1]
	}
	out.Write(raw)
}

func writeJSONValue(out *bytes.Buffer, value any, depth int) error {
	switch v := value.(type) {
	case *jsonObject:
		if len(v.keys) == 0 {
			out.WriteString("{}")
			return nil
		}
		out.WriteString("{\n")
		for i, key := range v.keys {
			out.WriteString(strings.Repeat("  ", depth+1))
			appendJSONString(out, key)
			out.WriteString(": ")
			if err := writeJSONValue(out, v.vals[key], depth+1); err != nil {
				return err
			}
			if i+1 < len(v.keys) {
				out.WriteByte(',')
			}
			out.WriteByte('\n')
		}
		out.WriteString(strings.Repeat("  ", depth))
		out.WriteByte('}')
		return nil
	case []any:
		if len(v) == 0 {
			out.WriteString("[]")
			return nil
		}
		out.WriteString("[\n")
		for i, item := range v {
			out.WriteString(strings.Repeat("  ", depth+1))
			if err := writeJSONValue(out, item, depth+1); err != nil {
				return err
			}
			if i+1 < len(v) {
				out.WriteByte(',')
			}
			out.WriteByte('\n')
		}
		out.WriteString(strings.Repeat("  ", depth))
		out.WriteByte(']')
		return nil
	case string:
		appendJSONString(out, v)
		return nil
	case json.Number:
		out.WriteString(v.String())
		return nil
	case float64:
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		out.Write(raw)
		return nil
	case int:
		fmt.Fprint(out, v)
		return nil
	case int64:
		fmt.Fprint(out, v)
		return nil
	case bool:
		if v {
			out.WriteString("true")
		} else {
			out.WriteString("false")
		}
		return nil
	case nil:
		out.WriteString("null")
		return nil
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		out.Write(raw)
		return nil
	}
}

func prettyJSON(value any) (string, error) {
	var out bytes.Buffer
	if err := writeJSONValue(&out, value, 0); err != nil {
		return "", err
	}
	return out.String(), nil
}

func readJSONSettings(path string) (*jsonObject, bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return newJSONObject(), false, nil
		}
		return nil, false, fmt.Errorf("reading %s: %w", path, err)
	}
	if strings.TrimSpace(string(raw)) == "" {
		return newJSONObject(), false, nil
	}
	value, comments, err := parseJSONC(string(raw))
	if err != nil {
		return nil, false, fmt.Errorf("can't read %s: %v (is not JSON); fix it, or add the server by hand", path, err)
	}
	doc, ok := value.(*jsonObject)
	if !ok {
		return nil, false, fmt.Errorf("can't read %s: is not a JSON object; fix it, or add the server by hand", path)
	}
	return doc, comments, nil
}

func byHand(path, servers string, entry any) error {
	head := fmt.Sprintf("%s has comments, which rewriting it would drop, so it was left as it is", path)
	if entry != nil {
		pretty, err := prettyJSON(entry)
		if err != nil {
			return err
		}
		return fmt.Errorf("%s. Add this to its `%s` object (create it if it is missing) by hand:\n  %q: %s", head, servers, Name, strings.ReplaceAll(pretty, "\n", "\n  "))
	}
	return fmt.Errorf("%s. Remove the `%s` entry from its `%s` object by hand.", head, Name, servers)
}

func changedAction(action string) bool {
	return action == "added" || action == "updated" || action == "removed"
}

func stringsToJSONArray(values []string) []any {
	out := make([]any, len(values))
	for i, value := range values {
		out[i] = value
	}
	return out
}

func saveChangedSettings(path string, doc *jsonObject, comments bool, opts Options, action string, entry any, servers string) (Change, error) {
	if comments && changedAction(action) {
		return Change{}, byHand(path, servers, entry)
	}
	backup := ""
	if !opts.DryRun && changedAction(action) {
		if opts.Backup {
			var err error
			backup, err = backupFile(path)
			if err != nil {
				return Change{}, err
			}
		}
		pretty, err := prettyJSON(doc)
		if err != nil {
			return Change{}, err
		}
		if err := writeFileAtomically(path, []byte(pretty+"\n")); err != nil {
			return Change{}, err
		}
	}
	return Change{File: path, Action: action, Backup: backup}, nil
}

// setupJSON updates the mcpServers entry of Claude Code, Cursor, or Gemini CLI.
func setupJSON(agent Agent, path string, run launcher, opts Options, stdioType bool) (Change, error) {
	doc, comments, err := readJSONSettings(path)
	if err != nil {
		return Change{}, err
	}
	serversValue, ok := doc.Get("mcpServers")
	var servers *jsonObject
	if !ok {
		servers = newJSONObject()
		doc.Set("mcpServers", servers)
	} else {
		servers, ok = serversValue.(*jsonObject)
		if !ok {
			return Change{}, fmt.Errorf("`mcpServers` in %s is not an object; add the server by hand", path)
		}
	}
	action := ""
	var wanted any
	if opts.Remove {
		if servers.Has(Name) {
			servers.Delete(Name)
			action = "removed"
		} else {
			action = "absent"
		}
	} else {
		existing, had := servers.Get(Name)
		original := cloneJSON(existing)
		next := newJSONObject()
		if obj, ok := existing.(*jsonObject); ok {
			next = cloneJSON(obj).(*jsonObject)
		}
		next.Set("command", run.command)
		next.Set("args", stringsToJSONArray(run.args))
		if stdioType || next.Has("type") {
			next.Set("type", "stdio")
		}
		if stdioType && !next.Has("env") {
			next.Set("env", newJSONObject())
		}
		next.Delete("url")
		wanted = next
		switch {
		case had && reflect.DeepEqual(original, next):
			action = "unchanged"
		case had:
			servers.Set(Name, next)
			action = "updated"
		default:
			servers.Set(Name, next)
			action = "added"
		}
	}
	change, err := saveChangedSettings(path, doc, comments, opts, action, wanted, "mcpServers")
	if err != nil {
		return Change{}, err
	}
	change.Agent = agent
	return change, nil
}

func opencodeServers(mcp *jsonObject, path string) (*jsonObject, error) {
	if mcp.Len() == 0 || mcp.Has("servers") {
		value, ok := mcp.Get("servers")
		if !ok {
			servers := newJSONObject()
			mcp.Set("servers", servers)
			return servers, nil
		}
		servers, ok := value.(*jsonObject)
		if !ok {
			return nil, fmt.Errorf("`mcp.servers` in %s is not an object; add the server by hand", path)
		}
		return servers, nil
	}
	// Older OpenCode files list servers directly under mcp. Keep that shape.
	return mcp, nil
}

// setupOpenCode updates mcp.servers.golang-anything in OpenCode's opencode.json, or the flat
// mcp.golang-anything shape older files use.
func setupOpenCode(agent Agent, path string, run launcher, opts Options) (Change, error) {
	doc, comments, err := readJSONSettings(path)
	if err != nil {
		return Change{}, err
	}
	mcpValue, ok := doc.Get("mcp")
	var mcp *jsonObject
	if !ok {
		mcp = newJSONObject()
		doc.Set("mcp", mcp)
	} else {
		mcp, ok = mcpValue.(*jsonObject)
		if !ok {
			return Change{}, fmt.Errorf("`mcp` in %s is not an object; add the server by hand", path)
		}
	}
	servers, err := opencodeServers(mcp, path)
	if err != nil {
		return Change{}, err
	}
	action := ""
	var wanted any
	if opts.Remove {
		if servers.Has(Name) {
			servers.Delete(Name)
			action = "removed"
		} else {
			action = "absent"
		}
	} else {
		existing, had := servers.Get(Name)
		original := cloneJSON(existing)
		next := newJSONObject()
		if obj, ok := existing.(*jsonObject); ok {
			next = cloneJSON(obj).(*jsonObject)
		}
		next.Set("type", "local")
		argv := append([]string{run.command}, run.args...)
		next.Set("command", stringsToJSONArray(argv))
		// Setting OpenCode up means neither the current disabled key nor the old enabled key.
		next.Delete("disabled")
		next.Delete("enabled")
		next.Delete("url")
		wanted = next
		switch {
		case had && reflect.DeepEqual(original, next):
			action = "unchanged"
		case had:
			servers.Set(Name, next)
			action = "updated"
		default:
			servers.Set(Name, next)
			action = "added"
		}
	}
	label := "mcp"
	if mcp.Has("servers") {
		label = "mcp.servers"
	}
	change, err := saveChangedSettings(path, doc, comments, opts, action, wanted, label)
	if err != nil {
		return Change{}, err
	}
	change.Agent = agent
	return change, nil
}
