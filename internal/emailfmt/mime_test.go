package emailfmt

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func wants(t *testing.T, got, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Fatalf("output does not contain %q:\n%s", want, got)
	}
}

func TestMultipartBodyWithoutOpeningBoundaryIsPreservedAsText(t *testing.T) {
	mail := "From: a@b.test\r\nSubject: malformed multipart\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=missing-boundary\r\n\r\n" +
		"This message has content but no matching boundary delimiter.\r\n"
	got := FormatEmail(mail)
	wants(t, got, "part text/plain\nThis message has content but no matching boundary delimiter.")
}

func TestMultipartBodyWithoutClosingBoundaryKeepsLastPart(t *testing.T) {
	mail := "From: a@b.test\r\nSubject: cut\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=b1\r\n\r\n" +
		"--b1\r\nContent-Type: text/plain\r\n\r\nfirst part\r\n" +
		"--b1\r\nContent-Type: text/plain\r\n\r\nlast part\r\n"
	got := FormatEmail(mail)
	wants(t, got, "first part")
	wants(t, got, "last part")
}

func TestWindows1252HeaderAndQuotedPrintableBodyDecode(t *testing.T) {
	mail := "Subject: =?windows-1252?Q?=80_=93hi=94?=\r\n" +
		"Content-Type: text/plain; charset=\"windows-1252\"\r\n" +
		"Content-Transfer-Encoding: quoted-printable\r\n\r\n" +
		"=93hi=94 costs =805\r\n"
	got := FormatEmail(mail)
	wants(t, got, "Subject: € “hi”\n")
	wants(t, got, "part text/plain\n“hi” costs €5\n")
	if strings.ContainsRune(got, '\u0080') || strings.ContainsRune(got, '\u0093') {
		t.Fatalf("C1 controls leaked into %q", got)
	}
}

func TestLatin1HeaderDecodesByteForByte(t *testing.T) {
	wants(t, FormatEmail("Subject: =?ISO-8859-1?Q?Caf=E9?=\r\n\r\n"), "Subject: Café\n")
}

func TestISO2022JPEncodedWordsStaySeparate(t *testing.T) {
	got := FormatEmail("Subject: =?iso-2022-jp?Q?=1B$B$\"=1B(B?= =?iso-2022-jp?Q?=1B$B$\"=1B(B?=\r\n\r\n")
	wants(t, got, "Subject: ああ\n")
}

func TestUTF16BodyReadsBOM(t *testing.T) {
	mail := "Content-Type: text/plain; charset=\"utf-16\"\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n/v8AQQ==\r\n"
	wants(t, FormatEmail(mail), "part text/plain\nA\n")
}

func TestMultibyteTextAroundEncodedWords(t *testing.T) {
	wants(t, FormatEmail("Subject: é\r\n\r\n"), "Subject: é\n")
	wants(t, FormatEmail("Subject: =?UTF-8?Q?a?=é\r\n\r\n"), "Subject: aé\n")
	wants(t, FormatEmail("Subject: =?UTF-8?Q?hello?=\r\n\r\n"), "Subject: hello\n")
	wants(t, FormatEmail("Subject: é =?UTF-8?Q?a?=\r\n\r\n"), "Subject: é a\n")
}

func encodedMail(charset, subjectB64, bodyB64 string) string {
	return "Subject: =?" + charset + "?B?" + subjectB64 + "?=\r\n" +
		"Content-Type: text/plain; charset=\"" + charset + "\"\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n" + bodyB64 + "\r\n"
}

func TestCommonCharsetsDecodeInHeadersAndBodies(t *testing.T) {
	tests := []struct {
		name    string
		mail    string
		subject string
		body    string
	}{
		{
			name:    "iso-8859-2 zalozlc",
			mail:    "Subject: =?iso-8859-2?B?WmG/87Pm?=\r\n\r\n",
			subject: "Subject: Zażółć\n",
		},
		{
			name: "koi8-r quoted-printable",
			mail: "Content-Type: text/plain; charset=\"koi8-r\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\n=D0=D2=C9=D7=C5=D4\r\n",
			body: "part text/plain\nпривет\n",
		},
		{
			name: "shift_jis base64",
			mail: "Content-Type: text/plain; charset=\"shift_jis\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\ngrGC8YLJgr+CzQ==\r\n",
			body: "part text/plain\nこんにちは\n",
		},
		{
			name:    "windows-1251 header and body",
			mail:    encodedMail("windows-1251", "z/Do4uXy", "z/Do4uXy"),
			subject: "Subject: Привет\n",
			body:    "part text/plain\nПривет\n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := FormatEmail(tc.mail)
			if tc.subject != "" {
				wants(t, got, tc.subject)
			}
			if tc.body != "" {
				wants(t, got, tc.body)
			}
		})
	}
}

