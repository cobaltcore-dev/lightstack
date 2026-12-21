package glance

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cobaltcore-dev/lightstack/internal/common"
	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"
)

// The web-download import (SPEC-038 FR-014, FR-021, FR-022; research R9–R10). Lightstack fetches
// inside the request and answers 202 once the image is active, or back in queued: a background
// fetch would be an async worker (constitution Article II; register entry 6).

// importFilter is upstream's import_filtering_opts with its defaults (allowed schemes http and
// https, allowed ports 80 and 443) and its address rules (resolve_pinned_address: no loopback, no
// link-local), plus the refusal of unspecified addresses, which Linux connects to the local host
// (register entry 7). It checks a URI before the fetch and every redirect, and pins every connection
// to an address that passed.
type importFilter struct {
	// allowedHosts are exempt from the address rules, as upstream's allowed_hosts. Production sets
	// none; tests list their local servers.
	allowedHosts []string
	allowedPorts []int
	resolver     interface {
		LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
	}
}

// importTimeout bounds each step of reaching a source — resolving its name, connecting, the TLS
// handshake, the response headers, every wait for the body's next bytes — as every external
// dependency is bounded (Article III). The body as a whole streams under the cap, not under a
// deadline, as long as it keeps arriving, and outlives a client that stops waiting (importFromWeb).
const importTimeout = time.Second

func newImportFilter() *importFilter {
	return &importFilter{allowedPorts: []int{80, 443}, resolver: net.DefaultResolver}
}

// check reports why uri may not be fetched, or nil.
func (f *importFilter) check(ctx context.Context, uri string) error {
	u, err := url.Parse(uri)
	if err != nil {
		return fmt.Errorf("unparsable URI: %w", redactedError(err)) // the parser quotes the whole URI
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("scheme %q not allowed", u.Scheme)
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	if n, err := strconv.Atoi(port); err != nil || !slices.Contains(f.allowedPorts, n) {
		return fmt.Errorf("port %s not allowed", port)
	}
	_, err = f.allowedAddrs(ctx, u.Hostname())
	return err
}

// allowedAddrs returns host's addresses that the rules allow: a host given as an IP only in standard
// notation, a name only when it resolves; loopback, link-local and unspecified addresses dropped
// (IPv4-mapped ones unwrapped), unless the host is listed in allowedHosts.
func (f *importFilter) allowedAddrs(ctx context.Context, host string) ([]netip.Addr, error) {
	if host == "" {
		return nil, errors.New("no host")
	}
	addrs, err := f.resolve(ctx, host)
	if err != nil {
		return nil, err
	}
	exempt := slices.Contains(f.allowedHosts, host)
	allowed := addrs[:0]
	for _, a := range addrs {
		if a = a.Unmap(); exempt || !reachesThisHost(a) {
			allowed = append(allowed, a)
		}
	}
	if len(allowed) == 0 {
		return nil, fmt.Errorf("no allowed address for host %s", host)
	}
	return allowed, nil
}

// reachesThisHost reports whether a connection to a stays on this host or its link: loopback and
// link-local as upstream's rule, and unspecified, which Linux connects to the local host.
func reachesThisHost(a netip.Addr) bool {
	return a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsUnspecified()
}

// resolve parses host as an IP in standard notation, or resolves it as a name. A string of digits
// and dots that is no standard IP (2130706433, 127.1, an octal form) is refused: the resolver might
// still read it as an encoded address.
func (f *importFilter) resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a}, nil
	}
	if strings.Trim(host, "0123456789.") == "" {
		return nil, fmt.Errorf("host %s is no IP in standard notation", host)
	}
	ctx, cancel := context.WithTimeout(ctx, importTimeout)
	defer cancel()
	addrs, err := f.resolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, fmt.Errorf("host %s does not resolve: %w", host, err)
	}
	return addrs, nil
}

// dial connects to the first reachable allowed address of the host it is asked for, so every
// connection — the first and every redirect's — goes only where the rules allow, whatever a second
// resolution would say (upstream's pinned connection).
func (f *importFilter) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	addrs, err := f.allowedAddrs(ctx, host)
	if err != nil {
		return nil, err
	}
	d := net.Dialer{Timeout: importTimeout}
	for _, a := range addrs {
		var conn net.Conn
		if conn, err = d.DialContext(ctx, network, net.JoinHostPort(a.String(), port)); err == nil {
			return conn, nil
		}
	}
	return nil, err
}

// checkRedirect holds every redirect to the same rules before it is followed (upstream's
// SafeRedirectHandler), at most ten.
func (f *importFilter) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	return f.check(req.Context(), req.URL.String())
}

// newImportClient is the client every fetch uses: no environment proxy (it would dial on the
// fetch's behalf, past the pin), no transfer compression (the stored bytes are the bytes sent, as
// upstream's client asks for none), no kept-alive connections (each closes after its response, as
// upstream's urllib client sends Connection: close; a pool would keep a socket to every host a tenant
// ever named), and the filter's dial and redirect check.
func newImportClient(f *importFilter) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 nil,
			DisableCompression:    true,
			DisableKeepAlives:     true,
			DialContext:           f.dial,
			TLSHandshakeTimeout:   importTimeout,
			ResponseHeaderTimeout: importTimeout,
		},
		CheckRedirect: f.checkRedirect,
	}
}

