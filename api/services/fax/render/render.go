// Package render turns documents into faxes: it takes PDFs, TIFFs, images
// and (with a document converter) Word files, adds an optional cover page,
// and produces the fax document as a PDF, a fax TIFF and one preview image
// per page, rendered exactly as the fax will be sent.
//
// Ghostscript does the PDF work. Images and TIFFs are turned into PDFs in
// Go first, so everything goes through the same render.
package render

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"callsign/services/fax/faxdoc"
)

// Limits.
const (
	MaxUploadBytes  = 20 << 20 // per prepare request
	DefaultMaxPages = 50       // after the cover page
	MaxImagePixels  = 4096     // longest side of an uploaded image
	gsTimeout       = 2 * time.Minute
	officeTimeout   = 2 * time.Minute
)

// A Size is a fax page size: its paper size in points and its height in
// fax rows (fine resolution, 196 lines per inch). Faxes are 1728 dots wide.
type Size struct {
	Name     string
	WidthPt  float64
	HeightPt float64
	Rows     int
}

// Page sizes.
var (
	Letter = Size{Name: "letter", WidthPt: 612, HeightPt: 792, Rows: 2156}
	A4     = Size{Name: "a4", WidthPt: 595.28, HeightPt: 841.89, Rows: 2292}
)

// FaxWidth is the width of a fax page in dots (204 per inch).
const FaxWidth = 1728

// SizeFor returns the page size by name; anything unknown is Letter.
func SizeFor(name string) Size {
	if strings.EqualFold(strings.TrimSpace(name), "a4") {
		return A4
	}
	return Letter
}

// Fit modes for images.
const (
	FitConstrain = "constrain" // fit inside the page, keeping proportions (default)
	FitFill      = "fill"      // fill the page, cropping the overflow
	FitStretch   = "stretch"   // fill the page, distorting proportions
)

// Input is one uploaded file.
type Input struct {
	Name string
	Data []byte
}

// Options control a render.
type Options struct {
	Size     Size
	Fit      string
	Cover    *Cover // nil or empty: no cover page
	MaxPages int    // 0: DefaultMaxPages
}

// Result is a rendered fax in its folder.
type Result struct {
	Dir      string
	PDF      string   // doc.pdf: the whole fax, cover first
	TIFF     string   // fax.tif: what is sent
	Previews []string // page-001.png, … in page order
	Pages    int      // including the cover
	HasCover bool
}

// UserError is a problem with the document that the sender can fix. Its
// message is meant for them. Status is the HTTP status to answer with.
type UserError struct {
	Status int
	Msg    string
}

func (e *UserError) Error() string { return e.Msg }

func userErr(status int, format string, a ...any) error {
	return &UserError{Status: status, Msg: fmt.Sprintf(format, a...)}
}

// ErrNoGhostscript means the server can't render faxes.
var ErrNoGhostscript = errors.New("fax sending needs Ghostscript (gs) on the server")

// Renderer renders faxes.
type Renderer struct {
	GS        string // path to gs; empty if not installed
	OfficeURL string // document converter for Word files; empty to refuse them
	Client    *http.Client
}

// New finds Ghostscript on the PATH and the document converter from
// FAX_OFFICE_CONVERTER_URL.
func New() *Renderer {
	gs, _ := exec.LookPath("gs")
	return &Renderer{
		GS:        gs,
		OfficeURL: strings.TrimRight(os.Getenv("FAX_OFFICE_CONVERTER_URL"), "/"),
		Client:    &http.Client{Timeout: officeTimeout},
	}
}

// Available reports whether faxes can be rendered here.
func (r *Renderer) Available() bool { return r.GS != "" }

