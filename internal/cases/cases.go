// Package cases is the wire: one JSON object per line, the same shape on both sides.
package cases

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/XiaoBinGan/golang-anything/internal/replayjson"
)

// Case is one call of one function: the arguments in, the answer out.
//
// `Ok` and `Err` are mutually exclusive; `Panic` carries the Go side's recovered panic text, which
// the original would have raised as an exception.
type Case struct {
	Fn     string         `json:"fn"`
	Args   []any          `json:"args"`
	Kwargs map[string]any `json:"kwargs,omitempty"`
	Ok     any            `json:"ok,omitempty"`
	// Path is where the function lives when it is not a free function: `Util.double` for a Ruby module
	// function. It is written by the fuzz runner and ignored by gate, which matches on Fn.
	Path  string `json:"path,omitempty"`
	Err   string `json:"error,omitempty"`
	Panic string `json:"panic,omitempty"`
	// Skip marks a call neither side should be compared on: the original could not answer it within the
	// recording's limits (its answer was gigabytes, or the run ran out of time).
	Skip string `json:"skip,omitempty"`
	// From says where a kept call came from, in the same object the recorder writes. It is metadata
	// for the recording, never part of a call's identity.
	From json.RawMessage `json:"from,omitempty"`

	// rawLine is the JSON object this case was read from. It keeps the spelling of numbers and the
	// order of object members, which a decoded map loses and known-diffs.jsonl compares exactly.
	rawLine json.RawMessage
}

// UnmarshalJSON keeps the source line beside the decoded fields. Callers that build a Case in Go
// have no source line; their arguments and result are encoded from the fields instead.
func (c *Case) UnmarshalJSON(data []byte) error {
	type plain Case
	var decoded plain
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*c = Case(decoded)
	c.rawLine = append(c.rawLine[:0], data...)
	return nil
}

// RawLine returns the JSON object the case was read from, or nil for a case built in Go.
func (c Case) RawLine() json.RawMessage { return append(json.RawMessage(nil), c.rawLine...) }

// RawArgs returns the arguments as JSON, keeping the recorded spelling and member order when the
// case came from a file. A zero-argument call is always [].
func (c Case) RawArgs() json.RawMessage {
	if raw := resultField(c.rawLine, "args"); raw != nil {
		return raw
	}
	if len(c.Args) == 0 {
		return json.RawMessage("[]")
	}
	encoded, err := replayjson.Marshal(c.Args)
	if err != nil {
		return json.RawMessage("null")
	}
	return encoded
}

// RawResult returns the answer half of a case as the JSON known-diffs.jsonl entries compare:
// ok, or error, or panic, plus any effect fields the recording kept. The function and arguments
// are not part of it.
func (c Case) RawResult() json.RawMessage {
	if result := resultObject(c.rawLine); result != nil {
		return result
	}
	answer := struct {
		Ok    any    `json:"ok,omitempty"`
		Error string `json:"error,omitempty"`
		Panic string `json:"panic,omitempty"`
	}{Ok: c.Ok, Error: c.Err, Panic: c.Panic}
	if c.Err == "" && c.Panic == "" && c.Ok == nil {
		return json.RawMessage("{}")
	}
	encoded, err := replayjson.Marshal(answer)
	if err != nil {
		return json.RawMessage("null")
	}
	return encoded
}

// resultObject copies a recorded JSON object without its call fields, preserving member order and
// the original spelling of every value.
func resultObject(line []byte) json.RawMessage {
	if len(line) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.UseNumber()
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		return nil
	}
	var out bytes.Buffer
	out.WriteByte('{')
	first := true
	for dec.More() {
		keyToken, err := dec.Token()
		if err != nil {
			return nil
		}
		key, ok := keyToken.(string)
		if !ok {
			return nil
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil
		}
		switch key {
		case "fn", "args", "kwargs", "path", "skip", "from":
			continue
		}
		if !first {
			out.WriteByte(',')
		}
		first = false
		encodedKey, _ := json.Marshal(key)
		out.Write(encodedKey)
		out.WriteByte(':')
		out.Write(value)
	}
	out.WriteByte('}')
	return json.RawMessage(out.Bytes())
}

// resultField returns one member of the original line, raw, or nil when it is absent.
func resultField(line []byte, wanted string) json.RawMessage {
	if len(line) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.UseNumber()
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		return nil
	}
	for dec.More() {
		keyToken, err := dec.Token()
		if err != nil {
			return nil
		}
		key, _ := keyToken.(string)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil
		}
		if key == wanted {
			return value
		}
	}
	return nil
}

// Read loads a JSONL file of cases.
func Read(path string) ([]Case, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Case
	// A reader, not a Scanner: one case can be a few hundred kilobytes (a long argument, a long
	// answer), and a Scanner stops at its buffer with "token too long" — which read as the tool being
	// broken rather than the case being big.
	reader := bufio.NewReaderSize(f, 1<<20)
	const maxLine = 64 << 20
	for n := 1; ; n++ {
		line, err := readLine(reader, maxLine)
		if len(line) > 0 {
			if err := validateRecordedCase(line); err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, n, err)
			}
			var c Case
			if jsonErr := replayjson.Unmarshal(line, &c); jsonErr != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, n, jsonErr)
			}
			out = append(out, c)
		}
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			if err == errTooLong {
				return nil, fmt.Errorf("%s:%d: the line is longer than 64 MB", path, n)
			}
			return nil, err
		}
	}
}

// Write appends cases to a JSONL file.
func Write(path string, list []Case) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	for _, c := range list {
		b, err := replayjson.Marshal(c)
		if err != nil {
			return err
		}
		if _, err := w.Write(append(b, '\n')); err != nil {
			return err
		}
	}
	return w.Flush()
}

var errTooLong = errors.New("line too long")

// readLine reads to a newline, dropping the rest of an oversized line and saying so.
func readLine(r *bufio.Reader, limit int) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if len(buf)+len(chunk) > limit {
			for err == bufio.ErrBufferFull {
				if _, err = r.ReadSlice('\n'); err != nil && err != bufio.ErrBufferFull {
					break
				}
			}
			return nil, errTooLong
		}
		buf = append(buf, chunk...)
		if err == bufio.ErrBufferFull {
			continue
		}
		return bytes.TrimRight(buf, "\r\n"), err
	}
}
