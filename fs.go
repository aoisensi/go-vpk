package vpk

import (
	"bytes"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
)

var (
	_ fs.FS         = (*VPK)(nil)
	_ fs.ReadFileFS = (*VPK)(nil)
	_ fs.ReadDirFS  = (*VPK)(nil)
	_ fs.StatFS     = (*VPK)(nil)
	_ fs.GlobFS     = (*VPK)(nil)
)

// Open opens a file or directory from the VPK.
func (v *VPK) Open(name string) (fs.File, error) {
	name = cleanName(name)
	if name == "." {
		return v.openDir(".")
	}
	if st, ok := v.entry(name); ok {
		data, err := v.readEntryData(st)
		if err != nil {
			return nil, err
		}
		return &memFile{
			reader: bytes.NewReader(data),
			info:   fileInfo{name: path.Base(name), size: int64(len(data))},
		}, nil
	}
	if v.hasDir(name) {
		return v.openDir(name)
	}
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

// ReadFile reads a file from the VPK.
func (v *VPK) ReadFile(name string) ([]byte, error) {
	f, err := v.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if rf, ok := f.(interface{ ReadAll() ([]byte, error) }); ok {
		return rf.ReadAll()
	}
	return io.ReadAll(f)
}

// ReadDir reads a directory from the VPK.
func (v *VPK) ReadDir(name string) ([]fs.DirEntry, error) {
	name = cleanName(name)
	entries := v.dirEntries(name)
	if entries == nil && name != "." {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrNotExist}
	}
	return entries, nil
}

// Glob returns the names of files and directories matching pattern.
// The pattern syntax is the same as in path.Match.
func (v *VPK) Glob(pattern string) ([]string, error) {
	if _, err := path.Match(pattern, ""); err != nil {
		return nil, err
	}
	if pattern == "." {
		return []string{"."}, nil
	}

	v.mu.RLock()
	defer v.mu.RUnlock()
	if v.closed {
		return nil, nil
	}

	matched := make(map[string]struct{})
	for _, name := range v.order {
		if !fs.ValidPath(name) || name == "." {
			continue
		}
		// VPK stores only files. Each slash also marks an implicit directory.
		for candidate := name; ; {
			if ok, _ := path.Match(pattern, candidate); ok {
				matched[candidate] = struct{}{}
			}
			slash := strings.LastIndexByte(candidate, '/')
			if slash < 0 {
				break
			}
			candidate = candidate[:slash]
		}
	}
	var matches []string
	for name := range matched {
		matches = append(matches, name)
	}
	sort.Strings(matches)
	return matches, nil
}

// Stat returns file or directory information for name.
func (v *VPK) Stat(name string) (fs.FileInfo, error) {
	name = cleanName(name)
	if name == "." {
		return fileInfo{name: ".", isDir: true}, nil
	}
	if st, ok := v.entry(name); ok {
		size := int64(len(st.entry.PreloadBytes)) + int64(st.entry.Size)
		if st.data != nil {
			size = int64(len(st.data))
		}
		return fileInfo{name: path.Base(name), size: size}, nil
	}
	if v.hasDir(name) {
		return fileInfo{name: path.Base(name), isDir: true}, nil
	}
	return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrNotExist}
}

func (v *VPK) openDir(name string) (fs.File, error) {
	entries := v.dirEntries(name)
	if entries == nil && name != "." {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return &dirFile{
		info:    fileInfo{name: path.Base(name), isDir: true},
		entries: entries,
	}, nil
}

func (v *VPK) hasDir(name string) bool {
	return v.dirEntries(name) != nil
}

func (v *VPK) dirEntries(dir string) []fs.DirEntry {
	v.mu.RLock()
	defer v.mu.RUnlock()
	if v.closed {
		return nil
	}
	children := map[string]dirEntry{}
	prefix := ""
	if dir != "." {
		prefix = strings.TrimSuffix(dir, "/") + "/"
	}
	for _, name := range v.order {
		if prefix != "" && !strings.HasPrefix(name, prefix) {
			continue
		}
		rel := strings.TrimPrefix(name, prefix)
		if rel == "" || strings.HasPrefix(rel, "../") {
			continue
		}
		part, rest, _ := strings.Cut(rel, "/")
		if part == "" {
			continue
		}
		if rest == "" {
			st := v.entries[name]
			size := int64(len(st.entry.PreloadBytes)) + int64(st.entry.Size)
			if st.data != nil {
				size = int64(len(st.data))
			}
			children[part] = dirEntry{info: fileInfo{name: part, size: size}}
		} else {
			children[part] = dirEntry{info: fileInfo{name: part, isDir: true}}
		}
	}
	if len(children) == 0 {
		return nil
	}
	names := make([]string, 0, len(children))
	for name := range children {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]fs.DirEntry, 0, len(names))
	for _, name := range names {
		out = append(out, children[name])
	}
	return out
}

type memFile struct {
	reader *bytes.Reader
	info   fileInfo
}

func (f *memFile) Stat() (fs.FileInfo, error) {
	return f.info, nil
}

func (f *memFile) Read(p []byte) (int, error) {
	return f.reader.Read(p)
}

func (f *memFile) Close() error {
	return nil
}

func (f *memFile) ReadAll() ([]byte, error) {
	remaining := f.reader.Len()
	data := make([]byte, remaining)
	_, err := io.ReadFull(f.reader, data)
	return data, err
}

type dirFile struct {
	info    fileInfo
	entries []fs.DirEntry
	offset  int
}

func (f *dirFile) Stat() (fs.FileInfo, error) {
	return f.info, nil
}

func (f *dirFile) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: f.info.name, Err: fs.ErrInvalid}
}

func (f *dirFile) Close() error {
	return nil
}

func (f *dirFile) ReadDir(n int) ([]fs.DirEntry, error) {
	if n <= 0 {
		out := append([]fs.DirEntry(nil), f.entries[f.offset:]...)
		f.offset = len(f.entries)
		return out, nil
	}
	if f.offset >= len(f.entries) {
		return nil, io.EOF
	}
	end := f.offset + n
	if end > len(f.entries) {
		end = len(f.entries)
	}
	out := append([]fs.DirEntry(nil), f.entries[f.offset:end]...)
	f.offset = end
	return out, nil
}
