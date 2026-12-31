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
}

// entry is one file in a listing. The last line is only End.
type entry struct {
	Path    string `json:"p,omitempty"`
	Size    int64  `json:"s,omitempty"`
	Changed int64  `json:"m,omitempty"` // nanoseconds
	Mode    uint32 `json:"x,omitempty"`
	End     bool   `json:"end,omitempty"`
	Missing bool   `json:"missing,omitempty"` // the folder isn't there
}

func (l *Link) root(name string) *Root {
	for i := range l.roots {
		if l.roots[i].Name == name {
			return &l.roots[i]
		}
	}
	return nil
}

// walk calls each for every file in the folder.
func (r *Root) walk(each func(entry) error) error {
	return fs.WalkDir(os.DirFS(r.Path), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p != "." && errors.Is(err, fs.ErrNotExist) {
				return nil // gone meanwhile
			}
			return err
		}
		if !d.Type().IsRegular() || strings.HasSuffix(p, partial) || r.Skip != nil && r.Skip(p) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		return each(entry{Path: p, Size: info.Size(), Changed: info.ModTime().UnixNano(), Mode: uint32(info.Mode().Perm())})
	})
}

func (l *Link) list(w http.ResponseWriter, r *http.Request) {
	root := l.root(r.URL.Query().Get("root"))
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
	} else if err := root.walk(func(e entry) error { return enc.Encode(e) }); err != nil {
		log.Warnf("Listing %s for the standby: %v", root.Name, err)
		return // without End, so it isn't taken for the whole list
	}
	_ = enc.Encode(last)
	out.Flush()
}

func (l *Link) send(w http.ResponseWriter, r *http.Request) {
	root := l.root(r.URL.Query().Get("root"))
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
	resp, err := l.get(ctx, "/files", url.Values{"root": {root.Name}})
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("it answered %s", resp.Status)
	}
	theirs := map[string]entry{}
	var last entry
	for dec := json.NewDecoder(resp.Body); !last.End; {
		last = entry{}
		if err := dec.Decode(&last); err != nil {
			return 0, fmt.Errorf("the list was cut short: %w", err)
		}
		if !last.End {
			theirs[last.Path] = last
		}
	}
	if last.Missing {
		return 0, nil // nothing to copy, and nothing says it was deleted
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
	kept := len(theirs) == 0 && last.End && len(gone) > many && l.empty(gone, root)
	if !kept {
		for _, p := range gone {
			if err := dir.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return 0, err
			}
		}
	}

	todo := make(chan entry)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var first error
	copied := 0
	for range workers {
		wg.Go(func() {
			for e := range todo {
				err := l.fetch(ctx, root, dir, e)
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
	for _, e := range theirs {
		if ctx.Err() != nil {
			break
		}
		todo <- e
	}
	close(todo)
	wg.Wait()
	if first == nil && kept {
		first = fmt.Errorf("the working server has no files here any more, so this server's %d were kept", len(gone))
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
	resp, err := l.get(ctx, "/file", url.Values{"root": {root.Name}, "path": {e.Path}})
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