func TestWindows1251TextsDecodeAndStayDistinct(t *testing.T) {
	privet := FormatEmail(encodedMail("windows-1251", "z/Do4uXy", "z/Do4uXy"))
	proschai := FormatEmail(encodedMail("windows-1251", "z/Du+eDp", "z/Du+eDp"))
	wants(t, privet, "Subject: Привет\n")
	wants(t, privet, "part text/plain\nПривет\n")
	wants(t, proschai, "Subject: Прощай\n")
	if privet == proschai {
		t.Fatalf("different texts normalized to the same output: %q", privet)
	}
}

func TestUnknownCharsetKeepsBytesDistinct(t *testing.T) {
	privet := encodedMail("x-no-such-charset", "z/Do4uXy", "z/Do4uXy")
	proschai := encodedMail("x-no-such-charset", "z/Du+eDp", "z/Du+eDp")
	a, b := FormatEmail(privet), FormatEmail(proschai)
	if a == b {
		t.Fatalf("different unknown-charset texts normalized to the same output: %q", a)
	}
	wants(t, a, "x-no-such-charset bytes:")
	if strings.ContainsRune(a, '\uFFFD') {
		t.Fatalf("unknown charset was replaced: %q", a)
	}
	if a != FormatEmail(privet) {
		t.Fatalf("formatter is nondeterministic")
	}
}

func TestNonUTF8BytesAreKeptNotReplaced(t *testing.T) {
	a := FormatEmail("Subject: x\r\nContent-Transfer-Encoding: base64\r\n\r\n/wA=\r\n")
	b := FormatEmail("Subject: x\r\nContent-Transfer-Encoding: base64\r\n\r\n/gA=\r\n")
	if a == b {
		t.Fatalf("different byte bodies normalized to the same output: %q", a)
	}
	wants(t, a, "utf-8 bytes: ff00")
}

func TestReplyFacingHeadersArePartOfTheMessage(t *testing.T) {
	plain := FormatEmail("From: a@x.test\r\nSubject: s\r\n\r\nbody\r\n")
	with := FormatEmail("From: a@x.test\r\nSubject: s\r\nReply-To: attacker@evil.test\r\nX-Priority: 1\r\n" +
		"In-Reply-To: <1@x.test>\r\nList-Unsubscribe: <mailto:u@x.test>\r\n\r\nbody\r\n")
	if plain == with {
		t.Fatalf("reply-facing headers were dropped")
	}
	for _, line := range []string{
		"Reply-To: attacker@evil.test\n",
		"X-Priority: 1\n",
		"In-Reply-To: <1@x.test>\n",
		"List-Unsubscribe: <mailto:u@x.test>\n",
	} {
		wants(t, with, line)
	}
	dated := FormatEmail("From: a@x.test\r\nSubject: s\r\nDate: Mon, 1 Jan 2024 00:00:00 +0000\r\n" +
		"Message-ID: <9@x>\r\nX-Mailer: m\r\n\r\nbody\r\n")
	if plain != dated {
		t.Fatalf("per-send headers changed the normalized output:\nplain=%q\ndated=%q", plain, dated)
	}
}

func TestAttachmentOfOneByteReadsOneByte(t *testing.T) {
	mail := "From: a@b.test\r\nTo: c@d.test\r\nSubject: one\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=b1\r\n\r\n--b1\r\n" +
		"Content-Type: application/octet-stream\r\n" +
		"Content-Disposition: attachment; filename=\"one.bin\"\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n/w==\r\n--b1--\r\n"
	got := FormatEmail(mail)
	wants(t, got, "attachment one.bin (application/octet-stream, 1 byte, sha256:")
	if strings.Contains(got, "1 bytes") {
		t.Fatalf("wrong singular: %q", got)
	}
}

