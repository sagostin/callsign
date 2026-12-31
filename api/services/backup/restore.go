package backup

import (
	"archive/tar"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"callsign/config"
	"callsign/services/encryption"

	"filippo.io/age"

	"github.com/klauspost/compress/zstd"
)

// Restorer checks an archive and puts it back: the database, then the
// files. It runs as a command on the server (callsign-api restore), with
// the API stopped, not from the API.
type Restorer struct {
	Roots []Root // where each folder in the archive goes, by name
	Tmp   string // where the database dump is unpacked for the checks
	// FilesOnly leaves the database as it is: for a server that shares one
	// with others and has lost its files.
	FilesOnly bool

	// The database steps; by default pg_restore with the API's settings.
	ListDump    func(ctx context.Context, dump string) error                                // the dump reads
	ScanSecrets func(ctx context.Context, dump string, seen func(sealed string) bool) error // sealed values in the dump's data
	LoadDump    func(ctx context.Context, dump string) error                                // replaces the database
	OtherUsers  func(ctx context.Context) (int, error)                                      // other connections to the database

	Cipher *encryption.Manager // the server's key; nil without one

	Identities []age.Identity // age private keys, for an encrypted off-site copy
}

// NewRestorer is the restorer with the API's settings.
func NewRestorer(cfg *config.Config) *Restorer {
	r := &Restorer{Roots: DefaultRoots(), Tmp: os.TempDir()}
	pgEnv := append(os.Environ(), "PGPASSWORD="+cfg.DBPassword, "PGSSLMODE="+cfg.DBSSLMode)
	conn := []string{"-h", cfg.DatabaseHost(), "-p", cfg.DBPort, "-U", cfg.DBUser}
	run := func(ctx context.Context, name string, stdout io.Writer, args ...string) error {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Env = pgEnv
		cmd.Stdout = stdout
		var stderr strings.Builder
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			if errors.Is(err, exec.ErrNotFound) {
				return fmt.Errorf("%s isn't installed here", name)
			}
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = err.Error()
			}
			return fmt.Errorf("%s: %s", name, lastLines(msg, 5))
		}
		return nil
	}
	r.ListDump = func(ctx context.Context, dump string) error {
		return run(ctx, "pg_restore", io.Discard, "--list", dump)
	}
	r.ScanSecrets = func(ctx context.Context, dump string, seen func(string) bool) error {
		pr, pw := io.Pipe()
		done := make(chan error, 1)
		go func() { done <- scanSealed(pr, seen) }()
		err := run(ctx, "pg_restore", pw, "--data-only", "-f", "-", dump)
		pw.CloseWithError(err)
		if serr := <-done; err == nil && serr != nil && !errors.Is(serr, errStopScan) {
			err = serr
		}
		if errors.Is(err, errStopScan) || (err != nil && strings.Contains(err.Error(), "broken pipe")) {
			return nil // stopped early: enough was seen
		}
		return err
	}
	// pg_restore writes the SQL, psql runs it in one transaction, stopping
	// at the first error. Between them go the settings a newer pg_dump
	// writes that an older server doesn't have (17's transaction_timeout
	// on a 15 or 16 server), which would otherwise stop the restore.
	r.LoadDump = func(ctx context.Context, dump string) error {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		gen := exec.CommandContext(ctx, "pg_restore", "--clean", "--if-exists", "--no-owner", "--no-privileges", "-f", "-", dump)
		gen.Env = pgEnv
		var genErr strings.Builder
		gen.Stderr = &genErr
		sql, err := gen.StdoutPipe()
		if err != nil {
			return err
		}
		apply := exec.CommandContext(ctx, "psql", append([]string{"-X", "-q", "-v", "ON_ERROR_STOP=1", "--single-transaction", "-d", cfg.DBName}, conn...)...)
		apply.Env = pgEnv
		var applyErr strings.Builder
		apply.Stdout, apply.Stderr = io.Discard, &applyErr
		in, err := apply.StdinPipe()
		if err != nil {
			return err
		}
		if err := gen.Start(); err != nil {
			return fmt.Errorf("pg_restore: %w", err)
		}
		if err := apply.Start(); err != nil {
			cancel()
			gen.Wait()
			return fmt.Errorf("psql: %w", err)
		}
		ferr := filterSQL(sql, in)
		in.Close()
		gerr, aerr := gen.Wait(), apply.Wait()
		switch {
		case aerr != nil:
			return fmt.Errorf("psql: %s", lastLines(orErr(applyErr.String(), aerr), 5))
		case gerr != nil:
			return fmt.Errorf("pg_restore: %s", lastLines(orErr(genErr.String(), gerr), 5))
		case ferr != nil:
			return ferr
		}
		return nil
	}
	r.OtherUsers = func(ctx context.Context) (int, error) {
		var out strings.Builder
		args := append([]string{"-At", "-d", cfg.DBName, "-c", "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND pid <> pg_backend_pid()"}, conn...)
		if err := run(ctx, "psql", &out, args...); err != nil {
			return 0, err
		}
		var n int
		fmt.Sscan(strings.TrimSpace(out.String()), &n)
		return n, nil
	}
	if cfg.EncryptionKey != "" && cfg.EncryptionSalt != "" {
		r.Cipher = encryption.NewManager(cfg.EncryptionKey, cfg.EncryptionSalt)
	}
	return r
}

