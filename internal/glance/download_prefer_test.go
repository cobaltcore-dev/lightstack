package glance

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion"
	"github.com/google/uuid"
)

// downloadableImage seeds an image of the seeded project in status with three bytes in svc's store.
func downloadableImage(t *testing.T, svc *Service, status string) string {
	t.Helper()
	ctx := context.Background()
	id := uuid.NewString()
	if _, err := testPool.Exec(ctx,
		`INSERT INTO images (id, name, project_id, status, visibility, disk_format, container_format, size_bytes)
		 VALUES ($1, 'prefer', $2, $3, 'private', 'raw', 'bare', 3)`, id, seededProjectID, status); err != nil {
		t.Fatalf("seed an image: %v", err)
	}
	t.Cleanup(func() { _, _ = testPool.Exec(context.Background(), "DELETE FROM images WHERE id = $1", id) })
	if _, _, err := svc.imageStore.UploadImage(ctx, id, strings.NewReader("abc")); err != nil {
		t.Fatalf("store data: %v", err)
	}
	return id
}

// prefer orders the stores under actual, is refused for a store not configured (after the lookup,
// before the state check), and means nothing under previous (SPEC-038 FR-008–FR-010).
func TestDownloadPrefer(t *testing.T) {
	requireDB(t)
	actual, _ := apiversion.Select(apiversion.Actual)
	previous, _ := apiversion.Select(apiversion.Previous)

	t.Run("actual", func(t *testing.T) {
		svc := newGlanceTestServiceFor(t, actual, "stub")
		r := newGlanceTestRouterForService(t, svc)
		active := downloadableImage(t, svc, "active")
		for _, prefer := range []string{"local", "%20local%20,", ","} {
			if code, body := doReq(r, http.MethodGet, "/images/"+active+"/file?prefer="+prefer, memberHdr()); code != http.StatusOK || len(body) != 3 {
				t.Errorf("prefer=%s = %d (%d bytes); want 200 with the image's 3 bytes", prefer, code, len(body))
			}
		}
		code, body := doReq(r, http.MethodGet, "/images/"+active+"/file?prefer=s3", memberHdr())
		if code != http.StatusBadRequest || !strings.Contains(body, "Store 's3' is not configured.") {
			t.Errorf("prefer=s3 = %d %s; want 400 naming the store", code, body)
		}
		if code, _ := doReq(r, http.MethodGet, "/images/"+active+"/file?prefer=s3", hdr(otherCacheProject, "member")); code != http.StatusNotFound {
			t.Errorf("an invisible image with prefer=s3 = %d; want 404 (lookup first)", code)
		}
		queued := downloadableImage(t, svc, "queued")
		if code, _ := doReq(r, http.MethodGet, "/images/"+queued+"/file?prefer=s3", memberHdr()); code != http.StatusBadRequest {
			t.Errorf("a queued image with prefer=s3 = %d; want 400 (stores before state)", code)
		}
		if code, _ := doReq(r, http.MethodGet, "/images/"+queued+"/file?prefer=local", memberHdr()); code != http.StatusConflict {
			t.Errorf("a queued image with prefer=local = %d; want 409", code)
		}
	})

	t.Run("previous", func(t *testing.T) {
		svc := newGlanceTestServiceFor(t, previous, "stub")
		r := newGlanceTestRouterForService(t, svc)
		active := downloadableImage(t, svc, "active")
		if code, body := doReq(r, http.MethodGet, "/images/"+active+"/file?prefer=s3", memberHdr()); code != http.StatusOK || len(body) != 3 {
			t.Errorf("prefer=s3 under previous = %d (%d bytes); want 200, prefer ignored", code, len(body))
		}
		queued := downloadableImage(t, svc, "queued")
		if code, _ := doReq(r, http.MethodGet, "/images/"+queued+"/file?prefer=s3", memberHdr()); code != http.StatusConflict {
			t.Errorf("a queued image with prefer=s3 under previous = %d; want 409", code)
		}
	})
}

// Under actual, prefer puts the named stores first, in its order, trimmed and each once, then the
// rest in their configured order; no store named means the configured order (SPEC-038 FR-009).
func TestDownloadOrder(t *testing.T) {
	actual, _ := apiversion.Select(apiversion.Actual)
	svc := newGlanceTestServiceFor(t, actual, "local,s3")
	for prefer, want := range map[string][]string{
		"s3":          {"s3", "local"},
		"local":       {"local", "s3"},
		"s3,local":    {"s3", "local"},
		"local,local": {"local", "s3"},
		" s3 , ":      {"s3", "local"},
		"":            nil,
		",":           nil,
	} {
		order, refusal := svc.downloadOrder(prefer)
		if refusal != nil || !slices.Equal(order, want) {
			t.Errorf("downloadOrder(%q) = %v, %v; want %v", prefer, order, refusal, want)
		}
	}
}
