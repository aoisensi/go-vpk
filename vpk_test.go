package vpk

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestGlob(t *testing.T) {
	pkg := New()
	for _, name := range []string{"a/z.txt", "a/b.txt", "a/sub/c.txt", "a/[x].txt", "a.txt"} {
		if err := pkg.Add(name, strings.NewReader("")); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		pattern string
		want    []string
	}{
		{".", []string{"."}},
		{"*", []string{"a", "a.txt"}},
		{"a/*", []string{"a/[x].txt", "a/b.txt", "a/sub", "a/z.txt"}},
		{"a/*.txt", []string{"a/[x].txt", "a/b.txt", "a/z.txt"}},
		{"*/sub/?.txt", []string{"a/sub/c.txt"}},
		{`a/\[x\].txt`, []string{"a/[x].txt"}},
		{"missing/*", nil},
	} {
		got, err := fs.Glob(pkg, tt.pattern)
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("Glob(%q) = %q, %v; want %q", tt.pattern, got, err, tt.want)
		}
	}
	if _, err := fs.Glob(New(), "missing/["); !errors.Is(err, path.ErrBadPattern) {
		t.Errorf("Glob with malformed pattern = %v; want %v", err, path.ErrBadPattern)
	}
}

func TestCreateOpenReadFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pak01_dir.vpk")

	pkg := New()
	if err := pkg.Add("scripts/items.txt", bytes.NewBufferString("hello")); err != nil {
		t.Fatal(err)
	}
	if err := pkg.Add("materials/foo.vmt", bytes.NewBufferString("world")); err != nil {
		t.Fatal(err)
	}
	if err := Create(path, pkg); err != nil {
		t.Fatal(err)
	}

	got, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()

	data, err := fs.ReadFile(got, "scripts/items.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "hello" {
		t.Fatalf("ReadFile = %q", data)
	}

	entries, err := fs.ReadDir(got, ".")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("root entries = %d", len(entries))
	}
}

func TestOpenFS(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pak01_dir.vpk")

	pkg := New()
	if err := pkg.Add("a/b.txt", bytes.NewBufferString("from fs")); err != nil {
		t.Fatal(err)
	}
	if err := Create(path, pkg); err != nil {
		t.Fatal(err)
	}

	got, err := OpenFS(os.DirFS(dir), "pak01_dir.vpk")
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()

	data, err := fs.ReadFile(got, "a/b.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "from fs" {
		t.Fatalf("ReadFile = %q", data)
	}
}

func TestOpenUsesDirName(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pak01_dir.vpk")

	pkg := New()
	if err := pkg.Add("a.txt", bytes.NewBufferString("x")); err != nil {
		t.Fatal(err)
	}
	if err := Create(path, pkg); err != nil {
		t.Fatal(err)
	}

	got, err := Open(filepath.Join(dir, "pak01.vpk"))
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()

	data, err := fs.ReadFile(got, "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "x" {
		t.Fatalf("ReadFile = %q", data)
	}
}

func TestAddFS(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "scripts"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scripts", "items.txt"), []byte("items"), 0644); err != nil {
		t.Fatal(err)
	}

	pkg := New()
	if err := pkg.AddFS(os.DirFS(dir), "."); err != nil {
		t.Fatal(err)
	}

	data, err := fs.ReadFile(pkg, "scripts/items.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "items" {
		t.Fatalf("ReadFile = %q", data)
	}
}

func TestEditOperations(t *testing.T) {
	pkg := New()

	if err := pkg.Add("dir\\a.txt", bytes.NewBufferString("a")); err != nil {
		t.Fatal(err)
	}
	if err := pkg.Add("dir/a.txt", bytes.NewBufferString("duplicate")); !errors.Is(err, ErrExist) {
		t.Fatalf("Add duplicate error = %v", err)
	}
	if err := pkg.Put("dir/a.txt", bytes.NewBufferString("new")); err != nil {
		t.Fatal(err)
	}
	data, err := fs.ReadFile(pkg, "dir/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "new" {
		t.Fatalf("ReadFile after Put = %q", data)
	}

	if err := pkg.Rename("dir/a.txt", "dir/b.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Stat(pkg, "dir/a.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("old Stat error = %v", err)
	}
	if data, err := fs.ReadFile(pkg, "dir/b.txt"); err != nil || string(data) != "new" {
		t.Fatalf("renamed ReadFile = %q, %v", data, err)
	}

	if err := pkg.Delete("dir/b.txt"); err != nil {
		t.Fatal(err)
	}
	if err := pkg.Delete("dir/b.txt"); !errors.Is(err, ErrNotExist) {
		t.Fatalf("Delete missing error = %v", err)
	}
	if got := pkg.Entries(); len(got) != 0 {
		t.Fatalf("Entries after Delete = %v", got)
	}
}