// Render turns inputs (and the cover page) into a fax in dir, which must
// exist and be empty.
func (r *Renderer) Render(ctx context.Context, dir string, inputs []Input, opt Options) (*Result, error) {
	if !r.Available() {
		return nil, ErrNoGhostscript
	}
	if opt.Size.Rows == 0 {
		opt.Size = Letter
	}
	maxPages := opt.MaxPages
	if maxPages <= 0 {
		maxPages = DefaultMaxPages
	}
	if len(inputs) == 0 {
		return nil, userErr(400, "Add a document to send")
	}

	// 1. Every input becomes a PDF.
	var parts []string
	for i, in := range inputs {
		pdf, err := r.toPDF(ctx, in, opt)
		if err != nil {
			return nil, err
		}
		p := filepath.Join(dir, fmt.Sprintf("part-%02d.pdf", i+1))
		if err := os.WriteFile(p, pdf, 0644); err != nil {
			return nil, err
		}
		parts = append(parts, p)
	}

	// 2. Merge them into one PDF. Re-writing through Ghostscript also
	// repairs PDFs that would otherwise render blank.
	// Ghostscript exits 0 on a PDF it can't open and writes a blank page,
	// so each part is opened on its own and its messages checked.
	for i, p := range parts {
		out, err := r.gsOut(ctx, "-sDEVICE=nullpage", p)
		if err != nil || unreadable(out) {
			return nil, userErr(400, "%s can't be read. Save it as a standard PDF and try again.", inputs[i].Name)
		}
	}
	body := filepath.Join(dir, "body.pdf")
	if err := r.gs(ctx, append([]string{"-sDEVICE=pdfwrite", "-o", body}, parts...)...); err != nil {
		return nil, userErr(400, "One of the documents can't be read. Save it as a standard PDF and try again.")
	}

	// 3. Count the pages by rendering them; a document that renders to
	// nothing would be sent as blank pages.
	bodyPages, err := r.previews(ctx, dir, "body", body, opt.Size)
	if err != nil {
		return nil, err
	}
	if len(bodyPages) == 0 {
		return nil, userErr(400, "The document can't be turned into a fax. Save it as a standard PDF and try again.")
	}
	if len(bodyPages) > maxPages {
		return nil, userErr(413, "The fax has %d pages; the most you can send is %d", len(bodyPages), maxPages)
	}

	res := &Result{Dir: dir, PDF: filepath.Join(dir, "doc.pdf"), TIFF: filepath.Join(dir, "fax.tif")}
	docPages := bodyPages
	if opt.Cover != nil && !opt.Cover.Empty() {
		cover := filepath.Join(dir, "cover.pdf")
		c := *opt.Cover
		c.Pages = len(bodyPages) + 1
		if err := os.WriteFile(cover, CoverPDF(c, opt.Size), 0644); err != nil {
			return nil, err
		}
		if err := r.gs(ctx, "-sDEVICE=pdfwrite", "-o", res.PDF, cover, body); err != nil {
			return nil, fmt.Errorf("merging the cover page: %w", err)
		}
		coverPrev, err := r.previews(ctx, dir, "cover", cover, opt.Size)
		if err != nil || len(coverPrev) != 1 {
			return nil, fmt.Errorf("rendering the cover page: %v", err)
		}
		docPages = append(coverPrev, bodyPages...)
		res.HasCover = true
	} else if err := os.Rename(body, res.PDF); err != nil {
		return nil, err
	}

	// Previews in page order: page-001.png, …
	for i, p := range docPages {
		name := filepath.Join(dir, fmt.Sprintf("page-%03d.png", i+1))
		if err := os.Rename(p, name); err != nil {
			return nil, err
		}
		res.Previews = append(res.Previews, name)
	}
	res.Pages = len(res.Previews)

	// 4. The fax itself.
	if err := r.gs(ctx, "-sDEVICE=tiffg3", "-r204x196", fmt.Sprintf("-g%dx%d", FaxWidth, opt.Size.Rows),
		"-dPDFFitPage", "-dFIXEDMEDIA", "-o", res.TIFF, res.PDF); err != nil {
		return nil, fmt.Errorf("making the fax TIFF: %w", err)
	}
	if st, err := os.Stat(res.TIFF); err != nil || st.Size() == 0 {
		return nil, errors.New("Ghostscript made an empty fax TIFF")
	}
	for _, f := range append(parts, body) {
		os.Remove(f)
	}
	os.Remove(filepath.Join(dir, "cover.pdf"))
	return res, nil
}

