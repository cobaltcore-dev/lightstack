package glance

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5" // #nosec G501 -- Glance's checksum is MD5; the test compares it
	"database/sql"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// importImage seeds an image of the seeded project for an import. A format given as "" is NULL.
func importImage(t *testing.T, status, diskFormat, containerFormat string) string {
	t.Helper()
	id := uuid.NewString()
	nullable := func(v string) any {
		if v == "" {
			return nil
		}
		return v
	}
	if _, err := testPool.Exec(context.Background(),
		`INSERT INTO images (id, name, project_id, status, visibility, disk_format, container_format)
		 VALUES ($1, 'web-download', $2, $3, 'private', $4, $5)`,
		id, seededProjectID, status, nullable(diskFormat), nullable(containerFormat)); err != nil {
		t.Fatalf("seed an image: %v", err)
	}
	t.Cleanup(func() { _, _ = testPool.Exec(context.Background(), "DELETE FROM images WHERE id = $1", id) })
	return id
}

func importBody(method, uri string) string {
	if uri == "" {
		return fmt.Sprintf(`{"method":{"name":%q}}`, method)
	}
	return fmt.Sprintf(`{"method":{"name":%q,"uri":%q}}`, method, uri)
}

// admitSource lets the service's import filter reach a test server on loopback and its port, as
// upstream's allowed_hosts and allowed_ports would.
func admitSource(t *testing.T, svc *Service, srv *httptest.Server) {
	t.Helper()
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	svc.importFilter.allowedHosts = append(svc.importFilter.allowedHosts, u.Hostname())
	svc.importFilter.allowedPorts = append(svc.importFilter.allowedPorts, port)
}

func imageRow(t *testing.T, id string) (status string, size sql.NullInt64, checksum sql.NullString) {
	t.Helper()
	if err := testPool.QueryRow(context.Background(),
		`SELECT status, size_bytes, checksum FROM images WHERE id = $1`, id).Scan(&status, &size, &checksum); err != nil {
		t.Fatalf("read image %s: %v", id, err)
	}
	return status, size, checksum
}

func md5Hex(b []byte) string {
	sum := md5.Sum(b) // #nosec G401 -- Glance's checksum is MD5
	return hex.EncodeToString(sum[:])
}

