package nova

import (
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestTenantUsageBelow240 pins the report below microversion 2.40 (SPEC-035 FR-009, contract C6):
// limit and marker are not read, no page links on, at most the first 1000 instances in (project,
// id) order come back — and the window and figures are the same as at 2.40.
func TestTenantUsageBelow240(t *testing.T) {
	requireDB(t)
	r := newNovaTestRouter()
	f := newPagingFixture(t)

	t.Run("limit and marker are ignored, no link", func(t *testing.T) {
		for _, query := range []string{"&limit=1&marker=" + f.ids[0], "&marker=" + uuid.NewString()} {
			code, page := usageGet(t, r, f.show+query, "2.39", f.hdr)
			if code != http.StatusOK {
				t.Fatalf("2.39%s: code=%d body=%v; want 200", query, code, page)
			}
			if got := showPageIDs(page); !slices.Equal(got, f.ids) {
				t.Errorf("2.39%s = %v; want every instance %v", query, got, f.ids)
			}
			if _, linked := page["tenant_usage_links"]; linked {
				t.Errorf("2.39%s carries a next link: %v", query, page)
			}
		}
	})

	t.Run("the figures are those of 2.40", func(t *testing.T) {
		_, old := usageGet(t, r, f.show, "2.39", f.hdr)
		_, cur := usageGet(t, r, f.show, "2.40", f.hdr)
		oldEntry, _ := old["tenant_usage"].(map[string]any)
		curEntry, _ := cur["tenant_usage"].(map[string]any)
		if a, b := entryTotals(oldEntry), entryTotals(curEntry); a != b || a[0] == 0 {
			t.Errorf("totals at 2.39 %v; at 2.40 %v; want the same, non-zero", a, b)
		}
	})

	t.Run("at most the first 1000 instances", func(t *testing.T) {
		project := usageProject(t)
		launched := usageBase().Add(time.Hour)
		ids := make([]string, 1001)
		var values []string
		var args []any
		for i := range ids {
			ids[i] = uuid.NewString()
			n := len(args)
			values = append(values, fmt.Sprintf("($%d, 'bulk', $%d, $%d, $%d, 'ACTIVE', $%d, $%d)", n+1, n+2, n+3, n+4, n+5, n+6))
			args = append(args, ids[i], project, seededUserID, usageFlavorTiny, launched, launched)
		}
		if _, err := testPool.Exec(t.Context(),
			`INSERT INTO instances (id, name, project_id, user_id, flavor_id, status, created_at, launched_at) VALUES `+
				strings.Join(values, ", "), args...); err != nil {
			t.Fatalf("insert 1001 instances: %v", err)
		}
		sort.Strings(ids)
		path := "/v2.1/os-simple-tenant-usage/" + project + "?" + usageWindow(usageBase(), usageBase().Add(10*time.Hour))
		code, page := usageGet(t, r, path, "2.39", testAuthHdr(project, seededUserID))
		if code != http.StatusOK {
			t.Fatalf("code=%d", code)
		}
		if got := showPageIDs(page); !slices.Equal(got, ids[:1000]) {
			t.Errorf("2.39 listed %d instances; want the first 1000 in id order", len(got))
		}
	})
}
