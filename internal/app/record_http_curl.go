package app

import (
	"errors"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// scanHTTPRecordExamples reads local curl commands from Markdown fences and
// shell scripts in the repository. Only requests addressed to loopback are
// returned: a documentation example pointing at an external service is not a
// request the recorder may make with the repository's state.
func scanHTTPRecordExamples(repo string) []wireRequest {
	var out []wireRequest
	_ = filepath.WalkDir(repo, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		rel, err := filepath.Rel(repo, path)
		if err != nil {
			return nil
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) > 4 {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".git", "node_modules", "target", "vendor", "golang-anything-cases", "spec":
				if path != repo {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		markdown := ext == ".md" || ext == ".markdown"
		if !markdown && ext != ".sh" {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil || !utf8.Valid(raw) {
			return nil
		}
		docDir := filepath.Dir(path)
		fence := ""
		pending := ""
		for _, rawLine := range strings.Split(string(raw), "\n") {
			line := strings.TrimSpace(rawLine)
			if markdown {
				if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
					pending = ""
					if fence != "" {
						fence = ""
					} else {
						trimmed := strings.TrimLeft(line, "`~")
						fields := strings.Fields(trimmed)
						if len(fields) > 0 {
							fence = strings.ToLower(fields[0])
						} else {
							fence = "plain"
						}
					}
					continue
				}
				if fence == "" {
					continue
				}
				if pending != "" {
					line = rawLine
				} else {
					start := strings.TrimLeft(rawLine, " \t")
					if rest, ok := strings.CutPrefix(start, "$ "); ok {
						line = rest
					} else if fence == "sh" || fence == "bash" || fence == "shell" || fence == "zsh" {
						line = start
					} else {
						continue
					}
				}
			} else if pending != "" {
				line = rawLine
			} else {
				start := strings.TrimLeft(rawLine, " \t")
				line = strings.TrimPrefix(start, "$ ")
			}
			if head, continued := httpRecordShellContinued(line); continued {
				pending += head
				continue
			}
			command := strings.TrimSpace(pending + line)
			pending = ""
			if !strings.HasPrefix(command, "curl ") && command != "curl" {
				continue
			}
			if req, ok := parseHTTPRecordCurl(command, repo, docDir); ok {
				out = append(out, req)
			}
		}
		return nil
	})
	return out
}

func httpRecordShellContinued(line string) (string, bool) {
	trimmed := strings.TrimRight(line, "\r")
	if !strings.HasSuffix(trimmed, "\\") {
		return "", false
	}
	head := strings.TrimSuffix(trimmed, "\\")
	backslashes := 0
	for i := len(head) - 1; i >= 0 && head[i] == '\\'; i-- {
		backslashes++
	}
	if backslashes%2 == 1 {
		return "", false
	}
	return head, true
}

func parseHTTPRecordCurl(command, repo, docDir string) (wireRequest, bool) {
	words, err := splitHTTPRecordShell(command)
	if err != nil || len(words) < 2 || words[0] != "curl" {
		return wireRequest{}, false
	}
	method := ""
	target := ""
	var headers []httpHeader
	var data []string
	jsonInput := false
	for i := 1; i < len(words); i++ {
		word := words[i]
		takeValue := func() (string, bool) {
			if index := strings.IndexByte(word, '='); index > 0 {
				return word[index+1:], true
			}
			if i+1 >= len(words) {
				return "", false
			}
			i++
			return words[i], true
		}
		switch {
		case word == "-X" || strings.HasPrefix(word, "-X") && len(word) > 2 || word == "--request" || strings.HasPrefix(word, "--request="):
			value := ""
			if strings.HasPrefix(word, "-X") && len(word) > 2 {
				value = word[2:]
			} else if strings.HasPrefix(word, "--request=") {
				value = strings.TrimPrefix(word, "--request=")
			} else {
				var ok bool
				value, ok = takeValue()
				if !ok {
					return wireRequest{}, false
				}
			}
			if !isHTTPToken(value) {
				return wireRequest{}, false
			}
			method = value
		case word == "-H" || strings.HasPrefix(word, "-H") && len(word) > 2 || word == "--header" || strings.HasPrefix(word, "--header="):
			value := ""
			var ok bool
			if strings.HasPrefix(word, "-H") && len(word) > 2 {
				value, ok = word[2:], true
			} else if strings.HasPrefix(word, "--header=") {
				value, ok = strings.TrimPrefix(word, "--header="), true
			} else {
				value, ok = takeValue()
			}
			if !ok {
				return wireRequest{}, false
			}
			name, headerValue, found := strings.Cut(value, ":")
			name = strings.TrimSpace(name)
			if !found || !isHTTPToken(name) || strings.ContainsAny(headerValue, "\r\n") {
				return wireRequest{}, false
			}
			headers = append(headers, httpHeader{Name: name, Value: strings.TrimSpace(headerValue)})
		case word == "-d" || strings.HasPrefix(word, "-d") && len(word) > 2 || word == "--data" || word == "--data-raw" || word == "--data-binary" ||
			strings.HasPrefix(word, "--data=") || strings.HasPrefix(word, "--data-raw=") || strings.HasPrefix(word, "--data-binary="):
			value := ""
			var ok bool
			if strings.HasPrefix(word, "-d") && len(word) > 2 {
				value, ok = word[2:], true
			} else if strings.HasPrefix(word, "--data=") {
				value, ok = strings.TrimPrefix(word, "--data="), true
			} else if strings.HasPrefix(word, "--data-raw=") {
				value, ok = strings.TrimPrefix(word, "--data-raw="), true
			} else if strings.HasPrefix(word, "--data-binary=") {
				value, ok = strings.TrimPrefix(word, "--data-binary="), true
			} else {
				value, ok = takeValue()
			}
			if !ok {
				return wireRequest{}, false
			}
			if strings.HasPrefix(value, "@") {
				path := strings.TrimPrefix(value, "@")
				if !filepath.IsAbs(path) {
					path = filepath.Join(docDir, path)
					if _, statErr := os.Stat(path); statErr != nil {
						path = filepath.Join(repo, strings.TrimPrefix(value, "@"))
					}
				}
				raw, readErr := os.ReadFile(path)
				if readErr != nil {
					return wireRequest{}, false
				}
				value = string(raw)
			}
			data = append(data, value)
		case word == "--json" || strings.HasPrefix(word, "--json="):
			value, ok := takeValue()
			if !ok {
				return wireRequest{}, false
			}
			data = append(data, value)
			jsonInput = true
		case word == "-G" || strings.HasPrefix(word, "--get"):
			return wireRequest{}, false
		case word == "-u" || word == "--user" || word == "-b" || word == "--cookie" ||
			word == "-c" || word == "--cookie-jar" || word == "--oauth2-bearer":
			return wireRequest{}, false
		case strings.HasPrefix(word, "-"):
			if !httpRecordCurlFlagWithoutValue(word) {
				return wireRequest{}, false
			}
		default:
			if target != "" {
				return wireRequest{}, false
			}
			target = word
		}
	}
	if target == "" {
		return wireRequest{}, false
	}
	if !strings.Contains(target, "://") {
		target = "http://" + target
	}
	parsed, err := url.Parse(target)
	scheme := strings.ToLower(parsed.Scheme)
	if err != nil || parsed.User != nil || (scheme != "http" && scheme != "https") || !httpRecordLocalHost(parsed.Hostname()) {
		return wireRequest{}, false
	}
	path := parsed.RequestURI()
	if path == "" {
		path = "/"
	}
	if !lastHTTPPathValid(path) {
		return wireRequest{}, false
	}
	if method == "" {
		method = "GET"
		if len(data) > 0 {
			method = "POST"
		}
	}
	req := wireRequest{Method: method, Target: path, Version: "HTTP/1.1"}
	if len(data) > 0 {
		req.Body = []byte(strings.Join(data, "&"))
		req.HasBody = true
	}
	if jsonInput || len(data) > 0 {
		found := false
		for _, h := range headers {
			if strings.EqualFold(h.Name, "content-type") {
				found = true
			}
		}
		if !found {
			value := "application/x-www-form-urlencoded"
			if jsonInput {
				value = "application/json"
			}
			headers = append(headers, httpHeader{Name: "Content-Type", Value: value})
		}
	}
	req.Headers = headers
	return req, true
}

func httpRecordCurlFlagWithoutValue(word string) bool {
	switch word {
	case "-s", "--silent", "-S", "--show-error", "-i", "--include", "-v", "--verbose",
		"-L", "--location", "--compressed", "-k", "--insecure", "-f", "--fail", "-g", "--globoff", "--fail-with-body":
		return true
	}
	if strings.HasPrefix(word, "-") && !strings.HasPrefix(word, "--") && len(word) > 2 {
		for _, flag := range word[1:] {
			if !strings.ContainsRune("sSiLvkfg", flag) {
				return false
			}
		}
		return true
	}
	for _, prefix := range []string{"--max-time=", "--connect-timeout=", "--retry="} {
		if strings.HasPrefix(word, prefix) {
			return true
		}
	}
	return false
}

func httpRecordLocalHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

func splitHTTPRecordShell(line string) ([]string, error) {
	var words []string
	var current strings.Builder
	quote := byte(0)
	escaped := false
	haveWord := false
	flush := func() {
		if haveWord {
			words = append(words, current.String())
			current.Reset()
			haveWord = false
		}
	}
	for i := 0; i < len(line); i++ {
		c := line[i]
		if escaped {
			current.WriteByte(c)
			haveWord = true
			escaped = false
			continue
		}
		if quote == '\'' {
			if c == '\'' {
				quote = 0
			} else {
				current.WriteByte(c)
			}
			haveWord = true
			continue
		}
		if quote == '"' {
			switch c {
			case '"':
				quote = 0
			case '\\':
				escaped = true
			default:
				current.WriteByte(c)
			}
			haveWord = true
			continue
		}
		switch c {
		case '\\':
			escaped = true
			haveWord = true
		case '\'', '"':
			quote = c
			haveWord = true
		case ' ', '\t', '\r', '\n':
			flush()
		case '|', '&', ';', '<', '>', '(', ')':
			return nil, errors.New("shell operator in curl example")
		case '#':
			if current.Len() == 0 {
				i = len(line)
				continue
			}
			current.WriteByte(c)
			haveWord = true
		default:
			current.WriteByte(c)
			haveWord = true
		}
	}
	if quote != 0 || escaped {
		return nil, errors.New("unterminated shell word")
	}
	flush()
	return words, nil
}

func httpRecordRequestKey(req wireRequest) string {
	var b strings.Builder
	b.WriteString(req.Method)
	b.WriteByte(' ')
	b.WriteString(req.Target)
	b.WriteByte(0)
	b.Write(req.Body)
	headers := append([]httpHeader{}, req.Headers...)
	sort.SliceStable(headers, func(i, j int) bool {
		return strings.ToLower(headers[i].Name) < strings.ToLower(headers[j].Name)
	})
	for _, header := range headers {
		b.WriteByte(0)
		b.WriteString(strings.ToLower(header.Name))
		b.WriteByte(':')
		b.WriteString(header.Value)
	}
	return b.String()
}
