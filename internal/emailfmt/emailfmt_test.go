package emailfmt

import (
	"strings"
	"testing"
)

func TestFormatEmail(t *testing.T) {
	raw := "From: Erika <erika@corp.com>\r\nTo: a@b.com\r\nSubject: hi\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nhello\r\n"
	got := FormatEmail(raw)
	if !strings.Contains(got, "From: Erika <erika@corp.com>\n") || !strings.Contains(got, "part text/plain\nhello\n") {
		t.Fatalf("got=%q", got)
	}
	multi := "From: a@b.com\nContent-Type: multipart/mixed; boundary=x\n\n--x\nContent-Type: text/plain\n\none\n--x\nContent-Type: application/octet-stream\nContent-Disposition: attachment; filename=a.bin\nContent-Transfer-Encoding: base64\n\nAQID\n--x--\n"
	got = FormatEmail(multi)
	if !strings.Contains(got, "part text/plain\none\n") || !strings.Contains(got, "attachment a.bin (application/octet-stream, 3 bytes, sha256:") {
		t.Fatalf("got=%q", got)
	}
}
