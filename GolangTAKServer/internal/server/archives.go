package server

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"io"
	"math"
)

// The end of a ZIP archive, which tells where the list of its files starts, with a second form for archives with more than 65,535 files or 4 GB.
const (
	zipEndMark          = "PK\x05\x06"
	zipEndBytes         = 22
	zipCountOffset      = 10
	zipLengthOffset     = 12
	zipStartOffset      = 16
	zipLongestComment   = math.MaxUint16
	largeZipLocator     = "PK\x06\x07"
	largeZipLocatorSize = 20
	largeZipEndOffset   = 8
	largeZipEndBytes    = 56
	largeZipLength      = 40
	largeZipStart       = 48
	// archiveListFactor is how much larger the list of files in an archive is in memory.
	archiveListFactor = 8
)

// openArchive opens an archive and holds memory for the list of its files.
func (m *requestMemory) openArchive(archive io.ReaderAt, size int64) (*zip.Reader, error) {
	if err := m.findMore(archiveListBytes(archive, size) * archiveListFactor); err != nil {
		return nil, err
	}
	return zip.NewReader(archive, size)
}

// archiveListBytes is how long the list of files in an archive can be at most, whatever length it claims to have, or the whole archive when that cannot be told.
func archiveListBytes(archive io.ReaderAt, size int64) int64 {
	tail := make([]byte, min(size, zipEndBytes+zipLongestComment+largeZipLocatorSize))
	if n, _ := archive.ReadAt(tail, size-int64(len(tail))); n < len(tail) {
		return size
	}
	at := bytes.LastIndex(tail, []byte(zipEndMark))
	if at < 0 || at+zipEndBytes > len(tail) {
		return size
	}
	end := tail[at:]
	count := binary.LittleEndian.Uint16(end[zipCountOffset:])
	length, start := binary.LittleEndian.Uint32(end[zipLengthOffset:]), binary.LittleEndian.Uint32(end[zipStartOffset:])
	endsAt := size - int64(len(tail)) + int64(at)
	if count == math.MaxUint16 || length == math.MaxUint32 || start == math.MaxUint32 {
		return largeArchiveListBytes(archive, size, endsAt, tail[:at])
	}
	return listBytes(size, endsAt, uint64(length), uint64(start))
}

// largeArchiveListBytes does the same for the second form of the end, which is found through a mark right before the first one.
func largeArchiveListBytes(archive io.ReaderAt, size, endsAt int64, before []byte) int64 {
	if len(before) < largeZipLocatorSize {
		return size
	}
	locator := before[len(before)-largeZipLocatorSize:]
	if !bytes.HasPrefix(locator, []byte(largeZipLocator)) {
		return size
	}
	at := binary.LittleEndian.Uint64(locator[largeZipEndOffset:])
	if at > uint64(size) {
		return size
	}
	end := make([]byte, largeZipEndBytes)
	if n, _ := archive.ReadAt(end, int64(at)); n < len(end) {
		return size
	}
	return listBytes(size, endsAt, binary.LittleEndian.Uint64(end[largeZipLength:]), binary.LittleEndian.Uint64(end[largeZipStart:]))
}

// listBytes takes the longer one of the claimed length and the distance from the claimed start, because an archive is read from there up to its end.
func listBytes(size, endsAt int64, length, start uint64) int64 {
	if start > uint64(endsAt) || length > uint64(endsAt) {
		return size
	}
	return max(int64(length), endsAt-int64(start))
}