// web-download fetches the source and stores it, under upstream's rules, and answers 202 once the
// fetch has ended (SPEC-038 FR-014, FR-021, FR-022, research R9–R10). Both values.
func TestWebDownload(t *testing.T) {
	requireDB(t)
	for _, name := range apiversion.Names() {
		t.Run(name, func(t *testing.T) {
			rel, _ := apiversion.Select(name)
			svc := newGlanceTestServiceFor(t, rel, "stub")
			r := newGlanceTestRouterForService(t, svc)
			post := func(id, body string) (int, string) {
				return doReqBody(r, http.MethodPost, "/images/"+id+"/import", body, memberHdr())
			}

			t.Run("success", func(t *testing.T) {
				var claim string
				id := importImage(t, "queued", "raw", "bare")
				src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					s, by, owner := claimOf(t, id)
					claim = s + "/" + by.String + "/" + owner.String
					_, _ = w.Write([]byte("abc"))
				}))
				defer src.Close()
				admitSource(t, svc, src)
				if code, body := post(id, importBody("web-download", src.URL+"/img")); code != http.StatusAccepted {
					t.Fatalf("import = %d %s; want 202", code, body)
				}
				if want := "importing/" + svc.owner.Node + "/" + svc.owner.ID; claim != want {
					t.Errorf("during the fetch the image read %q; want %q", claim, want)
				}
				status, size, checksum := imageRow(t, id)
				if status != "active" || size.Int64 != 3 || checksum.String != md5Hex([]byte("abc")) {
					t.Errorf("after the import: %s, size %v, checksum %v; want active, 3, md5(abc)", status, size, checksum)
				}
				if _, by, owner := claimOf(t, id); by.Valid || owner.Valid {
					t.Error("the claim was not cleared")
				}
				if !storedData(t, svc, id) {
					t.Error("nothing stored")
				}
			})

			t.Run("no transfer decoding", func(t *testing.T) {
				var gz bytes.Buffer
				zw := gzip.NewWriter(&gz)
				_, _ = zw.Write([]byte("plain image bytes"))
				_ = zw.Close()
				var askedGzip atomic.Bool
				id := importImage(t, "queued", "raw", "bare")
				src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					askedGzip.Store(strings.Contains(req.Header.Get("Accept-Encoding"), "gzip"))
					w.Header().Set("Content-Encoding", "gzip")
					_, _ = w.Write(gz.Bytes())
				}))
				defer src.Close()
				admitSource(t, svc, src)
				if code, body := post(id, importBody("web-download", src.URL)); code != http.StatusAccepted {
					t.Fatalf("import = %d %s", code, body)
				}
				if askedGzip.Load() {
					t.Error("the fetch asked for gzip; upstream's client asks for no compression")
				}
				if _, size, checksum := imageRow(t, id); size.Int64 != int64(gz.Len()) || checksum.String != md5Hex(gz.Bytes()) {
					t.Errorf("stored size %v checksum %v; want the %d gzip bytes as sent", size, checksum, gz.Len())
				}
			})

			t.Run("cap without Content-Length", func(t *testing.T) {
				svc.uploadCap = 10
				defer func() { svc.uploadCap = defaultMaxImageUploadBytes }()
				id := importImage(t, "queued", "raw", "bare")
				src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					for range 11 {
						_, _ = w.Write([]byte("x"))
						w.(http.Flusher).Flush() // chunked: no Content-Length
					}
				}))
				defer src.Close()
				admitSource(t, svc, src)
				post(id, importBody("web-download", src.URL))
				if status, _, _ := imageRow(t, id); status != "queued" || storedData(t, svc, id) {
					t.Errorf("over the cap: image %s, data stored %v; want queued, nothing stored", status, storedData(t, svc, id))
				}
			})

			t.Run("short body", func(t *testing.T) {
				id := importImage(t, "queued", "raw", "bare")
				src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					conn, buf, _ := w.(http.Hijacker).Hijack()
					_, _ = buf.WriteString("HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\nabc")
					_ = buf.Flush()
					_ = conn.Close()
				}))
				defer src.Close()
				admitSource(t, svc, src)
				post(id, importBody("web-download", src.URL))
				if status, _, _ := imageRow(t, id); status != "queued" || storedData(t, svc, id) {
					t.Errorf("short body: image %s; want queued, nothing stored", status)
				}
			})

			t.Run("redirects are filtered", func(t *testing.T) {
				var targetHits atomic.Int32
				target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					targetHits.Add(1)
					_, _ = w.Write([]byte("should not be fetched"))
				}))
				defer target.Close()
				_, targetPort, _ := net.SplitHostPort(strings.TrimPrefix(target.URL, "http://"))
				for _, dest := range []string{
					"http://127.0.0.2:" + targetPort + "/",  // loopback, not admitted
					"http://2130706433:" + targetPort + "/", // an encoded IP
					"http://0.0.0.0:" + targetPort + "/",    // unspecified: would reach the target
				} {
					id := importImage(t, "queued", "raw", "bare")
					src := httptest.NewServer(http.RedirectHandler(dest, http.StatusFound))
					admitSource(t, svc, src)
					svc.importFilter.allowedPorts = append(svc.importFilter.allowedPorts, mustPort(t, targetPort))
					post(id, importBody("web-download", src.URL))
					src.Close()
					if status, _, _ := imageRow(t, id); status != "queued" {
						t.Errorf("redirect to %s: image %s; want queued", dest, status)
					}
				}
				if n := targetHits.Load(); n != 0 {
					t.Errorf("a refused redirect reached the target %d times", n)
				}
			})

			t.Run("source answers 404", func(t *testing.T) {
				id := importImage(t, "queued", "raw", "bare")
				src := httptest.NewServer(http.NotFoundHandler())
				defer src.Close()
				admitSource(t, svc, src)
				post(id, importBody("web-download", src.URL))
				if status, _, _ := imageRow(t, id); status != "queued" {
					t.Errorf("a 404 source left the image %s; want queued", status)
				}
			})

			t.Run("checks before any fetch", func(t *testing.T) {
				queued := importImage(t, "queued", "raw", "bare")
				if code, _ := post(queued, importBody("web-download", "")); code != http.StatusBadRequest {
					t.Errorf("no uri = %d; want 400", code)
				}
				uri := "http://169.254.169.254/latest/meta-data" // link-local: never admitted
				if code, body := post(queued, importBody("web-download", uri)); code != http.StatusBadRequest ||
					!strings.Contains(body, "URI for web-download does not pass filtering: "+uri) {
					t.Errorf("a filtered uri = %d %s; want 400 with upstream's message", code, body)
				}
				if status, _, _ := imageRow(t, queued); status != "queued" {
					t.Errorf("a refused import left the image %s", status)
				}
				for _, tc := range []struct{ status, disk, container, msg string }{
					{"active", "raw", "bare", "Image with status active cannot be target for import"},
					{"killed", "raw", "bare", "Image needs to be in 'queued' state to use 'web-download' method"},
					{"queued", "raw", "", "'container_format' needs to be set before import"},
					{"queued", "", "bare", "'disk_format' needs to be set before import"},
				} {
					id := importImage(t, tc.status, tc.disk, tc.container)
					if code, body := post(id, importBody("web-download", "http://203.0.113.9/x")); code != http.StatusConflict || !strings.Contains(body, tc.msg) {
						t.Errorf("%s/%q/%q = %d %s; want 409 %q", tc.status, tc.disk, tc.container, code, body, tc.msg)
					}
				}
				other := importImage(t, "queued", "raw", "bare")
				if code, _ := doReqBody(r, http.MethodPost, "/images/"+other+"/import",
					importBody("web-download", "http://203.0.113.9/x"), hdr(otherCacheProject, "member")); code != http.StatusNotFound {
					t.Errorf("another project's image = %d; want 404", code)
				}
			})
		})
	}
}

