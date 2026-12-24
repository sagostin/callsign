package backup

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// S3 is a small client for S3-compatible storage (AWS, MinIO, Backblaze
// B2, Wasabi, Cloudflare R2…): signed requests (Signature V4) for the few
// calls backups need.
type S3 struct {
	Endpoint  string // https://s3.us-east-1.amazonaws.com, http://minio:9000
	Region    string // us-east-1 when the service doesn't care
	Bucket    string
	AccessKey string
	SecretKey string
	PathStyle bool // bucket in the path, not the host name (most non-AWS services)
	Client    *http.Client
	Now       func() time.Time
}

// S3Object is one object in a listing.
type S3Object struct {
	Key          string
	Size         int64
	LastModified time.Time
}

// S3Error is an error answer from the service.
type S3Error struct {
	Status  int
	Code    string `xml:"Code"`
	Message string `xml:"Message"`
}

func (e *S3Error) Error() string {
	switch {
	case e.Code != "" && e.Message != "":
		return fmt.Sprintf("%s: %s (HTTP %d)", e.Code, e.Message, e.Status)
	case e.Code != "":
		return fmt.Sprintf("%s (HTTP %d)", e.Code, e.Status)
	}
	return fmt.Sprintf("HTTP %d", e.Status)
}

func (s *S3) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *S3) client() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return &http.Client{Timeout: 30 * time.Minute}
}

// s3Escape encodes a path or query part as Signature V4 wants: all but
// the unreserved characters, and / too unless it's a path.
func s3Escape(v string, path bool) string {
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		c := v[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' || (path && c == '/') {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// target is the URL for a key (empty: the bucket).
func (s *S3) target(key string) (*url.URL, string, error) {
	u, err := url.Parse(strings.TrimRight(s.Endpoint, "/"))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, "", errors.New("the endpoint must be an http or https URL")
	}
	path := u.Path + "/" + key
	if s.PathStyle {
		path = u.Path + "/" + s.Bucket + "/" + key
	} else {
		u.Host = s.Bucket + "." + u.Host
	}
	return u, path, nil
}

// do sends one signed request. body is sent whole (its hash is signed).
func (s *S3) do(ctx context.Context, method, key string, query url.Values, body []byte, header http.Header) (*http.Response, error) {
	u, path, err := s.target(key)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(query))
	for k := range query {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var q []string
	for _, k := range keys {
		q = append(q, s3Escape(k, false)+"="+s3Escape(query.Get(k), false))
	}
	canonQuery := strings.Join(q, "&")
	escPath := s3Escape(path, true)
	full := u.Scheme + "://" + u.Host + escPath
	if canonQuery != "" {
		full += "?" + canonQuery
	}
	req, err := http.NewRequestWithContext(ctx, method, full, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.ContentLength = int64(len(body))
	for k, v := range header {
		req.Header[k] = v
	}
	sum := sha256.Sum256(body)
	payload := hex.EncodeToString(sum[:])
	t := s.now().UTC()
	amzDate, day := t.Format("20060102T150405Z"), t.Format("20060102")
	req.Header.Set("x-amz-content-sha256", payload)
	req.Header.Set("x-amz-date", amzDate)
	region := s.Region
	if region == "" {
		region = "us-east-1"
	}
	signed := "host;x-amz-content-sha256;x-amz-date"
	canon := strings.Join([]string{method, escPath, canonQuery,
		"host:" + u.Host + "\nx-amz-content-sha256:" + payload + "\nx-amz-date:" + amzDate + "\n",
		signed, payload}, "\n")
	scope := day + "/" + region + "/s3/aws4_request"
	ch := sha256.Sum256([]byte(canon))
	toSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(ch[:])
	k := hmacSHA256([]byte("AWS4"+s.SecretKey), day)
	k = hmacSHA256(k, region)
	k = hmacSHA256(k, "s3")
	k = hmacSHA256(k, "aws4_request")
	req.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		s.AccessKey, scope, signed, hex.EncodeToString(hmacSHA256(k, toSign))))

	resp, err := s.client().Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		e := &S3Error{Status: resp.StatusCode}
		xml.Unmarshal(raw, e)
		return nil, e
	}
	return resp, nil
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

// readOK reads a 2xx answer's body, which can still hold an error (a
// multipart completion that failed after the 200 was sent).
func readOK(resp *http.Response) ([]byte, error) {
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if bytes.Contains(raw[:min(len(raw), 256)], []byte("<Error>")) {
		e := &S3Error{Status: resp.StatusCode}
		xml.Unmarshal(raw, e)
		return nil, e
	}
	return raw, nil
}

