package glance

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion"
	"github.com/cobaltcore-dev/lightstack/internal/database/dbtest"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const otherCacheProject = "22222222-2222-2222-2222-222222222222"

// cacheImage seeds an image of the seeded project with the given status, visibility and size,
// cached at cachedAt (nil: not cached).
func cacheImage(t *testing.T, status, visibility string, size int64, cachedAt *time.Time) string {
	t.Helper()
	id := uuid.NewString()
	if _, err := testPool.Exec(context.Background(),
		`INSERT INTO images (id, name, project_id, status, visibility, disk_format, container_format, size_bytes, cached_at)
		 VALUES ($1, 'cache-api', $2, $3, $4, 'raw', 'bare', $5, $6)`,
		id, seededProjectID, status, visibility, size, cachedAt); err != nil {
		t.Fatalf("seed an image: %v", err)
	}
	t.Cleanup(func() { _, _ = testPool.Exec(context.Background(), "DELETE FROM images WHERE id = $1", id) })
	return id
}

func isCached(t *testing.T, id string) bool {
	t.Helper()
	var cached bool
	if err := testPool.QueryRow(context.Background(),
		"SELECT cached_at IS NOT NULL FROM images WHERE id = $1", id).Scan(&cached); err != nil {
		t.Fatalf("read image %s: %v", id, err)
	}
	return cached
}

// uncacheAll starts a cache test from an empty cache: prune and clean act on every cached image of
// the deployment, and the package's database is shared by its tests.
func uncacheAll(t *testing.T) {
	t.Helper()
	if _, err := testPool.Exec(context.Background(), "UPDATE images SET cached_at = NULL WHERE cached_at IS NOT NULL"); err != nil {
		t.Fatalf("empty the cache: %v", err)
	}
}

func adminHdr() map[string]string  { return hdr(seededProjectID, "admin") }
func memberHdr() map[string]string { return hdr(seededProjectID, "member") }

func ptr[T any](v T) *T { return &v }

