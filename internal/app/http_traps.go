package app

import (
	"encoding/json"
	"errors"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/rustutf8"
)

// httpUnknownRoute is the unknown-route trap path from the upstream HTTP
// recorder. A server that answers it means the route table was not fully
// recorded, so the trap is always kept ahead of generated probes.
const httpUnknownRoute = "/rust-anything-missing"

// maxHTTPTraps bounds the generated HTTP probes. Reserved traps are kept
// first; unique probes beyond the bound are counted as dropped.
const maxHTTPTraps = 300

var httpIntTraps = [...]string{
	"-7",
	"0",
	"-1",
	"2147483648",
	"9007199254740993",
	"9223372036854775807",
	"-9223372036854775808",
	"18446744073709551616",
}

var httpFloatTraps = [...]string{
	"-0.0",
	"0.1",
	"0.30000000000000004",
	"1e21",
	"1e-7",
	"5e-324",
	"1.7976931348623157e308",
}

var httpStringTraps = [...]string{
	"héllo wörld",
	"👍🏽 thumbs",
	"日本語",
	"",
	"e\u0301",
	"İstanbul",
	"straße",
	"ılık ırmak",
	"👨\u200d👩\u200d👧 family",
	"a\u00a0b",
}

var httpStdinTraps = [...]string{
	"naïve café 👍🏽\nsecond line\n",
	"",
	"日本語 テキスト\r\nline two\r\n",
	"  spaced   out  \n\n",
}

var httpJSONTraps = [...]string{
	`{"zebra":1,"apple":2,"10":3,"2":4,"é":5,"Apple":6}`,
	`{"n":9007199254740993,"f":1e21,"t":0.1,"neg":-7}`,
	`{"extra":{"keep":"v1"}}`,
	`{"extra":{"keep":"v1"},"value":null}`,
	`{"extra":{"keep":"v1"},"value":false}`,
	`{"extra":{"keep":"v1"},"value":0}`,
}

// httpTrapValues picks the boundary values for the type a recorded path
// segment or query value appears to have.
func httpTrapValues(raw string) []string {
	if parsesI128(raw) {
		return httpIntTraps[:]
	}
	if parsed, err := strconv.ParseFloat(raw, 64); err == nil || errors.Is(err, strconv.ErrRange) {
		if parsed == parsed && strings.ContainsAny(raw, ".eE") {
			return httpFloatTraps[:]
		}
	}
	return httpStringTraps[:]
}

func parsesI128(text string) bool {
	if text == "" {
		return false
	}
	digits := text
	if digits[0] == '+' || digits[0] == '-' {
		digits = digits[1:]
	}
	if digits == "" {
		return false
	}
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return false
		}
	}
	value, ok := new(big.Int).SetString(text, 10)
	if !ok {
		return false
	}
	limit := new(big.Int).Lsh(big.NewInt(1), 127)
	if text[0] == '-' {
		return value.Cmp(new(big.Int).Neg(limit)) >= 0
	}
	return value.Cmp(new(big.Int).Sub(limit, big.NewInt(1))) <= 0
}

// httpPercentDecode decodes only complete %HH escapes; malformed escapes stay
// literal. Invalid UTF-8 becomes the replacement character, as upstream's
// lossy decode does.
func httpPercentDecode(text string) string {
	bytes := make([]byte, 0, len(text))
	for i := 0; i < len(text); {
		if text[i] == '%' && i+2 < len(text) {
			high, highOK := httpHexValue(text[i+1])
			low, lowOK := httpHexValue(text[i+2])
			if highOK && lowOK {
				bytes = append(bytes, high<<4|low)
				i += 3
				continue
			}
		}
		bytes = append(bytes, text[i])
		i++
	}
	return rustutf8.Lossy(bytes)
}

func httpHexValue(b byte) (byte, bool) {
	switch {
	case '0' <= b && b <= '9':
		return b - '0', true
	case 'a' <= b && b <= 'f':
		return b - 'a' + 10, true
	case 'A' <= b && b <= 'F':
		return b - 'A' + 10, true
	default:
		return 0, false
	}
}

func httpPercentEncode(text string) string {
	const hex = "0123456789ABCDEF"
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		b := text[i]
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') ||
			b == '-' || b == '.' || b == '_' || b == '~' {
			out.WriteByte(b)
			continue
		}
		out.WriteByte('%')
		out.WriteByte(hex[b>>4])
		out.WriteByte(hex[b&0x0f])
	}
	return out.String()
}

func cloneWireRequest(req wireRequest) wireRequest {
	cloned := req
	cloned.Headers = append([]httpHeader(nil), req.Headers...)
	cloned.Body = append([]byte(nil), req.Body...)
	return cloned
}