// importFromWeb runs a web-download import of an image that passed the checks (importRefusal):
// the claim, the fetch into the store, then 202 — after the fetch, with the image active, or queued
// again with nothing stored when the fetch failed.
func (svc *Service) importFromWeb(c *gin.Context, imageID, uri string) {
	ctx := c.Request.Context()
	defer svc.inFlight.hold(imageID)()
	claimed, err := svc.claimImageData(ctx, imageID, "importing")
	if err != nil {
		log.Error().Err(err).Str("image_id", imageID).Msg("web-download: failed to claim the image")
		common.SendError(c, common.NewInternalServerError("failed to start the import"))
		return
	}
	if !claimed {
		common.SendError(c, common.NewConflictError(webDownload.refusal))
		return
	}
	// The answer comes after the fetch, however long it takes: the server's write deadline must not
	// close the connection first (FR-021). Only this request lifts it.
	if err := http.NewResponseController(c.Writer).SetWriteDeadline(time.Time{}); err != nil {
		log.Warn().Err(err).Msg("web-download: cannot lift the write deadline")
	}
	// Detached from the request: a client that stops waiting does not cancel the import, as
	// upstream's import task runs whatever its client does (register entry 6). The cap and the stall
	// bound (fetchImageData) bound it.
	if err := svc.fetchImageData(context.WithoutCancel(ctx), imageID, uri); err != nil {
		log.Warn().Err(redactedError(err)).Str("image_id", imageID).Str("source", redactedSource(uri)).
			Msg("web-download failed; the image is queued again")
		svc.abandonImageData(imageID, "importing")
	}
	c.Status(http.StatusAccepted)
}

// fetchImageData fetches uri and stores it as the image's data, at most the upload cap read,
// whether or not the source sends a length. net/http enforces a declared Content-Length: a shorter
// body fails the read, and a longer one is cut at it. A source that sends nothing for importTimeout
// while the body is read fails the fetch: the fetch alone is cancelled, never the store's work.
func (svc *Service) fetchImageData(ctx context.Context, imageID, uri string) error {
	fetchCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, uri, nil)
	if err != nil {
		return err
	}
	resp, err := svc.importClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("source answered %s", resp.Status)
	}
	body := &stallGuard{r: http.MaxBytesReader(nil, resp.Body, svc.uploadCap), idle: importTimeout,
		stall: func() { cancel(errSourceStalled) }}
	return svc.storeImageData(ctx, imageID, "importing", body)
}

var errSourceStalled = fmt.Errorf("the source sent nothing for %v", importTimeout)

// stallGuard calls stall when one read of r waits longer than idle: a source that has stopped
// sending. Only the wait inside a read counts, so a store slower than the source is no stall.
type stallGuard struct {
	r     io.Reader
	idle  time.Duration
	stall func()
}

func (g *stallGuard) Read(p []byte) (int, error) {
	t := time.AfterFunc(g.idle, g.stall)
	defer t.Stop()
	return g.r.Read(p)
}

// redactedSource is how a source URI is logged: scheme, host, port and path, without its user
// information, query or fragment. Those carry a source's credentials — a basic-auth password, a
// presigned URL's signature or token — and no list of key names could know every signing scheme's.
func redactedSource(uri string) string {
	u, err := url.Parse(uri)
	if err != nil {
		return "(unparsable)"
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String()
}

// redactedError is err with the URI inside its url.Error, if it has one, redacted as redactedSource
// does: the HTTP client's errors keep the query (it strips only a password), and the parser's quote
// the whole URI. A wrapper that already wrote the URI into its own text is out of its reach, so an
// error that wraps one is redacted where it is made (check).
func redactedError(err error) error {
	var uerr *url.Error
	if errors.As(err, &uerr) {
		uerr.URL = redactedSource(uerr.URL)
	}
	return err
}

// importFromRefusal checks an import task's import_from as upstream's
// validate_legacy_import_from_uri does (bug 2152110): http or https only, no file source, and the
// same filter as web-download. It returns upstream's message, or "" for an allowed location.
func (f *importFilter) importFromRefusal(ctx context.Context, location any) string {
	uri, _ := location.(string)
	switch {
	case uri == "" && location == nil:
		return "Invalid location: None"
	case uri == "":
		return fmt.Sprintf("Invalid location: %v", location)
	case strings.HasPrefix(uri, "file:///"), strings.HasPrefix(uri, "filesystem:///"):
		return "File based imports are not allowed. Please use a non-local source of image data."
	case !strings.HasPrefix(uri, "http://") && !strings.HasPrefix(uri, "https://"):
		return "The given uri is not valid. Please specify a valid uri from the following list of supported uri ['http']"
	case f.check(ctx, uri) != nil:
		return "URI for legacy import task does not pass filtering: " + uri
	}
	return ""
}
