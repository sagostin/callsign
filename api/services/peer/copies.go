package peer

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	log "github.com/sirupsen/logrus"
)

// Servers that share the load keep copies of each other's tenant files, in the
// folders they would be in if the tenant lived here. So when a server is lost,
// its tenants have their files on the next one at once.

// DiskMark names the file that tells a folder's disk from another: when it is
// not the one it was, files that are missing were lost, not deleted.
const DiskMark = ".callsign-disk"

var marking sync.Mutex

// Disk is the mark of the folder's disk, made when it has none. It's "" when
// the folder isn't there or can't be written.
func (r *Root) Disk() string {
	marking.Lock()
	defer marking.Unlock()
	name := filepath.Join(r.Path, DiskMark)
	if b, err := os.ReadFile(name); err == nil && len(b) > 0 {
		return string(b)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	if _, err := os.Stat(r.Path); err != nil {
		return ""
	}
	mark := rand.Text()
	if err := os.WriteFile(name, []byte(mark), 0o644); err != nil {
		return ""
	}
	return mark
}

// Copies are the files kept here for tenants on other servers. A list per
// tenant says which they are: only those are ever deleted.
type Copies struct {
	Dir     string // of the lists
	Roots   []Root // every folder that holds tenants' files
	Tenants Tenants
	Free    func(path string) int64
	// Keeps is the server a tenant lives on, and whether this one is to keep
	// copies of its files.
	Keeps func(tenant uint) (home string, ok bool)

	mu sync.Mutex
}

// spare is the room on the disk that copies leave to the server's own work.
const spare = 2 << 30

// kept is one tenant's list.
type kept struct {
	From    string
	Folders map[string]map[string]entry
	Marks   map[string]string // of this server's disks they are on, by folder
	Origin  map[string]string // of the disks they were on at the tenant's server when it moved there
}

func (k *kept) here(folder string) string {
	if k == nil {
		return ""
	}
	return k.Marks[folder]
}

type keptFile struct {
	From    string             `json:"from"`
	Folders map[string][]entry `json:"folders"`
	Marks   map[string]string  `json:"marks"`
	Origin  map[string]string  `json:"origin,omitempty"`
}

func (c *Copies) file(tenant uint) string {
	return filepath.Join(c.Dir, strconv.FormatUint(uint64(tenant), 10)+".json")
}

// load is a tenant's list, nil when nothing of it is kept here.
func (c *Copies) load(tenant uint) (*kept, error) {
	if c == nil {
		return nil, nil
	}
	b, err := os.ReadFile(c.file(tenant))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f keptFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	k := &kept{From: f.From, Folders: map[string]map[string]entry{}, Marks: map[string]string{}, Origin: map[string]string{}}
	maps.Copy(k.Marks, f.Marks)
	maps.Copy(k.Origin, f.Origin)
	for name, files := range f.Folders {
		k.Folders[name] = make(map[string]entry, len(files))
		for _, e := range files {
			k.Folders[name][e.Path] = e
		}
	}
	return k, nil
}

func (c *Copies) save(tenant uint, k *kept) error {
	f := keptFile{From: k.From, Folders: map[string][]entry{}, Marks: k.Marks, Origin: k.Origin}
	for name, files := range k.Folders {
		for _, e := range files {
			f.Folders[name] = append(f.Folders[name], e)
		}
	}
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.Dir, 0o700); err != nil {
		return err
	}
	tmp := c.file(tenant) + partial
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.file(tenant))
}

// Has is whether copies of a tenant's files are here, and from which server.
func (c *Copies) Has(tenant uint) (from string, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k, err := c.load(tenant)
	if err != nil || k == nil {
		return "", false
	}
	return k.From, true
}

// Kept are the tenants with copies here.
func (c *Copies) Kept() []uint {
	entries, _ := os.ReadDir(c.Dir)
	var out []uint
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), ".json"); ok {
			if id, err := strconv.ParseUint(name, 10, 32); err == nil {
				out = append(out, uint(id))
			}
		}
	}
	return out
}

