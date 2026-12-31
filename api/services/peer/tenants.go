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
	"slices"
	"strconv"
	"strings"
)

// A tenant that moves to another server: the new one asks the old one for its
// files, and to let go of it.

// Tenants is what a server does about one tenant when another one asks.
type Tenants interface {
	// Folders are where the tenant's files are, those of the folders a backup
	// takes that hold any, with what is its own in Under.
	Folders(tenant uint) ([]Root, error)
	// Calls is how many calls it has now.
	Calls(tenant uint) (int, error)
	// LetGo ends its calls here and forgets its phones, once its home is
	// another server.
	LetGo(tenant uint) error
	// Elsewhere is whether its home is another server.
	Elsewhere(tenant uint) bool
}

// SetTenants gives the link what answers for this server's tenants.
func (l *Link) SetTenants(t Tenants) { l.tenants.Store(&t) }

func (l *Link) answerTenants(mux *http.ServeMux) {
	on := func(pattern string, do func(w http.ResponseWriter, r *http.Request, t Tenants, id uint)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			t := l.tenants.Load()
			id, err := strconv.ParseUint(r.URL.Query().Get("tenant"), 10, 32)
			switch {
			case t == nil:
				http.Error(w, "the server is starting", http.StatusServiceUnavailable)
			case err != nil || id == 0:
				http.Error(w, "which tenant?", http.StatusBadRequest)
			default:
				do(w, r, *t, uint(id))
			}
		})
	}
	on("GET /tenant/files", func(w http.ResponseWriter, r *http.Request, t Tenants, id uint) {
		if root, ok := folder(w, r, t, id); ok {
			sendList(w, r, root)
		}
	})
	on("GET /tenant/file", func(w http.ResponseWriter, r *http.Request, t Tenants, id uint) {
		root, ok := folder(w, r, t, id)
		if !ok {
			return
		}
		if !root.holds(r.URL.Query().Get("path")) {
			root = nil
		}
		sendFile(w, r, root)
	})
	on("GET /tenant/calls", func(w http.ResponseWriter, r *http.Request, t Tenants, id uint) {
		n, err := t.Calls(id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, n)
	})
	on("POST /tenant/release", func(w http.ResponseWriter, r *http.Request, t Tenants, id uint) {
		if !t.Elsewhere(id) {
			http.Error(w, "the tenant's home is still here", http.StatusConflict)
			return
		}
		if err := t.LetGo(id); err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
		}
	})
	on("POST /tenant/erase", func(w http.ResponseWriter, r *http.Request, t Tenants, id uint) {
		if !t.Elsewhere(id) {
			http.Error(w, "the tenant's home is still here", http.StatusConflict)
			return
		}
		root, ok := folder(w, r, t, id)
		if !ok {
			return
		}
		theirs, _, err := readList(bufio.NewReader(r.Body))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		left, err := root.erase(theirs)
		if err != nil {
			http.Error(w, plainPath(err).Error(), http.StatusInternalServerError)
			return
		}
		fmt.Fprint(w, left)
	})
}

// folder is the folder a request asks for. A tenant with nothing of its own
// there has none of the files in it.
func folder(w http.ResponseWriter, r *http.Request, t Tenants, id uint) (*Root, bool) {
	all, err := t.Folders(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return nil, false
	}
	for i := range all {
		if all[i].Name == r.URL.Query().Get("root") {
			return narrow(all[i]), true
		}
	}
	http.NotFound(w, r)
	return nil, false
}

// narrow makes sure that a folder without anything in Under is empty, not
// everyone's.
func narrow(r Root) *Root {
	if r.Under == nil {
		r.Under = []string{}
	}
	return &r
}

// holds is whether a path is one of those that count.
func (r *Root) holds(p string) bool {
	return fs.ValidPath(p) && slices.ContainsFunc(r.Under, func(u string) bool { return p == u || strings.HasPrefix(p, u+"/") })
}

// erase deletes the files that are still as in the list, which another server
// has now, and the folders that leaves empty. left is how many aren't.
func (r *Root) erase(theirs map[string]entry) (left int, err error) {
	dir, err := os.OpenRoot(r.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer dir.Close()
	var done []string
	err = r.walk(func(e entry) error {
		if t, ok := theirs[e.Path]; !ok || t.Size != e.Size || t.Changed != e.Changed {
			left++
			return nil
		}
		done = append(done, e.Path)
		return nil
	})
	if err != nil {
		return left, err
	}
	folders := map[string]bool{}
	for _, p := range done {
		if err := dir.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return left, err
		}
		for d := path.Dir(p); r.holds(d); d = path.Dir(d) {
			folders[d] = true
		}
	}
	deepest := make([]string, 0, len(folders))
	for d := range folders {
		deepest = append(deepest, d)
	}
	slices.SortFunc(deepest, func(a, b string) int { return len(b) - len(a) })
	for _, d := range deepest {
		_ = dir.Remove(d) // one that still has something in it stays
	}
	return left, nil
}

// plainPath is an error without the file's path.
func plainPath(err error) error {
	var p *fs.PathError
	if errors.As(err, &p) {
		return p.Err
	}
	return err
}

// ErrNoRoom: the files don't fit on this server's disk.
var ErrNoRoom = errors.New("there isn't enough room on this server's disk")

// Taking is one tenant's files being copied from its old server to this one.
type Taking struct {
	Link    *Link // to the old server
	Tenant  uint
	Tenants Tenants // this server's
	// Free is how much room there is at a path, -1 when that can't be told.
	Free func(path string) int64

	seen map[string]map[string]entry // by folder: what the old server had
	// erasing: from now on what is gone there was deleted by Erase, so it
	// says nothing about what is here.
	erasing bool
}

