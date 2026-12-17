package glance

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/database/dbtest"
	"github.com/cobaltcore-dev/lightstack/internal/reservation"
	"github.com/cobaltcore-dev/lightstack/pkg/storage"
)

func TestUploadFailsWhenStateCannotBeRecorded(t *testing.T) {
	requireDB(t)
	for _, status := range []string{"saving", "active"} {
		t.Run(status, func(t *testing.T) {
			dbtest.RequirePostgres(t)
			id := seedPatchImage(t)
			if _, err := testPool.Exec(t.Context(), "UPDATE images SET status='queued' WHERE id=$1", id); err != nil {
				t.Fatal(err)
			}
			// A trigger injects a real write failure for only this image and state.
			name := "reject_upload_" + strings.ReplaceAll(id, "-", "")
			_, err := testPool.Exec(t.Context(), fmt.Sprintf(
				//sqlcheck:postgres-only
				`
				CREATE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $$
				BEGIN
				  IF NEW.id = '%s'::uuid AND NEW.status = '%s' THEN
				    RAISE EXCEPTION 'injected image write failure';
				  END IF;
				  RETURN NEW;
				END $$;
				CREATE TRIGGER %s BEFORE UPDATE ON images FOR EACH ROW EXECUTE FUNCTION %s();`, name, id, status, name, name))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				testPool.Exec(context.Background(), fmt.Sprintf("DROP TRIGGER %s ON images; DROP FUNCTION %s();", name, name))
			})
			code, body := doReqBody(newGlanceTestRouter(t), http.MethodPut, "/images/"+id+"/file", "test image", hdr(seededProjectID, "member"))
			if code < 500 {
				t.Errorf("failed state write returned %d %s; want 5xx", code, body)
			}
			if strings.Contains(body, "injected") {
				t.Errorf("database details leaked: %s", body)
			}
			if got := imageColumn(t, id, "status"); got != "queued" {
				t.Errorf("status=%s; want queued for retry", got)
			}
		})
	}
}

func TestUnreadableNormalizedImageCannotBecomeActive(t *testing.T) {
	requireDB(t)
	id := seedPatchImage(t)
	if _, err := testPool.Exec(t.Context(), "UPDATE images SET status='saving' WHERE id=$1", id); err != nil {
		t.Fatal(err)
	}
	svc, err := NewService(testPool, testRelease, storage.ImageStoreOptions{Mode: "stub"}, nil, reservation.NewOwner(testPool, testNode))
	if err != nil {
		t.Fatal(err)
	}
	// No local object exists for this fresh UUID. StoredChecksum performs a real
	// filesystem read and fails; the upload-stream hash must not be substituted.
	if err := svc.finishImageData(t.Context(), id, "saving", 1024, true, "original-stream-checksum"); err == nil {
		t.Fatal("activated an unreadable normalized image")
	}
	if got := imageColumn(t, id, "status"); got != "saving" {
		t.Errorf("status=%s; checksum failure must not activate the image", got)
	}
	if got := imageColumn(t, id, "checksum"); got != "" {
		t.Errorf("recorded an unverified checksum %q", got)
	}
}

// killingReader yields image data and, on its first read, sets the image killed, as the sweep does
// for a writer it took for stopped.
type killingReader struct {
	t    *testing.T
	id   string
	sent bool
}

func (k *killingReader) Read(p []byte) (int, error) {
	if k.sent {
		return 0, io.EOF
	}
	k.sent = true
	if _, err := testPool.Exec(context.Background(),
		`UPDATE images SET status = 'killed', reserved_by = NULL, reserved_owner = NULL WHERE id = $1`, k.id); err != nil {
		k.t.Errorf("kill the image: %v", err)
	}
	return copy(p, "abc"), nil
}

// An upload whose image the sweep set killed while it wrote cannot publish it: the finalise matches
// no row, the upload answers 503, the image stays killed and the written data is removed (SPEC-038
// FR-020).
func TestUploadFinaliseAfterTheSweepKilledTheImage(t *testing.T) {
	requireDB(t)
	svc := newGlanceTestService(t)
	id := importImage(t, "queued", "raw", "bare")
	req := httptest.NewRequest(http.MethodPut, "/images/"+id+"/file", &killingReader{t: t, id: id})
	req.Header.Set("Content-Type", "application/octet-stream")
	for k, v := range memberHdr() {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	newGlanceTestRouterForService(t, svc).ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "failed to finalize image upload") {
		t.Errorf("upload = %d %s; want 503 failed to finalize", w.Code, w.Body.String())
	}
	if status, _, _ := imageRow(t, id); status != "killed" {
		t.Errorf("image %s; want killed", status)
	}
	if storedData(t, svc, id) {
		t.Error("the killed image's written data was left in the store")
	}
}