// previews renders a PDF to one black-and-white PNG per page, at fax
// resolution and page size, and returns them in order.
func (r *Renderer) previews(ctx context.Context, dir, prefix, pdf string, size Size) ([]string, error) {
	pattern := filepath.Join(dir, prefix+"-%03d.png")
	if err := r.gs(ctx, "-sDEVICE=pngmono", "-r204x196", fmt.Sprintf("-g%dx%d", FaxWidth, size.Rows),
		"-dPDFFitPage", "-dFIXEDMEDIA", "-o", pattern, pdf); err != nil {
		return nil, userErr(400, "The document can't be turned into a fax. Save it as a standard PDF and try again.")
	}
	out, _ := filepath.Glob(filepath.Join(dir, prefix+"-*.png"))
	sort.Strings(out)
	return out, nil
}

// gs runs Ghostscript safely with a deadline.
func (r *Renderer) gs(ctx context.Context, args ...string) error {
	_, err := r.gsOut(ctx, args...)
	return err
}

// gsOut is gs, also returning what Ghostscript printed.
func (r *Renderer) gsOut(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gsTimeout)
	defer cancel()
	full := append([]string{"-q", "-dSAFER", "-dBATCH", "-dNOPAUSE"}, args...)
	cmd := exec.CommandContext(ctx, r.GS, full...)
	var out bytes.Buffer
	cmd.Stderr = &out
	cmd.Stdout = &out
	err := cmd.Run()
	msg := strings.TrimSpace(out.String())
	if err != nil {
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return msg, fmt.Errorf("gs: %v: %s", err, msg)
	}
	return msg, nil
}

// unreadable reports whether Ghostscript's messages say it couldn't open
// the PDF at all (as opposed to repairing it).
func unreadable(msg string) bool {
	for _, s := range []string{"Couldn't initialise file", "No pages will be processed", "Unrecoverable error"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

// Kinds of input, by content.
const (
	kindPDF   = "pdf"
	kindTIFF  = "tiff"
	kindPNG   = "png"
	kindJPEG  = "jpeg"
	kindWord  = "word"
	kindOther = ""
)

// sniff names what a file is from its content and checks the file name
// agrees, so a renamed file is caught before it reaches Ghostscript.
func sniff(in Input) (string, error) {
	ext := strings.ToLower(filepath.Ext(in.Name))
	b := in.Data
	var kind string
	switch {
	case bytes.HasPrefix(b, []byte("%PDF-")):
		kind = kindPDF
	case bytes.HasPrefix(b, []byte("II*\x00")), bytes.HasPrefix(b, []byte("MM\x00*")):
		kind = kindTIFF
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		kind = kindPNG
	case bytes.HasPrefix(b, []byte("\xff\xd8\xff")):
		kind = kindJPEG
	case bytes.HasPrefix(b, []byte("PK\x03\x04")) && ext == ".docx",
		bytes.HasPrefix(b, []byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1")) && ext == ".doc":
		kind = kindWord
	}
	want := map[string][]string{
		kindPDF:  {".pdf"},
		kindTIFF: {".tif", ".tiff"},
		kindPNG:  {".png"},
		kindJPEG: {".jpg", ".jpeg"},
		kindWord: {".docx", ".doc"},
	}
	if kind == kindOther {
		return "", userErr(415, "%s isn't a file type that can be faxed. Send a PDF, TIFF, PNG, JPEG or Word document.", in.Name)
	}
	for _, e := range want[kind] {
		if e == ext {
			return kind, nil
		}
	}
	return "", userErr(415, "%s doesn't match its file type; check the file and its name", in.Name)
}

// toPDF turns one input into a PDF.
func (r *Renderer) toPDF(ctx context.Context, in Input, opt Options) ([]byte, error) {
	kind, err := sniff(in)
	if err != nil {
		return nil, err
	}
	switch kind {
	case kindPDF:
		return in.Data, nil
	case kindTIFF:
		pages, err := faxdoc.ReadTIFF(in.Data)
		if err != nil {
			return nil, userErr(415, "%s isn't a black-and-white TIFF; save it as a PDF or PNG instead", in.Name)
		}
		return faxdoc.WritePDF(pages), nil
	case kindPNG, kindJPEG:
		page, err := imagePage(in, opt)
		if err != nil {
			return nil, err
		}
		return faxdoc.WritePDF([]faxdoc.Page{page}), nil
	case kindWord:
		return r.office(ctx, in)
	}
	return nil, userErr(415, "%s can't be faxed", in.Name)
}