// The cache API at upstream's paths, with upstream's bodies and checks, under both values
// (SPEC-038 FR-013, research R4–R5).
func TestCacheAPIAtUpstreamPaths(t *testing.T) {
	requireDB(t)
	for _, name := range apiversion.Names() {
		t.Run(name, func(t *testing.T) {
			rel, _ := apiversion.Select(name)
			r := newGlanceTestRouterForService(t, newGlanceTestServiceFor(t, rel, "stub"))
			uncacheAll(t)
			at := time.Now().UTC().Add(-time.Hour).Truncate(time.Second) // UTC, as CacheImage writes it

			t.Run("list", func(t *testing.T) {
				id := cacheImage(t, "active", "public", 42, &at)
				if code, _ := doReq(r, http.MethodGet, "/cache", memberHdr()); code != http.StatusForbidden {
					t.Errorf("member list = %d; want 403", code)
				}
				code, body := doReq(r, http.MethodGet, "/cache", adminHdr())
				if code != http.StatusOK {
					t.Fatalf("admin list = %d %s; want 200", code, body)
				}
				var got struct {
					Cached []map[string]any `json:"cached_images"`
					Queued []string         `json:"queued_images"`
				}
				if err := json.Unmarshal([]byte(body), &got); err != nil {
					t.Fatal(err)
				}
				if got.Queued == nil || len(got.Queued) != 0 {
					t.Errorf("queued_images = %v; want []", got.Queued)
				}
				var entry map[string]any
				for _, e := range got.Cached {
					if e["image_id"] == id {
						entry = e
					}
				}
				if entry == nil {
					t.Fatalf("the cached image is not listed: %s", body)
				}
				for _, key := range []string{"last_accessed", "last_modified"} {
					v, ok := entry[key].(float64)
					if !ok || math.Abs(v-float64(at.Unix())) > 1 {
						t.Errorf("%s = %v (%T); want the epoch seconds %d as a number", key, entry[key], entry[key], at.Unix())
					}
				}
				if entry["hits"] != float64(0) || entry["size"] != float64(42) {
					t.Errorf("hits = %v, size = %v; want 0, 42", entry["hits"], entry["size"])
				}
			})

			t.Run("clear", func(t *testing.T) {
				id := cacheImage(t, "active", "public", 1, &at)
				for _, h := range []string{"queue", "QUEUE"} {
					hd := adminHdr()
					hd["x-image-cache-clear-target"] = h
					if code, body := doReq(r, http.MethodDelete, "/cache", hd); code != http.StatusNoContent || !isCached(t, id) {
						t.Errorf("clear target %s = %d %s, cached %v; want 204 and the cache unchanged", h, code, body, isCached(t, id))
					}
				}
				bogus := adminHdr()
				bogus["x-image-cache-clear-target"] = "bogus"
				code, body := doReq(r, http.MethodDelete, "/cache", bogus)
				if code != http.StatusBadRequest || !strings.Contains(body, "If provided 'x-image-cache-clear-target' must be 'cache', 'queue' or empty string.") || !isCached(t, id) {
					t.Errorf("clear target bogus = %d %s; want 400 with upstream's message, nothing cleared", code, body)
				}
				if code, _ := doReq(r, http.MethodDelete, "/cache", memberHdr()); code != http.StatusForbidden || !isCached(t, id) {
					t.Errorf("member clear = %d; want 403, nothing cleared", code)
				}
				if code, _ := doReq(r, http.MethodDelete, "/cache", adminHdr()); code != http.StatusNoContent || isCached(t, id) {
					t.Errorf("admin clear = %d, cached %v; want 204 and nothing cached", code, isCached(t, id))
				}
				id2 := cacheImage(t, "active", "public", 1, &at)
				hd := adminHdr()
				hd["x-image-cache-clear-target"] = "cache"
				if code, _ := doReq(r, http.MethodDelete, "/cache", hd); code != http.StatusNoContent || isCached(t, id2) {
					t.Errorf("clear target cache = %d; want 204 and nothing cached", code)
				}
			})

			t.Run("queue one image", func(t *testing.T) {
				unknown := uuid.NewString()
				if code, body := doReq(r, http.MethodPut, "/cache/"+unknown, adminHdr()); code != http.StatusNotFound || !strings.Contains(body, "Image "+unknown+" not found.") {
					t.Errorf("queue an unknown image = %d %s; want 404 naming it", code, body)
				}
				private := cacheImage(t, "active", "private", 1, nil)
				if code, _ := doReq(r, http.MethodPut, "/cache/"+private, hdr(otherCacheProject, "member")); code != http.StatusNotFound {
					t.Errorf("another project's private image as member = %d; want 404 before 403", code)
				}
				active := cacheImage(t, "active", "public", 1, nil)
				if code, _ := doReq(r, http.MethodPut, "/cache/"+active, memberHdr()); code != http.StatusForbidden || isCached(t, active) {
					t.Errorf("member queue = %d; want 403, not cached", code)
				}
				queued := cacheImage(t, "queued", "public", 1, nil)
				if code, body := doReq(r, http.MethodPut, "/cache/"+queued, adminHdr()); code != http.StatusBadRequest || !strings.Contains(body, "Only images with status active can be targeted for queueing") {
					t.Errorf("queue a queued image = %d %s; want 400 with upstream's message", code, body)
				}
				for range 2 {
					if code, body := doReq(r, http.MethodPut, "/cache/"+active, adminHdr()); code != http.StatusAccepted || !isCached(t, active) {
						t.Errorf("admin queue = %d %s; want 202 and cached", code, body)
					}
				}
			})

			t.Run("delete one entry", func(t *testing.T) {
				if code, _ := doReq(r, http.MethodDelete, "/cache/"+uuid.NewString(), adminHdr()); code != http.StatusNotFound {
					t.Errorf("delete an entry neither cached nor an image = %d; want 404", code)
				}
				if code, _ := doReq(r, http.MethodDelete, "/cache/images", adminHdr()); code != http.StatusNotFound {
					t.Errorf("DELETE /cache/images = %d; want 404 (an image id 'images')", code)
				}
				id := cacheImage(t, "active", "public", 1, &at)
				if code, _ := doReq(r, http.MethodDelete, "/cache/"+id, memberHdr()); code != http.StatusForbidden || !isCached(t, id) {
					t.Errorf("member delete = %d; want 403, still cached", code)
				}
				if code, _ := doReq(r, http.MethodDelete, "/cache/"+id, adminHdr()); code != http.StatusNoContent || isCached(t, id) {
					t.Errorf("admin delete = %d; want 204 and no longer cached", code)
				}
			})
		})
	}
}

