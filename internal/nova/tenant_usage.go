package nova

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cobaltcore-dev/lightstack/internal/common"
	"github.com/cobaltcore-dev/lightstack/internal/database"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
)

// ListTenantUsage handles GET /v2.1/os-simple-tenant-usage — the aggregate form.
//
// Administrator-only (SPEC-023 FR-008b). It reports EVERY project's consumption
// broken down by project, so before this check any authenticated tenant could
// enumerate how large every other tenant on the deployment was. Usage is derived
// by grouping instances and has no owner row of its own, which is how it came to
// have no ownership check at all. The query is checked first, as upstream's schema
// validation runs before its policy.
func (svc *Service) ListTenantUsage(c *gin.Context) {
	if apiErr := checkUsageQuery(c, true); apiErr != nil {
		common.SendError(c, apiErr)
		return
	}
	if !common.RequireAdmin(c, "os-simple-tenant-usage:index") {
		return
	}
	svc.serveUsage(c, "")
}

// GetTenantUsage handles GET /v2.1/os-simple-tenant-usage/:id — one project.
//
// An administrator may name any project, a deleted one included; a non-administrator naming
// another project is refused with 403 (SPEC-023 FR-008c, SPEC-035 FR-027). Before SPEC-023 the
// `:id` path parameter went STRAIGHT into the query, so any tenant could read any named project's
// consumption just by knowing its id.
func (svc *Service) GetTenantUsage(c *gin.Context) {
	if apiErr := checkUsageQuery(c, false); apiErr != nil {
		common.SendError(c, apiErr)
		return
	}
	tenantID, apiErr := common.TargetProjectAllowGone(c, svc.pool)
	if apiErr != nil {
		// The shared resolver words its refusal for the quota endpoints; this one names the
		// usage policy, as the aggregate form's refusal does.
		if apiErr.StatusCode == http.StatusForbidden {
			apiErr = common.NewForbiddenError(
				"Policy doesn't allow os-simple-tenant-usage:show to be performed. Admin role required.")
		}
		common.SendError(c, apiErr)
		return
	}
	svc.serveUsage(c, tenantID)
}

// serveUsage answers a usage report whose query and policy have passed: of project, or of every
// project when project is "". A real error is reported, never flattened into zeroes (FR-008d).
func (svc *Service) serveUsage(c *gin.Context, project string) {
	req, apiErr := readUsageRequest(c, svc.pool, project == "")
	if apiErr != nil {
		common.SendError(c, apiErr)
		return
	}
	page, err := svc.readUsagePage(c.Request.Context(), req, project)
	if err != nil {
		log.Error().Err(err).Str("operation", "tenant_usage").Str("project", project).Msg("database error")
		common.SendError(c, common.NewInternalServerError("failed to read tenant usage"))
		return
	}
	body, linksKey := page.body(req, project)
	req.addNextLink(c, body, linksKey, page)
	c.JSON(http.StatusOK, body)
}

// body renders the page in the show form for a project — an empty object when the project has no
// instance on it, as upstream (FR-018) — or in the index form for every project, and names the key
// its next link goes under.
func (page usagePage) body(req usageRequest, project string) (gin.H, string) {
	if project != "" {
		entry := gin.H{}
		if u := page.totals[project]; u != nil {
			entry = u.entry(project, req)
		}
		return gin.H{"tenant_usage": entry}, "tenant_usage_links"
	}
	entries := []gin.H{}
	for _, id := range page.order {
		entries = append(entries, page.totals[id].entry(id, req))
	}
	return gin.H{"tenant_usages": entries}, "tenant_usages_links"
}

// usageMaxLimit is upstream's default CONF.api.max_limit: the most instances one page holds, and
// the most a report below 2.40 lists.
const usageMaxLimit = 1000

// usageTimeLayout is how the report renders its times.
const usageTimeLayout = "2006-01-02T15:04:05.000000"

