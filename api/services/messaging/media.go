package messaging

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"callsign/models"
	"callsign/utils/egress"

	log "github.com/sirupsen/logrus"
)

// Carriers fetch an MMS's pictures from a URL. A media link names one
// stored attachment until it expires, signed so it can't be guessed or
// altered; it needs no sign-in (docs/SHARED_INBOX_DESIGN.md §2.4).

// MediaLinkTTL is how long a media link works. Each send attempt makes a
// new one, so it only has to outlast the carrier's fetch.
var MediaLinkTTL = time.Hour

// Limits on what can be attached to a text.
const (
	MaxAttachments     = 10       // carriers take up to 10
	MaxAttachmentBytes = 10 << 20 // before resizing
	maxInboundMedia    = 10 << 20
)

// ErrNoPublicURL: media links need PUBLIC_URL, the address carriers reach.
var ErrNoPublicURL = errors.New("set PUBLIC_URL so carriers can fetch pictures")

func mediaKey(secret string) []byte {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte("callsign media links v1"))
	return m.Sum(nil)
}

func mediaSig(secret, payload string) string {
	m := hmac.New(sha256.New, mediaKey(secret))
	m.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:18])
}

// MediaToken signs a link to an attachment that works until expires.
func MediaToken(secret string, attachmentID uint, expires time.Time) string {
	payload := fmt.Sprintf("%d.%d", attachmentID, expires.Unix())
	return payload + "." + mediaSig(secret, payload)
}

// ParseMediaToken returns the attachment a link names, if its signature
// holds and it hasn't expired.
func ParseMediaToken(secret, token string, now time.Time) (uint, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || secret == "" {
		return 0, false
	}
	payload := parts[0] + "." + parts[1]
	if !hmac.Equal([]byte(parts[2]), []byte(mediaSig(secret, payload))) {
		return 0, false
	}
	id, err1 := strconv.ParseUint(parts[0], 10, 64)
	exp, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err1 != nil || err2 != nil || id == 0 || now.Unix() > exp {
		return 0, false
	}
	return uint(id), true
}

// MediaLink is the public URL a carrier fetches an attachment from.
func (m *Manager) MediaLink(attachmentID uint) (string, error) {
	if m.Config == nil || m.Config.PublicURL == "" {
		return "", ErrNoPublicURL
	}
	if m.Config.JWTSecret == "" {
		return "", errors.New("no signing secret is set")
	}
	return m.Config.PublicURL + "/api/media/m/" + MediaToken(m.Config.JWTSecret, attachmentID, time.Now().Add(MediaLinkTTL)), nil
}

// MediaAllowed reports whether a file type can go in a text.
func MediaAllowed(contentType string) bool {
	ct := strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	switch {
	case strings.HasPrefix(ct, "image/"), strings.HasPrefix(ct, "video/"), strings.HasPrefix(ct, "audio/"):
		return ct != "image/svg+xml" // scripts in an SVG would run where it's opened
	}
	switch ct {
	case "text/vcard", "text/x-vcard", "application/pdf":
		return true
	}
	return false
}

