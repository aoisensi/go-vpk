// Package vpk reads, edits, and writes Valve VPK archives.
//
// A VPK value is also an fs.FS, so callers can use the standard io/fs helpers
// to read files, stat entries, and list directories.
package vpk