// Clean, prune and nodes under actual, upstream's 405/404 under previous (SPEC-038 FR-004–FR-007).
func TestCacheMaintenance(t *testing.T) {
	requireDB(t)
	const gib = int64(1) << 30
	actual, _ := apiversion.Select(apiversion.Actual)
	previous, _ := apiversion.Select(apiversion.Previous)

	t.Run("actual clean", func(t *testing.T) {
		r := newGlanceTestRouterForService(t, newGlanceTestServiceFor(t, actual, "stub"))
		uncacheAll(t)
		active := cacheImage(t, "active", "public", 1, ptr(time.Now()))
		deactivated := cacheImage(t, "deactivated", "public", 1, ptr(time.Now()))
		if code, _ := doReq(r, http.MethodPost, "/cache/clean", memberHdr()); code != http.StatusForbidden || !isCached(t, deactivated) {
			t.Errorf("member clean = %d; want 403, nothing changed", code)
		}
		code, body := doReq(r, http.MethodPost, "/cache/clean", adminHdr())
		if code != http.StatusOK || body != "" {
			t.Errorf("admin clean = %d %q; want 200 with an empty body", code, body)
		}
		if !isCached(t, active) || isCached(t, deactivated) {
			t.Errorf("after clean: active cached %v, deactivated cached %v; want true, false", isCached(t, active), isCached(t, deactivated))
		}
	})

	t.Run("actual prune", func(t *testing.T) {
		r := newGlanceTestRouterForService(t, newGlanceTestServiceFor(t, actual, "stub"))
		uncacheAll(t)
		base := time.Now().Add(-time.Hour)
		oldest := cacheImage(t, "active", "public", 6*gib, ptr(base))
		middle := cacheImage(t, "active", "public", 4*gib, ptr(base.Add(time.Minute)))
		newest := cacheImage(t, "active", "public", 3*gib, ptr(base.Add(2*time.Minute)))
		if code, _ := doReq(r, http.MethodPost, "/cache/prune", memberHdr()); code != http.StatusForbidden || !isCached(t, oldest) {
			t.Errorf("member prune = %d; want 403, nothing changed", code)
		}
		code, body := doReq(r, http.MethodPost, "/cache/prune", adminHdr())
		if code != http.StatusOK || !jsonEqual(body, `{"total_files_pruned":1,"total_bytes_pruned":6442450944}`) {
			t.Errorf("admin prune = %d %s; want 200 with one file of 6 GiB", code, body)
		}
		if isCached(t, oldest) || !isCached(t, middle) || !isCached(t, newest) {
			t.Error("prune did not uncache exactly the oldest image")
		}
		if code, body := doReq(r, http.MethodPost, "/cache/prune", adminHdr()); code != http.StatusOK || !jsonEqual(body, `{"total_files_pruned":0,"total_bytes_pruned":0}`) {
			t.Errorf("prune within the maximum = %d %s; want 0 and 0", code, body)
		}
	})

	t.Run("actual prune is serialized", func(t *testing.T) {
		dbtest.RequirePostgres(t)
		svc := newGlanceTestServiceFor(t, actual, "stub")
		r := newGlanceTestRouterForService(t, svc)
		uncacheAll(t)
		base := time.Now().Add(-time.Hour)
		cacheImage(t, "active", "public", 6*gib, ptr(base))
		cacheImage(t, "active", "public", 4*gib, ptr(base.Add(time.Minute)))
		cacheImage(t, "active", "public", 3*gib, ptr(base.Add(2*time.Minute)))
		var wg sync.WaitGroup
		results := make([]string, 2)
		for i := range results {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, results[i] = doReq(r, http.MethodPost, "/cache/prune", adminHdr())
			}()
		}
		wg.Wait()
		total := 0
		for _, body := range results {
			var got struct {
				Files int `json:"total_files_pruned"`
			}
			_ = json.Unmarshal([]byte(body), &got)
			total += got.Files
		}
		if total != 1 {
			t.Errorf("two concurrent prunes reported %d files in total (%v); want 1", total, results)
		}
	})

	t.Run("actual nodes", func(t *testing.T) {
		r := newGlanceTestRouterForService(t, newGlanceTestServiceFor(t, actual, "stub"))
		existing := cacheImage(t, "active", "public", 1, nil)
		for _, id := range []string{existing, uuid.NewString()} {
			if code, body := doReq(r, http.MethodGet, "/cache/nodes/"+id, adminHdr()); code != http.StatusConflict || !strings.Contains(body, "Centralized caching is not enabled") {
				t.Errorf("admin nodes for %s = %d %s; want 409", id, code, body)
			}
			if code, _ := doReq(r, http.MethodGet, "/cache/nodes/"+id, memberHdr()); code != http.StatusForbidden {
				t.Errorf("member nodes = %d; want 403", code)
			}
		}
	})

	t.Run("actual other methods", func(t *testing.T) {
		r := newGlanceTestRouterForService(t, newGlanceTestServiceFor(t, actual, "stub"))
		for _, tc := range []struct{ method, path, allow string }{
			{http.MethodPut, "/cache/clean", "POST"},
			{http.MethodGet, "/cache/prune", "POST"},
			{http.MethodPost, "/cache/nodes/" + uuid.NewString(), "GET"},
		} {
			w := serve(r, tc.method, tc.path)
			if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != tc.allow {
				t.Errorf("%s %s = %d, Allow %q; want 405, Allow %s", tc.method, tc.path, w.Code, w.Header().Get("Allow"), tc.allow)
			}
		}
	})

	t.Run("previous", func(t *testing.T) {
		r := newGlanceTestRouterForService(t, newGlanceTestServiceFor(t, previous, "stub"))
		uncacheAll(t)
		cached := cacheImage(t, "deactivated", "public", 20*gib, ptr(time.Now()))
		for _, path := range []string{"/cache/clean", "/cache/prune"} {
			w := serve(r, http.MethodPost, path)
			if w.Code != http.StatusMethodNotAllowed || !slices.Equal(allowSet(w.Header().Get("Allow")), []string{"DELETE", "PUT"}) {
				t.Errorf("POST %s = %d, Allow %q; want 405, Allow DELETE, PUT", path, w.Code, w.Header().Get("Allow"))
			}
		}
		if !isCached(t, cached) {
			t.Error("a previous-release POST changed the cache")
		}
		if w := serve(r, http.MethodGet, "/cache/nodes/"+uuid.NewString()); w.Code != http.StatusNotFound {
			t.Errorf("GET /cache/nodes/{id} = %d; want 404", w.Code)
		}
	})
}

