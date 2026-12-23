// Package emailfax turns email into faxes: each fax box can have a
// mailbox that CallSign checks; messages from allowed senders are faxed
// (their attachments, and the text on a cover page) to the numbers in the
// subject or in the To address (fax+15551234567@example.com).
package emailfax

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"path/filepath"
	"regexp"
	"strings"

	"callsign/services/fax/render"
)

// Message is an email, as far as faxing it goes.
type Message struct {
	From        string // address, lower case
	FromName    string
	To          []string // addresses
	Subject     string
	Text        string // the plain text body (or the HTML body's text)
	Attachments []render.Input
	AuthResults []string // Authentication-Results headers, added by the receiving server
}

// maxParts caps how many MIME parts are read, against malformed mail.
const maxParts = 100

var wordDecoder = &mime.WordDecoder{CharsetReader: func(charset string, in io.Reader) (io.Reader, error) {
	return in, nil // UTF-8 and ASCII as is; other charsets are best effort
}}

// ParseMessage reads a raw email.
func ParseMessage(raw []byte) (*Message, error) {
	m, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	msg := &Message{AuthResults: m.Header["Authentication-Results"]}
	if from, err := mail.ParseAddress(decodeHeader(m.Header.Get("From"))); err == nil {
		msg.From = strings.ToLower(from.Address)
		msg.FromName = from.Name
	}
	for _, h := range []string{"To", "Cc", "Delivered-To", "X-Original-To"} {
		if list, err := mail.ParseAddressList(decodeHeader(m.Header.Get(h))); err == nil {
			for _, a := range list {
				msg.To = append(msg.To, strings.ToLower(a.Address))
			}
		}
	}
	msg.Subject = strings.TrimSpace(decodeHeader(m.Header.Get("Subject")))

	var html string
	parts := 0
	var walk func(h textproto, body io.Reader) error
	walk = func(h textproto, body io.Reader) error {
		parts++
		if parts > maxParts {
			return errors.New("too many parts")
		}
		ctype, params, err := mime.ParseMediaType(h.get("Content-Type"))
		if err != nil {
			ctype = "text/plain"
		}
		if strings.HasPrefix(ctype, "multipart/") {
			mr := multipart.NewReader(body, params["boundary"])
			for {
				p, err := mr.NextPart() // decodes quoted-printable parts itself
				if err == io.EOF {
					return nil
				}
				if err != nil {
					return err
				}
				if err := walk(textproto(p.Header), p); err != nil {
					return err
				}
			}
		}
		data, err := io.ReadAll(io.LimitReader(decodeBody(h.get("Content-Transfer-Encoding"), body), render.MaxUploadBytes+1))
		if err != nil {
			return err
		}
		disp, dparams, _ := mime.ParseMediaType(h.get("Content-Disposition"))
		name := dparams["filename"]
		if name == "" {
			name = params["name"]
		}
		name = filepath.Base(decodeHeader(name))
		switch {
		case disp == "attachment" || (name != "" && name != "." && !strings.HasPrefix(ctype, "text/")):
			if name == "" || name == "." {
				name = "attachment" + extFor(ctype)
			}
			msg.Attachments = append(msg.Attachments, render.Input{Name: name, Data: data})
		case ctype == "text/plain" && msg.Text == "":
			msg.Text = string(data)
		case ctype == "text/html" && html == "":
			html = string(data)
		}
		return nil
	}
	if err := walk(textproto(m.Header), m.Body); err != nil {
		return nil, err
	}
	if msg.Text == "" && html != "" {
		msg.Text = htmlText(html)
	}
	msg.Text = strings.TrimSpace(strings.ReplaceAll(msg.Text, "\r\n", "\n"))
	return msg, nil
}

// textproto reads headers of the message or of a part alike.
type textproto map[string][]string

func (h textproto) get(k string) string {
	for key, v := range h {
		if strings.EqualFold(key, k) && len(v) > 0 {
			return v[0]
		}
	}
	return ""
}

func decodeHeader(s string) string {
	if d, err := wordDecoder.DecodeHeader(s); err == nil {
		return d
	}
	return s
}

func decodeBody(cte string, r io.Reader) io.Reader {
	switch strings.ToLower(strings.TrimSpace(cte)) {
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, &noSpace{r: r})
	case "quoted-printable":
		return quotedprintable.NewReader(r)
	}
	return r
}

// noSpace drops the line breaks in base64 bodies.
type noSpace struct{ r io.Reader }

func (n *noSpace) Read(p []byte) (int, error) {
	for {
		k, err := n.r.Read(p)
		j := 0
		for _, c := range p[:k] {
			if c != '\r' && c != '\n' && c != ' ' && c != '\t' {
				p[j] = c
				j++
			}
		}
		if j > 0 || err != nil {
			return j, err
		}
	}
}

func extFor(ctype string) string {
	switch ctype {
	case "application/pdf":
		return ".pdf"
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/tiff":
		return ".tif"
	case "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		return ".docx"
	case "application/msword":
		return ".doc"
	}
	return ""
}

var (
	tagRE    = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>|<[^>]+>`)
	breakRE  = regexp.MustCompile(`(?i)<(br|/p|/div|/li|/tr|/h[1-6])\b[^>]*>`)
	blanksRE = regexp.MustCompile(`\n{3,}`)
)

// htmlText is an HTML body's text, roughly.
func htmlText(h string) string {
	h = breakRE.ReplaceAllString(h, "\n$0")
	h = tagRE.ReplaceAllString(h, "")
	for _, r := range [][2]string{{"&nbsp;", " "}, {"&amp;", "&"}, {"&lt;", "<"}, {"&gt;", ">"}, {"&quot;", `"`}, {"&#39;", "'"}} {
		h = strings.ReplaceAll(h, r[0], r[1])
	}
	lines := strings.Split(h, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(l)
	}
	return blanksRE.ReplaceAllString(strings.Join(lines, "\n"), "\n\n")
}
