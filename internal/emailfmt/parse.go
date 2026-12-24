package emailfmt

import (
	"errors"
	"strings"
)

const (
	// MaxMessageBytes bounds the input accepted by ParseMessage. It matches the
	// SMTP DATA bound used by the upstream effects sink (16 MiB).
	MaxMessageBytes = 16 << 20
	// MaxDepth is the deepest MIME entity ParseMessage descends to. A multipart
	// entity at this depth is returned as a leaf with DepthLimited set.
	MaxDepth = maxDepth
	// MaxHeaders bounds the total number of header fields in a parsed message,
	// including fields in nested MIME parts.
	MaxHeaders = 4096
	// MaxParts bounds the number of MIME entities ParseMessage returns, including
	// the root entity.
	MaxParts = 1024
)

var (
	// ErrMessageTooLarge reports that ParseMessage's input exceeds MaxMessageBytes.
	ErrMessageTooLarge = errors.New("emailfmt: message exceeds MaxMessageBytes")
	// ErrTooManyHeaders reports that the message exceeds MaxHeaders.
	ErrTooManyHeaders = errors.New("emailfmt: message exceeds MaxHeaders")
	// ErrTooManyParts reports that the message exceeds MaxParts.
	ErrTooManyParts = errors.New("emailfmt: message exceeds MaxParts")
)

// Header is one unfolded message or MIME-part header field.
type Header struct {
	// Name is the lowercased field name.
	Name string
	// Value is the unfolded field value with its original transfer encoding.
	Value string
}

// DecodedValue applies RFC 2047 encoded-word decoding to the field value.
func (h Header) DecodedValue() string {
	return decodeHeaderValue(h.Value)
}

// Message is the parsed view of an RFC 5322 / MIME message, such as the payload
// of an SMTP DATA command.
type Message struct {
	// Headers are the top-level message headers in their original order.
	Headers []Header
	// Body is the top-level body before content-transfer decoding, with CRLF
	// line endings normalized to LF.
	Body []byte
	// Root is the top-level MIME entity. Its Headers are the same fields as
	// Message.Headers; the undecoded top-level body is Message.Body.
	Root *Part
}

// Part is one node in a parsed MIME tree.
type Part struct {
	// Headers are this entity's headers in their original order.
	Headers []Header
	// MediaType is the lowercased Content-Type essence, defaulting to text/plain.
	MediaType string
	// Params are the decoded Content-Type parameters, keyed by lowercase name.
	Params map[string]string
	// TransferEncoding is the lowercased Content-Transfer-Encoding value.
	TransferEncoding string
	// Disposition is the lowercased Content-Disposition value, or empty when
	// the header is absent.
	Disposition string
	// DispositionParams are the decoded Content-Disposition parameters.
	DispositionParams map[string]string
	// Filename is the decoded Content-Disposition filename, then the
	// Content-Type name. Attachment leaves without one use "unnamed".
	Filename string
	// IsAttachment is true for a leaf treated as an attachment: its disposition
	// is attachment, it has a filename, or its media type is not text/*.
	IsAttachment bool
	// Data is the content-transfer-decoded bytes of a leaf. It is nil for a
	// descended multipart entity.
	Data []byte
	// Text is the charset-decoded body of a non-attachment text leaf. It is
	// empty for attachments and descended multipart entities.
	Text string
	// Children are the directly nested entities of a descended multipart part.
	Children []*Part
	// MalformedMultipart is true when Content-Type is multipart/* with a
	// boundary but no opening delimiter occurs. The part is then a leaf holding
	// the fallback body in Data and Text.
	MalformedMultipart bool
	// DepthLimited is true when a multipart entity was not descended because it
	// is already at MaxDepth. The entity is returned as a leaf.
	DepthLimited bool
}

// Leaves returns the tree's leaves in depth-first order. A multipart part with
// no children (including a malformed multipart fallback) is itself a leaf.
func (p *Part) Leaves() []*Part {
	if p == nil {
		return nil
	}
	var out []*Part
	var walk func(*Part)
	walk = func(part *Part) {
		if len(part.Children) == 0 {
			out = append(out, part)
			return
		}
		for _, child := range part.Children {
			walk(child)
		}
	}
	walk(p)
	return out
}

