package render

import (
	"fmt"
	"strings"
)

// Report is a fax's delivery report: a title, a few facts, and a table
// with a row per call.
type Report struct {
	Title   string
	Facts   [][2]string
	Columns []string
	Rows    [][]string
}

// reportWidths are the table's column widths, in points, for the six
// columns the fax module uses (try, time, call, result, pages, message).
var reportWidths = []float64{36, 92, 64, 58, 38, 180}

// ReportPDF draws a report as a one-page Letter PDF. Rows that don't fit
// are left off with a note.
func ReportPDF(r Report) []byte {
	const margin = 54.0
	W, H := 612.0, 792.0
	var s strings.Builder
	text := func(font string, pt, x, y float64, str string) {
		fmt.Fprintf(&s, "BT /%s %.1f Tf %.2f %.2f Td %s Tj ET\n", font, pt, x, y, pdfString(str))
	}
	y := H - margin - 20
	text("F2", 20, margin, y, r.Title)
	y -= 30
	for _, f := range r.Facts {
		text("F2", 10, margin, y, f[0])
		for i, l := range wrap(f[1], W-2*margin-110, 10) {
			if i > 0 {
				y -= 14
			}
			text("F1", 10, margin+110, y, l)
		}
		y -= 16
	}
	y -= 10
	widths := reportWidths
	if len(r.Columns) != len(widths) {
		widths = make([]float64, len(r.Columns))
		for i := range widths {
			widths[i] = (W - 2*margin) / float64(len(r.Columns))
		}
	}
	cell := func(font string, row []string) {
		x, lines := margin, 1
		for i, v := range row {
			if i >= len(widths) {
				break
			}
			ls := wrap(v, widths[i]-6, 8.5)
			for j, l := range ls {
				text(font, 8.5, x, y-float64(j)*11, l)
			}
			lines = max(lines, len(ls))
			x += widths[i]
		}
		y -= float64(lines)*11 + 6
	}
	cell("F2", r.Columns)
	fmt.Fprintf(&s, "0.5 w %.2f %.2f m %.2f %.2f l S\n", margin, y+12, W-margin, y+12)
	for i, row := range r.Rows {
		if y < margin+20 {
			text("F1", 8.5, margin, y, fmt.Sprintf("... and %d more", len(r.Rows)-i))
			break
		}
		cell("F1", row)
	}
	return pdfDoc(W, H, s.String())
}
