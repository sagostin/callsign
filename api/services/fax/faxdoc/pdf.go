// Package faxdoc turns fax TIFFs into PDFs without external tools.
//
// A received fax is a multi-page bilevel TIFF compressed with CCITT T.4
// (G3) or T.6 (G4). PDF can carry that compression as is (the
// CCITTFaxDecode filter), so each page's strip is copied into the PDF
// unchanged: nothing is decoded or re-encoded.
package faxdoc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"
	"os"
)

// Page is one page of a fax TIFF.
type Page struct {
	Width, Height int     // pixels
	XRes, YRes    float64 // dots per inch
	Compression   int     // 1 none, 2 CCITT RLE, 3 T.4, 4 T.6
	T4Options     uint32
	WhiteIsZero   bool
	Data          []byte // the page's image data, MSB-first
}

const (
	tagWidth         = 256
	tagLength        = 257
	tagBitsPerSample = 258
	tagCompression   = 259
	tagPhotometric   = 262
	tagFillOrder     = 266
	tagStripOffsets  = 273
	tagRowsPerStrip  = 278
	tagStripBytes    = 279
	tagXRes          = 282
	tagYRes          = 283
	tagT4Options     = 292
	tagResUnit       = 296
)

// ErrNotFax is returned for a TIFF this package can't put into a PDF.
var ErrNotFax = errors.New("not a bilevel fax TIFF")

type ifdEntry struct {
	typ   uint16
	count uint32
	raw   []byte // the 4-byte value field
}

// ReadTIFF parses every page of a bilevel TIFF.
func ReadTIFF(b []byte) ([]Page, error) {
	if len(b) < 8 {
		return nil, ErrNotFax
	}
	var bo binary.ByteOrder
	switch string(b[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return nil, ErrNotFax
	}
	if bo.Uint16(b[2:]) != 42 {
		return nil, ErrNotFax
	}
	var pages []Page
	off := bo.Uint32(b[4:])
	seen := map[uint32]bool{}
	for off != 0 {
		if seen[off] || int(off)+2 > len(b) || len(pages) > 1000 {
			return nil, fmt.Errorf("%w: bad page directory", ErrNotFax)
		}
		seen[off] = true
		n := int(bo.Uint16(b[off:]))
		end := int(off) + 2 + n*12
		if end+4 > len(b) {
			return nil, fmt.Errorf("%w: truncated page directory", ErrNotFax)
		}
		tags := map[uint16]ifdEntry{}
		for i := 0; i < n; i++ {
			e := b[int(off)+2+i*12:]
			tags[bo.Uint16(e)] = ifdEntry{typ: bo.Uint16(e[2:]), count: bo.Uint32(e[4:]), raw: e[8:12]}
		}
		p, err := readPage(b, bo, tags)
		if err != nil {
			return nil, fmt.Errorf("page %d: %w", len(pages)+1, err)
		}
		pages = append(pages, p)
		off = bo.Uint32(b[end:])
	}
	if len(pages) == 0 {
		return nil, ErrNotFax
	}
	return pages, nil
}

// values reads an entry's integer values (BYTE, SHORT or LONG).
func values(b []byte, bo binary.ByteOrder, e ifdEntry) ([]uint32, error) {
	size := map[uint16]int{1: 1, 3: 2, 4: 4}[e.typ]
	if size == 0 || e.count > 1<<20 {
		return nil, fmt.Errorf("unsupported tag type %d", e.typ)
	}
	data := e.raw
	if total := size * int(e.count); total > 4 {
		o := int(bo.Uint32(e.raw))
		if o < 0 || o+total > len(b) {
			return nil, errors.New("tag points outside the file")
		}
		data = b[o : o+total]
	}
	out := make([]uint32, e.count)
	for i := range out {
		switch size {
		case 1:
			out[i] = uint32(data[i])
		case 2:
			out[i] = uint32(bo.Uint16(data[i*2:]))
		case 4:
			out[i] = bo.Uint32(data[i*4:])
		}
	}
	return out, nil
}

func readPage(b []byte, bo binary.ByteOrder, tags map[uint16]ifdEntry) (Page, error) {
	one := func(tag uint16, def uint32) uint32 {
		e, ok := tags[tag]
		if !ok {
			return def
		}
		v, err := values(b, bo, e)
		if err != nil || len(v) == 0 {
			return def
		}
		return v[0]
	}
	rational := func(tag uint16, def float64) float64 {
		e, ok := tags[tag]
		if !ok || e.typ != 5 {
			return def
		}
		o := int(bo.Uint32(e.raw))
		if o+8 > len(b) {
			return def
		}
		num, den := bo.Uint32(b[o:]), bo.Uint32(b[o+4:])
		if den == 0 || num == 0 {
			return def
		}
		return float64(num) / float64(den)
	}

	p := Page{
		Width:       int(one(tagWidth, 0)),
		Height:      int(one(tagLength, 0)),
		Compression: int(one(tagCompression, 1)),
		T4Options:   one(tagT4Options, 0),
		WhiteIsZero: one(tagPhotometric, 0) == 0,
		XRes:        rational(tagXRes, 204),
		YRes:        rational(tagYRes, 196),
	}
	if one(tagResUnit, 2) == 3 { // centimetres
		p.XRes *= 2.54
		p.YRes *= 2.54
	}
	if p.Width <= 0 || p.Height <= 0 || p.Width > 20000 || p.Height > 100000 {
		return p, errors.New("bad page size")
	}
	if bps := one(tagBitsPerSample, 1); bps != 1 {
		return p, fmt.Errorf("%w: %d bits per pixel", ErrNotFax, bps)
	}
	switch p.Compression {
	case 1, 2, 3, 4:
	default:
		return p, fmt.Errorf("%w: compression %d", ErrNotFax, p.Compression)
	}

	offs, err1 := values(b, bo, tags[tagStripOffsets])
	counts, err2 := values(b, bo, tags[tagStripBytes])
	if err1 != nil || err2 != nil || len(offs) == 0 || len(offs) != len(counts) {
		return p, errors.New("missing image data")
	}
	// Strips can be joined for uncompressed and 1-D data (each row stands
	// alone); 2-D rows refer to the row above, so those need one strip.
	if len(offs) > 1 && (p.Compression == 4 || (p.Compression == 3 && p.T4Options&1 != 0)) {
		rows := one(tagRowsPerStrip, 0)
		if rows < uint32(p.Height) {
			return p, fmt.Errorf("%w: 2-D data in %d strips", ErrNotFax, len(offs))
		}
	}
	var data bytes.Buffer
	for i, o := range offs {
		if int(o)+int(counts[i]) > len(b) {
			return p, errors.New("image data outside the file")
		}
		data.Write(b[o : o+counts[i]])
	}
	p.Data = data.Bytes()
	if one(tagFillOrder, 1) == 2 { // least significant bit first
		for i, c := range p.Data {
			p.Data[i] = bits.Reverse8(c)
		}
	}
	return p, nil
}

// pageSize is the page in PDF points, from its pixels and resolution.
func pageSize(p Page) (w, h float64) {
	xr, yr := p.XRes, p.YRes
	if xr <= 0 {
		xr = 204
	}
	if yr <= 0 {
		yr = 196
	}
	return float64(p.Width) / xr * 72, float64(p.Height) / yr * 72
}

// imageDict is the PDF image dictionary (without /Length) for a page.
func imageDict(p Page) string {
	d := fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceGray /BitsPerComponent 1",
		p.Width, p.Height)
	if p.Compression <= 1 {
		// Raw bits (unset counts as raw): 1 = black when white is zero.
		if p.WhiteIsZero {
			d += " /Decode [1 0]"
		}
		return d
	}
	k, align := 0, false
	switch p.Compression {
	case 2:
		align = true
	case 3:
		if p.T4Options&1 != 0 {
			k = 1
		}
		align = p.T4Options&4 != 0
	case 4:
		k = -1
	}
	d += fmt.Sprintf(" /Filter /CCITTFaxDecode /DecodeParms << /K %d /Columns %d /Rows %d /EncodedByteAlign %t >>",
		k, p.Width, p.Height, align)
	// CCITT codes are white and black runs; only an inverted TIFF needs a flip.
	if !p.WhiteIsZero {
		d += " /Decode [1 0]"
	}
	return d
}