func (t *Taking) q(more ...string) url.Values {
	q := url.Values{"tenant": {strconv.FormatUint(uint64(t.Tenant), 10)}}
	for i := 0; i+1 < len(more); i += 2 {
		q.Set(more[i], more[i+1])
	}
	return q
}

// Copy brings over what is new or changed since the last time. A file that
// this server has a newer one of is left. One deleted there since the last
// time is deleted here, if it is still as it was copied.
func (t *Taking) Copy(ctx context.Context) (copied int, err error) {
	roots, err := t.Tenants.Folders(t.Tenant)
	if err != nil {
		return 0, err
	}
	if t.seen == nil {
		t.seen = map[string]map[string]entry{}
	}
	for i := range roots {
		n, err := t.copyRoot(ctx, narrow(roots[i]))
		copied += n
		if err != nil {
			return copied, fmt.Errorf("%s: %w", roots[i].Name, plainPath(err))
		}
	}
	return copied, nil
}

func (t *Taking) copyRoot(ctx context.Context, root *Root) (int, error) {
	theirs, _, err := t.Link.listing(ctx, "/tenant/files", t.q("root", root.Name))
	if err != nil {
		return 0, err
	}
	before := t.seen[root.Name]
	if len(theirs) == 0 && len(before) == 0 {
		return 0, nil
	}
	if err := os.MkdirAll(root.Path, 0o755); err != nil {
		return 0, err
	}
	dir, err := os.OpenRoot(root.Path)
	if err != nil {
		return 0, err
	}
	defer dir.Close()
	for p, was := range before {
		if _, ok := theirs[p]; ok || t.erasing {
			continue
		}
		if info, err := dir.Stat(p); err == nil && same(entryOf(p, info), was) {
			_ = dir.Remove(p)
		}
	}
	need := map[string]entry{}
	var bytes int64
	for p, e := range theirs {
		if !fs.ValidPath(p) {
			return 0, errors.New("a file's path is not one")
		}
		info, err := dir.Stat(p)
		if err == nil && (same(entryOf(p, info), e) || info.ModTime().UnixNano() > e.Changed) {
			continue
		}
		need[p] = e
		bytes += e.Size
	}
	if t.Free != nil && bytes > 0 {
		if free := t.Free(root.Path); free >= 0 && free < bytes+bytes/20 {
			return 0, ErrNoRoom
		}
	}
	t.seen[root.Name] = theirs
	return t.Link.fetchAll(ctx, "/tenant/file", t.q(), root, dir, need)
}

func same(a, b entry) bool { return a.Size == b.Size && a.Changed == b.Changed }

// Undo deletes what was copied here, for a tenant that stays where it was.
func (t *Taking) Undo(ctx context.Context) error {
	if t.erasing {
		return errors.New("its files were already deleted there")
	}
	roots, err := t.Tenants.Folders(t.Tenant)
	if err != nil {
		return err
	}
	for i := range roots {
		root := narrow(roots[i])
		had, ok := t.seen[root.Name]
		if !ok { // from before this server started again
			if had, _, err = t.Link.listing(ctx, "/tenant/files", t.q("root", root.Name)); err != nil {
				return err
			}
		}
		if _, err := root.erase(had); err != nil {
			return plainPath(err)
		}
	}
	return nil
}

// Erase has the old server delete what this one has now. left is how many
// files there haven't come over as they are now, and have to be copied first.
func (t *Taking) Erase(ctx context.Context) (left int, err error) {
	roots, err := t.Tenants.Folders(t.Tenant)
	if err != nil {
		return 0, err
	}
	t.erasing = true
	for i := range roots {
		name, files := roots[i].Name, t.seen[roots[i].Name]
		if len(files) == 0 {
			continue
		}
		dir, err := os.OpenRoot(roots[i].Path)
		if err != nil {
			return left, plainPath(err)
		}
		r, w := io.Pipe()
		go func() {
			defer dir.Close()
			enc := json.NewEncoder(w)
			for p, e := range files {
				// Only what is really here, whole or newer.
				if info, err := dir.Stat(p); err != nil || !same(entryOf(p, info), e) && info.ModTime().UnixNano() <= e.Changed {
					continue
				}
				if enc.Encode(e) != nil {
					return
				}
			}
			w.CloseWithError(enc.Encode(entry{End: true}))
		}()
		n, err := t.ask(ctx, "POST", "/tenant/erase", t.q("root", name), r)
		r.Close()
		if err != nil {
			return left, err
		}
		left += n
	}
	return left, nil
}

// Calls is how many calls the tenant has on its old server.
func (t *Taking) Calls(ctx context.Context) (int, error) {
	return t.ask(ctx, "GET", "/tenant/calls", t.q(), nil)
}

// Release has the old server end the tenant's calls there and forget it.
func (t *Taking) Release(ctx context.Context) error {
	_, err := t.ask(ctx, "POST", "/tenant/release", t.q(), nil)
	return err
}

// ask sends a request to the old server, whose answer is a number or nothing.
func (t *Taking) ask(ctx context.Context, method, path string, q url.Values, body io.Reader) (int, error) {
	req, err := http.NewRequestWithContext(ctx, method, "https://"+t.Link.address+path+"?"+q.Encode(), body)
	if err != nil {
		return 0, err
	}
	resp, err := t.Link.files.Do(req)
	if err != nil {
		return 0, plain(err)
	}
	defer resp.Body.Close()
	said, err := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
	if err != nil {
		return 0, err
	}
	text := strings.TrimSpace(string(said))
	if resp.StatusCode != http.StatusOK {
		return 0, errors.New(text)
	}
	if text == "" {
		return 0, nil
	}
	return strconv.Atoi(text)
}