// ParseMessage parses a raw RFC 5322 / MIME message, such as an SMTP DATA
// payload, into its header block, raw body and decoded MIME tree.
//
// Parsing is deliberately lenient in the same places as FormatEmail: malformed
// encoded words stay literal, transfer decoders keep undecodable bytes, and a
// multipart body without an opening boundary is preserved as fallback text.
// ParseMessage returns an error only when one of its resource bounds is
// exceeded. CRLF line endings are normalized to LF before parsing.
func ParseMessage(raw string) (*Message, error) {
	if len(raw) > MaxMessageBytes {
		return nil, ErrMessageTooLarge
	}
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	parser := messageParser{headersLeft: MaxHeaders}
	hs, body, err := parser.readHeaders(normalized)
	if err != nil {
		return nil, err
	}
	root, err := parser.buildPart(hs, body, 0)
	if err != nil {
		return nil, err
	}
	return &Message{Headers: root.Headers, Body: []byte(body), Root: root}, nil
}

type messageParser struct {
	headersLeft int
	parts       int
}

// readHeaders returns the header fields and body slice for an LF-normalized
// input. It counts the fields splitHeaderBlock would produce without
// allocating them, so an oversized header section is rejected before it is
// materialized.
func (p *messageParser) readHeaders(input string) ([]header, string, error) {
	block, body := splitHeaderBody(input)
	fields := 0
	for start := 0; start <= len(block); {
		end := len(block)
		if i := strings.IndexByte(block[start:], '\n'); i >= 0 {
			end = start + i
		}
		line := block[start:end]
		if line != "" && line[0] != ' ' && line[0] != '\t' {
			if strings.IndexByte(line, ':') >= 0 {
				fields++
				if fields > p.headersLeft {
					return nil, "", ErrTooManyHeaders
				}
			}
		}
		if end == len(block) {
			break
		}
		start = end + 1
	}
	hs := splitHeaderBlock(block)
	p.headersLeft -= len(hs)
	return hs, body, nil
}

func (p *messageParser) buildPart(hs []header, body string, depth int) (*Part, error) {
	p.parts++
	if p.parts > MaxParts {
		return nil, ErrTooManyParts
	}
	ctRaw, ok := findHeader(hs, "content-type")
	if !ok {
		ctRaw = "text/plain"
	}
	mediaType, params := parseHeaderParams(ctRaw)
	if mediaType == "" {
		mediaType = "text/plain"
	}
	out := &Part{
		Headers:           exportHeaders(hs),
		MediaType:         mediaType,
		Params:            params,
		DispositionParams: map[string]string{},
	}

	if strings.HasPrefix(mediaType, "multipart/") {
		if boundary := params["boundary"]; boundary != "" {
			if depth >= MaxDepth {
				out.DepthLimited = true
			} else {
				children, opened := splitMultipart(body, boundary)
				if !opened {
					out.MalformedMultipart = true
					out.Data = []byte(body)
					out.Text = body
					return out, nil
				}
				for _, child := range children {
					childHeaders, childBody, err := p.readHeaders(child)
					if err != nil {
						return nil, err
					}
					parsed, err := p.buildPart(childHeaders, childBody, depth+1)
					if err != nil {
						return nil, err
					}
					out.Children = append(out.Children, parsed)
				}
				return out, nil
			}
		}
	}

	cteRaw, _ := findHeader(hs, "content-transfer-encoding")
	cte := strings.ToLower(strings.TrimSpace(cteRaw))
	out.TransferEncoding = cte
	var decoded []byte
	switch cte {
	case "base64":
		decoded = decodeBase64(body)
	case "quoted-printable":
		decoded = decodeQuotedPrintable([]byte(body))
	default:
		decoded = []byte(body)
	}

	if raw, ok := findHeader(hs, "content-disposition"); ok {
		out.Disposition, out.DispositionParams = parseHeaderParams(raw)
	}
	filename, haveFilename := "", false
	if v, ok := out.DispositionParams["filename"]; ok {
		filename, haveFilename = v, true
	} else if v, ok := params["name"]; ok {
		filename, haveFilename = v, true
	}
	if out.Disposition == "attachment" || haveFilename || !strings.HasPrefix(mediaType, "text/") {
		out.IsAttachment = true
		out.Filename = filename
		if !haveFilename {
			out.Filename = "unnamed"
		}
		out.Data = decoded
		return out, nil
	}

	charset := "utf-8"
	if v, ok := params["charset"]; ok {
		charset = v
	}
	out.Data = decoded
	out.Text = strings.ReplaceAll(decodeCharset(decoded, charset), "\r\n", "\n")
	return out, nil
}

func exportHeaders(hs []header) []Header {
	out := make([]Header, len(hs))
	for i, h := range hs {
		out[i] = Header{Name: h.name, Value: h.value}
	}
	return out
}
