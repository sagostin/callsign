package faxdoc

import (
	"bytes"
	"encoding/binary"
	"strconv"
	"strings"
	"testing"
)

// testPage is a 1728x40 page with a black bar in rows 10-19.
func testPage() Page {
	w, h := 1728, 40
	data := make([]byte, (w+7)/8*h)
	for y := 10; y < 20; y++ {
		for x := 0; x < (w+7)/8; x++ {
			data[y*((w+7)/8)+x] = 0xff
		}
	}
	return Page{Width: w, Height: h, XRes: 204, YRes: 98, Data: data}
}

func TestTIFFRoundTripAndPDF(t *testing.T) {
	tif, err := WriteTIFF([]Page{testPage(), testPage()})
	if err != nil {
		t.Fatal(err)
	}
	pages, err := ReadTIFF(tif)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].Width != 1728 || pages[0].Height != 40 || pages[0].YRes != 98 || !pages[0].WhiteIsZero {
		t.Fatalf("pages: %+v", pages[0])
	}
	if !bytes.Equal(pages[1].Data, testPage().Data) {
		t.Fatal("page data changed")
	}
	pdf := string(WritePDF(pages))
	for _, want := range []string{"%PDF-1.4", "/Count 2", "/Width 1728 /Height 40", "/Decode [1 0]", "/MediaBox [0 0 609.88 29.39]", "%%EOF"} {
		if !strings.Contains(pdf, want) {
			t.Errorf("PDF lacks %q", want)
		}
	}
	// The xref offsets must point at the objects.
	xref := strings.Index(pdf, "\nxref\n") + 1
	lines := strings.Split(pdf[xref:], "\n")
	for i := 1; i <= 8; i++ {
		off, err := strconv.Atoi(strings.Fields(lines[2+i])[0])
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(pdf[off:], strconv.Itoa(i)+" 0 obj") {
			t.Fatalf("xref %d points at %q", i, pdf[off:off+10])
		}
	}
}

// A T.6 page as SpanDSP writes it (fill order LSB first) goes into the PDF
// untouched apart from the bit order, with the CCITT filter set for G4.
func TestCCITTPage(t *testing.T) {
	tif, _ := WriteTIFF([]Page{testPage()})
	le := binary.LittleEndian
	// Turn the page into "T.6, fill order 2" by patching tags in place.
	ifd := int(le.Uint32(tif[4:]))
	n := int(le.Uint16(tif[ifd:]))
	for i := 0; i < n; i++ {
		e := tif[ifd+2+i*12:]
		switch le.Uint16(e) {
		case tagCompression:
			le.PutUint16(e[8:], 4)
		case tagFillOrder:
			le.PutUint16(e[8:], 2)
		}
	}
	pages, err := ReadTIFF(tif)
	if err != nil {
		t.Fatal(err)
	}
	if pages[0].Compression != 4 || pages[0].Data[10*216] != 0xff || pages[0].Data[0] != 0 {
		t.Fatalf("page: compression %d", pages[0].Compression)
	}
	d := imageDict(pages[0])
	if !strings.Contains(d, "/Filter /CCITTFaxDecode /DecodeParms << /K -1 /Columns 1728 /Rows 40") || strings.Contains(d, "/Decode [") {
		t.Fatalf("dict: %s", d)
	}
	// T.4 2-D with fill bits
	pages[0].Compression, pages[0].T4Options = 3, 5
	if d := imageDict(pages[0]); !strings.Contains(d, "/K 1 ") || !strings.Contains(d, "/EncodedByteAlign true") {
		t.Fatalf("T.4 dict: %s", d)
	}
}

func TestReadTIFFRejects(t *testing.T) {
	for _, b := range [][]byte{nil, []byte("hello world"), []byte("II*\x00\xff\xff\xff\x7f")} {
		if _, err := ReadTIFF(b); err == nil {
			t.Errorf("accepted %q", b)
		}
	}
}
