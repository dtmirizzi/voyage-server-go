package data

import (
	"fmt"
	"os"
	pathpkg "path"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
)

const (
	imgJSONSuffix = ".img.json"
	imgDirSuffix  = ".img"
)

// Entity is a named entry in the asset directory hierarchy.
// Ported from provider/DataEntity.java.
type Entity interface {
	Name() string
	Parent() *Directory
}

// FileEntry represents one .img.json asset file inside a Directory without
// parsing its contents.
// Ported from provider/DataFileEntry.java and provider/wz/WZFileEntry.java.
type FileEntry struct {
	name   string
	parent *Directory
	rel    string
}

// Name returns the .img name (without the trailing ".json"), e.g. "Commodity.img".
func (f *FileEntry) Name() string { return f.name }

// Parent returns the containing Directory.
func (f *FileEntry) Parent() *Directory { return f.parent }

// Path returns the slash-separated path relative to the Provider root, e.g.
// "Map/Map1/100000000.img", suitable for passing directly to Provider.GetData.
func (f *FileEntry) Path() string { return f.rel }

// Directory represents a folder in an extracted WZ asset tree (such as Etc,
// String, Item, or Map/Map1). Scanning a Directory records only subdirectory
// and .img file names; it never opens or parses .img.json files.
//
// Ported from provider/DataDirectoryEntry.java and provider/wz/WZDirectoryEntry.java.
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

// Parent returns the parent Directory, or nil for the provider root.
func (d *Directory) Parent() *Directory { return d.parent }

// Subdirectories returns a copy of the child directories in sorted name order.
// Ported from provider/DataDirectoryEntry.java:getSubdirectories.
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
// Ported from provider/DataDirectoryEntry.java:getFiles.
func (d *Directory) Files() []*FileEntry {
	if d == nil || len(d.files) == 0 {
		return nil
	}
	out := make([]*FileEntry, len(d.files))
	copy(out, d.files)
	return out
}

// Entry returns the child Directory or FileEntry with the given name, or nil.
// Ported from provider/DataDirectoryEntry.java:getEntry.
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

// Option configures a Provider.
type Option func(*Provider)

// WithCustomDir sets an overlay folder (e.g. voyage-assets/customs/Etc) whose
// .img.json files take precedence over root, matching JsonWZFile(root, custom).
func WithCustomDir(customDir string) Option {
	return func(p *Provider) {
		p.custom = customDir
	}
}

// WithReadFile overrides how .img.json files are read from disk (primarily for
// tests verifying lazy loading or injecting custom I/O).
func WithReadFile(fn func(string) ([]byte, error)) Option {
	return func(p *Provider) {
		if fn != nil {
			p.readFile = fn
		}
	}
}

// Provider exposes one extracted WZ folder (such as voyage-assets/Etc or
// voyage-assets/Item). Constructing a Provider indexes directory/file names
// lazily without parsing any .img.json files; individual .img trees are parsed
// on demand when GetData is called.
//
// All methods are safe for concurrent use by multiple goroutines.
//
// Ported from provider/DataProvider.java and provider/json/JsonWZFile.java.
type Provider struct {
	root     string
	custom   string
	rootDir  *Directory
	readFile func(string) ([]byte, error)
	loads    atomic.Int64
}