// WritePDF builds a PDF with one page per fax page.
func WritePDF(pages []Page) []byte {
	var out bytes.Buffer
	var offsets []int
	obj := func(body string, stream []byte) {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n", len(offsets))
		if stream == nil {
			out.WriteString(body + "\nendobj\n")
			return
		}
		fmt.Fprintf(&out, "<< %s /Length %d >>\nstream\n", body, len(stream))
		out.Write(stream)
		out.WriteString("\nendstream\nendobj\n")
	}

	out.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	// 1 catalog, 2 pages, then 3 objects per page: page, contents, image.
	kids := ""
	for i := range pages {
		kids += fmt.Sprintf("%d 0 R ", 3+i*3)
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>", nil)
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids, len(pages)), nil)
	for i, p := range pages {
		w, h := pageSize(p)
		n := 3 + i*3
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Contents %d 0 R /Resources << /XObject << /Im0 %d 0 R >> >> >>",
			w, h, n+1, n+2), nil)
		obj("", []byte(fmt.Sprintf("q %.2f 0 0 %.2f 0 0 cm /Im0 Do Q", w, h)))
		obj(imageDict(p), p.Data)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return out.Bytes()
}

// TIFFFileToPDF converts the fax TIFF at src into a PDF at dst and returns
// the number of pages.
func TIFFFileToPDF(src, dst string) (int, error) {
	b, err := os.ReadFile(src)
	if err != nil {
		return 0, err
	}
	pages, err := ReadTIFF(b)
	if err != nil {
		return 0, err
	}
	if err := os.WriteFile(dst, WritePDF(pages), 0644); err != nil {
		return 0, err
	}
	return len(pages), nil
}
