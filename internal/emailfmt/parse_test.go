package emailfmt

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestParseMessageBuildsDecodedMIMETree(t *testing.T) {
	body := "--outer\r\n" +
		"Content-Type: multipart/alternative; boundary=inner\r\n\r\n" +
		"--inner\r\nContent-Type: text/plain; charset=utf-8\r\n" +
		"Content-Transfer-Encoding: quoted-printable\r\n\r\nHello Caf=C3=A9!\r\n" +
		"--inner\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>Hello</p>\r\n" +
		"--inner--\r\n" +
		"--outer\r\nContent-Type: application/pdf\r\n" +
		"Content-Disposition: attachment; filename*=UTF-8''invoice%201.pdf\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\nJVBERi0xLjQ=\r\n" +
		"--outer--\r\n"
	raw := "From: Alice <alice@example.test>\r\n" +
		"Subject: =?UTF-8?Q?Caf=C3=A9?=\r\n" +
		"X-Tag: one\r\nX-Tag: two\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=\"outer\"\r\n\r\n" + body

	msg, err := ParseMessage(raw)
	if err != nil {
		t.Fatalf("ParseMessage: %v", err)
	}
	if msg.Root == nil || len(msg.Headers) != 6 || len(msg.Root.Headers) != 6 {
		t.Fatalf("header counts: top=%d root=%v", len(msg.Headers), msg.Root)
	}
	if &msg.Headers[0] != &msg.Root.Headers[0] {
		t.Fatal("Message.Headers and Root.Headers do not share their fields")
	}
	if got, want := string(msg.Body), strings.ReplaceAll(body, "\r\n", "\n"); got != want {
		t.Fatalf("Message.Body = %q, want %q", got, want)
	}

	var subject, tag string
	tags := 0
	for _, h := range msg.Headers {
		switch h.Name {
		case "subject":
			subject = h.DecodedValue()
			if h.Value != "=?UTF-8?Q?Caf=C3=A9?=" {
				t.Fatalf("Subject raw value was rewritten: %q", h.Value)
			}
		case "x-tag":
			tags++
			tag += h.Value
		}
	}
	if subject != "Café" {
		t.Fatalf("decoded Subject = %q", subject)
	}
	if tags != 2 || tag != "onetwo" {
		t.Fatalf("duplicate headers: count=%d values=%q", tags, tag)
	}

	root := msg.Root
	if root.MediaType != "multipart/mixed" || root.Params["boundary"] != "outer" {
		t.Fatalf("root type=%q params=%v", root.MediaType, root.Params)
	}
	if root.IsAttachment || root.Data != nil || root.MalformedMultipart || root.DepthLimited {
		t.Fatalf("unexpected root state: %+v", root)
	}
	if len(root.Children) != 2 {
		t.Fatalf("root children = %d, want 2", len(root.Children))
	}

	alt := root.Children[0]
	if alt.MediaType != "multipart/alternative" || len(alt.Children) != 2 {
		t.Fatalf("alternative part: %+v", alt)
	}
	plain, html := alt.Children[0], alt.Children[1]
	if plain.MediaType != "text/plain" || plain.TransferEncoding != "quoted-printable" ||
		plain.IsAttachment || plain.Text != "Hello Café!" || string(plain.Data) != "Hello Café!" {
		t.Fatalf("plain part: %+v", plain)
	}
	if html.MediaType != "text/html" || html.Text != "<p>Hello</p>" || html.IsAttachment {
		t.Fatalf("html part: %+v", html)
	}

	pdf := root.Children[1]
	if pdf.MediaType != "application/pdf" || pdf.Disposition != "attachment" ||
		pdf.Filename != "invoice 1.pdf" || pdf.TransferEncoding != "base64" ||
		!pdf.IsAttachment || pdf.Text != "" || string(pdf.Data) != "%PDF-1.4" {
		t.Fatalf("attachment part: %+v", pdf)
	}
	if pdf.DispositionParams["filename"] != "invoice 1.pdf" {
		t.Fatalf("disposition params = %v", pdf.DispositionParams)
	}

	leaves := msg.Root.Leaves()
	if len(leaves) != 3 || leaves[0] != plain || leaves[1] != html || leaves[2] != pdf {
		t.Fatalf("leaves are not depth-first: %v", leaves)
	}
}

