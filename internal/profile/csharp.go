package profile

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
)

// isDotnetCommand says the program is the dotnet muxer, whatever it is asked to run. dotnet-trace wraps a
// compiled assembly; `dotnet run` would trace the CLI and its wait, not the app.
func isDotnetCommand(command []string) bool {
	if len(command) == 0 {
		return false
	}
	base := command[0]
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	return base == "dotnet" || base == "dotnet.exe"
}

// isDotnetWorkload recognises `dotnet <assembly.dll> ...`: the shape dotnet-trace can trace.
func isDotnetWorkload(command []string) bool {
	if len(command) < 2 || !isDotnetCommand(command) {
		return false
	}
	arg := command[1]
	if strings.HasPrefix(arg, "-") {
		return false
	}
	return strings.HasSuffix(arg, ".dll") || strings.HasSuffix(arg, ".exe")
}

// dotnetTrace locates dotnet-trace on PATH (or GOLANG_ANYTHING_DOTNET_TRACE); a tool installed with
// `dotnet tool install --global dotnet-trace` lives in ~/.dotnet/tools, which is often not on PATH.
func dotnetTrace() string {
	if env := os.Getenv("GOLANG_ANYTHING_DOTNET_TRACE"); env != "" {
		return env
	}
	if p, err := exec.LookPath("dotnet-trace"); err == nil {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil {
		p := home + "/.dotnet/tools/dotnet-trace"
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// speedscopeProfile is the evented SpeedScope shape dotnet-trace writes: every O/C event opens/closes a frame
// at a point in time. The sampled thread time is nested under the managed stack as a synthetic CPU_TIME frame,
// which is attributed to its nearest non-synthetic ancestor.
type speedscopeProfile struct {
	Shared struct {
		Frames []struct {
			Name string `json:"name"`
		} `json:"frames"`
	} `json:"shared"`
	Profiles []struct {
		Type   string `json:"type"`
		Events []struct {
			Type  string  `json:"type"`
			At    float64 `json:"at"`
			Frame int     `json:"frame"`
		} `json:"events"`
	} `json:"profiles"`
}

func isDotnetSynthetic(name string) bool {
	return name == "CPU_TIME" || name == "UNMANAGED_CODE_TIME" || name == "(Non-Activities)" ||
		name == "Threads" || strings.HasPrefix(name, "Thread (") || strings.HasPrefix(name, "Process")
}

// parseDotnetFrame turns "Work!Math2.Hot(int32)" into ("Math2", "Hot", true); runtime frame names without an
// assembly prefix are left out.
func parseDotnetFrame(name string) (class, method string, ok bool) {
	bang := strings.Index(name, "!")
	if bang < 0 {
		return "", "", false
	}
	rest := name[bang+1:]
	if i := strings.Index(rest, "("); i >= 0 {
		rest = rest[:i]
	}
	dot := strings.LastIndex(rest, ".")
	if dot < 0 {
		return "", "", false
	}
	return rest[:dot], rest[dot+1:], true
}

// summariseDotnetTrace computes self time from dotnet-trace SpeedScope events: when a synthetic CPU_TIME frame
// closes, its duration goes to the nearest enclosing real managed frame.
func summariseDotnetTrace(raw []byte) ([]Hot, int, error) {
	var prof speedscopeProfile
	if err := json.Unmarshal(raw, &prof); err != nil {
		return nil, 0, err
	}
	frames := prof.Shared.Frames
	nameOf := func(i int) string {
		if i < 0 || i >= len(frames) {
			return ""
		}
		return frames[i].Name
	}
	type openFrame struct {
		frame int
		at    float64
	}
	merged := map[string]*Hot{}
	total := 0.0
	samples := 0
	for _, p := range prof.Profiles {
		var stack []openFrame
		for _, ev := range p.Events {
			if ev.Type == "O" {
				stack = append(stack, openFrame{frame: ev.Frame, at: ev.At})
				continue
			}
			if len(stack) == 0 {
				continue
			}
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			name := nameOf(top.frame)
			if name != "CPU_TIME" && !strings.HasSuffix(name, "!CPU_TIME") {
				continue
			}
			samples++
			dur := ev.At - top.at
			parent := -1
			for i := len(stack) - 1; i >= 0; i-- {
				if !isDotnetSynthetic(nameOf(stack[i].frame)) {
					parent = stack[i].frame
					break
				}
			}
			if parent < 0 {
				continue
			}
			class, method, ok := parseDotnetFrame(nameOf(parent))
			if !ok {
				continue
			}
			key := class + "." + method
			h, ok := merged[key]
			if !ok {
				h = &Hot{Function: method, File: class + ".cs"}
				merged[key] = h
			}
			h.Share += dur
			total += dur
		}
	}
	out := make([]Hot, 0, len(merged))
	for _, h := range merged {
		if total > 0 {
			h.Share = h.Share / total * 100
		}
		out = append(out, *h)
	}
	sortHot(out)
	return out, samples, nil
}
