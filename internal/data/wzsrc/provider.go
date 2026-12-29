// Package wzsrc provides a direct-from-WZ data provider backed by package wz,
// exposing the same directory browsing and *data.Node API as package data's
// JSON provider without needing the Node.js extractor or extracted JSON files.
package wzsrc

import (
	"fmt"
	"os"
	pathpkg "path"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/wz"
)

// DataSource is the common .img loading interface satisfied by both
// *data.Provider (extracted JSON) and *WzProvider (direct .wz archive).
type DataSource interface {
	GetData(imgPath string) (*data.Node, error)
	LoadCount() int64
}

var (
	_ DataSource = (*data.Provider)(nil)
	_ DataSource = (*WzProvider)(nil)
)

// Entity is a named entry in a WZ archive directory hierarchy, mirroring
// data.Entity.
type Entity interface {
	Name() string
	Parent() *Directory
}

// FileEntry represents one .img entry inside a WZ archive directory, mirroring
// data.FileEntry.
type FileEntry struct {
	name   string
	parent *Directory
	rel    string
}

// Name returns the .img entry name (e.g. "Commodity.img").
func (f *FileEntry) Name() string { return f.name }

// Parent returns the containing Directory.
func (f *FileEntry) Parent() *Directory { return f.parent }

// Path returns the slash-separated path relative to the WZ root, suitable for
// passing directly to WzProvider.GetData.
func (f *FileEntry) Path() string { return f.rel }

// Directory represents a directory inside a WZ archive, mirroring
// data.Directory.
type Directory struct {
	name    string
	parent  *Directory
	subdirs []*Directory
	files   []*FileEntry
	entries map[string]Entity
}

func newDirectory(name string, parent *Directory) *Directory {
	return &Directory{
		name:    name,
		parent:  parent,
		entries: make(map[string]Entity),
	}
}

// Name returns this directory's name.
func (d *Directory) Name() string { return d.name }

// Parent returns the parent Directory, or nil for the archive root.
func (d *Directory) Parent() *Directory { return d.parent }

// Subdirectories returns a copy of the child directories in sorted name order.
func (d *Directory) Subdirectories() []*Directory {
	if d == nil || len(d.subdirs) == 0 {
		return nil
	}
	out := make([]*Directory, len(d.subdirs))
	copy(out, d.subdirs)
	return out
}

// Files returns a copy of the .img file entries in this directory in sorted
// name order.
func (d *Directory) Files() []*FileEntry {
	if d == nil || len(d.files) == 0 {
		return nil
	}
	out := make([]*FileEntry, len(d.files))
	copy(out, d.files)
	return out
}

// Entry returns the child Directory or FileEntry with the given name, or nil.
func (d *Directory) Entry(name string) Entity {
	if d == nil {
		return nil
	}
	return d.entries[name]
}

// Subdirectory returns the child Directory with the given name, or nil.
func (d *Directory) Subdirectory(name string) *Directory {
	if sub, ok := d.Entry(name).(*Directory); ok {
		return sub
	}
	return nil
}

// File returns the child FileEntry with the given name, or nil.
func (d *Directory) File(name string) *FileEntry {
	if f, ok := d.Entry(name).(*FileEntry); ok {
		return f
	}
	return nil
}

func (d *Directory) addSubdir(sub *Directory) {
	d.subdirs = append(d.subdirs, sub)
	d.entries[sub.name] = sub
}

func (d *Directory) addFile(f *FileEntry) {
	d.files = append(d.files, f)
	d.entries[f.name] = f
}

func (d *Directory) sortRecursive() {
	sort.Slice(d.subdirs, func(i, j int) bool { return d.subdirs[i].name < d.subdirs[j].name })
	sort.Slice(d.files, func(i, j int) bool { return d.files[i].name < d.files[j].name })
	for _, sub := range d.subdirs {
		sub.sortRecursive()
	}
}

// WzProvider reads a .wz (PKG1) archive directly via package wz and exposes
// its directory hierarchy and per-.img *data.Node trees through the same API
// as data.Provider.
//
// All methods are safe for concurrent use by multiple goroutines.
type WzProvider struct {
	source  string
	file    *wz.File
	rootDir *Directory
	images  map[string]*wz.Image
	loads   atomic.Int64
}