// PrepareMedia checks attachments and resizes them to the carriers'
// size limit. What can't be made small enough is refused.
func (m *Manager) PrepareMedia(items []MediaItem) ([]MediaItem, error) {
	if len(items) > MaxAttachments {
		return nil, fmt.Errorf("attach up to %d files", MaxAttachments)
	}
	limit := 600 << 10
	if m.Config != nil && m.Config.MaxMMSSizeKB > 0 {
		limit = m.Config.MaxMMSSizeKB << 10
	}
	out := make([]MediaItem, 0, len(items))
	for _, it := range items {
		it.ContentType = strings.ToLower(strings.TrimSpace(strings.SplitN(it.ContentType, ";", 2)[0]))
		if !MediaAllowed(it.ContentType) {
			return nil, fmt.Errorf("%s can't be sent in a text: send a picture, video, audio, contact card or PDF", displayName(it))
		}
		if len(it.Data) > MaxAttachmentBytes {
			return nil, fmt.Errorf("%s is over %d MB", displayName(it), MaxAttachmentBytes>>20)
		}
		if m.Transcoder != nil && m.Transcoder.NeedsTranscoding(it.Data, it.ContentType) {
			if res, err := m.Transcoder.Transcode(it.Data, it.ContentType); err == nil {
				it.Data, it.ContentType = res.Data, res.ContentType
				if res.ContentType == "image/jpeg" && !strings.HasSuffix(strings.ToLower(it.FileName), ".jpg") {
					it.FileName = strings.TrimSuffix(it.FileName, extOf(it.FileName)) + ".jpg"
				}
			} else {
				log.WithError(err).Debug("media resize failed")
			}
		}
		if len(it.Data) > limit {
			return nil, fmt.Errorf("%s is too large to text, even resized (carriers take about %d KB)", displayName(it), limit>>10)
		}
		out = append(out, it)
	}
	return out, nil
}

func displayName(it MediaItem) string {
	if it.FileName != "" {
		return it.FileName
	}
	return "The file"
}

func extOf(name string) string {
	if i := strings.LastIndex(name, "."); i > 0 {
		return name[i:]
	}
	return ""
}

// storeMediaAttachments keeps an inbound text's media: each is recorded
// with the carrier's URL at once, then fetched and stored here, since
// carriers' links don't last.
func (m *Manager) storeMediaAttachments(tenantID, messageID uint, mediaURLs []string) {
	var ids []uint
	for _, url := range mediaURLs {
		att := models.ChatAttachment{MessageID: messageID, TenantID: tenantID, FileName: "media", ContentType: "application/octet-stream", ExternalURL: url}
		if err := m.DB.Create(&att).Error; err != nil {
			log.WithError(err).Error("Failed to store media attachment")
			continue
		}
		ids = append(ids, att.ID)
	}
	if len(ids) == 0 {
		return
	}
	if m.FetchMediaNow {
		m.fetchInboundMedia(ids)
	} else {
		go m.fetchInboundMedia(ids)
	}
}

// fetchInboundMedia downloads inbound media the carrier links to and
// keeps a copy. A file that can't be fetched keeps its link.
func (m *Manager) fetchInboundMedia(ids []uint) {
	for _, id := range ids {
		var att models.ChatAttachment
		if m.DB.First(&att, id).Error != nil || att.ExternalURL == "" {
			continue
		}
		data, ct, err := fetchInboundFile(att.ExternalURL)
		if err != nil {
			log.WithError(err).WithField("attachment_id", id).Warn("Could not fetch inbound media; keeping the carrier's link")
			continue
		}
		name := mediaName(0, att.ExternalURL, ct)
		if len(name) > 100 {
			name = "media" + commonExt[ct]
		}
		m.DB.Model(&att).Updates(map[string]interface{}{"data_base64": base64.StdEncoding.EncodeToString(data), "content_type": ct,
			"file_size": len(data), "file_name": name, "data_hash": hashOf(data)})
	}
}

// fetchInboundFile gets a file through the egress guard, so a carrier's
// link can't reach the PBX's own network.
func fetchInboundFile(url string) ([]byte, string, error) {
	if err := egress.CheckURL(url); err != nil {
		return nil, "", err
	}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := egress.Do(req, 30*time.Second)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("carrier answered %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxInboundMedia+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > maxInboundMedia {
		return nil, "", errors.New("media too large")
	}
	ct := strings.ToLower(strings.TrimSpace(strings.SplitN(resp.Header.Get("Content-Type"), ";", 2)[0]))
	if ct == "" || ct == "application/octet-stream" {
		ct = http.DetectContentType(data)
		ct = strings.TrimSpace(strings.SplitN(ct, ";", 2)[0])
	}
	return data, ct, nil
}

func hashOf(data []byte) string {
	h := sha256.Sum256(data)
	return base64.RawURLEncoding.EncodeToString(h[:])
}
