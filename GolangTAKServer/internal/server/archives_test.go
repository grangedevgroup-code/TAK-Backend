package server

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/memory"
)

// archiveOf returns an archive with this many empty files.
func archiveOf(t *testing.T, files int) []byte {
	t.Helper()
	entries := make([]zipEntry, files)
	for i := range entries {
		entries[i].Name = strconv.Itoa(i)
	}
	archive, err := buildZip(entries)
	if err != nil {
		t.Fatal(err)
	}
	return archive
}

func TestTheListOfFilesInAnArchiveNeedsMemory(t *testing.T) {
	archive := archiveOf(t, 5000)
	size := int64(len(archive))
	if list := archiveListBytes(strings.NewReader(string(archive)), size); list < 5000*46 || list >= size {
		t.Errorf("the list of files of an archive of %d bytes takes %d", size, list)
	}
	if list := archiveListBytes(strings.NewReader("no archive"), 10); list != 10 {
		t.Errorf("another file has a list of %d bytes", list)
	}
	used := &requestMemory{held: memory.Reading.Hold(false, nil)}
	defer used.held.Close()
	if zr, err := used.openArchive(strings.NewReader(string(archive)), size); err != nil || len(zr.File) != 5000 {
		t.Errorf("with enough memory the archive gave %v", err)
	}
	haveMemory(t, megabyte)
	if _, err := used.openArchive(strings.NewReader(string(archive)), size); !errors.Is(err, memory.ErrShort) {
		t.Errorf("without memory the archive gave %v", err)
	}
}

func TestAnArchiveCannotHideTheLengthOfItsList(t *testing.T) {
	const files, shortest = 5000, 5000 * 46
	lying := archiveOf(t, files)
	end := lying[bytes.LastIndex(lying, []byte(zipEndMark)):]
	binary.LittleEndian.PutUint32(end[zipLengthOffset:], 46)
	size := int64(len(lying))
	if list := archiveListBytes(bytes.NewReader(lying), size); list < shortest {
		t.Errorf("an archive that claims a short list counts as %d bytes", list)
	}
	binary.LittleEndian.PutUint32(end[zipStartOffset:], math.MaxUint32)
	if list := archiveListBytes(bytes.NewReader(lying), size); list != size {
		t.Errorf("an archive without the end for large archives counts as %d of %d bytes", list, size)
	}
}

func TestTheListOfALargeArchiveIsFound(t *testing.T) {
	const files, shortest = math.MaxUint16 + 10, (math.MaxUint16 + 10) * 46
	large := archiveOf(t, files)
	size := int64(len(large))
	if list := archiveListBytes(bytes.NewReader(large), size); list < shortest || list > size*2/3 {
		t.Errorf("the list of an archive with %d files counts as %d of %d bytes", files, list, size)
	}
	for _, cut := range []int{largeZipEndBytes, 10} {
		if list := archiveListBytes(bytes.NewReader(large[len(large)-zipEndBytes-cut:]), int64(zipEndBytes+cut)); list != int64(zipEndBytes+cut) {
			t.Errorf("the end of an archive alone counts as %d bytes", list)
		}
	}
}

func TestPartsOfAJSONBodyCountWhateverItStartsWith(t *testing.T) {
	objects := strings.Repeat("{},", 1000)
	for name, parts := range map[string][]string{"at once": {"[" + objects}, "after blanks": {" \n", "\t[", objects}} {
		var used requestMemory
		for _, part := range parts {
			used.addParsed([]byte(part))
		}
		if used.parts < 1000*jsonObjectBytes {
			t.Errorf("%s: a thousand objects count as %d bytes", name, used.parts)
		}
	}
}
