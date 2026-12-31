package peer

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
)

const (
	workers = 4
	partial = ".callsign-copy" // ends the name of a file being copied
	// many is how many files may go at once when the other server suddenly
	// has none at all: more looks like a folder that isn't mounted.
	many = 20
)

// Root is a folder both servers have.
type Root struct {
	Name string
	Path string
	Skip func(rel string) bool
	// Under, when it isn't nil, are the only folders and files in it that count.
	Under []string
}

// entry is one file in a listing. The last line is only End.
type entry struct {
	Path    string `json:"p,omitempty"`
	Size    int64  `json:"s,omitempty"`
	Changed int64  `json:"m,omitempty"` // nanoseconds
	Mode    uint32 `json:"x,omitempty"`
	End     bool   `json:"end,omitempty"`
	// Missing on the last line: the folder isn't there. On a file: the server
	// that asks had it, and it was deleted there.
	Missing bool   `json:"missing,omitempty"`
	Disk    string `json:"disk,omitempty"` // on the last line, of a tenant's folder
}

func (l *Link) root(name string) *Root {
	for i := range l.roots {
		if l.roots[i].Name == name {
			return &l.roots[i]
		}
	}
	return nil
}

// marked adds the disk's mark to the last line, for a tenant's folder.
func (r *Root) marked(last *entry) *Root {
	if r.Under != nil {
		last.Disk = r.Disk()
	}
	return r
}

// walk calls each for every file in the folder.
func (r *Root) walk(each func(entry) error) error {
	from := r.Under
	if from == nil {
		from = []string{"."}
	}
	for _, start := range from {
		if err := r.walkIn(start, each); err != nil {
			return err
		}
	}
	return nil
}

func (r *Root) walkIn(start string, each func(entry) error) error {
	return fs.WalkDir(os.DirFS(r.Path), start, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p != "." && errors.Is(err, fs.ErrNotExist) {
				return nil // gone meanwhile
			}
			return err
		}
		if !d.Type().IsRegular() || strings.HasSuffix(p, partial) || path.Base(p) == DiskMark || r.Skip != nil && r.Skip(p) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		return each(entryOf(p, info))
	})
}

func entryOf(p string, info fs.FileInfo) entry {
	return entry{Path: p, Size: info.Size(), Changed: info.ModTime().UnixNano(), Mode: uint32(info.Mode().Perm())}
}

func (l *Link) list(w http.ResponseWriter, r *http.Request) {
	sendList(w, r, l.root(r.URL.Query().Get("root")))
}

func sendList(w http.ResponseWriter, r *http.Request, root *Root) {
	if root == nil {
		http.NotFound(w, r)
		return
	}
	out := bufio.NewWriter(w)
	enc := json.NewEncoder(out)
	last := entry{End: true}
	if _, err := os.Stat(root.Path); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			http.Error(w, "the folder can't be read", http.StatusInternalServerError)
			return
		}
		last.Missing = true
	} else if err := root.marked(&last).walk(func(e entry) error { return enc.Encode(e) }); err != nil {
		log.Warnf("Listing %s for another server: %v", root.Name, err)
		return // without End, so it isn't taken for the whole list
	}
	_ = enc.Encode(last)
	out.Flush()
}

func (l *Link) send(w http.ResponseWriter, r *http.Request) {
	sendFile(w, r, l.root(r.URL.Query().Get("root")))
}

func sendFile(w http.ResponseWriter, r *http.Request, root *Root) {
	if root == nil {
		http.NotFound(w, r)
		return
	}
	dir, err := os.OpenRoot(root.Path) // nothing outside it can be read
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer dir.Close()
	f, err := dir.Open(r.URL.Query().Get("path"))
	if errors.Is(err, fs.ErrPermission) { // there, so not to be taken for deleted
		http.Error(w, "a file can't be read", http.StatusInternalServerError)
		return
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	// As long as it is now: it may still be recording.
	w.Header().Set("Content-Length", fmt.Sprint(info.Size()))
	_, _ = io.CopyN(w, f, info.Size())
}

// Copy brings this server's folders in line with the other's: new and changed
// files are copied, and ones deleted there are deleted here.
func (l *Link) Copy(ctx context.Context) (copied int, err error) {
	var problems []error
	for i := range l.roots {
		n, err := l.copyRoot(ctx, &l.roots[i])
		copied += n
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", l.roots[i].Name, err))
		}
		if ctx.Err() != nil {
			return copied, ctx.Err()
		}
	}
	return copied, errors.Join(problems...)
}

