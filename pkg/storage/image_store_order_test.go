package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// newImageStoreWith builds a store with the given download table, for tests that exercise the
// store order without S3 settings or the node's image directory.
func newImageStoreWith(mode string, downloads map[string]downloadFunc) *ImageStore {
	return &ImageStore{mode: mode, downloads: downloads, stubImages: make(map[string]*stubImage)}
}

// Stores names the configured stores, in the order of the storage mode; stub mode has one,
// local (SPEC-038 R6). The first is the default.
func TestStores(t *testing.T) {
	for mode, want := range map[string][]string{
		"stub":      {"local"},
		"local":     {"local"},
		"s3":        {"s3"},
		"local,s3":  {"local", "s3"},
		"local,rbd": {"local", "rbd"},
	} {
		if got := newImageStoreWith(mode, nil).Stores(); !slices.Equal(got, want) {
			t.Errorf("Stores() in mode %q = %v; want %v", mode, got, want)
		}
	}
}

// fakeStore is one store of a download table: it records that it was asked, writes body, then
// fails with err if set.
type fakeStore struct {
	body  string
	err   error
	asked int
}

func (f *fakeStore) download(_ context.Context, _ string, w io.Writer) error {
	f.asked++
	if f.body != "" {
		if _, err := io.WriteString(w, f.body); err != nil {
			return err
		}
	}
	return f.err
}

func downloadsOf(stores map[string]*fakeStore) map[string]downloadFunc {
	m := make(map[string]downloadFunc, len(stores))
	for id, f := range stores {
		m[id] = f.download
	}
	return m
}

// DownloadImageFrom reads from the stores in the order given, nil meaning Stores(); it falls back
// to the next store only while nothing has been written, so a store that fails mid-stream never
// gets a second copy appended after its partial one (SPEC-038 R7).
func TestDownloadImageFromOrder(t *testing.T) {
	ctx := context.Background()
	notThere := errors.New("not in this store")

	t.Run("default order is Stores()", func(t *testing.T) {
		a, b := &fakeStore{body: "from-a"}, &fakeStore{body: "from-b"}
		s := newImageStoreWith("a,b", downloadsOf(map[string]*fakeStore{"a": a, "b": b}))
		var buf bytes.Buffer
		if err := s.DownloadImageFrom(ctx, "img", &buf, nil); err != nil || buf.String() != "from-a" || b.asked != 0 {
			t.Errorf("got %q, err %v, b asked %d times; want from-a, nil, b never asked", buf.String(), err, b.asked)
		}
	})

	t.Run("a repeated store is read once", func(t *testing.T) {
		a := &fakeStore{body: "from-a"}
		s := newImageStoreWith("a", downloadsOf(map[string]*fakeStore{"a": a}))
		var buf bytes.Buffer
		if err := s.DownloadImageFrom(ctx, "img", &buf, []string{"a", "a"}); err != nil || buf.String() != "from-a" || a.asked != 1 {
			t.Errorf("got %q, err %v, asked %d times; want from-a, nil, once", buf.String(), err, a.asked)
		}
	})

	t.Run("the preferred store first, then a fallback that has not written", func(t *testing.T) {
		a, b := &fakeStore{body: "from-a"}, &fakeStore{err: notThere}
		s := newImageStoreWith("a,b", downloadsOf(map[string]*fakeStore{"a": a, "b": b}))
		var buf bytes.Buffer
		if err := s.DownloadImageFrom(ctx, "img", &buf, []string{"b", "a"}); err != nil || buf.String() != "from-a" || b.asked != 1 {
			t.Errorf("got %q, err %v, b asked %d times; want from-a after b was tried once", buf.String(), err, b.asked)
		}
	})

	t.Run("no fallback after a partial write", func(t *testing.T) {
		a, b := &fakeStore{body: "from-a"}, &fakeStore{body: "x", err: errors.New("broke mid-stream")}
		s := newImageStoreWith("a,b", downloadsOf(map[string]*fakeStore{"a": a, "b": b}))
		var buf bytes.Buffer
		if err := s.DownloadImageFrom(ctx, "img", &buf, []string{"b", "a"}); err == nil || buf.String() != "x" || a.asked != 0 {
			t.Errorf("got %q, err %v, a asked %d times; want x, b's error, a never asked", buf.String(), err, a.asked)
		}
	})

	t.Run("a failed store is not tried again, and a store not configured is an error", func(t *testing.T) {
		a := &fakeStore{err: notThere}
		s := newImageStoreWith("a", downloadsOf(map[string]*fakeStore{"a": a}))
		err := s.DownloadImageFrom(ctx, "img", io.Discard, []string{"a", "a", "zz"})
		if a.asked != 1 || err == nil || !strings.Contains(err.Error(), `store "zz" is not configured`) {
			t.Errorf("a asked %d times, err %v; want once, then zz's not-configured error", a.asked, err)
		}
	})

	t.Run("every store failing returns the last error", func(t *testing.T) {
		a, b := &fakeStore{err: notThere}, &fakeStore{err: notThere}
		s := newImageStoreWith("a,b", downloadsOf(map[string]*fakeStore{"a": a, "b": b}))
		if err := s.DownloadImageFrom(ctx, "img", io.Discard, nil); !errors.Is(err, notThere) {
			t.Errorf("err = %v; want %v", err, notThere)
		}
	})
}

// DownloadImage is DownloadImageFrom in the default order.
func TestDownloadImageIsTheDefaultOrder(t *testing.T) {
	a, b := &fakeStore{err: errors.New("missing")}, &fakeStore{body: "from-b"}
	s := newImageStoreWith("a,b", downloadsOf(map[string]*fakeStore{"a": a, "b": b}))
	var buf bytes.Buffer
	if err := s.DownloadImage(context.Background(), "img", &buf); err != nil || buf.String() != "from-b" {
		t.Errorf("DownloadImage = %q, %v; want from-b after a", buf.String(), err)
	}
}

// Deleting an image removes what a write in progress left beside it — the upload's temp file and
// the raw conversion's — so an image whose writer stopped mid-write is reclaimed by its delete
// (SPEC-038 FR-020). Another image's files stay.
func TestDeleteImageLocalRemovesInterruptedWrites(t *testing.T) {
	dir := t.TempDir()
	s := &ImageStore{mode: "local", localPath: dir}
	own := filepath.Join(dir, imageFileName("img"))
	other := filepath.Join(dir, imageFileName("other"))
	for _, p := range []string{own, own + ".upload", own + ".convert", other, other + ".upload"} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DeleteImage(context.Background(), "img"); err != nil {
		t.Fatalf("DeleteImage: %v", err)
	}
	for _, p := range []string{own, own + ".upload", own + ".convert"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s survived the delete", filepath.Base(p))
		}
	}
	for _, p := range []string{other, other + ".upload"} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("another image's %s was removed", filepath.Base(p))
		}
	}
	// Only partial files left: the delete still succeeds.
	if err := os.WriteFile(own+".upload", []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteImage(context.Background(), "img"); err != nil {
		t.Errorf("DeleteImage with only an upload temp file: %v", err)
	}
}