// usageRequest is what a usage report was asked for (SPEC-035 research R1–R3, R7).
type usageRequest struct {
	start, end time.Time  // the window, in UTC, end no later than the time of the request
	paged      bool       // 2.40 or later: limit and marker apply, and a full page links to the next
	limit      int        // the effective limit, after the cap
	after      *[2]string // the marker's (project, id) position; nil without a marker
	detailed   bool       // list each project's instances: always on show, with detailed=1 on index
}

// usageLimitPattern is upstream's non_negative_integer query schema.
var usageLimitPattern = regexp.MustCompile(`^[0-9]+$`)

// usageTimePattern admits upstream's three window formats as clients write them: two-digit fields,
// and a `T`, or a space before fractional seconds. Python's strptime, upstream's parser, also takes
// one-digit fields, a lower-case `t` and any run of whitespace; those are refused here (a deviation the
// contract records). Without the pattern Go's time.Parse would take fractional seconds the layout does
// not name, and up to nine digits of them.
var usageTimePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}(T\d{2}:\d{2}:\d{2}(\.\d{1,6})?| \d{2}:\d{2}:\d{2}\.\d{1,6})$`)

// checkUsageQuery refuses what upstream's query schema refuses, before the policy and the window,
// as its validation runs first: from 2.75 a parameter the schema does not name (SPEC-035 FR-020),
// from 2.40 a limit that is not a non-negative integer (FR-003), any of its values when it is
// repeated, as upstream's schema declares limit a list. index says whether it is the every-project
// report, whose schema also names detailed.
func checkUsageQuery(c *gin.Context, index bool) *common.OpenStackError {
	if apiErr := refuseUnknownUsageParams(c, index); apiErr != nil {
		return apiErr
	}
	if !requestedMicroversion(c).atLeast(microversionUsagePaging) {
		return nil
	}
	for _, raw := range c.QueryArray("limit") {
		if !usageLimitPattern.MatchString(raw) {
			return common.NewBadRequestError(fmt.Sprintf(
				"Invalid input for query parameters limit. Value: %s. '%s' does not match '^[0-9]*$'", raw, raw))
		}
	}
	return nil
}

// refuseUnknownUsageParams refuses, from 2.75, a query parameter the report's schema does not name,
// worded as upstream's schema validation words it. Below 2.75 they are ignored.
func refuseUnknownUsageParams(c *gin.Context, index bool) *common.OpenStackError {
	if !requestedMicroversion(c).atLeast(microversionStrictQuery) {
		return nil
	}
	allowed := map[string]bool{"start": true, "end": true, "limit": true, "marker": true, "detailed": index}
	var unexpected []string
	for key := range c.Request.URL.Query() {
		if !allowed[key] {
			unexpected = append(unexpected, "'"+key+"'")
		}
	}
	if len(unexpected) == 0 {
		return nil
	}
	sort.Strings(unexpected)
	verb := "was"
	if len(unexpected) > 1 {
		verb = "were"
	}
	return common.NewBadRequestError(fmt.Sprintf("Additional properties are not allowed (%s %s unexpected)",
		strings.Join(unexpected, ", "), verb))
}

// readUsageRequest reads a usage report's window at every version, then its limit and marker from
// 2.40, in upstream's order (SPEC-035 research R2); checkUsageQuery has already passed the query.
func readUsageRequest(c *gin.Context, pool database.DB, index bool) (usageRequest, *common.OpenStackError) {
	req := usageRequest{limit: usageMaxLimit, detailed: !index || c.Query("detailed") == "1"}
	if apiErr := req.readWindow(c); apiErr != nil {
		return req, apiErr
	}
	if !requestedMicroversion(c).atLeast(microversionUsagePaging) {
		return req, nil
	}
	return req, req.readPaging(c, pool)
}

// readPaging reads limit and marker (SPEC-035 FR-002–FR-005): a limit above the cap, or too large
// for an int, is the cap; a marker resolves to its position or is refused. Of a repeated one the last
// value counts, as upstream reads both through webob, which answers a repeated key with its last.
func (req *usageRequest) readPaging(c *gin.Context, pool database.DB) *common.OpenStackError {
	req.paged = true
	if raw, given := lastQuery(c, "limit"); given {
		if n, err := strconv.Atoi(raw); err == nil && n < usageMaxLimit {
			req.limit = n
		}
	}
	raw, given := lastQuery(c, "marker")
	if !given {
		return nil
	}
	after, apiErr := usageMarker(c.Request.Context(), pool, raw)
	req.after = after
	return apiErr
}

// lastQuery returns the last value of the query parameter key, and whether it was given.
func lastQuery(c *gin.Context, key string) (string, bool) {
	values := c.QueryArray(key)
	if len(values) == 0 {
		return "", false
	}
	return values[len(values)-1], true
}

// readWindow reads start and end as upstream's _get_datetime_range does (SPEC-035 FR-010): the
// first value of each, an empty one as absent, absent as the time of the request, read as UTC;
// start must precede end; then end is lowered to the time of the request.
func (req *usageRequest) readWindow(c *gin.Context) *common.OpenStackError {
	now := time.Now().UTC()
	rawStart, rawEnd := c.Query("start"), c.Query("end")
	start, startOK := parseUsageTime(rawStart, now)
	end, endOK := parseUsageTime(rawEnd, now)
	if !startOK || !endOK {
		return common.NewBadRequestError("Invalid datetime string: Datetime is in invalid format")
	}
	// Upstream reads an absent start and end one after the other, so the two always differ.
	if (rawStart != "" || rawEnd != "") && !start.Before(end) {
		return common.NewBadRequestError("Invalid start time. The start time cannot occur after the end time.")
	}
	req.start, req.end = start, minTime(end, now)
	return nil
}

// parseUsageTime reads one bound of the window, absent when raw is empty, and reports whether raw
// is in one of upstream's formats.
func parseUsageTime(raw string, absent time.Time) (time.Time, bool) {
	if raw == "" {
		return absent, true
	}
	t, err := time.Parse("2006-01-02T15:04:05", strings.Replace(raw, " ", "T", 1))
	return t, err == nil && usageTimePattern.MatchString(raw)
}

// usageMarker resolves a marker to its (project, id) position, as upstream's elevated lookup does:
// among the live instances of every project, then among the deleted-instance records (SPEC-035
// FR-005). Upstream answers a marker it cannot find with 400; so does this. A value that is not a
// UUID names nothing; parsing it first keeps PostgreSQL from failing on a uuid cast, and the
// canonical lower-case form is what SQLite stores.
func usageMarker(ctx context.Context, pool database.DB, raw string) (*[2]string, *common.OpenStackError) {
	notFound := common.NewBadRequestError(fmt.Sprintf("Marker %s could not be found.", raw))
	id, err := uuid.Parse(raw)
	if err != nil || len(raw) != len(id.String()) {
		return nil, notFound
	}
	for _, table := range []string{"instances", "deleted_instances"} {
		var project, found string
		err := pool.QueryRow(ctx, "SELECT project_id, id FROM "+table+" WHERE id = $1", id.String()).Scan(&project, &found)
		switch {
		case err == nil:
			return &[2]string{project, found}, nil
		case !errors.Is(err, database.ErrNoRows):
			log.Error().Err(err).Str("marker", raw).Msg("failed to resolve usage marker")
			return nil, common.NewInternalServerError("failed to read tenant usage")
		}
	}
	return nil, notFound
}

// addNextLink adds the page's next link under key when the page is full (SPEC-035 FR-007): the
// request's own address with marker set to the page's last instance, as upstream's
// _get_collection_links builds it.
func (req usageRequest) addNextLink(c *gin.Context, body gin.H, key string, page usagePage) {
	if !req.paged || req.limit == 0 || page.rows != req.limit {
		return
	}
	q := c.Request.URL.Query()
	q.Set("marker", page.lastID)
	body[key] = []gin.H{{"rel": "next", "href": common.BaseURL(c, 8774) + c.Request.URL.Path + "?" + q.Encode()}}
}

// usagePage is one page of a usage report: its projects' totals in order, and its instance count
// and last instance id, which decide the next link.
type usagePage struct {
	totals map[string]*usageTotals
	order  []string
	rows   int
	lastID string
}

// The two halves of the report: live instances, and what deleted ones left behind (SPEC-035
// research R8). Both yield the same columns, so one scan reads either.
const (
	usageLiveSelect = `SELECT i.project_id, i.id, i.name, i.status, i.launched_at, NULL AS terminated_at,
	 f.name AS flavor_name, f.vcpus, f.ram_mb AS memory_mb, f.disk_gb AS local_gb
	 FROM instances i
	 LEFT JOIN flavors f ON i.flavor_id = f.id`
	usageDeletedSelect = `SELECT d.project_id, d.id, d.name, NULL, d.launched_at, d.terminated_at,
	 d.flavor_name, d.vcpus, d.memory_mb, d.local_gb
	 FROM deleted_instances d`
)

// readUsagePage reads one page of the report — of project, or of every project when project is
// "" — as upstream's instance_get_active_by_window_joined selects it: the instances launched before
// the window ends and not terminated until after it starts, in (project, id) order, after the
// marker's position and capped at the limit. Live instances have no termination, so one filter
// serves both halves.
func (svc *Service) readUsagePage(ctx context.Context, req usageRequest, project string) (usagePage, error) {
	var f common.SQLFilter
	f.Cond("u.launched_at < " + f.Arg(req.end))
	f.Cond("(u.terminated_at IS NULL OR u.terminated_at > " + f.Arg(req.start) + ")")
	if project != "" {
		f.Eq("u.project_id", project)
	}
	if req.after != nil {
		f.Cond(fmt.Sprintf("(u.project_id, u.id) > (%s, %s)", f.Arg(req.after[0]), f.Arg(req.after[1])))
	}
	rows, err := svc.pool.Query(ctx, `SELECT u.* FROM (`+usageLiveSelect+` UNION ALL `+usageDeletedSelect+`) u`+
		f.Where()+` ORDER BY u.project_id, u.id LIMIT `+f.Arg(req.limit), f.Args()...)
	if err != nil {
		return usagePage{}, err
	}
	return sumUsage(rows, req)
}

// usageTotals is one project's consumption on a page.
type usageTotals struct {
	hours, vcpus, memoryMB, localGB float64
	serverUsages                    []gin.H
}

// entry renders one project's usage as both os-simple-tenant-usage forms return it; the instance
// list only when the request is detailed (SPEC-035 FR-019).
func (u *usageTotals) entry(projectID string, req usageRequest) gin.H {
	e := gin.H{
		"tenant_id":             projectID,
		"total_local_gb_usage":  u.localGB,
		"total_vcpus_usage":     u.vcpus,
		"total_memory_mb_usage": u.memoryMB,
		"total_hours":           u.hours,
		"start":                 req.start.Format(usageTimeLayout),
		"stop":                  req.end.Format(usageTimeLayout),
	}
	if req.detailed {
		e["server_usages"] = u.serverUsages
	}
	return e
}

// add counts one instance into the totals with upstream's figures (SPEC-035 research R9): its hours
// inside the window, and its resources weighted by them.
func (u *usageTotals) add(r usageRow, req usageRequest, now time.Time) {
	hours := r.hours(req)
	u.hours += hours
	u.vcpus += float64(valueOf(r.vcpus)) * hours
	u.memoryMB += float64(valueOf(r.memoryMB)) * hours
	u.localGB += float64(valueOf(r.localGB)) * hours
	u.serverUsages = append(u.serverUsages, r.serverUsage(hours, now))
}

// usageRow is one instance of the report as the query yields it; terminated is nil for a live one.
type usageRow struct {
	projectID, instanceID, name string
	status, flavor              *string
	launched, terminated        *time.Time
	vcpus, memoryMB, localGB    *int
}

// hours is the row's time inside the window: from the later of its launch and the window's start
// to the earlier of its termination and the window's end. The query admits launched instances only.
// A window starting in the future counts no hours, where upstream's _hours_for would go negative.
func (r usageRow) hours(req usageRequest) float64 {
	to := req.end
	if r.terminated != nil {
		to = minTime(to, *r.terminated)
	}
	return max(to.Sub(maxTime(*r.launched, req.start)).Hours(), 0)
}

// serverUsage renders the row as one server_usages entry.
func (r usageRow) serverUsage(hours float64, now time.Time) gin.H {
	ended, state, endedAt := now, vmStateFor(valueOf(r.status)), any(nil)
	if r.terminated != nil {
		ended, state, endedAt = *r.terminated, "terminated", r.terminated.Format(usageTimeLayout)
	}
	return gin.H{
		"tenant_id": r.projectID, "instance_id": r.instanceID, "name": r.name,
		"state": state, "flavor": valueOf(r.flavor), "hours": hours,
		"uptime":     int64(ended.Sub(*r.launched).Seconds()),
		"started_at": r.launched.Format(usageTimeLayout), "ended_at": endedAt,
		"vcpus": valueOf(r.vcpus), "memory_mb": valueOf(r.memoryMB), "local_gb": valueOf(r.localGB),
	}
}

// sumUsage turns a page's rows into per-project totals, in the order the projects first appear.
// Hours are counted here, against one clock reading, rather than by date arithmetic in SQL, which
// the two backends spell differently.
func sumUsage(rows database.Rows, req usageRequest) (usagePage, error) {
	defer rows.Close()
	now := time.Now().UTC()
	page := usagePage{totals: map[string]*usageTotals{}}
	for rows.Next() {
		var r usageRow
		if err := rows.Scan(&r.projectID, &r.instanceID, &r.name, &r.status, &r.launched, &r.terminated,
			&r.flavor, &r.vcpus, &r.memoryMB, &r.localGB); err != nil {
			return usagePage{}, err
		}
		page.rows++
		page.lastID = r.instanceID
		page.totalsFor(r.projectID).add(r, req, now)
	}
	return page, rows.Err()
}

// totalsFor returns project's totals on the page, adding the project to the order the first time.
func (page *usagePage) totalsFor(project string) *usageTotals {
	u := page.totals[project]
	if u == nil {
		u = &usageTotals{serverUsages: []gin.H{}}
		page.totals[project] = u
		page.order = append(page.order, project)
	}
	return u
}

// usageVMStates maps a server status back to upstream's VM state: the reverse of upstream's
// _STATE_MAP (nova/api/openstack/common.py), whose statuses each name one VM state; a status upstream
// derives from a task under an active server is active (SPEC-035 FR-016).
var usageVMStates = map[string]string{
	"ACTIVE": "active", "BUILD": "building", "SHUTOFF": "stopped", "PAUSED": "paused",
	"SUSPENDED": "suspended", "RESCUE": "rescued", "ERROR": "error", "VERIFY_RESIZE": "resized",
	"REVERT_RESIZE": "resized", "SHELVED": "shelved", "SHELVED_OFFLOADED": "shelved_offloaded",
	"SOFT_DELETED": "soft-delete",
	"REBOOT":       "active", "HARD_REBOOT": "active", "REBUILD": "active", "PASSWORD": "active",
	"MIGRATING": "active", "RESIZE": "active",
}

// vmStateFor returns the VM state of a server status; a status outside the map is reported in
// lower case, never as active.
func vmStateFor(status string) string {
	if state, ok := usageVMStates[status]; ok {
		return state
	}
	return strings.ToLower(status)
}

// valueOf returns *p, or T's zero value for nil.
func valueOf[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
