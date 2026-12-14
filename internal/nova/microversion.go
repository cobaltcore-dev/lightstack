package nova

import (
	"fmt"
	"strings"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion"
	"github.com/cobaltcore-dev/lightstack/internal/common"
	"github.com/gin-gonic/gin"
)

// Requested-microversion handling: negotiation is read HERE and nowhere else.
//
// SPEC-025 left one gate in this file with a note that generalising negotiation was a
// concern of its own. SPEC-025-followup US6 is that concern, bounded by FR-042 to
// behaviours the product actually emits: the audit is recorded in
// docs/specs/025-followup/microversion-audit.md, and every gate it produced reads the
// version through this file.
//
// A MICROVERSION IS A PAIR OF INTEGERS, NOT A DECIMAL (apiversion.Microversion says why).
// Granting more than the client negotiated is the one thing these gates exist to prevent,
// so comparison goes through AtLeast and nothing here parses a version as a number.
//
// TWO DELIBERATE DIVERGENCES FROM UPSTREAM live here, both recorded in the constitution's
// Known Divergences register:
//
//   - A request with NO version header resolves to the advertised MAXIMUM. Upstream assumes
//     its minimum. Adopting upstream's default would strip behaviour from every existing
//     caller in a single release, which FR-040 forbids — so the consequence is accepted
//     instead: a gate only ever affects a client that negotiates EXPLICITLY (register
//     entry 2).
//   - An unparseable header is treated as no negotiation rather than refused. Upstream
//     answers 400. This was SPEC-025's decision, recorded as A-006 below (register entry 1).
//
// An out-of-RANGE version, by contrast, IS refused — 406, as upstream refuses it — because
// a client asking for behaviour the deployment does not offer needs to be told to negotiate
// down. Out of range and unparseable are different cases, and upstream answers them
// differently too.

// microversion is a compute microversion. The type, its ordering and its parser live with the
// version table (internal/apiversion), whose ranges are written in it; the alias keeps the gate
// declarations below readable.
type microversion = apiversion.Microversion

// microversionDeletedInstanceActions is the version from which upstream exposes action
// records for deleted instances.
var microversionDeletedInstanceActions = microversion{Major: 2, Minor: 21}

// microversionCreateImageID is the version from which upstream's createImage /
// createBackup action returns the new image's id in the response body. Before it, the
// image is identified by the Location header alone.
var microversionCreateImageID = microversion{Major: 2, Minor: 45}

// microversionUsagePaging is the version from which upstream pages os-simple-tenant-usage:
// limit and marker are read and a full page carries a next link.
var microversionUsagePaging = microversion{Major: 2, Minor: 40}

// microversionStrictQuery is the version from which upstream's os-simple-tenant-usage refuses a
// query parameter its schema does not name.
var microversionStrictQuery = microversion{Major: 2, Minor: 75}

// negotiatedVersionString returns the bare version the caller asked for, or "" if it did
// not negotiate. The middleware reads it once; the range check, the gates and the reported
// version all follow from that one reading, so a request cannot be refused at one version and
// answered at another.
func negotiatedVersionString(c *gin.Context) string {
	if c == nil || c.Request == nil {
		return ""
	}
	// "OpenStack-API-Version: compute 2.21" carries the service name; the Nova-specific
	// header carries the bare version. The service-qualified form wins, as upstream says.
	raw := c.GetHeader("OpenStack-API-Version")
	if raw == "" {
		raw = c.GetHeader("X-OpenStack-Nova-API-Version")
	}
	value := strings.TrimSpace(raw)
	if fields := strings.Fields(value); len(fields) == 2 && strings.EqualFold(fields[0], "compute") {
		value = fields[1]
	}
	return value
}

// microversionKey is where the negotiation middleware leaves the microversion it resolved.
const microversionKey = "nova.microversion"

// requestedMicroversion returns the compute microversion microversionMiddleware resolved for this
// request.
//
// Every /v2.1 route runs behind that middleware. A context it never saw — only a test can build
// one — yields the zero microversion, at which every gate is closed: no negotiation means no gated
// behaviour, never more than was asked for (SPEC-036 R6).
func requestedMicroversion(c *gin.Context) microversion {
	v, _ := c.Get(microversionKey)
	mv, _ := v.(microversion)
	return mv
}

// wantsDeletedInstanceActions reports whether the caller negotiated a version that
// exposes a deleted server's action records.
func wantsDeletedInstanceActions(c *gin.Context) bool {
	return requestedMicroversion(c).AtLeast(microversionDeletedInstanceActions)
}

// wantsCreateImageIDInBody reports whether the caller negotiated a version that receives
// the image_id body.
//
// The comment at that handler claimed this gate existed for as long as the handler has —
// "Microversion 2.45+ returns image_id in response body" — while returning the body
// unconditionally. The audit's first finding was that the code already documented a gate
// it did not have.
func wantsCreateImageIDInBody(c *gin.Context) bool {
	return requestedMicroversion(c).AtLeast(microversionCreateImageID)
}

// microversionMiddleware resolves the compute microversion a request asks for, once, within the
// selected release's range (SPEC-036 FR-010): it refuses an out-of-range version, leaves the resolved
// one for the gates, and reports it on every response (FR-038, FR-041).
//
// An absent header, "latest" (upstream's spelling for the same request) and one that does not parse
// all fail ParseMicroversion and resolve to the maximum: a client that does not negotiate gets the
// product's full behaviour, which every existing caller already receives. An unparseable version is
// not refused — upstream answers 400, but the gates exist to avoid granting MORE than a client
// negotiated, and treating nonsense as "no negotiation" keeps that property without inventing a
// rejection on a surface that never had one (A-006). Only a version that parses can be out of
// range, so tolerating nonsense does not weaken the range check. Out of range means below the
// minimum or above the maximum, both expressed with AtLeast: "2.100" is a minor of 100 and past
// 2.90, where a numeric read of the string would place it at 2.1.
//
// The applied version is echoed as the client spelled it ("2.09" stays "2.09"), and the maximum is
// reported as the string the deployment advertises. Re-rendering a parsed float once reported a
// client asking for 2.90 that 2.9 had applied — the reporting half of audit finding A6.
//
// A middleware rather than a per-handler call: the header must appear on EVERY compute
// response, and 24 handlers each remembering to set it is 24 chances to forget. It also
// puts the refusal ahead of every handler, so no work is done for a request that cannot be
// answered at the version it asked for.
func (svc *Service) microversionMiddleware() gin.HandlerFunc {
	rng := svc.release.Compute
	return func(c *gin.Context) {
		value := negotiatedVersionString(c)
		asked, ok := apiversion.ParseMicroversion(value)
		if !ok {
			asked, value = rng.Max, rng.Max.String()
		} else if !asked.AtLeast(rng.Min) || !rng.Max.AtLeast(asked) {
			c.Header("OpenStack-API-Minimum-Version", "compute "+rng.Min.String())
			c.Header("OpenStack-API-Version", "compute "+rng.Max.String())
			common.SendError(c, common.NewNotAcceptableError(fmt.Sprintf(
				"Version %s is not supported by the API. Minimum is %s and maximum is %s.",
				value, rng.Min, rng.Max)))
			c.Abort()
			return
		}
		c.Set(microversionKey, asked)
		c.Header("OpenStack-API-Version", "compute "+value)
		c.Header("OpenStack-API-Minimum-Version", "compute "+rng.Min.String())
		c.Next()
	}
}
