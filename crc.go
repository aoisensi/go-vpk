package vpk

import (
	"fmt"
	"hash/crc32"
)

// ChecksumError is returned when CRC verification fails while reading a file.
type ChecksumError struct {
	Name     string
	Expected uint32
	Actual   uint32
}

func (e ChecksumError) Error() string {
	return fmt.Sprintf("vpk: checksum mismatch for %s: expected %#08x, got %#08x", e.Name, e.Expected, e.Actual)
}

func crc32Bytes(data []byte) uint32 {
	return crc32.ChecksumIEEE(data)
}