// Put stores a small object in one request.
func (s *S3) Put(ctx context.Context, key string, body []byte) error {
	resp, err := s.do(ctx, http.MethodPut, key, nil, body, nil)
	if err != nil {
		return err
	}
	_, err = readOK(resp)
	return err
}

// Delete removes an object (a missing one is not an error).
func (s *S3) Delete(ctx context.Context, key string) error {
	resp, err := s.do(ctx, http.MethodDelete, key, nil, nil, nil)
	if err != nil {
		var se *S3Error
		if errors.As(err, &se) && se.Status == http.StatusNotFound {
			return nil
		}
		return err
	}
	_, err = readOK(resp)
	return err
}

// List returns the objects whose key starts with prefix.
func (s *S3) List(ctx context.Context, prefix string) ([]S3Object, error) {
	var out []S3Object
	token := ""
	for page := 0; page < 1000; page++ {
		q := url.Values{"list-type": {"2"}, "prefix": {prefix}}
		if token != "" {
			q.Set("continuation-token", token)
		}
		resp, err := s.do(ctx, http.MethodGet, "", q, nil, nil)
		if err != nil {
			return nil, err
		}
		raw, err := readOK(resp)
		if err != nil {
			return nil, err
		}
		var res struct {
			Contents []struct {
				Key          string
				Size         int64
				LastModified time.Time
			}
			IsTruncated           bool
			NextContinuationToken string
		}
		if err := xml.Unmarshal(raw, &res); err != nil {
			return nil, fmt.Errorf("the listing can't be read: %w", err)
		}
		for _, c := range res.Contents {
			out = append(out, S3Object{Key: c.Key, Size: c.Size, LastModified: c.LastModified})
		}
		if !res.IsTruncated || res.NextContinuationToken == "" {
			return out, nil
		}
		token = res.NextContinuationToken
	}
	return out, nil
}

// MinPart is the smallest part S3 accepts (but the last).
const MinPart = 5 << 20

// Upload streams r to key: one request if it fits in a part, else a
// multipart upload, aborted if anything fails. It returns the bytes sent.
func (s *S3) Upload(ctx context.Context, key string, r io.Reader, partSize int) (int64, error) {
	if partSize < MinPart {
		partSize = MinPart
	}
	buf := make([]byte, partSize)
	n, err := io.ReadFull(r, buf)
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return int64(n), s.Put(ctx, key, buf[:n])
	}
	if err != nil {
		return 0, err
	}

	resp, err := s.do(ctx, http.MethodPost, key, url.Values{"uploads": {""}}, nil, nil)
	if err != nil {
		return 0, err
	}
	raw, err := readOK(resp)
	if err != nil {
		return 0, err
	}
	var init struct{ UploadId string }
	if xml.Unmarshal(raw, &init); init.UploadId == "" {
		return 0, errors.New("the service didn't start the upload")
	}
	abort := func() {
		actx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if resp, err := s.do(actx, http.MethodDelete, key, url.Values{"uploadId": {init.UploadId}}, nil, nil); err == nil {
			resp.Body.Close()
		}
	}

	type part struct {
		PartNumber int
		ETag       string
	}
	var parts []part
	var sent int64
	for num := 1; ; num++ {
		if num > 10000 {
			abort()
			return sent, errors.New("too big for 10,000 parts")
		}
		resp, err := s.do(ctx, http.MethodPut, key, url.Values{"partNumber": {strconv.Itoa(num)}, "uploadId": {init.UploadId}}, buf[:n], nil)
		if err != nil {
			abort()
			return sent, fmt.Errorf("part %d: %w", num, err)
		}
		etag := resp.Header.Get("ETag")
		resp.Body.Close()
		parts = append(parts, part{num, etag})
		sent += int64(n)
		n, err = io.ReadFull(r, buf)
		if err == io.EOF {
			break
		}
		if err != nil && err != io.ErrUnexpectedEOF {
			abort()
			return sent, err
		}
	}
	var body bytes.Buffer
	body.WriteString("<CompleteMultipartUpload>")
	for _, p := range parts {
		fmt.Fprintf(&body, "<Part><PartNumber>%d</PartNumber><ETag>%s</ETag></Part>", p.PartNumber, xmlEscape(p.ETag))
	}
	body.WriteString("</CompleteMultipartUpload>")
	resp, err = s.do(ctx, http.MethodPost, key, url.Values{"uploadId": {init.UploadId}}, body.Bytes(), http.Header{"Content-Type": {"application/xml"}})
	if err == nil {
		_, err = readOK(resp)
	}
	if err != nil {
		abort()
		return sent, fmt.Errorf("finishing the upload: %w", err)
	}
	return sent, nil
}

func xmlEscape(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}
