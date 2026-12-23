// Package outbox queues faxes to send: one job per recipient, each with
// its own copy of the document. The ESL fax module's worker dials them.
package outbox

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"callsign/models"
	"callsign/services/esl"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// MaxRecipients is how many numbers one fax can go to at once.
const MaxRecipients = 20

var numberRE = regexp.MustCompile(`^\+?[0-9]{3,20}$`)

// Doc is a rendered fax: the TIFF that is sent and its PDF.
type Doc struct {
	TIFF, PDF string
	Pages     int
	Subject   string
}

// Source is where a fax came from and who hears how it went.
type Source struct {
	Type        string // portal, api, forward, email
	SentBy      *uint  // the user who sent it
	SenderEmail string // or, for email-to-fax, the sender's address
	ID          string // a label for the source, such as the API key
}

// ParseRecipients splits raw (lists or text separated by commas,
// semicolons or new lines) into distinct fax numbers, ignoring the
// punctuation people type in numbers.
func ParseRecipients(raw []string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, r := range raw {
		for _, part := range strings.FieldsFunc(r, func(c rune) bool { return c == ',' || c == ';' || c == '\n' }) {
			n := strings.Map(func(c rune) rune {
				if c == '+' || (c >= '0' && c <= '9') {
					return c
				}
				if strings.ContainsRune(" -().\t", c) {
					return -1
				}
				return 'x'
			}, part)
			if n == "" {
				continue
			}
			if !numberRE.MatchString(n) {
				return nil, fmt.Errorf("%q isn't a fax number", strings.TrimSpace(part))
			}
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("Add a number to send the fax to")
	}
	if len(out) > MaxRecipients {
		return nil, fmt.Errorf("A fax can go to at most %d numbers at once", MaxRecipients)
	}
	return out, nil
}

// Queue creates one queued job per number, sent from box.
func Queue(db *gorm.DB, box *models.FaxBox, doc Doc, to []string, src Source) ([]models.FaxJob, error) {
	dir := filepath.Join(esl.FaxRoot, fmt.Sprint(box.TenantID), box.UUID.String(), "outbox")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	now := time.Now()
	var jobs []models.FaxJob
	err := db.Transaction(func(tx *gorm.DB) error {
		for _, n := range to {
			id := uuid.New()
			job := models.FaxJob{
				UUID: id, TenantID: box.TenantID, FaxBoxID: &box.ID, Direction: "outbound",
				CallerNumber: box.DID, CalleeNumber: n, CallerIDName: box.CallerIDName, Header: box.Header,
				Status: models.FaxStatusQueued, Phase: "QUEUED", Pages: doc.Pages, MaxRetries: 3,
				StartedAt: &now, SourceType: src.Type, SourceID: src.ID, Subject: doc.Subject,
				SentBy: src.SentBy, SenderEmail: src.SenderEmail,
				FileName: filepath.Join(dir, id.String()+".tif"),
			}
			if err := copyFile(doc.TIFF, job.FileName); err != nil {
				return err
			}
			if doc.PDF != "" {
				job.PDFFileName = filepath.Join(dir, id.String()+".pdf")
				if err := copyFile(doc.PDF, job.PDFFileName); err != nil {
					return err
				}
			}
			if st, err := os.Stat(job.FileName); err == nil {
				job.FileSize = st.Size()
			}
			if err := tx.Create(&job).Error; err != nil {
				return err
			}
			jobs = append(jobs, job)
		}
		return nil
	})
	if err != nil {
		for _, j := range jobs {
			os.Remove(j.FileName)
			os.Remove(j.PDFFileName)
		}
		return nil, err
	}
	return jobs, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
