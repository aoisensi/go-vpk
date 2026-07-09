package vpk

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
)

// Reader reads a VPK directory archive from an io.ReaderAt.
type Reader struct {
	r    io.ReaderAt
	size int64
	opts readerOptions
}

// NewReader returns a Reader for a VPK directory archive.
func NewReader(r io.ReaderAt, size int64, opts ...ReaderOption) *Reader {
	ro := readerOptions{}
	for _, opt := range opts {
		opt(&ro)
	}
	return &Reader{r: r, size: size, opts: ro}
}

// Read parses the directory tree and returns an editable VPK.
func (r *Reader) Read() (*VPK, error) {
	header, err := readHeader(r.r)
	if err != nil {
		return nil, err
	}
	headerSize := headerSize(header.Version)
	if headerSize < 0 {
		return nil, fmt.Errorf("vpk: unsupported version %d", header.Version)
	}
	if r.size < int64(headerSize) || uint64(header.TreeSize) > uint64(r.size-int64(headerSize)) {
		return nil, fmt.Errorf("vpk: tree size %d exceeds archive size", header.TreeSize)
	}

	tree := make([]byte, header.TreeSize)
	if _, err := r.r.ReadAt(tree, int64(headerSize)); err != nil {
		return nil, err
	}

	v := New()
	v.header = header
	v.resolver = r.opts.resolver
	v.source = r.opts.source
	v.dirReader = r.r
	v.dataOffset = int64(headerSize) + int64(header.TreeSize)

	if err := v.readTree(bytes.NewReader(tree)); err != nil {
		return nil, err
	}
	return v, nil
}

func readHeader(r io.ReaderAt) (Header, error) {
	var base [12]byte
	if _, err := r.ReadAt(base[:], 0); err != nil {
		return Header{}, err
	}
	h := Header{
		Signature: binary.LittleEndian.Uint32(base[0:4]),
		Version:   binary.LittleEndian.Uint32(base[4:8]),
		TreeSize:  binary.LittleEndian.Uint32(base[8:12]),
	}
	if h.Signature != signature {
		return Header{}, fmt.Errorf("vpk: invalid signature %#x", h.Signature)
	}
	switch h.Version {
	case version1:
		return h, nil
	case version2:
		var ext [16]byte
		if _, err := r.ReadAt(ext[:], 12); err != nil {
			return Header{}, err
		}
		h.FileDataSectionSize = binary.LittleEndian.Uint32(ext[0:4])
		h.ArchiveMD5SectionSize = binary.LittleEndian.Uint32(ext[4:8])
		h.OtherMD5SectionSize = binary.LittleEndian.Uint32(ext[8:12])
		h.SignatureSectionSize = binary.LittleEndian.Uint32(ext[12:16])
		return h, nil
	default:
		return Header{}, fmt.Errorf("vpk: unsupported version %d", h.Version)
	}
}

func headerSize(version uint32) int {
	switch version {
	case version1:
		return 12
	case version2:
		return 28
	default:
		return -1
	}
}

func (v *VPK) readTree(r *bytes.Reader) error {
	for {
		ext, err := readCString(r)
		if err != nil {
			return err
		}
		if ext == "" {
			break
		}
		for {
			dir, err := readCString(r)
			if err != nil {
				return err
			}
			if dir == "" {
				break
			}
			for {
				base, err := readCString(r)
				if err != nil {
					return err
				}
				if base == "" {
					break
				}
				e, err := readEntry(r)
				if err != nil {
					return err
				}
				name := entryName(dir, base, ext)
				e.Name = name
				if err := v.putEntry(e, nil, false); err != nil {
					return err
				}
			}
		}
	}
	sort.Slice(v.order, func(i, j int) bool {
		return v.order[i] < v.order[j]
	})
	return nil
}

func readEntry(r *bytes.Reader) (Entry, error) {
	var fixed [18]byte
	if _, err := io.ReadFull(r, fixed[:]); err != nil {
		return Entry{}, err
	}
	preloadSize := binary.LittleEndian.Uint16(fixed[4:6])
	e := Entry{
		CRC32:        binary.LittleEndian.Uint32(fixed[0:4]),
		ArchiveIndex: binary.LittleEndian.Uint16(fixed[6:8]),
		Offset:       binary.LittleEndian.Uint32(fixed[8:12]),
		Size:         binary.LittleEndian.Uint32(fixed[12:16]),
	}
	if binary.LittleEndian.Uint16(fixed[16:18]) != entryTerminator {
		return Entry{}, fmt.Errorf("vpk: invalid entry terminator")
	}
	if preloadSize > 0 {
		e.PreloadBytes = make([]byte, preloadSize)
		if _, err := io.ReadFull(r, e.PreloadBytes); err != nil {
			return Entry{}, err
		}
	}
	return e, nil
}

func readCString(r *bytes.Reader) (string, error) {
	var b []byte
	for {
		c, err := r.ReadByte()
		if err != nil {
			return "", err
		}
		if c == 0 {
			return string(b), nil
		}
		b = append(b, c)
	}
}

func entryName(dir, base, ext string) string {
	name := base
	if ext != " " {
		name += "." + ext
	}
	if dir != " " {
		name = dir + "/" + name
	}
	return cleanName(name)
}

func splitEntryName(name string) (dir, base, ext string) {
	name = cleanName(name)
	dir, file := path.Split(name)
	dir = strings.TrimSuffix(dir, "/")
	if dir == "" {
		dir = " "
	}
	ext = path.Ext(file)
	if ext == "" {
		return dir, file, " "
	}
	return dir, strings.TrimSuffix(file, ext), strings.TrimPrefix(ext, ".")
}
