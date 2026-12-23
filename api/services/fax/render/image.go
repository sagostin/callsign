package render

import (
	"bytes"
	"image"
	_ "image/jpeg" // decoders for image.Decode
	_ "image/png"
	"math"

	"callsign/services/fax/faxdoc"
)

// imagePage turns a PNG or JPEG into one black-and-white fax page: it is
// flattened onto white (transparent areas would otherwise come out
// black), placed on the page by the fit mode, and reduced to black and
// white, dithered when it is a photo.
func imagePage(in Input, opt Options) (faxdoc.Page, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(in.Data))
	if err != nil {
		return faxdoc.Page{}, userErr(415, "%s can't be read as an image", in.Name)
	}
	if cfg.Width > MaxImagePixels || cfg.Height > MaxImagePixels {
		return faxdoc.Page{}, userErr(413, "%s is %dx%d pixels; images can be at most %d pixels on each side",
			in.Name, cfg.Width, cfg.Height, MaxImagePixels)
	}
	img, _, err := image.Decode(bytes.NewReader(in.Data))
	if err != nil {
		return faxdoc.Page{}, userErr(415, "%s can't be read as an image", in.Name)
	}
	return faxPage(gray(img), opt.Size, opt.Fit), nil
}

// grayImage is luminance from 0 (black) to 1 (white).
type grayImage struct {
	w, h int
	px   []float32
}

func (g *grayImage) at(x, y int) float32 { return g.px[y*g.w+x] }

// gray converts an image to luminance, flattened onto white.
func gray(img image.Image) *grayImage {
	b := img.Bounds()
	g := &grayImage{w: b.Dx(), h: b.Dy(), px: make([]float32, b.Dx()*b.Dy())}
	for y := 0; y < g.h; y++ {
		for x := 0; x < g.w; x++ {
			r, gg, bb, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA() // premultiplied, 0..65535
			// Over white: colour + (1 - alpha) * white.
			white := float32(65535 - a)
			lum := 0.299*(float32(r)+white) + 0.587*(float32(gg)+white) + 0.114*(float32(bb)+white)
			g.px[y*g.w+x] = lum / 65535
		}
	}
	return g
}

// faxPage places a picture on a fax page and makes it black and white.
func faxPage(src *grayImage, size Size, fit string) faxdoc.Page {
	const xdpi, ydpi = 204.0, 196.0
	W, H := FaxWidth, size.Rows
	pageW, pageH := float64(W)/xdpi, float64(H)/ydpi // inches

	// The picture's size on the page, in inches, and its top-left corner.
	var dw, dh float64
	switch fit {
	case FitStretch:
		dw, dh = pageW, pageH
	case FitFill:
		s := math.Max(pageW/float64(src.w), pageH/float64(src.h))
		dw, dh = float64(src.w)*s, float64(src.h)*s
	default:
		s := math.Min(pageW/float64(src.w), pageH/float64(src.h))
		dw, dh = float64(src.w)*s, float64(src.h)*s
	}
	ox, oy := (pageW-dw)/2, (pageH-dh)/2

	// Sample: each fax dot averages the source pixels it covers.
	lum := make([]float32, W*H)
	for i := range lum {
		lum[i] = 1
	}
	sx := float64(src.w) / dw // source pixels per inch
	sy := float64(src.h) / dh
	for y := 0; y < H; y++ {
		y0 := (float64(y)/ydpi - oy) * sy
		y1 := (float64(y+1)/ydpi - oy) * sy
		if y1 <= 0 || y0 >= float64(src.h) {
			continue
		}
		for x := 0; x < W; x++ {
			x0 := (float64(x)/xdpi - ox) * sx
			x1 := (float64(x+1)/xdpi - ox) * sx
			if x1 <= 0 || x0 >= float64(src.w) {
				continue
			}
			lum[y*W+x] = boxAverage(src, x0, y0, x1, y1)
		}
	}

	// Photos are dithered; documents (mostly black and white already) are
	// thresholded, which keeps text crisp.
	mid := 0
	for _, v := range lum {
		if v > 0.25 && v < 0.75 {
			mid++
		}
	}
	data := make([]byte, (W+7)/8*H)
	stride := (W + 7) / 8
	setBlack := func(x, y int) { data[y*stride+x/8] |= 0x80 >> (x % 8) }
	if float64(mid) > 0.15*float64(len(lum)) {
		// Floyd–Steinberg error diffusion.
		for y := 0; y < H; y++ {
			for x := 0; x < W; x++ {
				old := lum[y*W+x]
				var nw float32
				if old >= 0.5 {
					nw = 1
				} else {
					setBlack(x, y)
				}
				e := old - nw
				if x+1 < W {
					lum[y*W+x+1] += e * 7 / 16
				}
				if y+1 < H {
					if x > 0 {
						lum[(y+1)*W+x-1] += e * 3 / 16
					}
					lum[(y+1)*W+x] += e * 5 / 16
					if x+1 < W {
						lum[(y+1)*W+x+1] += e * 1 / 16
					}
				}
			}
		}
	} else {
		for y := 0; y < H; y++ {
			for x := 0; x < W; x++ {
				if lum[y*W+x] < 0.5 {
					setBlack(x, y)
				}
			}
		}
	}
	return faxdoc.Page{Width: W, Height: H, XRes: xdpi, YRes: ydpi, Compression: 1, WhiteIsZero: true, Data: data}
}

// boxAverage is the mean luminance of the source over a rectangle in
// source pixels, weighting partly covered pixels; outside the image is
// white.
func boxAverage(src *grayImage, x0, y0, x1, y1 float64) float32 {
	if x1-x0 < 1 && y1-y0 < 1 {
		// Enlarging: nearest pixel.
		x := int(math.Floor((x0 + x1) / 2))
		y := int(math.Floor((y0 + y1) / 2))
		if x < 0 || y < 0 || x >= src.w || y >= src.h {
			return 1
		}
		return src.at(x, y)
	}
	var sum, area float64
	for y := int(math.Floor(y0)); float64(y) < y1; y++ {
		hy := math.Min(y1, float64(y+1)) - math.Max(y0, float64(y))
		for x := int(math.Floor(x0)); float64(x) < x1; x++ {
			wx := math.Min(x1, float64(x+1)) - math.Max(x0, float64(x))
			w := wx * hy
			v := 1.0
			if x >= 0 && y >= 0 && x < src.w && y < src.h {
				v = float64(src.at(x, y))
			}
			sum += v * w
			area += w
		}
	}
	if area == 0 {
		return 1
	}
	return float32(sum / area)
}