// Open reads the .wz archive at wzPath and builds its directory and image
// index. Individual *data.Node trees are converted on demand when GetData is
// called.
func Open(wzPath string) (*WzProvider, error) {
	f, err := wz.Open(wzPath)
	if err != nil {
		return nil, fmt.Errorf("wzsrc: open %q: %w", wzPath, err)
	}
	rootName := strings.TrimSuffix(filepath.Base(wzPath), filepath.Ext(wzPath))
	p := New(f, rootName)
	p.source = filepath.Clean(wzPath)
	return p, nil
}

// New wraps an already-parsed *wz.File as a WzProvider whose root directory
// carries rootName (e.g. "Etc", "String", "Map").
func New(f *wz.File, rootName string) *WzProvider {
	p := &WzProvider{
		file:    f,
		rootDir: newDirectory(rootName, nil),
		images:  make(map[string]*wz.Image),
	}
	if f != nil && f.Root != nil {
		p.indexDir(f.Root, "", p.rootDir)
		p.rootDir.sortRecursive()
	}
	return p
}

func (p *WzProvider) indexDir(src *wz.Dir, relPrefix string, dst *Directory) {
	for _, sub := range src.Dirs {
		child := dst.Subdirectory(sub.Name)
		if child == nil {
			child = newDirectory(sub.Name, dst)
			dst.addSubdir(child)
		}
		nextRel := sub.Name
		if relPrefix != "" {
			nextRel = relPrefix + "/" + sub.Name
		}
		p.indexDir(sub, nextRel, child)
	}
	for _, img := range src.Images {
		rel := img.Name
		if relPrefix != "" {
			rel = relPrefix + "/" + img.Name
		}
		if dst.Entry(img.Name) == nil {
			dst.addFile(&FileEntry{name: img.Name, parent: dst, rel: rel})
		}
		p.images[rel] = img
	}
}

// Root returns the root Directory for navigating subdirectories and .img files.
func (p *WzProvider) Root() *Directory {
	return p.rootDir
}

// File returns the underlying parsed *wz.File.
func (p *WzProvider) File() *wz.File {
	return p.file
}

// LoadCount returns the number of .img trees converted via GetData so far.
func (p *WzProvider) LoadCount() int64 {
	return p.loads.Load()
}

// Image returns the raw *wz.Image at imgPath (accepting either "Foo.img" or
// "Foo.img.json"), or a wrapped os.ErrNotExist if absent.
func (p *WzProvider) Image(imgPath string) (*wz.Image, error) {
	rel, err := normalizeImgPath(imgPath)
	if err != nil {
		return nil, err
	}
	img, ok := p.images[rel]
	if !ok {
		return nil, fmt.Errorf("wzsrc: asset %q in %q: %w", imgPath, p.rootDir.name, os.ErrNotExist)
	}
	return img, nil
}

// GetData returns the *data.Node tree for the .img entry identified by imgPath
// (e.g. "Commodity.img" or "Map/Map1/100000000.img"). Accepts an optional
// trailing ".json" suffix for parity with data.Provider.GetData.
//
// Returns os.ErrNotExist (wrapped) if the entry does not exist in the archive.
func (p *WzProvider) GetData(imgPath string) (*data.Node, error) {
	rel, err := normalizeImgPath(imgPath)
	if err != nil {
		return nil, err
	}
	img, ok := p.images[rel]
	if !ok {
		return nil, fmt.Errorf("wzsrc: asset %q in %q: %w", imgPath, p.rootDir.name, os.ErrNotExist)
	}
	p.loads.Add(1)
	node, err := ConvertImage(img, rel)
	if err != nil {
		return nil, fmt.Errorf("wzsrc: convert %q in %q: %w", imgPath, p.rootDir.name, err)
	}
	return node, nil
}

func normalizeImgPath(imgPath string) (string, error) {
	cleaned := strings.TrimPrefix(pathpkg.Clean("/"+imgPath), "/")
	if cleaned == "" {
		return "", fmt.Errorf("wzsrc: empty asset path: %w", os.ErrNotExist)
	}
	cleaned = strings.TrimSuffix(cleaned, ".json")
	return cleaned, nil
}