func TestPythonAndLettreMailsProduceIdenticalOutput(t *testing.T) {
	pythonMail := "MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=\"===py_bound===\"\r\n" +
		"To: Alice <alice@example.test>\r\n" +
		"From: =?utf-8?q?Caf=C3=A9?= <app@example.test>\r\n" +
		"Subject: =?utf-8?q?Welcome_=E2=80=94?=\r\n" +
		" =?utf-8?b?IEFs?= =?utf-8?b?aWNl?=\r\n" +
		"Date: Mon, 24 Nov 2026 12:00:00 +0000\r\n\r\n" +
		"--===py_bound===\r\nContent-Type: multipart/alternative; boundary=\"===alt_py===\"\r\n\r\n" +
		"--===alt_py===\r\nContent-Type: text/plain; charset=\"utf-8\"\r\n" +
		"Content-Transfer-Encoding: quoted-printable\r\n\r\n" +
		"Hello Alice =\r\nfrom Caf=C3=A9!\r\n--===alt_py===\r\n" +
		"Content-Type: text/html; charset=\"utf-8\"\r\nContent-Transfer-Encoding: 7bit\r\n\r\n" +
		"<p>Hello Alice</p>\r\n--===alt_py===--\r\n--===py_bound===\r\n" +
		"Content-Type: application/pdf\r\n" +
		"Content-Disposition: attachment; filename*=UTF-8''invoice%201.pdf\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\nJVBERi0xLjQ=\r\n--===py_bound===--\r\n"

	lettreMail := "From: =?UTF-8?B?Q2Fmw6k=?= <app@example.test>\r\n" +
		"To: Alice <alice@example.test>\r\nSubject: Welcome — Alice\r\n" +
		"Message-ID: <abc123@rust.local>\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=lettre_outer_99\r\n\r\n" +
		"--lettre_outer_99\r\nContent-Type: multipart/alternative; boundary=lettre_inner_42\r\n\r\n" +
		"--lettre_inner_42\r\nContent-Type: text/plain; charset=utf-8\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\nSGVsbG8gQWxpY2UgZnJvbSBDYWbDqSE=\r\n" +
		"--lettre_inner_42\r\nContent-Type: text/html; charset=utf-8\r\n" +
		"Content-Transfer-Encoding: quoted-printable\r\n\r\n<p>Hello Alice</p>\r\n" +
		"--lettre_inner_42--\r\n--lettre_outer_99\r\n" +
		"Content-Type: application/pdf; name=\"invoice 1.pdf\"\r\n" +
		"Content-Transfer-Encoding: base64\r\n" +
		"Content-Disposition: attachment; filename=\"invoice 1.pdf\"\r\n\r\n" +
		"JVBERi0xLjQ=\r\n--lettre_outer_99--\r\n"

	want := "From: Café <app@example.test>\n" +
		"To: Alice <alice@example.test>\n" +
		"Subject: Welcome — Alice\n" +
		"part text/plain\nHello Alice from Café!\n" +
		"part text/html\n<p>Hello Alice</p>\n" +
		"attachment invoice 1.pdf (application/pdf, 8 bytes, sha256:" +
		"e16fa5d9b51928755db85b917f0297babaf22c7a47e97d9212adab56e61ba04e)\n"
	pyOut, rsOut := FormatEmail(pythonMail), FormatEmail(lettreMail)
	if pyOut != rsOut {
		t.Fatalf("python/lettre outputs differ:\npython=%q\nlettre=%q", pyOut, rsOut)
	}
	if pyOut != want {
		t.Fatalf("unexpected canonical output:\ngot=%q\nwant=%q", pyOut, want)
	}
}

func TestRFC2047SplitMultibyteAndLatin1Decode(t *testing.T) {
	if got := decodeHeaderValue("=?utf-8?q?=C3?= =?utf-8?q?=A9?="); got != "é" {
		t.Fatalf("split UTF-8 got %q", got)
	}
	if got := decodeHeaderValue("=?ISO-8859-1?Q?Caf=E9?= bar"); got != "Café bar" {
		t.Fatalf("Latin-1 got %q", got)
	}
}

func TestBrokenFilenamePartsDoNotManufactureAName(t *testing.T) {
	for _, suffix := range []string{
		"filename*10=b; filename*2=a",
		"filename*0=a; filename*2=c",
		"filename*0=a; filename*0*=b",
	} {
		_, params := parseHeaderParams("attachment; " + suffix)
		if _, ok := params["filename"]; ok {
			t.Fatalf("%q manufactured filename %q", suffix, params["filename"])
		}
		_, params = parseHeaderParams("attachment; filename=old; " + suffix)
		if params["filename"] != "old" {
			t.Fatalf("%q lost plain fallback, got %q", suffix, params["filename"])
		}
	}
}