func orErr(msg string, err error) string {
	if msg = strings.TrimSpace(msg); msg != "" {
		return msg
	}
	return err.Error()
}

// skipSQL are settings lines a newer pg_dump writes that older servers
// reject.
var skipSQL = regexp.MustCompile(`^SET (transaction_timeout) = `)

// filterSQL copies a pg_restore script, leaving out skipSQL lines.
// Table data (between COPY … FROM stdin; and \.) is copied untouched.
func filterSQL(r io.Reader, w io.Writer) error {
	br := bufio.NewReaderSize(r, 1<<20)
	bw := bufio.NewWriterSize(w, 1<<20)
	inData := false
	for {
		line, err := br.ReadString('\n')
		skip := false
		switch {
		case inData:
			if line == "\\.\n" || line == "\\." {
				inData = false
			}
		case strings.HasPrefix(line, "COPY ") && strings.HasSuffix(strings.TrimRight(line, "\n"), "FROM stdin;"):
			inData = true
		default:
			skip = skipSQL.MatchString(line)
		}
		if line != "" && !skip {
			if _, werr := bw.WriteString(line); werr != nil {
				io.Copy(io.Discard, br)
				return nil // psql stopped; its error says why
			}
		}
		if err == io.EOF {
			return bw.Flush()
		}
		if err != nil {
			return err
		}
	}
}

func lastLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " / ")
}

var sealedRe = regexp.MustCompile(`enc:([A-Za-z0-9+/]{40,}={0,2})`)

var errStopScan = errors.New("stop")

// scanSealed reports each sealed value (enc:…) in a data dump until seen
// says stop.
func scanSealed(r io.Reader, seen func(string) bool) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		for _, m := range sealedRe.FindAllStringSubmatch(sc.Text(), -1) {
			if !seen(m[1]) {
				io.Copy(io.Discard, r) // let pg_restore finish writing
				return errStopScan
			}
		}
	}
	return sc.Err()
}

// Report is what a check found.
type Report struct {
	Archive            string         `json:"archive"`
	CreatedAt          time.Time      `json:"created_at"`
	Host               string         `json:"host"`
	IncludesRecordings bool           `json:"includes_recordings"`
	Files              map[string]int `json:"files"` // per folder
	Bytes              int64          `json:"bytes"`
	Key                string         `json:"key"` // what the key check found
	Problems           []string       `json:"problems"`
	Warnings           []string       `json:"warnings"`

	dump string // the unpacked database dump, removed by Close
	man  Manifest
}

// OK says whether the archive can be restored.
func (r *Report) OK() bool { return len(r.Problems) == 0 }

// Close removes the unpacked dump.
func (r *Report) Close() {
	if r.dump != "" {
		os.Remove(r.dump)
	}
}

func (r *Report) problem(f string, a ...interface{}) {
	r.Problems = append(r.Problems, fmt.Sprintf(f, a...))
}
func (r *Report) warn(f string, a ...interface{}) {
	r.Warnings = append(r.Warnings, fmt.Sprintf(f, a...))
}

