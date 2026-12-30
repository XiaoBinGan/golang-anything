// Package personaldata ports rust-anything's src/personal_data.rs likely-data scanner.
package personaldata

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Kind is a likely personal-data category.
type Kind string

const (
	EmailAddress Kind = "email_address"
	CardNumber   Kind = "card_number"
	PrivateKey   Kind = "private_key"
	AccessKey    Kind = "access_key"
)

var emailREOnce sync.Once
var emailRECache *regexp.Regexp

func emailRE() *regexp.Regexp {
	emailREOnce.Do(func() {
		emailRECache = regexp.MustCompile(`(?i)([a-z0-9._%+'-]*[a-z0-9_+-])(?:@|%40)((?:[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.)+(?:[a-z]{2,}|xn--[a-z0-9-]+))`)
	})
	return emailRECache
}

var cardREOnce sync.Once
var cardRECache *regexp.Regexp

func cardRE() *regexp.Regexp {
	cardREOnce.Do(func() {
		cardRECache = regexp.MustCompile(`[0-9]{14,16}|[0-9]{4} [0-9]{4} [0-9]{4} [0-9]{4}|[0-9]{4}-[0-9]{4}-[0-9]{4}-[0-9]{4}|[0-9]{4} [0-9]{6} [0-9]{4,5}|[0-9]{4}-[0-9]{6}-[0-9]{4,5}`)
	})
	return cardRECache
}

var privateKeyREOnce sync.Once
var privateKeyRECache *regexp.Regexp

