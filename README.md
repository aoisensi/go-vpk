# go-vpk

Go library for reading, editing, and writing Valve VPK archives.

This project was built with OpenAI Codex.

The package centers on `*vpk.VPK`: open an archive, use it as an `fs.FS`,
modify entries, then either save back to the original path or create a new VPK.

## Install

```sh
go get github.com/aoisensi/go-vpk
```

## Read

```go
pkg, err := vpk.Open("pak01.vpk")
if err != nil {
	return err
}
defer pkg.Close()

data, err := fs.ReadFile(pkg, "scripts/items/items_game.txt")
```

`Open` accepts either `pak01.vpk` or `pak01_dir.vpk`. Sub archives such as
`pak01_000.vpk` are opened lazily when file data is read.

CRC32 verification is optional and happens when file data is read.

```go
pkg.SetVerifyCRC(true)
```

## Read From `io.ReaderAt`

```go
pkg, err := vpk.NewReader(readerAt, size).Read()
if err != nil {
	return err
}
```

`NewReader(...).Read()` parses the directory tree and returns a `*VPK`. Because
this path does not know the original filename, `pkg.Save()` returns
`vpk.ErrNoSavePath` unless the package was opened with `vpk.Open`.

## Use As `fs.FS`

```go
entries, err := fs.ReadDir(pkg, "materials")
file, err := pkg.Open("materials/example.vmt")
info, err := fs.Stat(pkg, "scripts/items/items_game.txt")
matches, err := fs.Glob(pkg, "materials/*.vmt")
```

`VPK` implements:

- `fs.FS`
- `fs.ReadFileFS`
- `fs.ReadDirFS`
- `fs.StatFS`
- `fs.GlobFS`

## Create

```go
pkg := vpk.New()

err := pkg.Add("scripts/example.txt", strings.NewReader("hello"))
if err != nil {
	return err
}

err = vpk.Create("pak01_dir.vpk", pkg)
```

To write a VPK v2 directory archive:

```go
err := vpk.Create("pak01_dir.vpk", pkg, vpk.WithVersion(vpk.Version2))
```

You can also add every file from an `fs.FS`.

```go
pkg := vpk.New()
err := pkg.AddFS(os.DirFS("assets"), ".")
```

## Edit And Save

```go
pkg, err := vpk.Open("pak01_dir.vpk")
if err != nil {
	return err
}
defer pkg.Close()

pkg.Delete("scripts/old.txt")
pkg.Put("scripts/new.txt", strings.NewReader("updated"))

err = pkg.Save()
```

`Save` overwrites the path used by `Open`. To write to a different path, use
`Create`.

```go
err := vpk.Create("pak01_copy_dir.vpk", pkg)
```

## Current Scope

- Reads VPK v1 and v2 directory archives.
- Lazily opens numbered sub archives when file data is needed.
- Writes a single `_dir.vpk` archive containing all file data.
- Writes v1 by default, or v2 with `WithVersion(Version2)`.
- Supports basic in-memory editing with `Add`, `Put`, `Delete`, `Rename`, and
  `Clear`.

## License

MIT