func TestClearAndInvalidAdd(t *testing.T) {
	pkg := New()
	if err := pkg.Add("a.txt", bytes.NewBufferString("a")); err != nil {
		t.Fatal(err)
	}
	if err := pkg.Clear(); err != nil {
		t.Fatal(err)
	}
	if got := pkg.Entries(); len(got) != 0 {
		t.Fatalf("Entries after Clear = %v", got)
	}

	for _, name := range []string{"", ".", "dir/"} {
		if err := pkg.Add(name, bytes.NewBufferString("x")); !errors.Is(err, fs.ErrInvalid) {
			t.Fatalf("Add(%q) error = %v", name, err)
		}
	}
}

func TestReadDirStatAndDirFile(t *testing.T) {
	pkg := New()
	if err := pkg.Add("root.txt", bytes.NewBufferString("root")); err != nil {
		t.Fatal(err)
	}
	if err := pkg.Add("a/b.txt", bytes.NewBufferString("b")); err != nil {
		t.Fatal(err)
	}
	if err := pkg.Add("a/c.txt", bytes.NewBufferString("cc")); err != nil {
		t.Fatal(err)
	}

	info, err := fs.Stat(pkg, "a")
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsDir() || info.Name() != "a" {
		t.Fatalf("dir info = %#v", info)
	}
	info, err = fs.Stat(pkg, "a/c.txt")
	if err != nil {
		t.Fatal(err)
	}
	if info.IsDir() || info.Size() != 2 {
		t.Fatalf("file info = %#v", info)
	}

	entries, err := fs.ReadDir(pkg, ".")
	if err != nil {
		t.Fatal(err)
	}
	if names := dirEntryNames(entries); !reflect.DeepEqual(names, []string{"a", "root.txt"}) {
		t.Fatalf("root names = %v", names)
	}

	f, err := pkg.Open("a")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rdf, ok := f.(fs.ReadDirFile)
	if !ok {
		t.Fatalf("dir file does not implement fs.ReadDirFile")
	}
	first, err := rdf.ReadDir(1)
	if err != nil {
		t.Fatal(err)
	}
	second, err := rdf.ReadDir(1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rdf.ReadDir(1); !errors.Is(err, io.EOF) {
		t.Fatalf("ReadDir EOF error = %v", err)
	}
	if names := dirEntryNames(append(first, second...)); !reflect.DeepEqual(names, []string{"b.txt", "c.txt"}) {
		t.Fatalf("chunked names = %v", names)
	}

	if _, err := f.Read(make([]byte, 1)); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("read dir error = %v", err)
	}
}

func TestSave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pak01_dir.vpk")

	pkg := New()
	if err := pkg.Add("a.txt", bytes.NewBufferString("old")); err != nil {
		t.Fatal(err)
	}
	if err := Create(path, pkg); err != nil {
		t.Fatal(err)
	}

	got, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := got.Put("a.txt", bytes.NewBufferString("new")); err != nil {
		t.Fatal(err)
	}
	if err := got.Save(); err != nil {
		t.Fatal(err)
	}
	got.Close()

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	data, err := fs.ReadFile(reopened, "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "new" {
		t.Fatalf("ReadFile = %q", data)
	}
}

