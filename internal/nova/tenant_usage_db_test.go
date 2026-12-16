package nova

import (
	"math"
	"net/http"
	"testing"
	"time"
)

// serverUsageByID returns the entry's server usage for instance id, or nil.
func serverUsageByID(entry map[string]any, id string) map[string]any {
	usages, _ := entry["server_usages"].([]any)
	for _, u := range usages {
		if m := u.(map[string]any); m["instance_id"] == id {
			return m
		}
	}
	return nil
}

// TestTenantUsageFigures pins the report's figures to upstream's (SPEC-035 FR-011–FR-015,
// contract C1): the instances active in the window, deleted ones included; each one's hours inside
// the window; totals weighted by those hours; the flavor's name; launch and termination times; the
// VM state; and the window itself as the entry's start and stop. One project's report and its
// entry in the every-project report agree.
func TestTenantUsageFigures(t *testing.T) {
	requireDB(t)
	r := newNovaTestRouter()
	project := usageProject(t)
	hdr := testAuthHdr(project, seededUserID)
	base := usageBase()
	tiny := ptr(usageFlavorTiny)

	a := insertUsageInstance(t, project, "a", "ACTIVE", tiny, ptr(base.Add(-2*time.Hour)))
	b := insertDeletedInstance(t, project, "b", true, ptr(base.Add(4*time.Hour)), base.Add(6*time.Hour))
	c := insertUsageInstance(t, project, "c", "SHUTOFF", tiny, ptr(base.Add(8*time.Hour)))
	d := insertUsageInstance(t, project, "d", "ERROR", tiny, nil)                          // never launched
	e := insertUsageInstance(t, project, "e", "ACTIVE", tiny, ptr(base.Add(11*time.Hour))) // after the window
	window := usageWindow(base, base.Add(10*time.Hour))

	check := func(t *testing.T, form string, entry map[string]any) {
		t.Helper()
		if entry == nil {
			t.Fatalf("%s: no entry for the project", form)
		}
		want := [4]float64{14, 14, 14 * 512, 14} // hours a 10 + b 2 + c 2; m1.tiny is 1 vCPU, 512 MB, 1 GB
		got := entryTotals(entry)
		for i := range want {
			if math.Abs(got[i]-want[i]) > 1e-6 {
				t.Errorf("%s: totals (hours, vCPU-h, MB-h, GB-h) = %v; want %v", form, got, want)
				break
			}
		}
		if entry["start"] != base.Format(usageTimeLayout) || entry["stop"] != base.Add(10*time.Hour).Format(usageTimeLayout) {
			t.Errorf("%s: start/stop = %v/%v; want the window", form, entry["start"], entry["stop"])
		}
		for _, absent := range []string{d, e} {
			if serverUsageByID(entry, absent) != nil {
				t.Errorf("%s: instance %s is outside the window or never launched, but is listed", form, absent)
			}
		}
		for _, tc := range []struct {
			id, state      string
			hours          float64
			started, ended any
			uptime         float64 // checked only for a terminated instance
		}{
			{a, "active", 10, base.Add(-2 * time.Hour).Format(usageTimeLayout), nil, -1},
			{b, "terminated", 2, base.Add(4 * time.Hour).Format(usageTimeLayout), base.Add(6 * time.Hour).Format(usageTimeLayout), 7200},
			{c, "stopped", 2, base.Add(8 * time.Hour).Format(usageTimeLayout), nil, -1},
		} {
			u := serverUsageByID(entry, tc.id)
			if u == nil {
				t.Errorf("%s: instance %s missing", form, tc.id)
				continue
			}
			if h, _ := u["hours"].(float64); math.Abs(h-tc.hours) > 1e-6 {
				t.Errorf("%s: %s hours = %v; want %v", form, tc.id, u["hours"], tc.hours)
			}
			if u["state"] != tc.state || u["flavor"] != "m1.tiny" || u["started_at"] != tc.started || u["ended_at"] != tc.ended {
				t.Errorf("%s: %s = state %v, flavor %v, started_at %v, ended_at %v; want %s, m1.tiny, %v, %v",
					form, tc.id, u["state"], u["flavor"], u["started_at"], u["ended_at"], tc.state, tc.started, tc.ended)
			}
			if u["vcpus"] != 1.0 || u["memory_mb"] != 512.0 || u["local_gb"] != 1.0 {
				t.Errorf("%s: %s figures = %v/%v/%v; want 1/512/1", form, tc.id, u["vcpus"], u["memory_mb"], u["local_gb"])
			}
			if tc.uptime >= 0 && u["uptime"] != tc.uptime {
				t.Errorf("%s: %s uptime = %v; want %v", form, tc.id, u["uptime"], tc.uptime)
			}
		}
	}

	code, one := usageGet(t, r, "/v2.1/os-simple-tenant-usage/"+project+"?"+window, "2.40", hdr)
	if code != http.StatusOK {
		t.Fatalf("show: code=%d body=%v", code, one)
	}
	entry, _ := one["tenant_usage"].(map[string]any)
	check(t, "show", entry)

	code, all := usageGet(t, r, "/v2.1/os-simple-tenant-usage?"+window+"&detailed=1", "2.40", hdr)
	if code != http.StatusOK {
		t.Fatalf("index: code=%d body=%v", code, all)
	}
	check(t, "index", usageEntryFor(all, project))

	t.Run("an instance without a flavor counts hours, not resource-hours", func(t *testing.T) {
		bare := usageProject(t)
		id := insertUsageInstance(t, bare, "bare", "ACTIVE", nil, ptr(base.Add(9*time.Hour)))
		code, one := usageGet(t, r, "/v2.1/os-simple-tenant-usage/"+bare+"?"+window, "2.40", testAuthHdr(bare, seededUserID))
		if code != http.StatusOK {
			t.Fatalf("show: code=%d body=%v", code, one)
		}
		entry, _ := one["tenant_usage"].(map[string]any)
		if got := entryTotals(entry); got != [4]float64{1, 0, 0, 0} {
			t.Errorf("totals = %v; want 1 hour and no resource-hours", got)
		}
		if u := serverUsageByID(entry, id); u == nil || u["flavor"] != "" || u["vcpus"] != 0.0 || u["memory_mb"] != 0.0 || u["local_gb"] != 0.0 {
			t.Errorf("flavorless instance = %v; want flavor \"\" and figures 0", u)
		}
	})

	t.Run("an end in the future stops at the time of the request", func(t *testing.T) {
		before := time.Now().UTC()
		path := "/v2.1/os-simple-tenant-usage/" + project + "?" + usageWindow(base, before.Add(24*time.Hour))
		code, one := usageGet(t, r, path, "2.40", hdr)
		if code != http.StatusOK {
			t.Fatalf("show: code=%d body=%v", code, one)
		}
		entry, _ := one["tenant_usage"].(map[string]any)
		stop, err := time.Parse(usageTimeLayout, fmtAny(entry["stop"]))
		if err != nil || stop.After(time.Now().UTC()) || stop.Before(before.Add(-time.Second)) {
			t.Errorf("stop = %v; want the time of the request", entry["stop"])
		}
	})
}

// fmtAny renders a decoded JSON value as a string, "" for anything else.
func fmtAny(v any) string {
	s, _ := v.(string)
	return s
}