func serve(r *gin.Engine, method, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, nil)
	for k, v := range adminHdr() {
		req.Header.Set(k, v)
	}
	r.ServeHTTP(w, req)
	return w
}

func jsonEqual(got, want string) bool {
	var a, b any
	if json.Unmarshal([]byte(got), &a) != nil || json.Unmarshal([]byte(want), &b) != nil {
		return false
	}
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return string(ja) == string(jb)
}

// Prune uncaches the images cached longest ago, in order, only while the rest exceed the cap.
func TestOldestOverCap(t *testing.T) {
	cached := []cachedImage{{ImageID: "a", Size: 4}, {ImageID: "b", Size: 3}, {ImageID: "c", Size: 2}}
	for _, tc := range []struct {
		max   int64
		drop  []string
		bytes int64
	}{
		{9, nil, 0}, {8, []string{"a"}, 4}, {5, []string{"a"}, 4}, {2, []string{"a", "b"}, 7}, {0, []string{"a", "b", "c"}, 9},
	} {
		if drop, bytes := oldestOverCap(cached, tc.max); !slices.Equal(drop, tc.drop) || bytes != tc.bytes {
			t.Errorf("oldestOverCap(max %d) = %v, %d; want %v, %d", tc.max, drop, bytes, tc.drop, tc.bytes)
		}
	}
}
