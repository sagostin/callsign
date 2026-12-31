package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"callsign/models"

	"filippo.io/age"
	log "github.com/sirupsen/logrus"
)

// Recipients reads age public keys, one per line (# comments and blank
// lines skipped). None is fine: copies then go up unencrypted.
func Recipients(text string) ([]age.Recipient, error) {
	var out []age.Recipient
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "AGE-SECRET-KEY-") {
			return nil, errors.New("that's an age private key: paste its public key (age1…) here, and keep the private key off the server")
		}
		r, err := age.ParseX25519Recipient(line)
		if err != nil {
			return nil, fmt.Errorf("line %d isn't an age public key (age1…)", i+1)
		}
		out = append(out, r)
	}
	return out, nil
}

// S3From is the client for the saved settings, with the secret opened.
func S3From(set models.BackupSettings) *S3 {
	return &S3{Endpoint: set.S3Endpoint, Region: set.S3Region, Bucket: set.S3Bucket, PathStyle: set.S3PathStyle,
		AccessKey: set.S3AccessKey, SecretKey: models.OpenSecret(set.S3SecretKey)}
}

// CheckOffsite says what's missing from off-site settings, if anything.
func CheckOffsite(set models.BackupSettings) error {
	switch {
	case strings.TrimSpace(set.S3Endpoint) == "":
		return errors.New("enter the storage's endpoint URL")
	case !strings.HasPrefix(set.S3Endpoint, "https://") && !strings.HasPrefix(set.S3Endpoint, "http://"):
		return errors.New("the endpoint must start with https:// (or http:// on a private network)")
	case strings.TrimSpace(set.S3Bucket) == "":
		return errors.New("enter the bucket")
	case set.S3AccessKey == "" || set.S3SecretKey == "":
		return errors.New("enter the access key and secret key")
	}
	if strings.Contains(set.S3Prefix, "..") {
		return errors.New("the folder can't contain ..")
	}
	_, err := Recipients(set.AgeRecipient)
	return err
}

// objectPrefix is the folder copies go in ("" or "folder/").
var notPlain = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func objectPrefix(set models.BackupSettings) string {
	p := strings.Trim(set.S3Prefix, "/ ")
	if name := models.ThisServer(); name != "" {
		// Each server keeps its own number of copies.
		p += "/" + strings.Trim(notPlain.ReplaceAllString(name, "-"), ".")
	}
	if p = strings.Trim(p, "/"); p == "" {
		return ""
	}
	return path.Clean(p) + "/"
}

// TestOffsite writes a small object and removes it, to show the settings
// work.
func TestOffsite(ctx context.Context, set models.BackupSettings) error {
	if err := CheckOffsite(set); err != nil {
		return err
	}
	s := S3From(set)
	key := objectPrefix(set) + ".callsign-test-" + time.Now().UTC().Format("20060102T150405")
	if err := s.Put(ctx, key, []byte("CallSign checks it can write here; this file is removed straight away.\n")); err != nil {
		return fmt.Errorf("couldn't write to the bucket: %w", err)
	}
	if err := s.Delete(ctx, key); err != nil {
		return fmt.Errorf("could write but not delete (old copies can't be pruned): %w", err)
	}
	if _, err := s.List(ctx, objectPrefix(set)); err != nil {
		return fmt.Errorf("could write but not list the bucket (old copies can't be pruned): %w", err)
	}
	return nil
}

// PartSize is the multipart upload's part size.
var PartSize = 16 << 20

// Offsite uploads a finished backup's archive, encrypted when recipients
// are set, then prunes old copies there. The backup's row records how it
// went.
func (s *Service) Offsite(b *models.Backup) error {
	set := Settings(s.DB)
	if !set.OffsiteEnabled {
		return nil
	}
	err := s.upload(b, set)
	if err != nil {
		b.OffsiteStatus, b.OffsiteError = "failed", err.Error()
		log.WithError(err).Error("backup: the off-site copy failed")
	} else {
		b.OffsiteStatus, b.OffsiteError = "uploaded", ""
		done := s.now()
		b.OffsiteAt = &done
	}
	s.DB.Model(b).Select("offsite_status", "offsite_key", "offsite_size", "offsite_at", "offsite_error", "encrypted").Updates(b)
	if err == nil {
		s.PruneOffsite(set)
	}
	return err
}

func (s *Service) upload(b *models.Backup, set models.BackupSettings) error {
	if err := CheckOffsite(set); err != nil {
		return err
	}
	recips, _ := Recipients(set.AgeRecipient)
	p := s.Path(b)
	f, err := os.Open(p)
	if err != nil {
		return fmt.Errorf("the archive isn't here: %w", err)
	}
	defer f.Close()

	key := objectPrefix(set) + b.FileName
	var body io.Reader = f
	if len(recips) > 0 {
		key += ".age"
		pr, pw := io.Pipe()
		go func() {
			w, err := age.Encrypt(pw, recips...)
			if err == nil {
				_, err = io.Copy(w, f)
				if cerr := w.Close(); err == nil {
					err = cerr
				}
			}
			pw.CloseWithError(err)
		}()
		defer pr.Close()
		body = pr
	}
	b.OffsiteStatus, b.OffsiteKey, b.Encrypted = "uploading", key, len(recips) > 0
	s.DB.Model(b).Select("offsite_status", "offsite_key", "encrypted").Updates(b)

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Hour)
	defer cancel()
	n, err := S3From(set).Upload(ctx, key, body, PartSize)
	if err != nil {
		return err
	}
	b.OffsiteSize = n
	return nil
}

// copyName is a CallSign backup's object name: only these are pruned.
var copyName = regexp.MustCompile(`^callsign-\d{8}-\d{6}\.tar\.zst(\.age)?$`)

// PruneOffsite keeps the newest OffsiteKeep copies in the folder; other
// objects there are never touched.
func (s *Service) PruneOffsite(set models.BackupSettings) {
	keep := set.OffsiteKeep
	if keep < 1 {
		keep = models.DefaultBackupSettings().OffsiteKeep
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	st := S3From(set)
	prefix := objectPrefix(set)
	objs, err := st.List(ctx, prefix)
	if err != nil {
		log.WithError(err).Warn("backup: couldn't list off-site copies to prune")
		return
	}
	var ours []string
	for _, o := range objs {
		if name := strings.TrimPrefix(o.Key, prefix); !strings.Contains(name, "/") && copyName.MatchString(name) {
			ours = append(ours, o.Key)
		}
	}
	// The names sort by time: callsign-YYYYMMDD-HHMMSS.
	sort.Sort(sort.Reverse(sort.StringSlice(ours)))
	for i := keep; i < len(ours); i++ {
		if err := st.Delete(ctx, ours[i]); err != nil {
			log.WithError(err).Warn("backup: couldn't remove an old off-site copy")
			continue
		}
		// Gone everywhere: its row goes. Still here: it says so.
		s.DB.Where("offsite_key = ? AND status = ?", ours[i], models.BackupOffsiteOnly).Delete(&models.Backup{})
		s.DB.Model(&models.Backup{}).Where("offsite_key = ?", ours[i]).Update("offsite_status", "pruned")
	}
}
