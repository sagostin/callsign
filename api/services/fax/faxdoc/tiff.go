package faxdoc

import (
	"bytes"
	"encoding/binary"
	"errors"
)

// WriteTIFF writes uncompressed bilevel pages (Compression 1, white is
// zero, one strip per page) as a multi-page TIFF. Each page's Data is
// Height rows of (Width+7)/8 bytes, MSB first, 1 = black. SpanDSP's txfax
// reads this and encodes it for the line.
func WriteTIFF(pages []Page) ([]byte, error) {
	if len(pages) == 0 {
		return nil, errors.New("no pages")
	}
	le := binary.LittleEndian
	var out bytes.Buffer
	out.WriteString("II")
	binary.Write(&out, le, uint16(42))
	binary.Write(&out, le, uint32(0)) // first IFD, patched below
	prevNext := 4                     // where to write the next IFD's offset

	for i, p := range pages {
		if len(p.Data) != (p.Width+7)/8*p.Height {
			return nil, errors.New("page data doesn't match its size")
		}
		xr, yr := p.XRes, p.YRes
		if xr <= 0 {
			xr = 204
		}
		if yr <= 0 {
			yr = 196
		}
		dataOff := out.Len()
		out.Write(p.Data)
		if out.Len()%2 == 1 {
			out.WriteByte(0)
		}
		resOff := out.Len()
		binary.Write(&out, le, [4]uint32{uint32(xr), 1, uint32(yr), 1})

		ifd := out.Len()
		b := out.Bytes()
		le.PutUint32(b[prevNext:], uint32(ifd))
		type ent struct {
			tag, typ uint16
			val      uint32
		}
		ents := []ent{
			{tagWidth, 4, uint32(p.Width)},
			{tagLength, 4, uint32(p.Height)},
			{tagBitsPerSample, 3, 1},
			{tagCompression, 3, 1},
			{tagPhotometric, 3, 0},
			{tagFillOrder, 3, 1},
			{tagStripOffsets, 4, uint32(dataOff)},
			{277, 3, 1}, // samples per pixel
			{tagRowsPerStrip, 4, uint32(p.Height)},
			{tagStripBytes, 4, uint32(len(p.Data))},
			{tagXRes, 5, uint32(resOff)},
			{tagYRes, 5, uint32(resOff + 8)},
			{tagResUnit, 3, 2},
			{297, 3, 0}, // page number: patched per page below
		}
		binary.Write(&out, le, uint16(len(ents)))
		for _, e := range ents {
			binary.Write(&out, le, e.tag)
			binary.Write(&out, le, e.typ)
			binary.Write(&out, le, uint32(1))
			if e.tag == 297 {
				binary.Write(&out, le, uint16(i))
				binary.Write(&out, le, uint16(len(pages)))
				continue
			}
			if e.typ == 3 {
				binary.Write(&out, le, uint16(e.val))
				binary.Write(&out, le, uint16(0))
			} else {
				binary.Write(&out, le, e.val)
			}
		}
		prevNext = out.Len()
		binary.Write(&out, le, uint32(0))
	}
	return out.Bytes(), nil
}
