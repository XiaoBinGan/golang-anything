package profile

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

// isJavaWorkload recognises a `java ...` command line (the executable name, not an argument).
func isJavaWorkload(command []string) bool {
	if len(command) < 2 {
		return false
	}
	base := filepath.Base(command[0])
	return base == "java" || base == "java.exe"
}

// jfrProfile is the part of `jfr print --json --events jdk.ExecutionSample` this needs. Every frame is
// deeply nested in the JFR JSON; only the method's class/method name and the line number are read.
type jfrProfile struct {
	Recording struct {
		Events []struct {
			Values struct {
				StackTrace struct {
					Frames []struct {
						Method struct {
							Name string `json:"name"`
							Type struct {
								Name string `json:"name"`
							} `json:"type"`
						} `json:"method"`
						LineNumber int `json:"lineNumber"`
					} `json:"frames"`
				} `json:"stackTrace"`
			} `json:"values"`
		} `json:"events"`
	} `json:"recording"`
}

// summariseJava turns JFR ExecutionSample events into self time per method: the first frame of each stack.
// File is "<ClassName>.java", which the caller maps to a unit by its base name.
func summariseJava(raw []byte) ([]Hot, int, error) {
	var prof jfrProfile
	if err := json.Unmarshal(raw, &prof); err != nil {
		return nil, 0, fmt.Errorf("jfr print json: %w", err)
	}
	events := prof.Recording.Events
	if len(events) == 0 {
		return nil, 0, nil
	}
	merged := map[string]*Hot{}
	for _, e := range events {
		frames := e.Values.StackTrace.Frames
		if len(frames) == 0 {
			continue
		}
		top := frames[0]
		cls := strings.ReplaceAll(top.Method.Type.Name, "/", ".")
		key := cls + "." + top.Method.Name
		h, ok := merged[key]
		if !ok {
			h = &Hot{Function: top.Method.Name, File: cls + ".java", Line: top.LineNumber}
			merged[key] = h
		}
		h.Share += 1.0 / float64(len(events)) * 100
	}
	out := make([]Hot, 0, len(merged))
	for _, h := range merged {
		out = append(out, *h)
	}
	sortHot(out)
	return out, len(events), nil
}
