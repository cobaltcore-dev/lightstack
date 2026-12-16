package nova

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestTenantUsagePagingMarkers pins where a marker is found (SPEC-035 FR-005, clarifications Q2,
// Q6): among live instances, then deleted-instance records, in every project, inside or outside
// the window. The page starts after the marker's (project, id) position.
func TestTenantUsagePagingMarkers(t *testing.T) {
	requireDB(t)
	r := newNovaTestRouter()
	const v = "2.40"

	// after returns the ids of want that sort after marker.
	after := func(ids []string, marker string) []string {
		var out []string
		for _, id := range ids {
			if id > marker {
				out = append(out, id)
			}
		}
		return out
	}
	check := func(t *testing.T, path string, hdr map[string]string, want []string) {
		t.Helper()
		code, page := usageGet(t, r, path, v, hdr)
		if code != http.StatusOK {
			t.Fatalf("GET %s: code=%d body=%v; want 200", path, code, page)
		}
		if got := showPageIDs(page); !slices.Equal(got, want) {
			t.Errorf("GET %s = %v; want %v", path, got, want)
		}
	}

	t.Run("a deleted instance's marker continues after its position", func(t *testing.T) {
		f := newPagingFixture(t)
		base := usageBase()
		// A record whose id sorts strictly inside the live ids, so the page differs from "all".
		var deleted string
		for deleted == "" || deleted <= f.ids[0] || deleted >= f.ids[2] {
			deleted = uuid.NewString()
		}
		if _, err := testPool.Exec(t.Context(),
			`INSERT INTO deleted_instances (id, project_id, name, launched_at, terminated_at) VALUES ($1, $2, 'gone', $3, $4)`,
			deleted, f.project, base.Add(time.Hour), base.Add(2*time.Hour)); err != nil {
			t.Fatal(err)
		}
		check(t, f.show+"&marker="+deleted, f.hdr, after(f.ids, deleted))
	})

	t.Run("another project's marker: before it the whole project, after it nothing", func(t *testing.T) {
		ps := usageProjects(t, 2) // lo < hi
		lo, hi := ps[0], ps[1]
		base := usageBase()
		launched := ptr(base.Add(time.Hour))
		loID := insertUsageInstance(t, lo, "lo", "ACTIVE", ptr(usageFlavorTiny), launched)
		hiID := insertUsageInstance(t, hi, "hi", "ACTIVE", ptr(usageFlavorTiny), launched)
		window := "?" + usageWindow(base, base.Add(10*time.Hour))

		check(t, "/v2.1/os-simple-tenant-usage/"+hi+window+"&marker="+loID, testAuthHdr(hi, seededUserID), []string{hiID})
		check(t, "/v2.1/os-simple-tenant-usage/"+lo+window+"&marker="+hiID, testAuthHdr(lo, seededUserID), nil)
	})

	t.Run("a marker outside the window is a position like any other", func(t *testing.T) {
		f := newPagingFixture(t)
		// Launched after the window ends: never on a page, but still a valid marker.
		var outside string
		for outside == "" || outside <= f.ids[0] || outside >= f.ids[2] {
			outside = insertUsageInstance(t, f.project, "late", "ACTIVE", ptr(usageFlavorTiny), ptr(usageBase().Add(20*time.Hour)))
		}
		check(t, f.show+"&marker="+outside, f.hdr, after(f.ids, outside))
	})
}
