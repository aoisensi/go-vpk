package vpk

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// Create writes v to path as a new VPK directory archive.
func Create(path string, v *VPK, opts ...CreateOption) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := NewWriter(f, opts...)
	if err := w.Write(v); err != nil {
		return err
	}
	return w.Close()
}

// Writer writes VPK archives to an io.Writer.
type Writer struct {
	w      io.Writer
	opts   createOptions
	closed bool
}

// NewWriter returns a writer that serializes VPK values to w.
func NewWriter(w io.Writer, opts ...CreateOption) *Writer {
	wo := createOptions{}
	for _, opt := range opts {
		opt(&wo)
	}
	return &Writer{w: w, opts: wo}
}

// Write serializes v to the underlying writer.
func (w *Writer) Write(v *VPK) error {
	if w.closed {
		return ErrClosed
	}
	files, err := materialize(v)
	if err != nil {
		return err
	}
	return writePackedFiles(w.w, files, w.opts.versionFor(v))
}

func writePackedFiles(w io.Writer, files []packedFile, version Version) error {
	tree, data, err := buildArchive(files)
	if err != nil {
		return err
	}
	switch version {
	case Version1, Version2:
	default:
		return fmt.Errorf("vpk: unsupported version %d", version)
	}
	if len(tree) > int(^uint32(0)) {
		return fmt.Errorf("vpk: tree too large")
	}
	if len(data) > int(^uint32(0)) {
		return fmt.Errorf("vpk: data too large")
	}
	var header [28]byte
	binary.LittleEndian.PutUint32(header[0:4], signature)
	binary.LittleEndian.PutUint32(header[4:8], uint32(version))
	binary.LittleEndian.PutUint32(header[8:12], uint32(len(tree)))
	size := 12
	if version == Version2 {
		binary.LittleEndian.PutUint32(header[12:16], uint32(len(data)))
		size = 28
	}
	if _, err := w.Write(header[:size]); err != nil {
		return err
	}
	if _, err := w.Write(tree); err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// Close closes the underlying writer when it implements io.Closer.
func (w *Writer) Close() error {
	w.closed = true
	if c, ok := w.w.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

type packedFile struct {
	name string
	data []byte
	crc  uint32
}

func materialize(v *VPK) ([]packedFile, error) {
	entries := v.Entries()
	files := make([]packedFile, 0, len(entries))
	for _, e := range entries {
		st, ok := v.entry(e.Name)
		if !ok {
			continue
		}
		data, err := v.readEntryData(st)
		if err != nil {
			return nil, err
		}
		files = append(files, packedFile{
			name: e.Name,
			data: data,
			crc:  crc32Bytes(data),
		})
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].name < files[j].name
	})
	return files, nil
}

func buildArchive(files []packedFile) ([]byte, []byte, error) {
	type treeEntry struct {
		base string
		file packedFile
		off  uint32
	}
	type dirGroup map[string][]treeEntry
	type extGroup map[string]dirGroup

	groups := extGroup{}
	var data bytes.Buffer
	for _, f := range files {
		if len(f.data) > int(^uint32(0)) {
			return nil, nil, fmt.Errorf("vpk: file too large: %s", f.name)
		}
		if data.Len() > int(^uint32(0)) {
			return nil, nil, fmt.Errorf("vpk: data too large")
		}
		dir, base, ext := splitEntryName(f.name)
		if groups[ext] == nil {
			groups[ext] = dirGroup{}
		}
		groups[ext][dir] = append(groups[ext][dir], treeEntry{
			base: base,
			file: f,
			off:  uint32(data.Len()),
		})
		data.Write(f.data)
	}

	var tree bytes.Buffer
	exts := sortedKeys(groups)
	for _, ext := range exts {
		writeCString(&tree, ext)
		dirs := groups[ext]
		dirNames := sortedKeys(dirs)
		for _, dir := range dirNames {
			writeCString(&tree, dir)
			entries := dirs[dir]
			sort.Slice(entries, func(i, j int) bool {
				return entries[i].base < entries[j].base
			})
			for _, e := range entries {
				writeCString(&tree, e.base)
				writeEntry(&tree, e)
			}
			tree.WriteByte(0)
		}
		tree.WriteByte(0)
	}
	tree.WriteByte(0)
	return tree.Bytes(), data.Bytes(), nil
}

func writeEntry(w *bytes.Buffer, e struct {
	base string
	file packedFile
	off  uint32
}) {
	var fixed [18]byte
	binary.LittleEndian.PutUint32(fixed[0:4], e.file.crc)
	binary.LittleEndian.PutUint16(fixed[4:6], 0)
	binary.LittleEndian.PutUint16(fixed[6:8], dirArchiveID)
	binary.LittleEndian.PutUint32(fixed[8:12], e.off)
	binary.LittleEndian.PutUint32(fixed[12:16], uint32(len(e.file.data)))
	binary.LittleEndian.PutUint16(fixed[16:18], entryTerminator)
	w.Write(fixed[:])
}

func writeCString(w *bytes.Buffer, s string) {
	w.WriteString(s)
	w.WriteByte(0)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

type saveSource interface {
	Save(*VPK) error
}

type fileSource struct {
	path string
}

func (s fileSource) Save(v *VPK) error {
	files, err := materialize(v)
	if err != nil {
		return err
	}
	v.replaceWithPackedFiles(files)
	if err := v.closeSources(); err != nil {
		return err
	}

	dir := filepath.Dir(s.path)
	tmp, err := os.CreateTemp(dir, ".vpk-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if err := writePackedFiles(tmp, files, createOptions{}.versionFor(v)); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}
