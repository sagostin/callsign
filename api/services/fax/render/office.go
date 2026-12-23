package render

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
)

// office converts a Word document to PDF with the document converter at
// FAX_OFFICE_CONVERTER_URL: a service that takes the file as the "files"
// form field at /forms/libreoffice/convert and answers with the PDF.
func (r *Renderer) office(ctx context.Context, in Input) ([]byte, error) {
	if r.OfficeURL == "" {
		return nil, userErr(415, "Word documents can't be faxed on this server. Save %s as a PDF and send that.", in.Name)
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("files", filepath.Base(in.Name))
	if err != nil {
		return nil, err
	}
	fw.Write(in.Data)
	mw.Close()

	ctx, cancel := context.WithTimeout(ctx, officeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.OfficeURL+"/forms/libreoffice/convert", &body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := r.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("document converter: %w", err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 4*MaxUploadBytes))
	if err != nil {
		return nil, fmt.Errorf("document converter: %w", err)
	}
	if resp.StatusCode != http.StatusOK || !bytes.HasPrefix(out, []byte("%PDF-")) {
		return nil, userErr(400, "%s couldn't be converted. Save it as a PDF and send that.", in.Name)
	}
	return out, nil
}