func TestVersion2CreateOpenSave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pak01_dir.vpk")

	pkg := New()
	if err := pkg.Add("a.txt", bytes.NewBufferString("v2")); err != nil {
		t.Fatal(err)
	}
	if err := Create(path, pkg, WithVersion(Version2)); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := binary.LittleEndian.Uint32(raw[4:8]); got != uint32(Version2) {
		t.Fatalf("version = %d", got)
	}
	if got := binary.LittleEndian.Uint32(raw[12:16]); got == 0 {
		t.Fatalf("file data section size = %d", got)
	}

	got, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := fs.ReadFile(got, "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "v2" {
		t.Fatalf("ReadFile = %q", data)
	}
	if err := got.Put("a.txt", bytes.NewBufferString("saved")); err != nil {
		t.Fatal(err)
	}
	if err := got.Save(); err != nil {
		t.Fatal(err)
	}
	got.Close()

	raw, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := binary.LittleEndian.Uint32(raw[4:8]); got != uint32(Version2) {
		t.Fatalf("saved version = %d", got)
	}
}

func TestVerifyCRC(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pak01_dir.vpk")

	pkg := New()
	if err := pkg.Add("a.txt", bytes.NewBufferString("hello")); err != nil {
		t.Fatal(err)
	}
	if err := Create(path, pkg); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-1] ^= 0xff
	if err := os.WriteFile(path, raw, 0644); err != nil {
		t.Fatal(err)
	}

	unchecked, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.ReadFile(unchecked, "a.txt"); err != nil {
		t.Fatal(err)
	}
	unchecked.Close()

	checked, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer checked.Close()
	checked.SetVerifyCRC(true)
	if !checked.VerifyCRC() {
		t.Fatal("VerifyCRC = false")
	}

	_, err = fs.ReadFile(checked, "a.txt")
	var checksumErr ChecksumError
	if !errors.As(err, &checksumErr) {
		t.Fatalf("ReadFile error = %v", err)
	}

	checked.SetVerifyCRC(false)
	if _, err := fs.ReadFile(checked, "a.txt"); err != nil {
		t.Fatal(err)
	}
}

func TestReaderReadNoSavePath(t *testing.T) {
	var buf bytes.Buffer
	pkg := New()
	if err := pkg.Add("a.txt", bytes.NewBufferString("x")); err != nil {
		t.Fatal(err)
	}
	if err := NewWriter(&buf).Write(pkg); err != nil {
		t.Fatal(err)
	}

	got, err := NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len())).Read()
	if err != nil {
		t.Fatal(err)
	}
	if err := got.Save(); err != ErrNoSavePath {
		t.Fatalf("Save error = %v", err)
	}
}

func TestReaderRejectsInvalidHeaders(t *testing.T) {
	tests := []struct {
		name string
		raw  []byte
	}{
		{
			name: "bad signature",
			raw:  headerBytes(0, version1, 0),
		},
		{
			name: "bad version",
			raw:  headerBytes(signature, 99, 0),
		},
		{
			name: "oversized tree",
			raw:  headerBytes(signature, version1, 1),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewReader(bytes.NewReader(tt.raw), int64(len(tt.raw))).Read()
			if err == nil {
				t.Fatal("Read succeeded")
			}
		})
	}
}

func TestWriterErrors(t *testing.T) {
	pkg := New()
	if err := pkg.Add("a.txt", bytes.NewBufferString("a")); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	w := NewWriter(&buf, WithVersion(Version(99)))
	if err := w.Write(pkg); err == nil {
		t.Fatal("Write with bad version succeeded")
	}

	w = NewWriter(&buf)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w.Write(pkg); !errors.Is(err, ErrClosed) {
		t.Fatalf("Write after Close error = %v", err)
	}
}

func TestOpenFSUsesDirName(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pak01_dir.vpk")

	pkg := New()
	if err := pkg.Add("a.txt", strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	if err := Create(path, pkg); err != nil {
		t.Fatal(err)
	}

	got, err := OpenFS(os.DirFS(dir), "pak01.vpk")
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()

	data, err := fs.ReadFile(got, "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "x" {
		t.Fatalf("ReadFile = %q", data)
	}
}

func dirEntryNames(entries []fs.DirEntry) []string {
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func headerBytes(sig, version, treeSize uint32) []byte {
	var buf [12]byte
	binary.LittleEndian.PutUint32(buf[0:4], sig)
	binary.LittleEndian.PutUint32(buf[4:8], version)
	binary.LittleEndian.PutUint32(buf[8:12], treeSize)
	return buf[:]
}
