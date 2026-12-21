package glance

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"testing"
)

// fakeResolver answers names from a table; a name it does not know does not resolve.
type fakeResolver map[string][]string

func (f fakeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	addrs, ok := f[host]
	if !ok {
		return nil, errors.New("no such host")
	}
	out := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, netip.MustParseAddr(a))
	}
	return out, nil
}

func testFilter() *importFilter {
	f := newImportFilter()
	f.resolver = fakeResolver{
		"images.example.com":  {"203.0.113.10"},
		"loopback.example":    {"127.0.0.1"},
		"unspecified.example": {"0.0.0.0"},
		"mixed.example":       {"127.0.0.1", "203.0.113.11"},
	}
	return f
}

// The import filter is upstream's import_filtering_opts with its defaults, plus the refusal of
// unspecified addresses (SPEC-038 FR-014, FR-022, research R10).
func TestImportFilter(t *testing.T) {
	ctx := context.Background()
	f := testFilter()
	for _, uri := range []string{
		"ftp://images.example.com/x", "file:///etc/passwd", "http://images.example.com:8080/x",
		"http://2130706433/x", "http://0x7f000001/x", "http://017700000001/x", "http://127.1/x",
		"http://127.0.0.1/x", "http://[::1]/x", "http://[::ffff:127.0.0.1]/x",
		"http://169.254.169.254/latest/meta-data", "http://[fe80::1]/x",
		"http://0.0.0.0/x", "http://[::]/x", "http://[::ffff:0.0.0.0]/x",
		"http://loopback.example/x", "http://unspecified.example/x", "http://nowhere.example/x",
		"http:///x", "not a uri",
	} {
		if err := f.check(ctx, uri); err == nil {
			t.Errorf("check(%q) passed; want it refused", uri)
		}
	}
	for _, uri := range []string{
		"http://10.0.0.5/x", "https://192.168.1.1:443/x", "http://images.example.com/x",
		"https://images.example.com/x", "http://mixed.example/x",
	} {
		if err := f.check(ctx, uri); err != nil {
			t.Errorf("check(%q) = %v; want it allowed", uri, err)
		}
	}
}

// A name resolving to an allowed and a refused address keeps only the allowed one, so the dial
// never reaches the refused one.
func TestImportFilterDropsRefusedAddresses(t *testing.T) {
	addrs, err := testFilter().allowedAddrs(context.Background(), "mixed.example")
	if err != nil || !slices.Equal(addrs, []netip.Addr{netip.MustParseAddr("203.0.113.11")}) {
		t.Errorf("allowedAddrs(mixed.example) = %v, %v; want only 203.0.113.11", addrs, err)
	}
}

// A host listed as allowed is exempt from the loopback rule, as upstream's allowed_hosts; the port
// list still applies.
func TestImportFilterAllowedHosts(t *testing.T) {
	ctx := context.Background()
	f := testFilter()
	f.allowedHosts = []string{"127.0.0.1"}
	if err := f.check(ctx, "http://127.0.0.1/x"); err != nil {
		t.Errorf("an allowed host was refused: %v", err)
	}
	if err := f.check(ctx, "http://127.0.0.1:8080/x"); err == nil {
		t.Error("an allowed host on a refused port passed")
	}
	f.allowedPorts = append(f.allowedPorts, 8080)
	if err := f.check(ctx, "http://127.0.0.1:8080/x"); err != nil {
		t.Errorf("an allowed host on an allowed port was refused: %v", err)
	}
}

// rebindingResolver answers first on its first lookup and then on every later one, as a name whose
// owner rebinds it between the check and the connection.
type rebindingResolver struct {
	first, then netip.Addr
	calls       int
}

func (r *rebindingResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	r.calls++
	if r.calls == 1 {
		return []netip.Addr{r.first}, nil
	}
	return []netip.Addr{r.then}, nil
}

// The dial applies the address rules again to the address it is about to connect to: a name that
// passed the check and then rebinds to loopback is not connected to (upstream's pinned connection,
// research R10).
func TestImportFilterPinsTheDial(t *testing.T) {
	ctx := context.Background()
	f := newImportFilter()
	f.resolver = &rebindingResolver{first: netip.MustParseAddr("203.0.113.10"), then: netip.MustParseAddr("127.0.0.1")}
	if err := f.check(ctx, "http://rebind.example/x"); err != nil {
		t.Fatalf("check before the rebinding = %v; want it allowed", err)
	}
	if conn, err := f.dial(ctx, "tcp", "rebind.example:80"); err == nil {
		_ = conn.Close()
		t.Error("the dial connected to a name that now resolves to loopback")
	}
	if _, err := f.dial(ctx, "tcp", "no-port"); err == nil {
		t.Error("the dial accepted an address without a port")
	}
}

// A redirect chain is followed at most ten hops, each held to the rules.
func TestImportFilterStopsAfterTenRedirects(t *testing.T) {
	f := testFilter()
	req := httptest.NewRequest(http.MethodGet, "http://images.example.com/x", nil)
	if err := f.checkRedirect(req, make([]*http.Request, 9)); err != nil {
		t.Errorf("the tenth hop = %v; want it followed", err)
	}
	if err := f.checkRedirect(req, make([]*http.Request, 10)); err == nil {
		t.Error("an eleventh hop was followed")
	}
}