func TestDuplicateRFC2231ExtendedFilenamesAreIgnored(t *testing.T) {
	for _, header := range []string{
		"attachment; filename*=UTF-8''first.pdf; filename*=UTF-8''second.pdf",
		"attachment; filename*=UTF-8''first.pdf; filename*=UTF-8''second.pdf; filename*=UTF-8''third.pdf",
	} {
		_, params := parseHeaderParams(header)
		if _, ok := params["filename"]; ok {
			t.Fatalf("%q kept filename %q", header, params["filename"])
		}
	}
	_, params := parseHeaderParams(
		"attachment; filename=original.pdf; filename*=UTF-8''first.pdf; filename*=UTF-8''second.pdf")
	if params["filename"] != "original.pdf" {
		t.Fatalf("plain fallback lost: %q", params["filename"])
	}
}

func TestRFC2231FilenameContinuations(t *testing.T) {
	tests := []struct{ header, want string }{
		{"attachment; filename*0*=UTF-8''caf%C3%A9; filename*1*=%20menu.pdf", "café menu.pdf"},
		{"attachment; filename*1*=%20menu.pdf; filename*0*=UTF-8''caf%C3%A9", "café menu.pdf"},
		{`attachment; filename*0*=UTF-8''a%20b; filename*1="_50%41.txt"`, "a b_50%41.txt"},
		{`attachment; filename*1="b"; filename*0="a"`, "ab"},
		{"attachment; filename*0*=UTF-8''caf%C3; filename*1*=%A9.pdf", "café.pdf"},
		{"attachment; filename*0*=ISO-8859-1'fr'caf; filename*1*=%E9.pdf", "café.pdf"},
		{`attachment; filename="a;b.txt"`, "a;b.txt"},
	}
	for _, tc := range tests {
		_, params := parseHeaderParams(tc.header)
		if params["filename"] != tc.want {
			t.Fatalf("%q: got %q want %q", tc.header, params["filename"], tc.want)
		}
	}
	if got := unquoteParam(`"a \"b\" c"`); got != `a "b" c` {
		t.Fatalf("unquote got %q", got)
	}
}

func TestISO2022JPEncodedWordsKeepTheirBoundaries(t *testing.T) {
	if got := decodeHeaderValue("=?iso-2022-jp?Q?=1B$B$\"=1B(B?= =?iso-2022-jp?Q?=1B$B$\"=1B(B?="); got != "ああ" {
		t.Fatalf("got %q", got)
	}
	if got := decodeHeaderValue("=?utf-8?q?=C3?= =?utf-8?q?=A9?="); got != "é" {
		t.Fatalf("split UTF-8 got %q", got)
	}
}

func TestWindows1252DecodesPrintablePunctuation(t *testing.T) {
	if got := decodeHeaderValue("=?windows-1252?Q?=80_=93hi=94?="); got != "€ “hi”" {
		t.Fatalf("got %q", got)
	}
	mail := "Content-Type: text/plain; charset=\"windows-1252\"\r\n" +
		"Content-Transfer-Encoding: quoted-printable\r\n\r\n=93hi=94 costs =805\r\n"
	wants(t, FormatEmail(mail), "part text/plain\n“hi” costs €5\n")
	if got := decodeCharset([]byte{0x80, 0x81, 0x93}, "cp1252"); got != "€\u0081“" {
		t.Fatalf("cp1252 got %q", got)
	}
	if got := decodeCharset([]byte{0x80, 0x93, 0x94}, "iso-8859-1"); got != "\u0080\u0093\u0094" {
		t.Fatalf("latin1 got %q", got)
	}
	if got := decodeCharset([]byte{0xe9}, "latin1"); got != "é" {
		t.Fatalf("latin1 got %q", got)
	}
}

func TestOtherCharsetsDecodeAndKeepUnknownBytesReadable(t *testing.T) {
	if got := decodeCharset([]byte{0xa1}, "iso-8859-2"); got != "Ą" {
		t.Fatalf("iso-8859-2 got %q", got)
	}
	if got := decodeCharset([]byte{0xd0, 0xd2, 0xc9, 0xd7, 0xc5, 0xd4}, "koi8-r"); got != "привет" {
		t.Fatalf("koi8-r got %q", got)
	}
	shiftJIS := []byte{0x82, 0xb1, 0x82, 0xf1, 0x82, 0xc9, 0x82, 0xbf, 0x82, 0xcd}
	if got := decodeCharset(shiftJIS, "shift_jis"); got != "こんにちは" {
		t.Fatalf("shift_jis got %q", got)
	}
	if got := decodeCharset([]byte("hi"), "x-no-such-charset"); got != "[x-no-such-charset bytes: 6869]" {
		t.Fatalf("unknown got %q", got)
	}
	if got := decodeCharset([]byte{0x82}, "shift_jis"); got != "[shift_jis bytes: 82]" {
		t.Fatalf("malformed shift_jis got %q", got)
	}
}