// NewProvider creates a Provider rooted at root (e.g. ".../voyage-assets/Etc").
// It walks root (and any configured custom overlay folder) to build the
// Directory index without opening or parsing any .img.json files.
//
// Ported from provider/json/JsonWZFile.java:JsonWZFile.
func NewProvider(root string, opts ...Option) (*Provider, error) {
	p := &Provider{
		root:     filepath.Clean(root),
		readFile: os.ReadFile,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	if p.custom != "" {
		p.custom = filepath.Clean(p.custom)
	}

	p.rootDir = newDirectory(filepath.Base(p.root), nil)

	info, err := os.Stat(p.root)
	if err != nil {
		return nil, fmt.Errorf("data: open provider root %q: %w", p.root, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("data: provider root %q is not a directory", p.root)
	}
	if err := fillDirectory(p.root, "", p.rootDir); err != nil {
		return nil, err
	}

	if p.custom != "" {
		if cinfo, err := os.Stat(p.custom); err == nil && cinfo.IsDir() {
			if err := fillDirectory(p.custom, "", p.rootDir); err != nil {
				return nil, err
			}
		}
	}

	p.rootDir.sortRecursive()
	return p, nil
}

// fillDirectory mirrors provider/json/JsonWZFile.java:fill.
// It indexes "*.img.json" files (stripping ".json") and recurses into non-".img"
// subdirectories, skipping image-asset folders like "EmotionEffect.img/".
func fillDirectory(dirPath, relPrefix string, into *Directory) error {
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return fmt.Errorf("data: read directory %q: %w", dirPath, err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasSuffix(name, imgJSONSuffix) {
			imgName := strings.TrimSuffix(name, ".json")
			if into.Entry(imgName) == nil {
				rel := imgName
				if relPrefix != "" {
					rel = relPrefix + "/" + imgName
				}
				into.addFile(&FileEntry{name: imgName, parent: into, rel: rel})
			}
		} else if !strings.HasSuffix(name, imgDirSuffix) && entry.IsDir() {
			sub := into.Subdirectory(name)
			if sub == nil {
				sub = newDirectory(name, into)
				into.addSubdir(sub)
			}
			nextRel := name
			if relPrefix != "" {
				nextRel = relPrefix + "/" + name
			}
			if err := fillDirectory(filepath.Join(dirPath, name), nextRel, sub); err != nil {
				return err
			}
		}
	}
	return nil
}

// Root returns the root Directory for navigating subdirectories and .img files.
// Ported from provider/json/JsonWZFile.java:getRoot.
func (p *Provider) Root() *Directory {
	return p.rootDir
}

// LoadCount returns the number of .img.json files parsed via GetData so far.
func (p *Provider) LoadCount() int64 {
	return p.loads.Load()
}

// Has reports whether the .img.json file of imgPath is there now, in the overlay or in
// the root. Ported from provider/DataProvider.java:hasData.
func (p *Provider) Has(imgPath string) bool {
	rel := strings.TrimPrefix(pathpkg.Clean("/"+imgPath), "/")
	if !strings.HasSuffix(rel, ".json") {
		rel += ".json"
	}
	for _, root := range []string{p.custom, p.root} {
		if root == "" {
			continue
		}
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}

// GetData lazily reads and parses the .img.json file identified by imgPath
// (e.g. "Commodity.img" or "Map/Map1/100000000.img"). If a custom overlay
// directory is configured and holds the file, that file wins over root.
//
// Returns os.ErrNotExist (wrapped) if the file does not exist.
// Ported from provider/json/JsonWZFile.java:getData.
func (p *Provider) GetData(imgPath string) (*Node, error) {
	cleaned := strings.TrimPrefix(pathpkg.Clean("/"+imgPath), "/")
	if cleaned == "" {
		return nil, fmt.Errorf("data: empty asset path: %w", os.ErrNotExist)
	}
	// Accept either "Foo.img" (Java convention) or "Foo.img.json".
	jsonRel := cleaned
	if !strings.HasSuffix(jsonRel, ".json") {
		jsonRel += ".json"
	}
	imgName := strings.TrimSuffix(pathpkg.Base(jsonRel), ".json")

	var target string
	if p.custom != "" {
		candidate := filepath.Join(p.custom, filepath.FromSlash(jsonRel))
		if _, err := os.Stat(candidate); err == nil {
			target = candidate
		}
	}
	if target == "" {
		candidate := filepath.Join(p.root, filepath.FromSlash(jsonRel))
		if _, err := os.Stat(candidate); err != nil {
			return nil, fmt.Errorf("data: asset %q in %q: %w", imgPath, p.root, err)
		}
		target = candidate
	}

	raw, err := p.readFile(target)
	if err != nil {
		return nil, fmt.Errorf("data: read %q: %w", target, err)
	}
	p.loads.Add(1)
	node, err := Parse(raw, imgName)
	if err != nil {
		return nil, fmt.Errorf("data: asset %q in %q: %w", imgPath, p.root, err)
	}
	return node, nil
}
