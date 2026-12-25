package store

import (
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func open[T any](t *testing.T, content string) (*Collection[T], string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "x.jsonl")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return reopen[T](t, path), path
}

func reopen[T any](t *testing.T, path string) *Collection[T] {
	t.Helper()
	c, err := Open[T](path, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestALastLineWithoutALineBreakIsKept(t *testing.T) {
	for _, writes := range []bool{false, true} {
		c, path := open[string](t, `{"k":"a","v":"1"}`+"\n"+`{"k":"b","v":"2"}`)
		want := []string{"a", "b"}
		if writes {
			want = append(want, "c")
			if err := c.Put("c", "3"); err != nil {
				t.Fatal(err)
			}
		}
		again, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(again), `"b"`) {
			t.Fatalf("the file lost its last record: %s %v", again, err)
		}
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
		if got := reopen[string](t, path).Keys(); !slices.Equal(got, want) {
			t.Errorf("after a restart the file holds %v, want %v", got, want)
		}
	}
}

func TestDamagedRecordsDoNotHideTheOthers(t *testing.T) {
	c, _ := open[int](t, "{\"k\":\"a\",\"v\":1}\nnot json\n{\"v\":2}\n\n{\"k\":\"text\",\"v\":\"x\"}\n{\"k\":\"z\",\"v\":26}\n")
	if c.Skipped != 2 {
		t.Errorf("%d damaged lines were counted", c.Skipped)
	}
	if _, found := c.Get("text"); found {
		t.Error("a value of the wrong kind was returned")
	}
	if got := c.All(); !slices.Equal(got, []int{1, 26}) {
		t.Errorf("the readable values are %v", got)
	}
	var seen []string
	c.Each(func(key string, v int) bool { seen = append(seen, key); return true })
	if !slices.Equal(seen, []string{"a", "z"}) {
		t.Errorf("visited %v", seen)
	}
	c.Each(func(key string, v int) bool { seen = append(seen, key); return false })
	if len(seen) != 3 {
		t.Errorf("the visit went on after it was stopped: %v", seen)
	}
	if _, err := c.Update("text", func(v int, _ bool) (int, bool, error) { return v, true, nil }); err == nil {
		t.Error("an unreadable value was changed")
	}
}

func TestValuesThatCannotBeSavedAreRefused(t *testing.T) {
	c, _ := open[float64](t, "")
	if err := c.Put("pi", math.Pi); err != nil {
		t.Fatal(err)
	}
	if c.Put("", 1) == nil || c.Put("pi", math.NaN()) == nil {
		t.Error("a bad record was accepted")
	}
	if c.ApplyRaw("", []byte("1"), false) == nil || c.ApplyRaw("x", []byte("{"), false) == nil {
		t.Error("a bad record from another node was accepted")
	}
	if err := errors.Join(c.ApplyRaw("missing", nil, true), c.ApplyRaw("pi", []byte("3.141592653589793"), false)); err != nil {
		t.Error(err)
	}
	refused := errors.New("no")
	for _, change := range []func(float64, bool) (float64, bool, error){
		func(v float64, _ bool) (float64, bool, error) { return math.Inf(1), true, nil },
		func(v float64, _ bool) (float64, bool, error) { return 0, true, refused },
	} {
		if _, err := c.Update("pi", change); err == nil {
			t.Error("a bad change was accepted")
		}
	}
	if v, _ := c.Get("pi"); v != math.Pi || c.Len() != 1 {
		t.Errorf("a refused change left %v in %v", v, c.Keys())
	}
	if _, err := c.Update("missing", func(float64, bool) (float64, bool, error) { return 0, false, nil }); err != nil || c.Has("missing") {
		t.Errorf("dropping a missing record: %v", err)
	}
}

func TestSavingAgainWritesWhatAFailedWriteKeptOut(t *testing.T) {
	for name, save := range map[string]func(*Collection[string]) error{
		"sync":  (*Collection[string]).Sync,
		"close": (*Collection[string]).Close,
	} {
		c, path := open[string](t, "")
		c.f.Close()
		if c.Put("during", "1") == nil {
			t.Fatal("a write to a closed file reported success")
		}
		if err := save(c); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		c.Close()
		if err := c.Sync(); err != nil {
			t.Errorf("saving a closed store: %v", err)
		}
		if c.Compact() == nil {
			t.Error("a closed store was rewritten")
		}
		if !reopen[string](t, path).Has("during") {
			t.Errorf("%s lost the change", name)
		}
	}
}

func TestAStoreThatCannotBeOpenedSaysSo(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, filepath.Join(file, "x.jsonl")} {
		if _, err := Open[string](path, false); err == nil {
			t.Errorf("%s was opened as a store", path)
		}
	}
	if _, err := OpenBlobs(filepath.Join(file, "blobs")); err == nil {
		t.Error("a file was opened as a folder")
	}
}

type brokenReader struct{}

func (brokenReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestBlobsRefuseBadNamesAndBrokenUploads(t *testing.T) {
	dir := t.TempDir()
	b, err := OpenBlobs(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, hash := range []string{"", "../secret", strings.Repeat("g", 64), strings.Repeat("0", 64)} {
		if _, err := b.Open(hash); !errors.Is(err, ErrNotFound) {
			t.Errorf("open %q: %v", hash, err)
		}
		if _, err := b.Read(hash); !errors.Is(err, ErrNotFound) {
			t.Errorf("read %q: %v", hash, err)
		}
		if size, err := b.Size(hash), b.Delete(hash); size != -1 || err != nil || b.Exists(hash) {
			t.Errorf("%q has the size %d, delete said %v", hash, size, err)
		}
	}
	if _, _, err := b.Put(brokenReader{}, 0); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("a broken upload gave %v", err)
	}
	if _, _, err := b.Put(strings.NewReader("too long"), 3); err == nil {
		t.Error("a file over the limit was stored")
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
		t.Errorf("refused uploads left %v behind, %v", left, err)
	}
}