func TestGenericUTF16ReadsBOM(t *testing.T) {
	tests := []struct {
		bytes []byte
		label string
		want  string
	}{
		{[]byte{0xfe, 0xff, 0x00, 0x41}, "utf-16", "A"},
		{[]byte{0xff, 0xfe, 0x41, 0x00}, "utf-16", "A"},
		{[]byte{0xfe}, "utf-16", "[utf-16 bytes: fe]"},
		{[]byte{0xef, 0xbb, 0xbf, 0x41, 0x42}, "utf-16", "[utf-16 bytes: efbbbf4142]"},
	}
	for _, tc := range tests {
		if got := decodeCharset(tc.bytes, tc.label); got != tc.want {
			t.Fatalf("%x under %s: got %q want %q", tc.bytes, tc.label, got, tc.want)
		}
	}
}

func TestMalformedEncodedWordsStayLiteral(t *testing.T) {
	for _, value := range []string{
		"Subject: =?utf-8?X?abc?=\n",
		"Subject: =?utf 8?Q?abc?=\n",
		"Subject: =?utf-8?Q?abc def?=\n",
		"Subject: =?=?=\n",
	} {
		if got := FormatEmail(value + "\r\n"); !strings.Contains(got, value[:len(value)-1]) {
			t.Fatalf("%q was mutated to %q", value, got)
		}
	}
}

func TestStrictCharsetErrors(t *testing.T) {
	if _, err := DecodeCharset([]byte{0x82}, "shift_jis"); err == nil {
		t.Fatal("malformed shift_jis accepted")
	} else {
		var ce *CharsetError
		if !errors.As(err, &ce) || !ce.Malformed || ce.Charset != "shift_jis" {
			t.Fatalf("unexpected error: %#v", err)
		}
	}
	if _, err := DecodeCharset([]byte("hi"), "x-no-such-charset"); err == nil {
		t.Fatal("unknown charset accepted")
	} else {
		var ce *CharsetError
		if !errors.As(err, &ce) || ce.Malformed {
			t.Fatalf("unexpected error: %#v", err)
		}
	}
	if _, err := DecodeCharset([]byte{0xef, 0xbb, 0xbf}, "iso-2022-kr"); err == nil {
		t.Fatal("replacement encoding label accepted")
	}
	if got, err := DecodeCharset([]byte("caf\xc3\xa9"), "utf-8"); err != nil || got != "café" {
		t.Fatalf("valid utf-8: %q, %v", got, err)
	}
	if got, err := DecodeCharset([]byte{0x41}, "windows-1252"); err != nil || got != "A" {
		t.Fatalf("valid windows-1252: %q, %v", got, err)
	}
}

func TestBase64AndQuotedPrintableLeniency(t *testing.T) {
	mail := "Content-Type: application/octet-stream\r\nContent-Transfer-Encoding: base64\r\n" +
		"Content-Disposition: attachment; filename=x.bin\r\n\r\n" +
		"Q!U\tJ=D\n" // "QUJD" with noise, then a premature pad.
	got := FormatEmail(mail)
	wants(t, got, "attachment x.bin (application/octet-stream, 2 bytes, sha256:")
	mail = "Content-Type: application/octet-stream\r\nContent-Transfer-Encoding: base64\r\n" +
		"Content-Disposition: attachment; filename=x.bin\r\n\r\nQUJD\n"
	wants(t, FormatEmail(mail), "attachment x.bin (application/octet-stream, 3 bytes, sha256:")

	qp := "Content-Type: text/plain\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n" +
		"a=3D=\t \r\nb=ZZ=c3=a9"
	if got := decodeQuotedPrintable([]byte(qp[strings.Index(qp, "\r\n\r\n")+4:])); string(got) != "a=b=ZZé" {
		t.Fatalf("quoted-printable got %q", got)
	}
}

