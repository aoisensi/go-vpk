package vpk

import (
	"bytes"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"sync"
)

// VPK is an editable VPK archive and implements fs.FS.
type VPK struct {
	mu         sync.RWMutex
	closed     bool
	header     Header
	entries    map[string]*entryState
	order      []string
	resolver   ArchiveResolver
	verifyCRC  bool
	archives   map[uint16]*archiveHandle
	closers    []io.Closer
	source     saveSource
	dirReader  io.ReaderAt
	dataOffset int64
}

type entryState struct {
	entry Entry
	data  []byte
}

type archiveHandle struct {
	r io.ReaderAt
	c io.Closer
}

// New returns an empty editable VPK.
func New() *VPK {
	return &VPK{
		header:   Header{Signature: signature, Version: version1},
		entries:  make(map[string]*entryState),
		archives: make(map[uint16]*archiveHandle),
	}
}

// SetVerifyCRC controls whether file reads verify Entry.CRC32.
func (v *VPK) SetVerifyCRC(enabled bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.verifyCRC = enabled
}

// VerifyCRC reports whether file reads verify Entry.CRC32.
func (v *VPK) VerifyCRC() bool {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.verifyCRC
}

// Entries returns the VPK file entries sorted by name.
func (v *VPK) Entries() []Entry {
	v.mu.RLock()
	defer v.mu.RUnlock()
	entries := make([]Entry, 0, len(v.order))
	for _, name := range v.order {
		if st := v.entries[name]; st != nil {
			entries = append(entries, cloneEntry(st.entry))
		}
	}
	return entries
}

// Add adds a new file entry. It returns ErrExist if name already exists.
func (v *VPK) Add(name string, r io.Reader, opts ...EntryOption) error {
	return v.add(name, r, false, opts...)
}

// Put adds or replaces a file entry.
func (v *VPK) Put(name string, r io.Reader, opts ...EntryOption) error {
	return v.add(name, r, true, opts...)
}

// AddFS adds regular files below root from fsys.
//
// When root is ".", file names are stored relative to the filesystem root.
func (v *VPK) AddFS(fsys fs.FS, root string, opts ...EntryOption) error {
	root = strings.Trim(cleanName(root), "/")
	if root == "." {
		root = ""
	}
	walkRoot := root
	if walkRoot == "" {
		walkRoot = "."
	}
	return fs.WalkDir(fsys, walkRoot, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		f, err := fsys.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		outName := name
		if root != "" {
			outName = strings.TrimPrefix(name, strings.TrimSuffix(root, "/")+"/")
		}
		return v.Add(outName, f, opts...)
	})
}

// Delete removes a file entry.
func (v *VPK) Delete(name string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return ErrClosed
	}
	name = cleanName(name)
	if _, ok := v.entries[name]; !ok {
		return ErrNotExist
	}
	delete(v.entries, name)
	v.rebuildOrderLocked()
	return nil
}

// Rename changes a file entry name.
func (v *VPK) Rename(oldName, newName string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return ErrClosed
	}
	oldName = cleanName(oldName)
	newName = cleanName(newName)
	st, ok := v.entries[oldName]
	if !ok {
		return ErrNotExist
	}
	if _, ok := v.entries[newName]; ok {
		return ErrExist
	}
	delete(v.entries, oldName)
	st.entry.Name = newName
	v.entries[newName] = st
	v.rebuildOrderLocked()
	return nil
}

// Clear removes all entries from the VPK.
func (v *VPK) Clear() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return ErrClosed
	}
	v.entries = make(map[string]*entryState)
	v.order = nil
	return nil
}

// Save overwrites the original path used by Open.
//
// It returns ErrNoSavePath for VPK values created with New, OpenFS, or
// NewReader(...).Read().
func (v *VPK) Save() error {
	v.mu.RLock()
	source := v.source
	v.mu.RUnlock()
	if source == nil {
		return ErrNoSavePath
	}
	return source.Save(v)
}

// Close releases any open directory or sub archive handles.
func (v *VPK) Close() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return nil
	}
	v.closed = true
	var first error
	for _, h := range v.archives {
		if h.c != nil {
			if err := h.c.Close(); err != nil && first == nil {
				first = err
			}
		}
	}
	for _, c := range v.closers {
		if err := c.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (v *VPK) add(name string, r io.Reader, replace bool, opts ...EntryOption) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return ErrClosed
	}
	rawName := strings.ReplaceAll(name, "\\", "/")
	if rawName == "" || rawName == "." || strings.HasSuffix(rawName, "/") {
		return &fs.PathError{Op: "add", Path: name, Err: fs.ErrInvalid}
	}
	name = cleanName(name)
	if name == "." || name == "" {
		return &fs.PathError{Op: "add", Path: name, Err: fs.ErrInvalid}
	}
	if _, ok := v.entries[name]; ok && !replace {
		return ErrExist
	}
	e := Entry{
		Name:         name,
		CRC32:        crc32Bytes(data),
		ArchiveIndex: dirArchiveID,
		Size:         uint32(len(data)),
	}
	if err := v.putEntry(e, data, replace); err != nil {
		return err
	}
	return nil
}