func (l *Link) copyRoot(ctx context.Context, root *Root) (int, error) {
	theirs, end, err := l.listing(ctx, "/files", url.Values{"root": {root.Name}})
	if err != nil || end.Missing { // nothing to copy, and nothing says it was deleted
		return 0, err
	}
	if err := os.MkdirAll(root.Path, 0o755); err != nil {
		return 0, err
	}
	dir, err := os.OpenRoot(root.Path)
	if err != nil {
		return 0, err
	}
	defer dir.Close()

	var gone []string
	err = root.walk(func(e entry) error {
		if t, ok := theirs[e.Path]; !ok {
			gone = append(gone, e.Path)
		} else if t.Size == e.Size && t.Changed == e.Changed {
			delete(theirs, e.Path) // the same
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	kept := len(theirs) == 0 && len(gone) > many && l.empty(gone, root)
	if !kept {
		for _, p := range gone {
			if err := dir.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return 0, err
			}
		}
	}

	copied, err := l.fetchAll(ctx, "/file", url.Values{}, root, dir, theirs)
	if err == nil && kept {
		err = fmt.Errorf("the working server has no files here any more, so this server's %d were kept", len(gone))
	}
	return copied, err
}

// listing is the other server's files in a folder, and the list's last line.
func (l *Link) listing(ctx context.Context, path string, q url.Values) (all map[string]entry, end entry, err error) {
	resp, err := l.get(ctx, path, q)
	if err != nil {
		return nil, end, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusServiceUnavailable {
		return nil, end, errors.New("the other server is starting")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, end, fmt.Errorf("it answered %s", resp.Status)
	}
	return readList(resp.Body)
}

func readList(from io.Reader) (all map[string]entry, end entry, err error) {
	all = map[string]entry{}
	for dec := json.NewDecoder(from); ; {
		var e entry
		if err := dec.Decode(&e); err != nil {
			return nil, end, fmt.Errorf("the list was cut short: %w", err)
		}
		if e.End {
			return all, e, nil
		}
		all[e.Path] = e
	}
}

// fetchAll copies files, a few at a time. One that is gone by then is left out.
func (l *Link) fetchAll(ctx context.Context, at string, q url.Values, root *Root, dir *os.Root, files map[string]entry) (copied int, first error) {
	todo := make(chan entry)
	var wg sync.WaitGroup
	var mu sync.Mutex
	for range workers {
		wg.Go(func() {
			for e := range todo {
				err := l.fetchFrom(ctx, at, q, root, dir, e)
				mu.Lock()
				if err == nil {
					copied++
				} else if first == nil && !errors.Is(err, fs.ErrNotExist) {
					first = err
				}
				mu.Unlock()
			}
		})
	}
	for _, e := range files {
		if ctx.Err() != nil {
			break
		}
		todo <- e
	}
	close(todo)
	wg.Wait()
	if first == nil {
		first = ctx.Err()
	}
	return copied, first
}

// empty is whether gone is all this server has.
func (l *Link) empty(gone []string, root *Root) bool {
	n := 0
	_ = root.walk(func(entry) error { n++; return nil })
	return n == len(gone)
}

// fetch copies one file. It appears under its name once it is complete.
func (l *Link) fetch(ctx context.Context, root *Root, dir *os.Root, e entry) error {
	return l.fetchFrom(ctx, "/file", url.Values{}, root, dir, e)
}

func (l *Link) fetchFrom(ctx context.Context, at string, more url.Values, root *Root, dir *os.Root, e entry) error {
	q := url.Values{"root": {root.Name}, "path": {e.Path}}
	for k, v := range more {
		q[k] = v
	}
	resp, err := l.get(ctx, at, q)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return fs.ErrNotExist // deleted since the list was made
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("it answered %s", resp.Status)
	}
	if folder := path.Dir(e.Path); folder != "." {
		if err := dir.MkdirAll(folder, 0o755); err != nil {
			return err
		}
	}
	tmp := e.Path + partial
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, fs.FileMode(e.Mode).Perm()|0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, resp.Body) // fails when it's cut short
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		at := time.Unix(0, e.Changed)
		err = dir.Chtimes(tmp, at, at)
	}
	if err == nil {
		own(dir, root.Path, e.Path, tmp)
		err = dir.Rename(tmp, e.Path)
	}
	if err != nil {
		_ = dir.Remove(tmp)
	}
	return err
}