// Paths are all files that are copies, by folder. A backup leaves them to
// their own server's.
func (c *Copies) Paths() map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, id := range c.Kept() {
		c.mu.Lock()
		k, err := c.load(id)
		c.mu.Unlock()
		if err != nil || k == nil {
			continue
		}
		if home, ok := c.Keeps(id); !ok || home != k.From {
			continue // it may live here now
		}
		for name, files := range k.Folders {
			if out[name] == nil {
				out[name] = map[string]bool{}
			}
			for p := range files {
				out[name][p] = true
			}
		}
	}
	return out
}

// Forget keeps a tenant's files as this server's own.
func (c *Copies) Forget(tenant uint) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := os.Remove(c.file(tenant)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Drop deletes a tenant's copies, those that are still as they were copied.
func (c *Copies) Drop(tenant uint) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	k, err := c.load(tenant)
	if err != nil || k == nil {
		return err
	}
	for _, r := range c.Roots {
		files := k.Folders[r.Name]
		if len(files) == 0 {
			continue
		}
		dir, err := os.OpenRoot(r.Path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return plainPath(err)
		}
		err = remove(dir, files)
		dir.Close()
		if err != nil {
			return plainPath(err)
		}
	}
	return os.Remove(c.file(tenant))
}

// remove deletes files that are still as listed, and the folders that leaves
// empty.
func remove(dir *os.Root, files map[string]entry) error {
	folders := map[string]bool{}
	for p, was := range files {
		info, err := dir.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || !same(entryOf(p, info), was) {
			continue
		}
		if err := dir.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			folders[d] = true
		}
	}
	prune(dir, folders)
	return nil
}

// prune removes those of the folders that are empty.
func prune(dir *os.Root, folders map[string]bool) {
	deepest := make([]string, 0, len(folders))
	for d := range folders {
		deepest = append(deepest, d)
	}
	slices.SortFunc(deepest, func(a, b string) int { return len(b) - len(a) })
	for _, d := range deepest {
		_ = dir.Remove(d) // one that still has something in it stays
	}
}

// adopt lists files of a folder as copies, that were this server's own. origin
// marks the disk they are on at home.
func (c *Copies) adopt(tenant uint, home string, root *Root, files map[string]entry, origin string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	k, err := c.load(tenant)
	if err != nil {
		return err
	}
	if k == nil || k.From != home {
		k = &kept{Folders: map[string]map[string]entry{}, Marks: map[string]string{}, Origin: map[string]string{}}
	}
	k.From = home
	k.Folders[root.Name], k.Marks[root.Name] = files, root.Disk()
	if origin != "" {
		k.Origin[root.Name] = origin
	}
	return c.save(tenant, k)
}

// Keeping is one tenant's files being brought in line with its server's.
type Keeping struct {
	Link   *Link // to its server
	Tenant uint
	Home   string
	// Disks are the marks of the home's folders that the copies are from.
	// Note adds one that wasn't known. With another mark than the known one
	// nothing is deleted here: its server gets the files back first.
	Disks map[string]string
	Note  func(folder, mark string) error
	// Still is whether the tenant lives there and isn't being moved.
	Still func() bool
}

// ErrNotStill: the tenant moved, or is about to.
var ErrNotStill = errors.New("the tenant is being moved")

// KeptSize says how much of a tenant is here.
type KeptSize struct {
	Copied, Files int
	Bytes         int64
}

