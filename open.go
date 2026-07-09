package vpk

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Open opens a VPK from a filesystem path.
//
// The path may point to either "name.vpk" or "name_dir.vpk". Numbered sub
// archives are opened lazily when their file data is read.
func Open(path string, opts ...Option) (*VPK, error) {
	o := options{}
	for _, opt := range opts {
		opt(&o)
	}
	f, err := os.Open(path)
	if err != nil {
		dirPath := dirPathFor(path)
		if dirPath == path {
			return nil, err
		}
		f, err = os.Open(dirPath)
		if err != nil {
			return nil, err
		}
		path = dirPath
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if o.resolver == nil {
		o.resolver = fileResolver{dirPath: path}
	}
	o.source = fileSource{path: path}
	v, err := NewReader(f, st.Size(), WithReaderArchiveResolver(o.resolver), withReaderSource(o.source)).Read()
	if err != nil {
		f.Close()
		return nil, err
	}
	v.closers = append(v.closers, f)
	return v, nil
}

// OpenFS opens a VPK directory archive from fsys.
//
// The opened file and any lazily opened sub archives must implement
// io.ReaderAt.
func OpenFS(fsys fs.FS, name string, opts ...Option) (*VPK, error) {
	o := options{}
	for _, opt := range opts {
		opt(&o)
	}
	f, err := fsys.Open(name)
	if err != nil {
		dirName := dirNameFor(name)
		if dirName == name {
			return nil, err
		}
		f, err = fsys.Open(dirName)
		if err != nil {
			return nil, err
		}
		name = dirName
	}
	ra, ok := f.(io.ReaderAt)
	if !ok {
		f.Close()
		return nil, fmt.Errorf("vpk: %s does not implement io.ReaderAt", name)
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if o.resolver == nil {
		o.resolver = fsResolver{fsys: fsys, dirName: name}
	}
	v, err := NewReader(ra, info.Size(), WithReaderArchiveResolver(o.resolver)).Read()
	if err != nil {
		f.Close()
		return nil, err
	}
	v.closers = append(v.closers, f)
	return v, nil
}

func withReaderSource(source saveSource) ReaderOption {
	return func(o *readerOptions) {
		o.source = source
	}
}

type fileResolver struct {
	dirPath string
}

func (r fileResolver) OpenArchive(index uint16) (io.ReaderAt, io.Closer, int64, error) {
	name := archivePath(r.dirPath, index)
	f, err := os.Open(name)
	if err != nil {
		return nil, nil, 0, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, 0, err
	}
	return f, f, st.Size(), nil
}

type fsResolver struct {
	fsys    fs.FS
	dirName string
}

func (r fsResolver) OpenArchive(index uint16) (io.ReaderAt, io.Closer, int64, error) {
	name := archiveFSName(r.dirName, index)
	f, err := r.fsys.Open(name)
	if err != nil {
		return nil, nil, 0, err
	}
	ra, ok := f.(io.ReaderAt)
	if !ok {
		f.Close()
		return nil, nil, 0, fmt.Errorf("vpk: %s does not implement io.ReaderAt", name)
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, 0, err
	}
	return ra, f, st.Size(), nil
}

func archivePath(dirPath string, index uint16) string {
	base := strings.TrimSuffix(dirPath, filepath.Ext(dirPath))
	base = strings.TrimSuffix(base, "_dir")
	return fmt.Sprintf("%s_%03d.vpk", base, index)
}

func dirPathFor(name string) string {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if strings.HasSuffix(base, "_dir") {
		return name
	}
	if ext == "" {
		ext = ".vpk"
	}
	return base + "_dir" + ext
}

func archiveFSName(dirName string, index uint16) string {
	base := strings.TrimSuffix(dirName, pathExt(dirName))
	base = strings.TrimSuffix(base, "_dir")
	return fmt.Sprintf("%s_%03d.vpk", base, index)
}

func dirNameFor(name string) string {
	ext := pathExt(name)
	base := strings.TrimSuffix(name, ext)
	if strings.HasSuffix(base, "_dir") {
		return name
	}
	if ext == "" {
		ext = ".vpk"
	}
	return base + "_dir" + ext
}

func pathExt(name string) string {
	i := strings.LastIndexByte(name, '.')
	if i < 0 {
		return ""
	}
	return name[i:]
}