// safeName says whether an entry's name stays inside the archive's tree.
func safeName(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, `\`) {
		return false
	}
	clean := path.Clean(name)
	return clean == name && clean != ".." && !strings.HasPrefix(clean, "../")
}

// ErrNeedIdentity: the archive is age-encrypted and no private key was
// given.
var ErrNeedIdentity = errors.New("the archive is encrypted (age): pass the private key file with --identity")

// ageHeader starts every age-encrypted file.
const ageHeader = "age-encryption.org/v1\n"

// eachEntry reads an archive's entries in order, decrypting it first if
// it's an age-encrypted off-site copy.
func eachEntry(archive string, ids []age.Identity, fn func(h *tar.Header, r io.Reader) error) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	br := bufio.NewReader(f)
	var src io.Reader = br
	if head, _ := br.Peek(len(ageHeader)); string(head) == ageHeader {
		if len(ids) == 0 {
			return ErrNeedIdentity
		}
		dr, err := age.Decrypt(br, ids...)
		if err != nil {
			return fmt.Errorf("can't decrypt the archive: %w", err)
		}
		src = dr
	}
	zr, err := zstd.NewReader(src)
	if err != nil {
		return fmt.Errorf("not a CallSign backup (zstd): %w", err)
	}
	defer zr.Close()
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("the archive is damaged or cut short: %w", err)
		}
		if err := fn(h, tr); err != nil {
			return err
		}
	}
}

// Check reads the whole archive: every file against the manifest, the
// database dump, and whether this server's key opens its secrets. Nothing
// is changed. Close the report when done.
func (rs *Restorer) Check(ctx context.Context, archive string) (*Report, error) {
	rep := &Report{Archive: archive, Files: map[string]int{}}
	type seen struct {
		size int64
		sum  string
	}
	got := map[string]seen{}
	var manifest []byte

	dump, err := os.CreateTemp(rs.Tmp, "callsign-restore-*.dump")
	if err != nil {
		return nil, err
	}
	dump.Chmod(0o600)
	rep.dump = dump.Name()

	err = eachEntry(archive, rs.Identities, func(h *tar.Header, r io.Reader) error {
		if h.Typeflag != tar.TypeReg {
			rep.problem("%s isn't a plain file", h.Name)
			return nil
		}
		if !safeName(h.Name) {
			rep.problem("%s points outside the archive", h.Name)
			return nil
		}
		if h.Name == "manifest.json" {
			b, err := io.ReadAll(io.LimitReader(r, 512<<20))
			manifest = b
			return err
		}
		var w io.Writer = io.Discard
		if h.Name == "db/callsign.dump" {
			w = dump
		}
		hs := sha256.New()
		n, err := io.Copy(io.MultiWriter(w, hs), r)
		if err != nil {
			return fmt.Errorf("the archive is damaged or cut short: %w", err)
		}
		got[h.Name] = seen{n, hex.EncodeToString(hs.Sum(nil))}
		return nil
	})
	if cerr := dump.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		rep.Close()
		return nil, err
	}

	if manifest == nil {
		rep.problem("no manifest.json: the archive is cut short or isn't a CallSign backup")
		return rep, nil
	}
	if err := json.Unmarshal(manifest, &rep.man); err != nil {
		rep.problem("manifest.json can't be read: %v", err)
		return rep, nil
	}
	m := rep.man
	rep.CreatedAt, rep.Host, rep.IncludesRecordings = m.CreatedAt, m.Host, m.IncludesRecordings
	switch {
	case m.Format != FormatVersion:
		rep.problem("archive format %d; this CallSign reads format %d", m.Format, FormatVersion)
	case m.Scope != "system":
		rep.problem("this is a %q backup, not a system backup", m.Scope)
	case m.Database != "db/callsign.dump":
		rep.problem("the manifest names no database dump")
	}
	listed := map[string]bool{}
	for _, f := range m.Files {
		listed[f.Path] = true
		g, ok := got[f.Path]
		switch {
		case !ok:
			rep.problem("%s is missing", f.Path)
		case g.size != f.Size || g.sum != f.SHA256:
			rep.problem("%s doesn't match its checksum", f.Path)
		default:
			rep.Bytes += f.Size
			if parts := strings.SplitN(f.Path, "/", 3); parts[0] == "files" && len(parts) == 3 {
				rep.Files[parts[1]]++
			}
		}
	}
	for name := range got {
		if !listed[name] {
			rep.problem("%s isn't in the manifest", name)
		}
	}
	for folder := range rep.Files {
		if rs.root(folder) == "" {
			rep.warn("the %s folder isn't one this CallSign knows; its files won't be restored", folder)
		}
	}
	if !rep.OK() {
		return rep, nil
	}

	if err := rs.ListDump(ctx, rep.dump); err != nil {
		rep.problem("the database dump doesn't read: %v", err)
		return rep, nil
	}
	rs.checkKey(ctx, rep)
	return rep, nil
}

// checkKey tries this server's key on the dump's sealed values (texting
// message text, connector keys, fax mailbox passwords).
func (rs *Restorer) checkKey(ctx context.Context, rep *Report) {
	tried, opened := 0, 0
	err := rs.ScanSecrets(ctx, rep.dump, func(sealed string) bool {
		tried++
		if rs.Cipher != nil {
			if _, err := rs.Cipher.Decrypt(sealed); err == nil {
				opened++
				return false // one is enough
			}
		}
		return tried < 20
	})
	switch {
	case err != nil:
		rep.warn("the key couldn't be checked: %v", err)
		rep.Key = "not checked"
	case tried == 0:
		rep.Key = "nothing encrypted to check"
	case opened > 0:
		rep.Key = "this server's ENCRYPTION_KEY and ENCRYPTION_SALT open the backup's secrets"
	case rs.Cipher == nil:
		rep.problem("the backup has encrypted secrets, and this server has no ENCRYPTION_KEY and ENCRYPTION_SALT: set the ones the backed-up server used")
		rep.Key = "no key"
	default:
		rep.problem("this server's ENCRYPTION_KEY and ENCRYPTION_SALT don't open the backup's secrets: set the ones the backed-up server used")
		rep.Key = "wrong key"
	}
}

func (rs *Restorer) root(name string) string {
	for _, r := range rs.Roots {
		if r.Name == name {
			return r.Path
		}
	}
	return ""
}

// ErrInUse: something else is connected to the database.
var ErrInUse = errors.New("the database is in use")

// Restore replaces the database with the checked archive's, then writes
// its files over the folders they came from. Files already there that
// the backup doesn't have are left. progress hears each step.
func (rs *Restorer) Restore(ctx context.Context, rep *Report, force bool, progress func(string)) (written int, err error) {
	if !rep.OK() {
		return 0, errors.New("the archive didn't pass its check")
	}
	if !force && !rs.FilesOnly {
		n, err := rs.OtherUsers(ctx)
		if err != nil {
			return 0, fmt.Errorf("couldn't see who's using the database: %w", err)
		}
		if n > 0 {
			return 0, fmt.Errorf("%w (%d other connections): stop the API first, or pass --force", ErrInUse, n)
		}
	}
	stopped := "writing files stopped: %w"
	if rs.FilesOnly {
		progress("Writing files…")
	} else {
		progress("Restoring the database (one transaction: on an error nothing changes)…")
		if err := rs.LoadDump(ctx, rep.dump); err != nil {
			return 0, fmt.Errorf("the database wasn't restored: %w", err)
		}
		progress("Database restored. Writing files…")
		stopped = "the database is restored, but " + stopped
	}
	sums := map[string]FileEntry{}
	for _, f := range rep.man.Files {
		sums[f.Path] = f
	}
	err = eachEntry(rep.Archive, rs.Identities, func(h *tar.Header, r io.Reader) error {
		parts := strings.SplitN(h.Name, "/", 3)
		if len(parts) != 3 || parts[0] != "files" || !safeName(h.Name) {
			return nil
		}
		root := rs.root(parts[1])
		if root == "" {
			return nil
		}
		dst := filepath.Join(root, filepath.FromSlash(parts[2]))
		if !strings.HasPrefix(dst, filepath.Clean(root)+string(filepath.Separator)) {
			return nil
		}
		if err := writeFile(dst, r, sums[h.Name], h.ModTime); err != nil {
			return fmt.Errorf("%s: %w", dst, err)
		}
		written++
		return nil
	})
	if err != nil {
		return written, fmt.Errorf(stopped, err)
	}
	return written, nil
}

// writeFile writes one file beside its place and renames it in, checking
// it against the manifest on the way.
func writeFile(dst string, r io.Reader, want FileEntry, mod time.Time) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".restoring"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && hex.EncodeToString(h.Sum(nil)) != want.SHA256 {
		err = errors.New("changed since it was checked")
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	os.Chtimes(tmp, mod, mod)
	return os.Rename(tmp, dst)
}
