package render

import (
	"bytes"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// MaxCoverField is the longest a cover page field can be.
const MaxCoverField = 500

// Cover is the optional first page of a fax.
type Cover struct {
	To         string
	ToNumber   string
	From       string
	FromNumber string
	Subject    string
	Comments   string
	Pages      int       // the whole fax, cover included (set by Render)
	Date       time.Time // zero: now
}

// Empty reports whether the sender filled nothing in, in which case no
// cover page is sent.
func (c Cover) Empty() bool {
	return strings.TrimSpace(c.To+c.From+c.Subject+c.Comments) == ""
}

// Clip shortens every field to MaxCoverField characters.
func (c *Cover) Clip() {
	for _, f := range []*string{&c.To, &c.ToNumber, &c.From, &c.FromNumber, &c.Subject, &c.Comments} {
		if utf8.RuneCountInString(*f) > MaxCoverField {
			*f = string([]rune(*f)[:MaxCoverField])
		}
	}
}

// CoverPDF draws the cover page as a one-page PDF using the standard
// Helvetica font, which every PDF reader (and Ghostscript) has built in.
func CoverPDF(c Cover, size Size) []byte {
	if c.Date.IsZero() {
		c.Date = time.Now()
	}
	const margin = 72.0
	W, H := size.WidthPt, size.HeightPt
	var s strings.Builder
	text := func(font string, pt, x, y float64, str string) {
		fmt.Fprintf(&s, "BT /%s %.1f Tf %.2f %.2f Td %s Tj ET\n", font, pt, x, y, pdfString(str))
	}
	y := H - margin - 40
	text("F2", 44, margin, y, "FAX")
	text("F1", 12, W-margin-190, y+16, c.Date.Format("January 2, 2006"))
	text("F1", 12, W-margin-190, y, c.Date.Format("3:04 PM"))
	y -= 24
	fmt.Fprintf(&s, "2 w %.2f %.2f m %.2f %.2f l S\n", margin, y, W-margin, y)
	y -= 34

	row := func(label, value string) {
		if strings.TrimSpace(value) == "" {
			return
		}
		lines := wrap(value, W-2*margin-110, 13)
		text("F2", 13, margin, y, label)
		for _, l := range lines {
			text("F1", 13, margin+110, y, l)
			y -= 19
		}
		y -= 8
	}
	row("To:", c.To)
	row("Fax:", c.ToNumber)
	row("From:", c.From)
	row("Fax:", c.FromNumber)
	row("Subject:", c.Subject)
	if c.Pages > 0 {
		row("Pages:", fmt.Sprintf("%d (including this cover page)", c.Pages))
	}

	if strings.TrimSpace(c.Comments) != "" {
		y -= 6
		fmt.Fprintf(&s, "1 w %.2f %.2f m %.2f %.2f l S\n", margin, y+14, W-margin, y+14)
		y -= 14
		text("F2", 13, margin, y, "Comments")
		y -= 24
		for _, para := range strings.Split(strings.ReplaceAll(c.Comments, "\r\n", "\n"), "\n") {
			for _, l := range wrap(para, W-2*margin, 12) {
				if y < margin {
					break
				}
				text("F1", 12, margin, y, l)
				y -= 17
			}
		}
	}
	return pdfDoc(W, H, s.String())
}

// wrap breaks text into lines no wider than width points in Helvetica at
// pt, estimating each character's width.
func wrap(text string, width, pt float64) []string {
	var lines []string
	line := ""
	for _, word := range strings.Fields(text) {
		try := word
		if line != "" {
			try = line + " " + word
		}
		if textWidth(try, pt) <= width || line == "" {
			line = try
			// A single word wider than the line is cut.
			for textWidth(line, pt) > width && len([]rune(line)) > 1 {
				r := []rune(line)
				cut := len(r) - 1
				for cut > 1 && textWidth(string(r[:cut]), pt) > width {
					cut--
				}
				lines = append(lines, string(r[:cut]))
				line = string(r[cut:])
			}
			continue
		}
		lines = append(lines, line)
		line = word
	}
	if line != "" || len(lines) == 0 {
		lines = append(lines, line)
	}
	return lines
}

// textWidth estimates Helvetica's width of s at pt: narrow, wide and
// average characters, which is close enough to wrap lines.
func textWidth(s string, pt float64) float64 {
	w := 0.0
	for _, r := range s {
		switch {
		case strings.ContainsRune("iljI.,:;'|!", r):
			w += 0.25
		case r == ' ' || strings.ContainsRune("ftr()[]", r):
			w += 0.32
		case strings.ContainsRune("mwMW@", r):
			w += 0.85
		case r >= 'A' && r <= 'Z':
			w += 0.68
		default:
			w += 0.56
		}
	}
	return w * pt
}

// pdfString is a PDF literal string in WinAnsi encoding: Latin-1
// characters are kept, others become "?".
func pdfString(s string) string {
	var b strings.Builder
	b.WriteByte('(')
	for _, r := range s {
		switch {
		case r == '(' || r == ')' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\t':
			b.WriteByte(' ')
		case r >= 0x20 && r < 0x7f:
			b.WriteRune(r)
		case r >= 0xa0 && r <= 0xff:
			fmt.Fprintf(&b, "\\%03o", r)
		default:
			b.WriteByte('?')
		}
	}
	b.WriteByte(')')
	return b.String()
}

// pdfDoc wraps one page's content stream in a PDF with Helvetica (F1) and
// Helvetica-Bold (F2).
func pdfDoc(w, h float64, content string) []byte {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /Font << /F1 4 0 R /F2 5 0 R >> >> /Contents 6 0 R >>", w, h),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(content), content),
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return b.Bytes()
}
