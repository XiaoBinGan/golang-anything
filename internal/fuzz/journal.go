package fuzz

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/diff"
)

// JournalCounts is what a shadow journal held, by what became of each call. A call is new when it
// names a ported export and neither the recording nor an earlier journal line holds it.
type JournalCounts struct {
	Path             string `json:"path"`
	Lines            int    `json:"lines"`
	New              int    `json:"new"`
	NotPorted        int    `json:"not_ported"`
	Repeated         int    `json:"repeated"`
	NotRecorded      int    `json:"not_recorded"`
	Nondeterministic int    `json:"nondeterministic"`
}

// journalCalls reads the call list of a shadow's JSONL journal. It keeps only calls of ported
// exports that neither the recording (seen) nor an earlier line already holds, and marks each kept
// call in seen so a later journal replay cannot treat it as new.
//
// The journal line may carry the shadow's mismatch fields (want, got, why); only fn and args are
// inputs to the replay, exactly as upstream's journal_inputs reads them.
func journalCalls(path string, exports, seen map[string]bool) ([]cases.Case, JournalCounts, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, JournalCounts{}, err
	}
	counts := JournalCounts{Path: absolute}
	f, err := os.Open(absolute)
	if err != nil {
		return nil, counts, fmt.Errorf("reading the journal %s: %w", absolute, err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 64<<20)
	out := []cases.Case{}
	for lineNo := 1; scanner.Scan(); lineNo++ {
		line := scanner.Text()
		if lineNo == 1 {
			line = strings.TrimPrefix(line, "\uFEFF")
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		counts.Lines++
		at := fmt.Sprintf("%s:%d", absolute, lineNo)
		var entry struct {
			Fn     string          `json:"fn"`
			Args   json.RawMessage `json:"args"`
			Kwargs json.RawMessage `json:"kwargs"`
		}
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			return nil, counts, fmt.Errorf("%s: not a JSON line: %w", at, err)
		}
		if entry.Fn == "" {
			return nil, counts, fmt.Errorf("%s: \"fn\" is missing", at)
		}
		rawArgs := bytes.TrimSpace(entry.Args)
		if len(rawArgs) == 0 || rawArgs[0] != '[' {
			return nil, counts, fmt.Errorf("%s: \"args\" must be an array of arguments", at)
		}
		var args []any
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, counts, fmt.Errorf("%s: \"args\" must be an array of arguments: %w", at, err)
		}
		if !exports[entry.Fn] {
			counts.NotPorted++
			continue
		}
		var kwargs map[string]any
		if raw := bytes.TrimSpace(entry.Kwargs); len(raw) > 0 && string(raw) != "null" {
			if err := json.Unmarshal(raw, &kwargs); err != nil {
				return nil, counts, fmt.Errorf("%s: \"kwargs\" must be an object: %w", at, err)
			}
		}
		key := diff.CallKey(entry.Fn, args, kwargs)
		if seen[key] {
			counts.Repeated++
			continue
		}
		seen[key] = true
		from, err := json.Marshal(map[string]any{
			"source": "shadow",
			"file":   absolute,
			"line":   lineNo,
		})
		if err != nil {
			return nil, counts, err
		}
		out = append(out, cases.Case{Fn: entry.Fn, Args: args, Kwargs: kwargs, From: from})
		counts.New++
	}
	if err := scanner.Err(); err != nil {
		return nil, counts, fmt.Errorf("reading the journal %s: %w", absolute, err)
	}
	return out, counts, nil
}

func counted(n int, singular string) string {
	if n == 1 {
		return "1 " + singular
	}
	return fmt.Sprintf("%d %ss", n, singular)
}

// JournalLines is what a journal replay reports before its mismatches. It is nil for a generated
// run, so a caller can tell the two apart and print the normal seed summary only when it applies.
func JournalLines(res Result) []string {
	j := res.Journal
	if j == nil {
		return nil
	}
	lines := []string{fmt.Sprintf(
		"%s: %s, %s new to the recording (%d already recorded or repeated, %d of functions not ported)",
		j.Path, counted(j.Lines, "line"), counted(j.New, "call"), j.Repeated, j.NotPorted,
	)}
	if j.Nondeterministic > 0 {
		lines = append(lines, fmt.Sprintf(
			"%s answered differently by the original on two runs: not compared, not kept",
			counted(j.Nondeterministic, "call"),
		))
	}
	if j.NotRecorded > 0 {
		lines = append(lines, fmt.Sprintf(
			"%s the original could not be recorded on",
			counted(j.NotRecorded, "call"),
		))
	}
	if compared := res.Calls - res.Skipped; compared > 0 {
		lines = append(lines, fmt.Sprintf("%d/%d reproducible calls match the port", res.Matched, compared))
	}
	if res.Kept > 0 {
		lines = append(lines, fmt.Sprintf(
			"Kept %s in cases.jsonl: the next diff and gate check them",
			counted(res.Kept, "case"),
		))
	} else if failed := res.Calls - res.Skipped - res.Matched; failed > 0 {
		lines = append(lines, "Add --keep to append the calls the port gets wrong to the recording")
	}
	return lines
}
