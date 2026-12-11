package nova

import (
	"net/http"
	"slices"
	"sort"
	"testing"
	"time"
)

// TestTenantUsagePagingIndex pins the every-project report's paging from 2.40 (SPEC-035
// FR-001, FR-007, FR-008, contract C3): instances in (project, id) order across projects, a
// project split by a page boundary on both pages with page-local totals, and a link on every
// full page.
//
// The index sees every package's rows, so the walk starts at a marker of this test's own and stops
// once it has passed its last project: every marker it follows is one of its own instances, and no
// other test's cleanup can pull one away mid-walk. The adjacent project ids keep other projects
// from sorting in between.
func TestTenantUsagePagingIndex(t *testing.T) {
	requireDB(t)
	r := newNovaTestRouter()
	ps := usageAdjacentProjects(t, 3) // o < p < q
	o, p, q := ps[0], ps[1], ps[2]
	base := usageBase()
	launched := ptr(base.Add(time.Hour))
	start := insertUsageInstance(t, o, "o", "ACTIVE", ptr(usageFlavorTiny), launched)
	pIDs := []string{
		insertUsageInstance(t, p, "p1", "ACTIVE", ptr(usageFlavorTiny), launched),
		insertUsageInstance(t, p, "p2", "ACTIVE", ptr(usageFlavorTiny), launched),
	}
	sort.Strings(pIDs)
	qID := insertUsageInstance(t, q, "q", "ACTIVE", ptr(usageFlavorTiny), launched)
	hdr := testAuthHdr(o, seededUserID)

	path := "/v2.1/os-simple-tenant-usage?" + usageWindow(base, base.Add(10*time.Hour)) +
		"&detailed=1&limit=1&marker=" + start
	var got []string
	pPages := 0
	for range 10 {
		code, page := usageGet(t, r, path, "2.40", hdr)
		if code != http.StatusOK {
			t.Fatalf("GET %s: code=%d body=%v", path, code, page)
		}
		for _, project := range []string{p, q} {
			entry := usageEntryFor(page, project)
			if entry == nil {
				continue
			}
			ids := serverIDs(entry)
			got = append(got, ids...)
			if project == p {
				pPages++
				if len(ids) != 1 || entryTotals(entry)[0] != entry["server_usages"].([]any)[0].(map[string]any)["hours"].(float64) {
					t.Errorf("p's entry on page %d holds %v with totals %v; want one instance, totalled alone", pPages, ids, entryTotals(entry))
				}
			}
		}
		if slices.Contains(got, qID) {
			break
		}
		if path = usageLinkPath(t, page, "tenant_usages_links"); path == "" {
			t.Fatalf("page holding %v has no next link before q's instance was reached; body: %v", got, page)
		}
	}
	if want := append(slices.Clone(pIDs), qID); !slices.Equal(got, want) {
		t.Errorf("walked ids = %v; want %v (p's in id order, then q's)", got, want)
	}
	if pPages != 2 {
		t.Errorf("p appeared on %d pages; want 2 (one instance each)", pPages)
	}
}
