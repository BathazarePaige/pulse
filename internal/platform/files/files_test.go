package files

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
)

// broken gives some bytes, and then fails: a write that stops halfway.
type broken struct{ given bool }

func (b *broken) Read(p []byte) (int, error) {
	if b.given {
		return 0, errors.New("the connection dropped")
	}
	b.given = true
	return copy(p, "the first half"), nil
}

// A write that fails leaves nothing behind: no file, and no half of one.
func TestWriteIsAllOrNothing(t *testing.T) {
	store, _ := NewLocal(t.TempDir())
	if _, err := store.Write(t.Context(), "a/copy.zip", &broken{}); err == nil {
		t.Fatal("a write that broke halfway worked")
	}
	if names, _ := store.List(t.Context(), ""); len(names) != 0 {
		t.Fatalf("left behind: %v", names)
	}
	if _, _, err := store.Open(t.Context(), "a/copy.zip"); err == nil {
		t.Fatal("half a file can be read")
	}
}

// While a file is being written, its name isn't there yet: nobody reads half.
func TestNobodyReadsAFileBeingWritten(t *testing.T) {
	store, _ := NewLocal(t.TempDir())
	r, w := io.Pipe()
	done := make(chan error)
	go func() {
		_, err := store.Write(t.Context(), "copy.zip", r)
		done <- err
	}()
	w.Write([]byte("the first half"))
	if _, _, err := store.Open(t.Context(), "copy.zip"); err == nil {
		t.Fatal("a file being written can be read")
	}
	w.Write([]byte(", and the rest"))
	w.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	f, size, err := store.Open(t.Context(), "copy.zip")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if body, _ := io.ReadAll(f); string(body) != "the first half, and the rest" || size != 28 {
		t.Fatalf("read %q, %d bytes", body, size)
	}
}

// List finds what's under a prefix, and Delete takes a file, or a whole folder.
func TestPrefixAndDelete(t *testing.T) {
	store, _ := NewLocal(t.TempDir())
	for _, name := range []string{"acme/1/a.gz", "acme/1/b.gz", "acme/2.zip", "globex/1.zip"} {
		if _, err := store.Write(t.Context(), name, strings.NewReader(name)); err != nil {
			t.Fatal(err)
		}
	}
	names, _ := store.List(t.Context(), "acme/")
	if !slices.Equal(names, []string{"acme/1/a.gz", "acme/1/b.gz", "acme/2.zip"}) {
		t.Fatalf("acme/ has %v", names)
	}
	if err := store.Delete(t.Context(), "acme/1/"); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(t.Context(), "acme/2.zip"); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(t.Context(), "acme/2.zip"); err != nil {
		t.Fatalf("a file that's gone already: %v", err)
	}
	if names, _ := store.List(t.Context(), ""); !slices.Equal(names, []string{"globex/1.zip"}) {
		t.Fatalf("left: %v", names)
	}
}

// A name can't reach outside the store.
func TestNamesStayInside(t *testing.T) {
	store, _ := NewLocal(t.TempDir())
	for _, name := range []string{"../secrets", "/etc/passwd", "a/../../b", ""} {
		if _, err := store.Write(t.Context(), name, strings.NewReader("x")); !errors.Is(err, ErrName) {
			t.Errorf("%q: %v", name, err)
		}
	}
}