// httpWireRequestKey is the deduplication key for generated traps: method,
// target, sorted headers, body presence and body bytes.
func httpWireRequestKey(req wireRequest) string {
	headers := append([]httpHeader(nil), req.Headers...)
	sort.Slice(headers, func(i, j int) bool {
		if headers[i].Name != headers[j].Name {
			return headers[i].Name < headers[j].Name
		}
		return headers[i].Value < headers[j].Value
	})
	var b strings.Builder
	write := func(value string) {
		b.WriteString(strconv.Itoa(len(value)))
		b.WriteByte(':')
		b.WriteString(value)
		b.WriteByte('|')
	}
	write(req.Method)
	write(req.Target)
	b.WriteString(strconv.FormatBool(req.HasBody))
	b.WriteByte('|')
	write(string(req.Body))
	for _, header := range headers {
		write(header.Name)
		write(header.Value)
	}
	return b.String()
}

func httpInterleave(groups [][]wireRequest) []wireRequest {
	queues := make([][]wireRequest, len(groups))
	for i, group := range groups {
		queues[i] = append([]wireRequest(nil), group...)
	}
	total := 0
	for _, group := range groups {
		total += len(group)
	}
	out := make([]wireRequest, 0, total)
	for {
		progressed := false
		for i := range queues {
			if len(queues[i]) == 0 {
				continue
			}
			out = append(out, queues[i][0])
			queues[i] = queues[i][1:]
			progressed = true
		}
		if !progressed {
			return out
		}
	}
}

// httpSpreadTraps keeps reserved traps first, then spreads generated traps
// round-robin across bases. Duplicates of existing requests or earlier traps
// are skipped before the limit is applied.
func httpSpreadTraps(groups [][]wireRequest, reserved []wireRequest, existing map[string]bool, limit int) ([]wireRequest, int) {
	seen := make(map[string]bool, len(existing))
	for key := range existing {
		seen[key] = true
	}
	out := make([]wireRequest, 0)
	dropped := 0
	keep := func(req wireRequest) bool {
		key := httpWireRequestKey(req)
		if seen[key] {
			return false
		}
		seen[key] = true
		if len(out) < limit {
			out = append(out, req)
		} else {
			dropped++
		}
		return true
	}
	for _, req := range reserved {
		keep(req)
	}
	queues := make([][]wireRequest, len(groups))
	for i, group := range groups {
		queues[i] = append([]wireRequest(nil), group...)
	}
	for {
		any := false
		for i := range queues {
			for len(queues[i]) > 0 {
				req := queues[i][0]
				queues[i] = queues[i][1:]
				if keep(req) {
					any = true
					break
				}
			}
		}
		if !any {
			return out, dropped
		}
	}
}

func wireRequestBodyIsJSON(req wireRequest) bool {
	if !req.HasBody && len(req.Body) == 0 {
		return false
	}
	var value any
	if err := json.Unmarshal(req.Body, &value); err != nil {
		return false
	}
	switch value.(type) {
	case map[string]any, []any:
		return true
	default:
		return false
	}
}

// httpTraps generates bounded boundary probes for recorded requests: typed
// values for path segments and query values, body traps, and the reserved
// unknown-route probe. Returned probes are unique and distinct from bases.
func httpTraps(bases []wireRequest) ([]wireRequest, int) {
	perBase := make([][]wireRequest, 0, len(bases))
	for _, base := range bases {
		var slots [][]wireRequest
		path, query, hasQuery := strings.Cut(base.Target, "?")
		segments := strings.Split(path, "/")
		for i := 2; i < len(segments); i++ {
			raw := httpPercentDecode(segments[i])
			var slot []wireRequest
			for _, value := range httpTrapValues(raw) {
				if value == raw {
					continue
				}
				parts := append([]string(nil), segments...)
				parts[i] = httpPercentEncode(value)
				req := cloneWireRequest(base)
				req.Target = strings.Join(parts, "/")
				if hasQuery {
					req.Target += "?" + query
				}
				slot = append(slot, req)
			}
			if len(slot) > 0 {
				slots = append(slots, slot)
			}
		}
		if hasQuery {
			pairs := strings.Split(query, "&")
			for i, pair := range pairs {
				key, raw, ok := strings.Cut(pair, "=")
				if !ok {
					continue
				}
				decoded := httpPercentDecode(raw)
				var slot []wireRequest
				for _, value := range httpTrapValues(decoded) {
					if value == decoded {
						continue
					}
					changed := append([]string(nil), pairs...)
					changed[i] = key + "=" + httpPercentEncode(value)
					req := cloneWireRequest(base)
					req.Target = path + "?" + strings.Join(changed, "&")
					slot = append(slot, req)
				}
				if len(slot) > 0 {
					slots = append(slots, slot)
				}
			}
		}
		if base.HasBody {
			values := httpStdinTraps[:]
			if wireRequestBodyIsJSON(base) {
				values = httpJSONTraps[:]
			}
			slot := make([]wireRequest, 0, len(values))
			for _, value := range values {
				req := cloneWireRequest(base)
				req.Body = []byte(value)
				req.HasBody = true
				slot = append(slot, req)
			}
			slots = append(slots, slot)
		}
		perBase = append(perBase, httpInterleave(slots))
	}
	existing := make(map[string]bool, len(bases))
	for _, base := range bases {
		existing[httpWireRequestKey(base)] = true
	}
	unknown := wireRequest{Method: "GET", Target: httpUnknownRoute}
	return httpSpreadTraps(perBase, []wireRequest{unknown}, existing, maxHTTPTraps)
}