// The answer comes once the fetch has ended, however long it takes: the server's own write
// deadline does not close the connection first (SPEC-038 FR-021, constitution register entry 6).
func TestWebDownloadOutlastsTheWriteDeadline(t *testing.T) {
	requireDB(t)
	svc := newGlanceTestService(t)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		for range 6 {
			_, _ = w.Write([]byte("chunk"))
			w.(http.Flusher).Flush()
			time.Sleep(100 * time.Millisecond)
		}
	}))
	defer src.Close()
	admitSource(t, svc, src)
	api := httptest.NewUnstartedServer(newGlanceTestRouterForService(t, svc))
	api.Config.WriteTimeout = 200 * time.Millisecond
	api.Start()
	defer api.Close()

	id := importImage(t, "queued", "raw", "bare")
	req, _ := http.NewRequest(http.MethodPost, api.URL+"/images/"+id+"/import", strings.NewReader(importBody("web-download", src.URL)))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range memberHdr() {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("the client lost the answer of a fetch longer than the write timeout: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Errorf("import = %d; want 202", resp.StatusCode)
	}
	if status, _, _ := imageRow(t, id); status != "active" {
		t.Errorf("image %s; want active", status)
	}
}

// A client that gives up before the answer does not cancel the import: upstream's task completes
// whatever its client does, so the image ends active here too (SPEC-038 FR-021, register entry 6).
func TestWebDownloadOutlastsTheClient(t *testing.T) {
	requireDB(t)
	svc := newGlanceTestService(t)
	started, release := make(chan struct{}), make(chan struct{})
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		_, _ = w.Write([]byte("abc"))
	}))
	defer src.Close()
	admitSource(t, svc, src)
	r := newGlanceTestRouterForService(t, svc)

	id := importImage(t, "queued", "raw", "bare")
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/images/"+id+"/import",
		strings.NewReader(importBody("web-download", src.URL)))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range memberHdr() {
		req.Header.Set(k, v)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.ServeHTTP(httptest.NewRecorder(), req)
	}()
	<-started
	cancel() // the client goes away while the source has not answered yet
	close(release)
	<-done
	if status, size, _ := imageRow(t, id); status != "active" || size.Int64 != 3 {
		t.Errorf("after the client went away: image %s, size %v; want active, 3", status, size)
	}
}

// An image claimed by another write between the checks and the claim is not imported: the claim is
// compare-and-set on queued, and its loss answers upstream's 409.
func TestWebDownloadLosesTheClaim(t *testing.T) {
	requireDB(t)
	svc := newGlanceTestService(t)
	id := importImage(t, "saving", "raw", "bare") // an upload claimed it after the checks passed
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/images/"+id+"/import", nil)
	svc.importFromWeb(c, id, "http://203.0.113.9/x")
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Image needs to be in 'queued' state to use 'web-download' method") {
		t.Errorf("a lost claim = %d %s; want 409 with upstream's message", w.Code, w.Body.String())
	}
	if status, _, _ := imageRow(t, id); status != "saving" {
		t.Errorf("a lost claim left the image %s; want saving", status)
	}
}

func mustPort(t *testing.T, p string) int {
	t.Helper()
	n, err := strconv.Atoi(p)
	if err != nil {
		t.Fatal(err)
	}
	return n
}
