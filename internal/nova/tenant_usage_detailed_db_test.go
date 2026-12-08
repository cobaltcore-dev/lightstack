package nova

import (
	"net/http"
	"testing"
	"time"
)

// TestTenantUsageDetailed pins the every-project report's detailed flag (SPEC-035 FR-019, contract
// C3): instance lists only with detailed=1, totals and links regardless; one project's report lists
// its instances without asking.
func TestTenantUsageDetailed(t *testing.T) {
	requireDB(t)
	r := newNovaTestRouter()
	ps := usageAdjacentProjects(t, 2) // o < p: o's instance is the marker before p's
	o, p := ps[0], ps[1]
	base := usageBase()
	launched := ptr(base.Add(time.Hour))
	marker := insertUsageInstance(t, o, "o", "ACTIVE", ptr(usageFlavorTiny), launched)
	id := insertUsageInstance(t, p, "p1", "ACTIVE", ptr(usageFlavorTiny), launched)
	insertUsageInstance(t, p, "p2", "ACTIVE", ptr(usageFlavorTiny), launched)
	hdr := testAuthHdr(o, seededUserID)
	window := usageWindow(base, base.Add(10*time.Hour))

	index := func(t *testing.T, query string) map[string]any {
		t.Helper()
		code, page := usageGet(t, r, "/v2.1/os-simple-tenant-usage?"+window+query, "2.40", hdr)
		if code != http.StatusOK {
			t.Fatalf("index%s: code=%d body=%v", query, code, page)
		}
		return page
	}
	detailed := entryTotals(usageEntryFor(index(t, "&detailed=1"), p))

	for _, query := range []string{"", "&detailed=0", "&detailed=true"} {
		entry := usageEntryFor(index(t, query), p)
		if _, listed := entry["server_usages"]; listed || entry == nil {
			t.Errorf("index%s: entry %v; want p's totals without server_usages", query, entry)
		}
		if got := entryTotals(entry); got != detailed {
			t.Errorf("index%s: totals %v; want the detailed report's %v", query, got, detailed)
		}
	}
	if entry := usageEntryFor(index(t, "&detailed=1"), p); serverUsageByID(entry, id) == nil {
		t.Errorf("index&detailed=1: p's entry %v does not list instance %s", entry, id)
	}

	t.Run("a full page links on without detailed", func(t *testing.T) {
		page := index(t, "&limit=1&marker="+marker)
		next := usageLinkPath(t, page, "tenant_usages_links")
		if next == "" {
			t.Fatalf("a full page without detailed has no next link: %v", page)
		}
		code, second := usageGet(t, r, next, "2.40", hdr)
		if entry := usageEntryFor(second, p); code != http.StatusOK || entry == nil || entryTotals(entry)[0] == 0 {
			t.Errorf("following %s: code=%d body=%v; want p's second instance", next, code, second)
		}
	})

	t.Run("show lists instances without asking", func(t *testing.T) {
		code, one := usageGet(t, r, "/v2.1/os-simple-tenant-usage/"+p+"?"+window, "2.40", testAuthHdr(p, seededUserID))
		entry, _ := one["tenant_usage"].(map[string]any)
		if code != http.StatusOK || serverUsageByID(entry, id) == nil {
			t.Errorf("show: code=%d body=%v; want the instances listed", code, one)
		}
	})
}