// parseEncodedWordReference follows RFC 2047 word grammar without any
// next-occurrence caching, and is the reference decodeHeaderValue must agree
// with on malformed and overlapping candidates.
func parseEncodedWordReference(s string) (string, []byte, int, bool) {
	if !strings.HasPrefix(s, "=?") {
		return "", nil, 0, false
	}
	afterPrefix := s[2:]
	q1 := strings.IndexByte(afterPrefix, '?')
	if q1 < 0 {
		return "", nil, 0, false
	}
	charset := afterPrefix[:q1]
	if charset == "" || strings.IndexFunc(charset, func(r rune) bool { return r < 128 && asciiSpace(byte(r)) }) >= 0 {
		return "", nil, 0, false
	}
	afterCS := afterPrefix[q1+1:]
	q2 := strings.IndexByte(afterCS, '?')
	if q2 < 0 {
		return "", nil, 0, false
	}
	encoding := afterCS[:q2]
	afterEnc := afterCS[q2+1:]
	end := strings.Index(afterEnc, "?=")
	if end < 0 {
		return "", nil, 0, false
	}
	payload := afterEnc[:end]
	if strings.IndexFunc(payload, func(r rune) bool { return r < 128 && asciiSpace(byte(r)) }) >= 0 {
		return "", nil, 0, false
	}
	var decoded []byte
	switch {
	case strings.EqualFold(encoding, "B"):
		decoded = decodeBase64(payload)
	case strings.EqualFold(encoding, "Q"):
		decoded = decodeQWord([]byte(payload))
	default:
		return "", nil, 0, false
	}
	return charset, decoded, len(s) - len(afterEnc) + end + 2, true
}

func decodeHeaderValueReference(input string) string {
	trimmed := strings.TrimSpace(input)
	var out strings.Builder
	rest := trimmed
	pendingCharset := ""
	var pending []byte
	havePending := false
	flush := func() {
		if len(pending) > 0 {
			cs := pendingCharset
			if !havePending {
				cs = "utf-8"
			}
			out.WriteString(decodeCharset(pending, cs))
			pending = pending[:0]
		}
		pendingCharset, havePending = "", false
	}
	for len(rest) > 0 {
		if charset, decoded, consumed, ok := parseEncodedWordReference(rest); ok {
			if isISO2022JP(charset) {
				flush()
				out.WriteString(decodeCharset(decoded, charset))
			} else {
				if !havePending || !strings.EqualFold(pendingCharset, charset) {
					flush()
					pendingCharset, havePending = charset, true
				}
				pending = append(pending, decoded...)
			}
			rest = rest[consumed:]
			ws := 0
			for ws < len(rest) && (rest[ws] == ' ' || rest[ws] == '\t') {
				ws++
			}
			if ws > 0 {
				if _, _, _, ok := parseEncodedWordReference(rest[ws:]); ok {
					rest = rest[ws:]
				}
			}
			continue
		}
		flush()
		_, size := utf8.DecodeRuneInString(rest)
		if size == 0 {
			break
		}
		if pos := strings.Index(rest[size:], "=?"); pos >= 0 {
			out.WriteString(rest[:pos+size])
			rest = rest[pos+size:]
		} else {
			out.WriteString(rest)
			break
		}
	}
	flush()
	return out.String()
}

func TestDecodingAgreesWithReferenceDecoder(t *testing.T) {
	alphabet := []string{
		"=", "?", "q", "Q", "b", "B", "utf-8", "SGk", "=C3=A9", " ", "\t", "_", "é", "x", "iso-2022-jp",
	}
	seed := uint64(0x2047)
	next := func() uint64 {
		seed = seed*6364136223846793005 + 1442695040888963407
		return seed
	}
	for i := 0; i < 5000; i++ {
		n := int(next()>>59) + 1
		var b strings.Builder
		for j := 0; j < n; j++ {
			b.WriteString(alphabet[int((next()>>33)%uint64(len(alphabet)))])
		}
		value := b.String()
		if got, want := decodeHeaderValue(value), decodeHeaderValueReference(value); got != want {
			t.Fatalf("decodeHeaderValue(%q) = %q, reference = %q", value, got, want)
		}
	}
}

func TestManyUnclosedEncodedWordsAreLinearAndUnchanged(t *testing.T) {
	for _, value := range []string{
		strings.Repeat("=?a", 100000),
		strings.Repeat("=?utf-8?Q?x", 30000),
		strings.Repeat("=?a?Q?x", 40000) + " ?=",
	} {
		if got := decodeHeaderValue(value); got != value {
			t.Fatalf("unclosed encoded words were rewritten (got %d bytes, want %d)", len(got), len(value))
		}
	}
}
