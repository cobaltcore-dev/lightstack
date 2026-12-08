package nova

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"
)

// pagingFixture is a project with three instances of m1.tiny launched inside the window
// base..base+10h, its ids in ascending order, and the admin headers and show path for it.
type pagingFixture struct {
	project string
	ids     []string
	hdr     map[string]string
	show    string // the show path with the window, without paging parameters
}

func newPagingFixture(t *testing.T) pagingFixture {
	t.Helper()
	project := usageProject(t)
	base := usageBase()
	var ids []string
	for i := range 3 {
		ids = append(ids, insertUsageInstance(t, project, fmt.Sprintf("paged-%d", i), "ACTIVE",
			ptr(usageFlavorTiny), ptr(base.Add(time.Duration(i+1)*time.Hour))))
	}
	sort.Strings(ids)
	return pagingFixture{
		project: project,
		ids:     ids,
		hdr:     testAuthHdr(project, seededUserID),
		show:    "/v2.1/os-simple-tenant-usage/" + project + "?" + usageWindow(base, base.Add(10*time.Hour)),
	}
}

// TestTenantUsagePagingShow pins upstream's paging of one project's report from 2.40 (SPEC-035
// FR-001–FR-007, contract C2): limit and marker are honoured in (project, id) order, a full page
// links to the next, and the pages add up to the unpaged report.
func TestTenantUsagePagingShow(t *testing.T) {
	requireDB(t)
	r := newNovaTestRouter()
	f := newPagingFixture(t)
	const v = "2.40"

	t.Run("limit=1 takes N+1 requests, each instance once, in order", func(t *testing.T) {
		pages := followUsage(t, r, f.show+"&limit=1", v, "tenant_usage_links", f.hdr)
		if len(pages) != len(f.ids)+1 {
			t.Fatalf("paging %d instances at limit=1 took %d requests; want %d", len(f.ids), len(pages), len(f.ids)+1)
		}
		var got []string
		for _, p := range pages {
			got = append(got, showPageIDs(p)...)
		}
		if !slices.Equal(got, f.ids) {
			t.Errorf("paged ids = %v; want %v", got, f.ids)
		}
		if last := showPageIDs(pages[len(pages)-1]); len(last) != 0 {
			t.Errorf("last page holds %v; want no instances", last)
		}
	})

	t.Run("a full page links to the next, keeping the query", func(t *testing.T) {
		pages := followUsage(t, r, f.show+"&limit=1", v, "tenant_usage_links", f.hdr)
		for i, p := range pages[:len(pages)-1] {
			next, err := url.Parse(usageLinkPath(t, p, "tenant_usage_links"))
			if err != nil {
				t.Fatal(err)
			}
			q := next.Query()
			ids := showPageIDs(p)
			if q.Get("limit") != "1" || q.Get("start") == "" || q.Get("end") == "" {
				t.Errorf("page %d next link %q dropped a query parameter", i, next)
			}
			if len(ids) == 0 || q.Get("marker") != ids[len(ids)-1] {
				t.Errorf("page %d next link marker = %q; want the page's last instance (%v)", i, q.Get("marker"), ids)
			}
		}
	})

	t.Run("the pages add up to the unpaged report", func(t *testing.T) {
		code, whole := usageGet(t, r, f.show, v, f.hdr)
		if code != http.StatusOK {
			t.Fatalf("unpaged: code=%d body=%v", code, whole)
		}
		want := entryTotals(whole["tenant_usage"].(map[string]any))
		var sum [4]float64
		for _, p := range followUsage(t, r, f.show+"&limit=1", v, "tenant_usage_links", f.hdr) {
			entry, _ := p["tenant_usage"].(map[string]any)
			for i, x := range entryTotals(entry) {
				sum[i] += x
			}
		}
		for i := range sum {
			if math.Abs(sum[i]-want[i]) > 1e-6 {
				t.Errorf("sum of page totals = %v; want the unpaged totals %v", sum, want)
				break
			}
		}
	})

	for _, tc := range []struct {
		name, query string
		want        [][]string // ids per page
	}{
		{"marker on the last instance: no instances", "&marker=" + f.ids[2], [][]string{nil}},
		{"limit=2: a full page, then a short one", "&limit=2", [][]string{f.ids[:2], f.ids[2:]}},
		{"no limit: one page of all", "", [][]string{f.ids}},
		{"limit above 1000 is capped silently", "&limit=5000", [][]string{f.ids}},
		{"limit=0: no instances, no link", "&limit=0", [][]string{nil}},
		// Upstream reads limit and marker with webob, which answers a repeated key with its last value.
		{"repeated limit: the last one decides", "&limit=5&limit=2", [][]string{f.ids[:2], f.ids[2:]}},
		{"repeated marker: the last one decides", "&marker=" + uuid.NewString() + "&marker=" + f.ids[0], [][]string{f.ids[1:]}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pages := followUsage(t, r, f.show+tc.query, v, "tenant_usage_links", f.hdr)
			if len(pages) != len(tc.want) {
				t.Fatalf("%s took %d requests; want %d", tc.query, len(pages), len(tc.want))
			}
			for i, p := range pages {
				if got := showPageIDs(p); !slices.Equal(got, tc.want[i]) {
					t.Errorf("%s page %d = %v; want %v", tc.query, i, got, tc.want[i])
				}
			}
		})
	}
}