func (v *VPK) putEntry(e Entry, data []byte, replace bool) error {
	name := cleanName(e.Name)
	e.Name = name
	if _, ok := v.entries[name]; ok && !replace {
		return ErrExist
	}
	v.entries[name] = &entryState{entry: cloneEntry(e), data: cloneBytes(data)}
	v.rebuildOrderLocked()
	return nil
}

func (v *VPK) rebuildOrderLocked() {
	v.order = v.order[:0]
	for name := range v.entries {
		v.order = append(v.order, name)
	}
	sort.Strings(v.order)
}

func (v *VPK) entry(name string) (*entryState, bool) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	st, ok := v.entries[cleanName(name)]
	if !ok {
		return nil, false
	}
	cp := *st
	cp.entry = cloneEntry(st.entry)
	cp.data = cloneBytes(st.data)
	return &cp, true
}

func (v *VPK) readEntryData(st *entryState) ([]byte, error) {
	if st.data != nil {
		data := cloneBytes(st.data)
		if err := v.verifyEntryCRC(st.entry, data); err != nil {
			return nil, err
		}
		return data, nil
	}
	e := st.entry
	data := make([]byte, 0, len(e.PreloadBytes)+int(e.Size))
	data = append(data, e.PreloadBytes...)
	if e.Size == 0 {
		return data, nil
	}
	r, off, err := v.readerForEntry(e)
	if err != nil {
		return nil, err
	}
	body := make([]byte, e.Size)
	if _, err := r.ReadAt(body, off); err != nil {
		return nil, err
	}
	data = append(data, body...)
	if err := v.verifyEntryCRC(e, data); err != nil {
		return nil, err
	}
	return data, nil
}

func (v *VPK) verifyEntryCRC(e Entry, data []byte) error {
	v.mu.RLock()
	enabled := v.verifyCRC
	v.mu.RUnlock()
	if !enabled {
		return nil
	}
	actual := crc32Bytes(data)
	if actual != e.CRC32 {
		return ChecksumError{Name: e.Name, Expected: e.CRC32, Actual: actual}
	}
	return nil
}

func (v *VPK) readerForEntry(e Entry) (io.ReaderAt, int64, error) {
	if e.ArchiveIndex == dirArchiveID {
		if v.dirReader == nil {
			return nil, 0, ErrNotExist
		}
		return v.dirReader, v.dataOffset + int64(e.Offset), nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return nil, 0, ErrClosed
	}
	if h := v.archives[e.ArchiveIndex]; h != nil {
		return h.r, int64(e.Offset), nil
	}
	if v.resolver == nil {
		return nil, 0, ErrNotExist
	}
	r, c, _, err := v.resolver.OpenArchive(e.ArchiveIndex)
	if err != nil {
		return nil, 0, err
	}
	v.archives[e.ArchiveIndex] = &archiveHandle{r: r, c: c}
	return r, int64(e.Offset), nil
}

func (v *VPK) replaceWithPackedFiles(files []packedFile) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.entries = make(map[string]*entryState, len(files))
	v.order = v.order[:0]
	for _, f := range files {
		e := Entry{
			Name:         f.name,
			CRC32:        f.crc,
			ArchiveIndex: dirArchiveID,
			Size:         uint32(len(f.data)),
		}
		v.entries[f.name] = &entryState{entry: e, data: cloneBytes(f.data)}
		v.order = append(v.order, f.name)
	}
	sort.Strings(v.order)
	v.dirReader = nil
	v.dataOffset = 0
}

func (v *VPK) closeSources() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	var first error
	for index, h := range v.archives {
		if h.c != nil {
			if err := h.c.Close(); err != nil && first == nil {
				first = err
			}
		}
		delete(v.archives, index)
	}
	for _, c := range v.closers {
		if err := c.Close(); err != nil && first == nil {
			first = err
		}
	}
	v.closers = nil
	return first
}

func cleanName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = path.Clean(name)
	name = strings.TrimPrefix(name, "/")
	if name == "." {
		return "."
	}
	return name
}

func cloneEntry(e Entry) Entry {
	e.PreloadBytes = cloneBytes(e.PreloadBytes)
	return e
}

func cloneBytes(b []byte) []byte {
	if b == nil {
		return nil
	}
	return bytes.Clone(b)
}
