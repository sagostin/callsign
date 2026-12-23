package render

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"

	"callsign/services/fax/faxdoc"
)

func pngBytes(t *testing.T, w, h int, draw func(x, y int) color.Color) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, draw(x, y))
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

func TestSniff(t *testing.T) {
	ok := []Input{
		{"a.pdf", []byte("%PDF-1.4 …")},
		{"a.TIF", []byte("II*\x00rest")},
		{"a.jpeg", []byte("\xff\xd8\xff\xe0")},
		{"a.docx", []byte("PK\x03\x04…")},
	}
	for _, in := range ok {
		if _, err := sniff(in); err != nil {
			t.Errorf("%s: %v", in.Name, err)
		}
	}
	bad := []Input{
		{"a.png", []byte("%PDF-1.4")},    // renamed
		{"a.zip", []byte("PK\x03\x04…")}, // a zip is not a document
		{"a.txt", []byte("hello")},
	}
	for _, in := range bad {
		var ue *UserError
		if _, err := sniff(in); !errors.As(err, &ue) || ue.Status != 415 {
			t.Errorf("%s: want 415, got %v", in.Name, err)
		}
	}
}

// A transparent PNG comes out white, not black; constrain keeps a square
// square (allowing for fax dots not being square); stretch fills the page.
func TestImagePage(t *testing.T) {
	// 100x100: transparent with a black 50x50 square in the middle.
	data := pngBytes(t, 100, 100, func(x, y int) color.Color {
		if x >= 25 && x < 75 && y >= 25 && y < 75 {
			return color.Black
		}
		return color.NRGBA{0, 0, 0, 0}
	})
	p, err := imagePage(Input{"a.png", data}, Options{Size: Letter})
	if err != nil {
		t.Fatal(err)
	}
	if p.Width != FaxWidth || p.Height != Letter.Rows || len(p.Data) != (FaxWidth/8)*Letter.Rows {
		t.Fatalf("size %dx%d", p.Width, p.Height)
	}
	black := func(x, y int) bool { return p.Data[y*(FaxWidth/8)+x/8]&(0x80>>(x%8)) != 0 }
	count := 0
	minX, maxX, minY, maxY := FaxWidth, 0, Letter.Rows, 0
	for y := 0; y < p.Height; y++ {
		for x := 0; x < p.Width; x++ {
			if black(x, y) {
				count++
				minX, maxX = min(minX, x), max(maxX, x)
				minY, maxY = min(minY, y), max(maxY, y)
			}
		}
	}
	if black(5, 5) || count == 0 {
		t.Fatalf("transparent area black or square missing (%d black)", count)
	}
	wIn := float64(maxX-minX+1) / 204
	hIn := float64(maxY-minY+1) / 196
	if d := wIn - hIn; d > 0.05 || d < -0.05 {
		t.Fatalf("square came out %.2fx%.2f in", wIn, hIn)
	}
	// Constrain: the page is narrower than tall, so the image spans the width.
	if wIn < 4.1 || wIn > 4.4 {
		t.Fatalf("square width %.2f in, want about half the page", wIn)
	}

	// The page goes into the PDF as raw bits, not as fax-compressed data.
	pdf := faxdoc.WritePDF([]faxdoc.Page{p})
	if bytes.Contains(pdf, []byte("CCITTFaxDecode")) || !bytes.Contains(pdf, []byte("/Decode [1 0]")) {
		t.Fatal("image page written with the wrong encoding")
	}

	big := pngBytes(t, 4097, 10, func(x, y int) color.Color { return color.White })
	var ue *UserError
	if _, err := imagePage(Input{"big.png", big}, Options{Size: Letter}); !errors.As(err, &ue) || ue.Status != 413 {
		t.Fatalf("oversized image: %v", err)
	}
}

func TestCover(t *testing.T) {
	if !(Cover{ToNumber: "555"}).Empty() || (Cover{Subject: "Hi"}).Empty() {
		t.Fatal("Empty")
	}
	c := Cover{Comments: strings.Repeat("é", 600)}
	c.Clip()
	if len([]rune(c.Comments)) != MaxCoverField {
		t.Fatal("Clip")
	}
	pdf := CoverPDF(Cover{To: "Ann (Sales)", Subject: "Résumé", Comments: strings.Repeat("word ", 300), Pages: 3}, A4)
	for _, want := range []string{"/MediaBox [0 0 595.28 841.89]", `(Ann \(Sales\))`, `(R\351sum\351)`, "(3 \\(including this cover page\\))"} {
		if !bytes.Contains(pdf, []byte(want)) {
			t.Errorf("cover PDF lacks %s", want)
		}
	}
	for _, l := range wrap(strings.Repeat("x", 200)+" end", 200, 12) {
		if textWidth(l, 12) > 200 {
			t.Fatalf("line too wide: %q", l)
		}
	}
}

// With Ghostscript: a PDF and a PNG with a cover page become a 3-page fax
// with previews and a fax TIFF; the page cap and unreadable PDFs are
// refused with errors the sender can act on.
func TestRenderWithGhostscript(t *testing.T) {
	r := New()
	if !r.Available() {
		t.Skip("Ghostscript not installed")
	}
	ctx := context.Background()
	img := pngBytes(t, 400, 300, func(x, y int) color.Color {
		if (x/20+y/20)%2 == 0 {
			return color.Black
		}
		return color.White
	})
	doc := CoverPDF(Cover{Subject: "Body page"}, Letter) // any one-page PDF
	dir := t.TempDir()
	res, err := r.Render(ctx, dir, []Input{{"doc.pdf", doc}, {"pic.png", img}},
		Options{Size: Letter, Cover: &Cover{To: "Ann", Subject: "Test"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Pages != 3 || len(res.Previews) != 3 || !res.HasCover {
		t.Fatalf("pages %d previews %d", res.Pages, len(res.Previews))
	}
	tif, _ := os.ReadFile(res.TIFF)
	pages, err := faxdoc.ReadTIFF(tif)
	if err != nil || len(pages) != 3 || pages[0].Width != FaxWidth || pages[0].Height != Letter.Rows {
		t.Fatalf("fax TIFF: %v %d pages", err, len(pages))
	}
	cover, _ := os.ReadFile(res.Previews[0])
	if _, err := png.Decode(bytes.NewReader(cover)); err != nil {
		t.Fatal(err)
	}

	var ue *UserError
	if _, err := r.Render(ctx, t.TempDir(), []Input{{"doc.pdf", doc}, {"doc2.pdf", doc}}, Options{MaxPages: 1}); !errors.As(err, &ue) || ue.Status != 413 {
		t.Fatalf("page cap: %v", err)
	}
	if _, err := r.Render(ctx, t.TempDir(), []Input{{"bad.pdf", []byte("%PDF-1.4 nonsense")}}, Options{}); !errors.As(err, &ue) || ue.Status != 400 {
		t.Fatalf("bad PDF: %v", err)
	}
}
