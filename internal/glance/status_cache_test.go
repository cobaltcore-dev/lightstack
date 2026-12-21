package glance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cobaltcore-dev/lightstack/internal/reservation"
)

// Every write of an image's status evicts every caller's cached view of it. GetImage caches the
// whole image, status included, for an hour, so a write that skips the eviction leaves a client
// polling for active reading the old status for that long: the data claims and their finalise and
// undo, both imports, staging, deactivate and reactivate, and both sweeps (SPEC-038 FR-020,
// FR-021).
func TestStatusWritesEvictCache(t *testing.T) {
	requireDB(t)
	svc, r := newGlanceCacheService(t)
	ctx := context.Background()
	hdr := map[string]string{"X-Test-Project": seededProjectID}
	node, self := svc.owner.Node, svc.owner.ID
	if err := svc.owner.Register(ctx); err != nil {
		t.Fatalf("register: %v", err)
	}
	stopped := insertOwner(t, node, time.Now().Add(-2*reservation.StaleAfter))
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("abc"))
	}))
	defer src.Close()
	admitSource(t, svc, src)

	shown := func(id string) string {
		t.Helper()
		code, body := doReq(r, http.MethodGet, "/images/"+id, hdr)
		var image struct {
			Status string `json:"status"`
		}
		if code != http.StatusOK || json.Unmarshal([]byte(body), &image) != nil {
			t.Fatalf("show image %s = %d %s; want 200", id, code, body)
		}
		return image.Status
	}
	post := func(path, body string) func(string) {
		return func(id string) { doReqBody(r, http.MethodPost, "/images/"+id+path, body, hdr) }
	}

	for _, tc := range []struct {
		name, from, owner, want string
		write                   func(id string)
	}{
		{"claim", "queued", "", "saving", func(id string) { _, _ = svc.claimImageData(ctx, id, "saving") }},
		{"undo", "saving", self, "queued", func(id string) { svc.abandonImageData(id, "saving") }},
		{"finish", "saving", self, "active", func(id string) { _ = svc.finishImageData(ctx, id, "saving", 3, false, "md5") }},
		{"web-download", "queued", "", "active", post("/import", importBody("web-download", src.URL))},
		{"stage", "queued", "", "uploading", func(id string) { doReqBody(r, http.MethodPut, "/images/"+id+"/stage", "abc", hdr) }},
		{"glance-direct", "uploading", "", "active", post("/import", importBody("glance-direct", ""))},
		{"deactivate", "active", "", "deactivated", post("/actions/deactivate", "")},
		{"reactivate", "deactivated", "", "active", post("/actions/reactivate", "")},
		{"sweep: stopped owner", "importing", stopped, "killed", func(string) { svc.SweepInterruptedWrites(ctx) }},
		{"sweep: own leftover", "saving", self, "queued", func(string) { svc.SweepInterruptedWrites(ctx) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := claimedImage(t, svc, tc.from, node, tc.owner)
			if got := shown(id); got != tc.from {
				t.Fatalf("before the write the image shows %q; want %q", got, tc.from)
			}
			tc.write(id)
			if status, _, _ := claimOf(t, id); status != tc.want {
				t.Fatalf("the write left the image %q; want %q", status, tc.want)
			}
			if got := shown(id); got != tc.want {
				t.Errorf("after the write the image shows %q, its cached view; want %q", got, tc.want)
			}
		})
	}
}
