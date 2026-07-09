package vpk

import "errors"

var (
	// ErrClosed is returned when an operation uses a closed VPK or Writer.
	ErrClosed = errors.New("vpk: closed")
	// ErrExist is returned when adding an entry that already exists.
	ErrExist = errors.New("vpk: file already exists")
	// ErrNoSavePath is returned when Save is called for a VPK without an
	// original filesystem path.
	ErrNoSavePath = errors.New("vpk: no save path")
	// ErrNotExist is returned when an entry does not exist.
	ErrNotExist = errors.New("vpk: file does not exist")
)