func privateKeyRE() *regexp.Regexp {
	privateKeyREOnce.Do(func() {
		privateKeyRECache = regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY(?: BLOCK)?-----`)
	})
	return privateKeyRECache
}

var accessKeyREOnce sync.Once
var accessKeyRECache *regexp.Regexp

func accessKeyRE() *regexp.Regexp {
	accessKeyREOnce.Do(func() {
		accessKeyRECache = regexp.MustCompile(`\b(?:(?:AKIA|ASIA)[A-Z0-9]{16}|gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,}|glpat-[A-Za-z0-9_-]{20,}|npm_[A-Za-z0-9]{36}|[sr]k_live_[A-Za-z0-9]{16,}|sk-(?:ant|proj)-[A-Za-z0-9_-]{20,}|xox[abeoprs]-[A-Za-z0-9-]{10,}|AIza[A-Za-z0-9_-]{35})`)
	})
	return accessKeyRECache
}

var fileEndingsOnce sync.Once
var fileEndings map[string]bool

func fileEndingsMap() map[string]bool {
	fileEndingsOnce.Do(func() {
		fileEndings = map[string]bool{"avif": true, "css": true, "gif": true, "html": true, "ico": true, "jpeg": true, "jpg": true, "js": true, "json": true, "jsx": true, "md": true, "mjs": true, "pdf": true, "png": true, "scss": true, "svg": true, "ts": true, "tsx": true, "txt": true, "webp": true, "xml": true, "yml": true}
	})
	return fileEndings
}

// Found summarizes likely data without retaining values.
type Found struct {
	Cases   int          `json:"cases"`
	Kinds   map[Kind]int `json:"kinds"`
	Warning string       `json:"warning"`
}

func (k Kind) name() string {
	switch k {
	case EmailAddress:
		return "an email address"
	case CardNumber:
		return "a card number"
	case PrivateKey:
		return "a private key"
	case AccessKey:
		return "an access key"
	}
	return string(k)
}

func countFound(sets []map[Kind]bool) *Found {
	total := 0
	kinds := map[Kind]int{}
	for _, s := range sets {
		if len(s) == 0 {
			continue
		}
		total++
		for k := range s {
			kinds[k]++
		}
	}
	if total == 0 {
		return nil
	}
	keys := make([]Kind, 0, len(kinds))
	for k := range kinds {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	listed := make([]string, 0, len(keys))
	for _, k := range keys {
		listed = append(listed, fmt.Sprintf("%s in %d", k.name(), kinds[k]))
	}
	hold := "hold"
	if total == 1 {
		hold = "holds"
	}
	return &Found{Cases: total, Kinds: kinds, Warning: fmt.Sprintf("%d recorded from the inputs you supplied %s what looks like personal data or a key: %s. The recording is meant to be committed. If it is real, replace it in your inputs with made-up values (addresses at example.com) and record again. Only common forms of these four are looked for: email addresses, card numbers, private keys and access keys", total, hold, strings.Join(listed, ", "))}
}

func reservedDomain(domain string) bool {
	domain = strings.ToLower(domain)
	labels := strings.Split(domain, ".")
	last := labels[len(labels)-1]
	if last == "example" || last == "test" || last == "invalid" || last == "localhost" || last == "local" {
		return true
	}
	return len(labels) >= 2 && labels[len(labels)-2] == "example" && (last == "com" || last == "net" || last == "org" || last == "edu")
}
func digits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
func hasEmail(text string) bool {
	for _, m := range emailRE().FindAllStringSubmatchIndex(text, -1) {
		local, domain := text[m[2]:m[3]], strings.ToLower(text[m[4]:m[5]])
		labels := strings.Split(domain, ".")
		first, second := labels[0], ""
		if len(labels) > 1 {
			second = labels[1]
		}
		version := digits(first) && len(second) > 0 && second[0] >= '0' && second[0] <= '9'
		file := len(labels) > 0 && fileEndingsMap()[labels[len(labels)-1]]
		placeholder := len(local) == 1 && len(first) == 1
		before := text[:m[2]]
		if i := strings.LastIndexAny(before, " \t\n\"'<>"); i >= 0 {
			before = before[i+1:]
		}
		inAddress := false
		if i := strings.Index(before, "://"); i >= 0 {
			rest := before[i+3:]
			inAddress = !strings.ContainsAny(rest, "/?#")
		}
		if !(reservedDomain(domain) || version || file || placeholder || inAddress || strings.EqualFold(local, "git")) {
			return true
		}
	}
	return false
}
func checkDigit(s string) bool {
	sum := 0
	for i := 0; i < len(s); i++ {
		d := int(s[len(s)-1-i] - '0')
		if i%2 == 1 {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
	}
	return sum%10 == 0
}
func cardNetwork(s string) bool {
	atoi := func(n int) int {
		if n > len(s) {
			return 0
		}
		v := 0
		for i := 0; i < n; i++ {
			v = v*10 + int(s[i]-'0')
		}
		return v
	}
	switch len(s) {
	case 14:
		p3, p2 := atoi(3), atoi(2)
		return (p3 >= 300 && p3 <= 305) || p2 == 36 || p2 == 38 || p2 == 39
	case 15:
		p2 := atoi(2)
		return p2 == 34 || p2 == 37
	case 16:
		p1, p2, p3, p4 := atoi(1), atoi(2), atoi(3), atoi(4)
		return p1 == 4 || (p2 >= 51 && p2 <= 55) || p2 == 62 || p2 == 65 || (p3 >= 644 && p3 <= 649) || (p4 >= 2221 && p4 <= 2720) || (p4 >= 3528 && p4 <= 3589) || p4 == 6011
	}
	return false
}
func hasCard(text string) bool {
	joined := func(r rune) bool {
		return (r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r == '.' || r == '-' || r == '_'
	}
	for _, loc := range cardRE().FindAllStringIndex(text, -1) {
		before := rune(0)
		if loc[0] > 0 {
			rs := []rune(text[:loc[0]])
			before = rs[len(rs)-1]
		}
		after := text[loc[1]:]
		ends := true
		if len(after) > 0 {
			r := []rune(after)[0]
			if r == '.' || r == '-' {
				rest := after[len(string(r)):]
				ends = !(len(rest) > 0 && joined([]rune(rest)[0]))
			} else {
				ends = !joined(r)
			}
		}
		ds := strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, text[loc[0]:loc[1]])
		if !joined(before) && ends && cardNetwork(ds) && checkDigit(ds) {
			return true
		}
	}
	return false
}
func kindsIn(text string, out map[Kind]bool) {
	if hasEmail(text) {
		out[EmailAddress] = true
	}
	if hasCard(text) {
		out[CardNumber] = true
	}
	if privateKeyRE().MatchString(text) {
		out[PrivateKey] = true
	}
	if accessKeyRE().MatchString(text) {
		out[AccessKey] = true
	}
}

// Likely reports whether text looks like personal data or a key.
func Likely(text string) bool { s := map[Kind]bool{}; kindsIn(text, s); return len(s) > 0 }
func inValue(v any, out map[Kind]bool) {
	switch x := v.(type) {
	case string:
		kindsIn(x, out)
	case []any:
		for _, i := range x {
			inValue(i, out)
		}
	case map[string]any:
		for k, i := range x {
			kindsIn(k, out)
			inValue(i, out)
		}
	}
}

// InCases scans supplied-recorded cases and returns a value-free warning.
func InCases(cases []map[string]any) *Found {
	var sets []map[Kind]bool
	for _, c := range cases {
		if from, ok := c["from"].(map[string]any); ok {
			if src, ok := from["source"].(string); ok {
				switch src {
				case "boundary", "domain", "search", "fuzz", "generated":
					continue
				}
			}
		} else {
			continue
		}
		s := map[Kind]bool{}
		for _, f := range []string{"args", "kwargs", "ctor", "calls"} {
			inValue(c[f], s)
		}
		sets = append(sets, s)
	}
	return countFound(sets)
}