func TestParseMessagePreservesMalformedMultipartAsFallback(t *testing.T) {
	raw := "Content-Type: multipart/mixed; boundary=missing\r\n\r\n" +
		"raw fallback\r\n--another\r\nstill fallback\r\n"
	msg, err := ParseMessage(raw)
	if err != nil {
		t.Fatalf("ParseMessage: %v", err)
	}
	root := msg.Root
	if root.MediaType != "multipart/mixed" || !root.MalformedMultipart {
		t.Fatalf("root = %+v", root)
	}
	if root.IsAttachment || root.DepthLimited || len(root.Children) != 0 {
		t.Fatalf("fallback was not kept as a plain leaf: %+v", root)
	}
	want := "raw fallback\n--another\nstill fallback\n"
	if root.Text != want || string(root.Data) != want {
		t.Fatalf("fallback text=%q data=%q, want %q", root.Text, root.Data, want)
	}
	leaves := msg.Root.Leaves()
	if len(leaves) != 1 || leaves[0] != root {
		t.Fatalf("fallback leaves = %v", leaves)
	}

	unclosed := "Content-Type: multipart/mixed; boundary=b\r\n\r\n" +
		"--b\r\nContent-Type: text/plain\r\n\r\nlast part\r\n"
	msg, err = ParseMessage(unclosed)
	if err != nil {
		t.Fatalf("ParseMessage(unclosed): %v", err)
	}
	if len(msg.Root.Children) != 1 || msg.Root.Children[0].Text != "last part\n" {
		t.Fatalf("unclosed multipart children = %+v", msg.Root.Children)
	}
}

func TestParseMessageRejectsOversizedInput(t *testing.T) {
	if _, err := ParseMessage(strings.Repeat("a", MaxMessageBytes+1)); !errors.Is(err, ErrMessageTooLarge) {
		t.Fatalf("oversized input error = %v, want ErrMessageTooLarge", err)
	}
}

func TestParseMessageBoundsTotalHeaders(t *testing.T) {
	raw := strings.Repeat("X-A: b\r\n", MaxHeaders+1) + "\r\nbody\r\n"
	if _, err := ParseMessage(raw); !errors.Is(err, ErrTooManyHeaders) {
		t.Fatalf("header bound error = %v, want ErrTooManyHeaders", err)
	}

	// The budget covers nested parts, not just the top-level header block.
	nested := strings.Repeat("X-A: b\r\n", MaxHeaders-1) +
		"Content-Type: multipart/mixed; boundary=b\r\n\r\n" +
		"--b\r\nX-B: c\r\nX-C: d\r\n\r\n--b--\r\n"
	if _, err := ParseMessage(nested); !errors.Is(err, ErrTooManyHeaders) {
		t.Fatalf("nested header bound error = %v, want ErrTooManyHeaders", err)
	}
}

func TestParseMessageBoundsPartCount(t *testing.T) {
	raw := "Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\n" +
		strings.Repeat("--b\r\n", MaxParts) + "--b--\r\n"
	if _, err := ParseMessage(raw); !errors.Is(err, ErrTooManyParts) {
		t.Fatalf("part bound error = %v, want ErrTooManyParts", err)
	}
}

func TestParseMessageStopsDescendingAtMaxDepth(t *testing.T) {
	nested := "Content-Type: text/plain\r\n\r\nleaf\r\n"
	for i := 0; i < MaxDepth+2; i++ {
		boundary := fmt.Sprintf("depth-%d", i)
		nested = "Content-Type: multipart/mixed; boundary=" + boundary + "\r\n\r\n" +
			"--" + boundary + "\r\n" + nested + "\r\n--" + boundary + "--\r\n"
	}
	msg, err := ParseMessage(nested)
	if err != nil {
		t.Fatalf("ParseMessage: %v", err)
	}
	part := msg.Root
	for depth := 0; depth < MaxDepth; depth++ {
		if len(part.Children) != 1 {
			t.Fatalf("depth %d has %d children, want 1", depth, len(part.Children))
		}
		part = part.Children[0]
	}
	if !part.DepthLimited || part.MalformedMultipart {
		t.Fatalf("depth-limit flag missing at depth %d: %+v", MaxDepth, part)
	}
	if len(part.Children) != 0 || part.MediaType != "multipart/mixed" || !part.IsAttachment {
		t.Fatalf("depth-limited part was not returned as a leaf: %+v", part)
	}
	if len(part.Data) == 0 || part.Filename == "" {
		t.Fatalf("depth-limited leaf has no fallback content: %+v", part)
	}
}