// Keep copies what is new or changed on the tenant's server, and deletes the
// copies of what was deleted there.
func (c *Copies) Keep(ctx context.Context, w Keeping) (size KeptSize, err error) {
	c.mu.Lock()
	k, err := c.load(w.Tenant)
	c.mu.Unlock()
	if err != nil { // then the files are only added to
		log.Warnf("The list of tenant %d's copies can't be read, and is made again: %v", w.Tenant, err)
		k = nil
	}
	if k == nil {
		k = &kept{Folders: map[string]map[string]entry{}, Marks: map[string]string{}, Origin: map[string]string{}}
	}
	if k.From != w.Home {
		k.From, k.Origin = w.Home, map[string]string{}
	}
	roots, err := c.Tenants.Folders(w.Tenant)
	if err != nil {
		return size, err
	}
	var first error
	for i := range roots {
		n, err := c.keepRoot(ctx, w, k, narrow(roots[i]))
		size.Copied += n
		if err != nil && first == nil {
			first = fmt.Errorf("%s: %w", roots[i].Name, plainPath(err))
		}
		if ctx.Err() != nil || errors.Is(err, ErrNotStill) {
			break
		}
	}
	for _, files := range k.Folders {
		size.Files += len(files)
		for _, e := range files {
			size.Bytes += e.Size
		}
	}
	return size, first
}

func (c *Copies) keepRoot(ctx context.Context, w Keeping, k *kept, root *Root) (int, error) {
	q := url.Values{"tenant": {strconv.FormatUint(uint64(w.Tenant), 10)}}
	theirs, end, err := w.Link.listing(ctx, "/tenant/files", url.Values{"tenant": q["tenant"], "root": {root.Name}})
	if err != nil {
		return 0, err
	}
	// The list is only worth something if the tenant lived there when it was
	// made.
	if !w.Still() {
		return 0, ErrNotStill
	}
	for p := range theirs {
		if !fs.ValidPath(p) {
			return 0, errors.New("a file's path is not one")
		}
	}
	before := k.Folders[root.Name]
	if len(theirs) == 0 && len(before) == 0 && end.Disk == "" && k.Origin[root.Name] == "" {
		return 0, nil
	}
	known, ok := w.Disks[root.Name]
	if first := cmp.Or(k.Origin[root.Name], end.Disk); !ok && first != "" {
		if err := w.Note(root.Name, first); err != nil {
			return 0, err
		}
		known, ok = first, true
	}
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

	now := make(map[string]entry, len(theirs))
	changed := false
	gone := map[string]entry{}
	for p, was := range before {
		if _, there := theirs[p]; !there {
			gone[p] = was
		}
	}
	if len(gone) > 0 {
		if ok && end.Disk != "" && end.Disk == known {
			if err := remove(dir, gone); err != nil {
				return 0, err
			}
			changed = true
		} else {
			for p, was := range gone { // lost there: kept until it has them back
				now[p] = was
			}
		}
	}
	need := map[string]entry{}
	var bytes int64
	for p, e := range theirs {
		if info, err := dir.Stat(p); err == nil && same(entryOf(p, info), e) {
			now[p] = e
			if was, listed := before[p]; !listed || !same(was, e) {
				changed = true
			}
			continue
		}
		need[p] = e
		bytes += e.Size
	}
	var copied int
	if c.Free != nil && bytes > 0 {
		if free := c.Free(root.Path); free >= 0 && free < bytes+spare {
			err = ErrNoRoom
		}
	}
	if err == nil && len(need) > 0 {
		copied, err = w.Link.fetchAll(ctx, "/tenant/file", q, root, dir, need)
	}
	for p, e := range need {
		if info, serr := dir.Stat(p); serr == nil && same(entryOf(p, info), e) {
			now[p] = e
			changed = true
		} else if was, listed := before[p]; listed {
			now[p] = was // the earlier one is still there
		}
	}
	k.Folders[root.Name] = now
	if mark := root.Disk(); k.Marks[root.Name] != mark {
		k.Marks[root.Name], changed = mark, true
	}
	if changed {
		c.mu.Lock()
		defer c.mu.Unlock()
		if serr := c.save(w.Tenant, k); serr != nil && err == nil {
			err = serr
		}
	}
	return copied, err
}
