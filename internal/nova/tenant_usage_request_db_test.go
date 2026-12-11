package nova

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestTenantUsageRefusals pins every refusal of the usage reports, with upstream's status and
// message (SPEC-035 FR-003, FR-005, FR-010, FR-020; contract C4), and the versions at which a
// parameter is not checked at all. Every value of a repeated limit is checked, as upstream's schema
// declares limit a list.
func TestTenantUsageRefusals(t *testing.T) {
	requireDB(t)
	r := newNovaTestRouter()
	project := usageProject(t)
	base := usageBase()
	insertUsageInstance(t, project, "x", "ACTIVE", ptr(usageFlavorTiny), ptr(base.Add(time.Hour)))
	hdr := testAuthHdr(project, seededUserID)
	window := usageWindow(base, base.Add(10*time.Hour))
	at := func(t time.Time) string { return t.Format(usageLayout) }
	unknown := uuid.NewString()

	const show, index = "show", "index"
	for _, tc := range []struct {
		name, query, version string
		forms                []string // the forms the case applies to
		wantCode             int
		wantMessage          string // "" when the request succeeds
	}{
		{"unknown marker", window + "&marker=" + unknown, "2.40", []string{show, index}, 400, "Marker " + unknown + " could not be found."},
		{"marker that is not a UUID", window + "&marker=not-a-uuid", "2.40", []string{show, index}, 400, "Marker not-a-uuid could not be found."},
		{"negative limit", window + "&limit=-1", "2.40", []string{show, index}, 400, "Invalid input for query parameters limit. Value: -1. '-1' does not match '^[0-9]*$'"},
		{"repeated limit, the second negative", window + "&limit=1&limit=-1", "2.40", []string{show, index}, 400, "Invalid input for query parameters limit. Value: -1. '-1' does not match '^[0-9]*$'"},
		{"repeated limit, the second negative, at 2.75", window + "&limit=1&limit=-1", "2.75", []string{show, index}, 400, "Invalid input for query parameters limit. Value: -1. '-1' does not match '^[0-9]*$'"},
		{"repeated limit, the first negative", window + "&limit=-1&limit=1", "2.40", []string{show, index}, 400, "Invalid input for query parameters limit. Value: -1. '-1' does not match '^[0-9]*$'"},
		{"limit that is not a number", window + "&limit=abc", "2.40", []string{show, index}, 400, "Invalid input for query parameters limit. Value: abc. 'abc' does not match '^[0-9]*$'"},
		{"start with Z", "start=" + at(base) + "Z", "2.40", []string{show, index}, 400, "Invalid datetime string: Datetime is in invalid format"},
		{"start with an offset", "start=" + at(base) + "%2B01:00", "2.40", []string{show, index}, 400, "Invalid datetime string: Datetime is in invalid format"},
		{"seven fractional digits", "start=" + at(base) + ".1234567", "2.40", []string{show, index}, 400, "Invalid datetime string: Datetime is in invalid format"},
		{"start equal to end", usageWindow(base, base), "2.40", []string{show, index}, 400, "Invalid start time. The start time cannot occur after the end time."},
		{"start after end", usageWindow(base.Add(time.Hour), base), "2.40", []string{show, index}, 400, "Invalid start time. The start time cannot occur after the end time."},
		{"unknown parameter at 2.75", window + "&foo=1", "2.75", []string{show, index}, 400, "Additional properties are not allowed ('foo' was unexpected)"},
		{"unknown parameter at 2.90", window + "&foo=1", "2.90", []string{show, index}, 400, "Additional properties are not allowed ('foo' was unexpected)"},
		{"two unknown parameters at 2.75", window + "&foo=1&bar=2", "2.75", []string{show, index}, 400, "Additional properties are not allowed ('bar', 'foo' were unexpected)"},
		{"detailed on show at 2.75", window + "&detailed=1", "2.75", []string{show}, 400, "Additional properties are not allowed ('detailed' was unexpected)"},
		{"detailed on index at 2.75", window + "&detailed=1", "2.75", []string{index}, 200, ""},
		{"unknown parameter at 2.74", window + "&foo=1", "2.74", []string{show, index}, 200, ""},
		{"negative limit below 2.40", window + "&limit=-1", "2.39", []string{show, index}, 200, ""},
		{"repeated limit, the second negative, below 2.40", window + "&limit=1&limit=-1", "2.39", []string{show, index}, 200, ""},
		{"bad window and bad limit", "start=bad&limit=x", "2.40", []string{show, index}, 400, "Invalid input for query parameters limit. Value: x. 'x' does not match '^[0-9]*$'"},
		{"space-separated start with fraction", "start=" + strings.Replace(at(base), "T", "%20", 1) + ".5", "2.40", []string{show, index}, 200, ""},
	} {
		for _, form := range tc.forms {
			path := "/v2.1/os-simple-tenant-usage?" + tc.query
			if form == show {
				path = "/v2.1/os-simple-tenant-usage/" + project + "?" + tc.query
			}
			t.Run(form+": "+tc.name, func(t *testing.T) {
				code, body := doReq(r, http.MethodGet, path, "", withHeader(hdr, "OpenStack-API-Version", "compute "+tc.version))
				if code != tc.wantCode {
					t.Fatalf("GET %s at %s: code=%d body=%s; want %d", path, tc.version, code, body, tc.wantCode)
				}
				if tc.wantMessage == "" {
					return
				}
				var out map[string]map[string]any
				if err := json.Unmarshal([]byte(body), &out); err != nil {
					t.Fatalf("decode %s: %v", body, err)
				}
				if _, leaked := out["tenant_usage"]; leaked {
					t.Errorf("a refused request carried a report: %s", body)
				}
				if got := out["badRequest"]["message"]; got != tc.wantMessage {
					t.Errorf("GET %s: message %q; want %q", path, got, tc.wantMessage)
				}
			})
		}
	}

	// Upstream validates the query before its policy: a member's every-project request with a bad
	// limit is refused for the limit, not for the policy.
	member := map[string]string{"X-Test-Project": project, "X-Test-User": seededUserID, "X-Test-Roles": "member"}
	code, body := doReq(r, http.MethodGet, "/v2.1/os-simple-tenant-usage?"+window+"&limit=x", "",
		withHeader(member, "OpenStack-API-Version", "compute 2.40"))
	if code != http.StatusBadRequest || !strings.Contains(body, "Invalid input for query parameters limit") {
		t.Errorf("member, every project, bad limit: code=%d body=%s; want 400 for the limit", code, body)
	}
}
