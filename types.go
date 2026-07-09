package vpk

import (
	"io"
	"io/fs"
	"time"
)

const (
	signature       uint32 = 0x55aa1234
	version1        uint32 = 1
	version2        uint32 = 2
	dirArchiveID    uint16 = 0x7fff
	entryTerminator uint16 = 0xffff
)

// Version is a VPK directory archive format version.
type Version uint32

const (
	// Version1 is the original VPK directory format.
	Version1 Version = Version(version1)
	// Version2 is the extended VPK directory format with section sizes.
	Version2 Version = Version(version2)
)

// Header is the fixed VPK header parsed from a directory archive.
type Header struct {
	Signature             uint32
	Version               uint32
	TreeSize              uint32
	FileDataSectionSize   uint32
	ArchiveMD5SectionSize uint32
	OtherMD5SectionSize   uint32
	SignatureSectionSize  uint32
}

// Entry describes a file entry in a VPK directory tree.
type Entry struct {
	Name         string
	CRC32        uint32
	PreloadBytes []byte
	ArchiveIndex uint16
	Offset       uint32
	Size         uint32
}

// File is a named reader that can be used by helper code building a VPK.
type File struct {
	Name string
	Body io.Reader
}

// ArchiveResolver opens numbered sub archives referenced by directory entries.
type ArchiveResolver interface {
	OpenArchive(index uint16) (io.ReaderAt, io.Closer, int64, error)
}

// Option configures Open and OpenFS.
type Option func(*options)

type options struct {
	resolver ArchiveResolver
	source   saveSource
}

// WithArchiveResolver sets the resolver used to lazily open numbered sub
// archives while reading file contents.
func WithArchiveResolver(resolver ArchiveResolver) Option {
	return func(o *options) {
		o.resolver = resolver
	}
}

// ReaderOption configures Reader.
type ReaderOption func(*readerOptions)

type readerOptions struct {
	resolver ArchiveResolver
	source   saveSource
}

// WithReaderArchiveResolver sets the resolver used by the VPK returned from
// Reader.Read.
func WithReaderArchiveResolver(resolver ArchiveResolver) ReaderOption {
	return func(o *readerOptions) {
		o.resolver = resolver
	}
}

// EntryOption configures an entry added to a VPK.
type EntryOption func(*entryOptions)

type entryOptions struct{}

// CreateOption configures archive creation.
type CreateOption func(*createOptions)

type createOptions struct {
	version Version
}

// WithVersion sets the VPK version used when writing.
//
// Supported versions are Version1 and Version2.
func WithVersion(version Version) CreateOption {
	return func(o *createOptions) {
		o.version = version
	}
}

func (o createOptions) versionFor(v *VPK) Version {
	if o.version != 0 {
		return o.version
	}
	if v != nil && v.header.Version == version2 {
		return Version2
	}
	return Version1
}

type fileInfo struct {
	name  string
	size  int64
	mode  fs.FileMode
	isDir bool
}

func (i fileInfo) Name() string {
	return i.name
}

func (i fileInfo) Size() int64 {
	return i.size
}

func (i fileInfo) Mode() fs.FileMode {
	if i.isDir {
		return fs.ModeDir | 0555
	}
	if i.mode != 0 {
		return i.mode
	}
	return 0444
}

func (i fileInfo) ModTime() time.Time {
	return time.Time{}
}

func (i fileInfo) IsDir() bool {
	return i.isDir
}

func (i fileInfo) Sys() any {
	return nil
}

type dirEntry struct {
	info fileInfo
}

func (e dirEntry) Name() string {
	return e.info.name
}

func (e dirEntry) IsDir() bool {
	return e.info.isDir
}

func (e dirEntry) Type() fs.FileMode {
	return e.info.Mode().Type()
}

func (e dirEntry) Info() (fs.FileInfo, error) {
	return e.info, nil
}
