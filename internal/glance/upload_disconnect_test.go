package glance

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion"
	"github.com/cobaltcore-dev/lightstack/pkg/paths"
)

// cutReader yields its data, then fails as a body does when the client goes away.
type cutReader struct {
	data string
	err  error
}

func (c *cutReader) Read(p []byte) (int, error) {
	if c.data == "" {
		return 0, c.err
	}
	n := copy(p, c.data)
	c.data = c.data[n:]
	return n, nil
}

func sendCut(r http.Handler, method, path string, cut error) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, io.NopCloser(&cutReader{data: "abc", err: cut}))
	req.Header.Set("Content-Type", "application/octet-stream")
	for k, v := range memberHdr() {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// useTempNodeRoot points the node-local storage root at a temporary directory for one test, so a
// local store writes nowhere else, and restores it afterwards.
func useTempNodeRoot(t *testing.T) string {
	t.Helper()
	old := paths.Base()
	dir := t.TempDir()
	paths.SetBase(dir)
	t.Cleanup(func() { paths.SetBase(old) })
	if err := os.MkdirAll(paths.ImagesDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// An upload the client cuts short answers 400 under actual and today's answer under previous; the
// image returns to queued with nothing stored, and a complete retry succeeds (SPEC-038 FR-011).
func TestUploadDisconnect(t *testing.T) {
	requireDB(t)
	cuts := map[string]error{"unexpected EOF": io.ErrUnexpectedEOF, "connection reset": syscall.ECONNRESET}
	for _, mode := range []string{"stub", "local"} {
		for _, name := range apiversion.Names() {
			t.Run(mode+"/"+name, func(t *testing.T) {
				if mode == "local" {
					useTempNodeRoot(t)
				}
				rel, _ := apiversion.Select(name)
				svc := newGlanceTestServiceFor(t, rel, mode)
				r := newGlanceTestRouterForService(t, svc)
				wantFile, wantStage := http.StatusServiceUnavailable, "Failed to read image data"
				if rel.Image.DisconnectIsClientError {
					wantFile, wantStage = http.StatusBadRequest, "Client disconnected during chunked upload."
				}
				for label, cut := range cuts {
					id := importImage(t, "queued", "raw", "bare")
					w := sendCut(r, http.MethodPut, "/images/"+id+"/file", cut)
					if w.Code != wantFile || (wantFile == http.StatusBadRequest && !strings.Contains(w.Body.String(), wantStage)) {
						t.Errorf("%s: cut upload = %d %s; want %d", label, w.Code, w.Body.String(), wantFile)
					}
					status, by, owner := claimOf(t, id)
					if status != "queued" || by.Valid || owner.Valid || storedData(t, svc, id) {
						t.Errorf("%s: after the cut: %s, claim (%v, %v), data %v; want queued, no claim, nothing stored",
							label, status, by, owner, storedData(t, svc, id))
					}
					if mode == "local" {
						entries, _ := os.ReadDir(paths.ImagesDir())
						for _, e := range entries {
							if strings.Contains(e.Name(), id) {
								t.Errorf("%s: the cut upload left %s in the image directory", label, e.Name())
							}
						}
					}
					if code, body := doReqBody(r, http.MethodPut, "/images/"+id+"/file", "abc", memberHdr()); code != http.StatusNoContent {
						t.Errorf("%s: retry = %d %s; want 204", label, code, body)
					}
					if status, _, _ := claimOf(t, id); status != "active" {
						t.Errorf("%s: after the retry the image is %s; want active", label, status)
					}

					staged := importImage(t, "queued", "raw", "bare")
					w = sendCut(r, http.MethodPut, "/images/"+staged+"/stage", cut)
					if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), wantStage) {
						t.Errorf("%s: cut stage = %d %s; want 400 %q", label, w.Code, w.Body.String(), wantStage)
					}
					if status, _, _ := claimOf(t, staged); status != "queued" {
						t.Errorf("%s: after the cut stage the image is %s; want queued", label, status)
					}
				}

				svc.uploadCap = 2
				id := importImage(t, "queued", "raw", "bare")
				if code, _ := doReqBody(r, http.MethodPut, "/images/"+id+"/file", "too long", memberHdr()); code != http.StatusRequestEntityTooLarge {
					t.Errorf("over the cap = %d; want 413", code)
				}
			})
		}
	}
}

// The recorded read error is what tells a client disconnect from a store failure.
func TestRecordingReaderKeepsTheFirstClientError(t *testing.T) {
	r := &recordingReader{r: &cutReader{data: "ab", err: io.ErrUnexpectedEOF}}
	if _, err := io.ReadAll(r); !errors.Is(err, io.ErrUnexpectedEOF) || !errors.Is(r.err, io.ErrUnexpectedEOF) {
		t.Errorf("ReadAll = %v, recorded %v; want unexpected EOF for both", err, r.err)
	}
	clean := &recordingReader{r: strings.NewReader("abc")}
	if _, err := io.ReadAll(clean); err != nil || clean.err != nil {
		t.Errorf("a complete body recorded %v (%v); want nothing", clean.err, err)
	}
}
