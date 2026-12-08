package nova

import (
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/cobaltcore-dev/lightstack/internal/common"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
)

// ListServerGroups handles GET /v2.1/os-server-groups: the caller's project's groups, or every
// project's for an administrator asking with all_projects, as upstream's; a non-administrator's
// all_projects is ignored. A deleted project's groups are found this way (SPEC-035 FR-027).
func (svc *Service) ListServerGroups(c *gin.Context) {
	projectID := c.GetString("project_id")
	all := common.QueryFlag(c, "all_projects") && common.HasRole(c, common.RoleAdmin)
	// An unscoped token names no project, so it owns no server group. Bound as ""
	// the empty project would fail the uuid cast and answer 500.
	if projectID == "" && !all {
		c.JSON(http.StatusOK, gin.H{"server_groups": []gin.H{}})
		return
	}

	f := &common.SQLFilter{}
	if !all {
		f.Eq("project_id", projectID)
	}
	rows, err := svc.pool.Query(c.Request.Context(),
		`SELECT id, name, policies, members, project_id, rules, created_at, updated_at
		 FROM server_groups`+f.Where(), f.Args()...)
	if err != nil {
		log.Error().Err(err).Str("operation", "list_server_groups").Msg("database error")
		common.SendError(c, common.NewInternalServerError("failed to list server groups"))
		return
	}
	defer rows.Close()

	serverGroups := []gin.H{}
	for rows.Next() {
		var id, name, projectID string
		var policies []string
		var members []string
		var rules map[string]int
		var createdAt, updatedAt time.Time

		err := rows.Scan(&id, &name, &policies, &members, &projectID, &rules, &createdAt, &updatedAt)
		if err != nil {
			continue
		}

		serverGroups = append(serverGroups,
			serverGroupResponse(serverGroupRow{ID: id, Name: name, Policies: policies, Members: members, ProjectID: projectID, Rules: rules}))
	}
	if err := rows.Err(); err != nil {
		log.Error().Err(err).Msg("rows iteration error")
		common.SendError(c, common.NewInternalServerError("failed to list server groups"))
		return
	}

	c.JSON(http.StatusOK, gin.H{"server_groups": serverGroups})
}

// validServerGroupPolicies — the vocabulary upstream accepts for either the
// legacy `policies` array or the 2.64+ `policy` string.
var validServerGroupPolicies = map[string]bool{
	"affinity":           true,
	"anti-affinity":      true,
	"soft-affinity":      true,
	"soft-anti-affinity": true,
}

// serverGroupPolicyFrom resolves the policy from either request shape:
// pre-2.63 clients send `policies: ["anti-affinity"]`, 2.64+ clients (OSC 7
// among them, whenever the negotiated microversion is ≥2.64 — and the server
// advertises 2.90) send `policy: "anti-affinity"`. Returns ok=false when
// both or neither is present, which upstream answers with 400.
func serverGroupPolicyFrom(policies []string, policy string) (string, bool) {
	if policy != "" && len(policies) > 0 {
		return "", false
	}
	if policy != "" {
		if !validServerGroupPolicies[policy] {
			return "", false
		}
		return policy, true
	}
	if len(policies) == 1 {
		if !validServerGroupPolicies[policies[0]] {
			return "", false
		}
		return policies[0], true
	}
	// An empty policies array or more than one entry: upstream's array form
	// takes exactly one policy.
	return "", false
}

// serverGroupRow keeps the mostly-string response fields named at call sites.
type serverGroupRow struct {
	ID, Name, ProjectID string
	Policies, Members   []string
	Rules               map[string]int
}

// serverGroupResponse renders one server group for the API. It carries both
// the legacy policies array and the 2.64+ policy string, so clients of any
// microversion read the field they negotiated for.
func serverGroupResponse(group serverGroupRow) gin.H {
	if group.Rules == nil {
		group.Rules = map[string]int{}
	}
	policy := ""
	if len(group.Policies) > 0 {
		policy = group.Policies[0]
	}
	return gin.H{
		"id":         group.ID,
		"name":       group.Name,
		"policies":   group.Policies,
		"policy":     policy,
		"members":    group.Members,
		"metadata":   gin.H{},
		"rules":      group.Rules,
		"project_id": group.ProjectID,
	}
}

// CreateServerGroup handles POST /v2.1/os-server-groups
func (svc *Service) CreateServerGroup(c *gin.Context) {
	projectID := c.GetString("project_id")

	var req struct {
		ServerGroup struct {
			Name     string         `json:"name"`
			Policies []string       `json:"policies"`
			Policy   string         `json:"policy"`
			Rules    map[string]int `json:"rules"`
		} `json:"server_group"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		common.SendError(c, common.NewBadRequestError("invalid request body"))
		return
	}
	if req.ServerGroup.Name == "" || utf8.RuneCountInString(req.ServerGroup.Name) > 255 {
		common.SendError(c, common.NewBadRequestError("name must contain 1 to 255 characters"))
		return
	}

	policy, ok := serverGroupPolicyFrom(req.ServerGroup.Policies, req.ServerGroup.Policy)
	if !ok {
		common.SendError(c, common.NewBadRequestError(
			"server group needs exactly one policy (policy string or policies array)"))
		return
	}

	for key, value := range req.ServerGroup.Rules {
		if key != "max_server_per_host" || value < 1 || policy != "anti-affinity" {
			common.SendError(c, common.NewBadRequestError("rules require anti-affinity and a positive max_server_per_host"))
			return
		}
	}
	if req.ServerGroup.Rules == nil {
		req.ServerGroup.Rules = map[string]int{}
	}

	// An unscoped token has no project to create the group in.
	if projectID == "" {
		common.SendError(c, common.NewForbiddenError(
			"a server group belongs to a project; use a project-scoped token"))
		return
	}

	groupID := uuid.New().String()
	now := time.Now()

	_, err := svc.pool.Exec(c.Request.Context(),
		`INSERT INTO server_groups (id, name, policies, members, project_id, rules, created_at, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		groupID, req.ServerGroup.Name, []string{policy}, []string{}, projectID, req.ServerGroup.Rules, now, now,
	)
	if err != nil {
		log.Error().Err(err).Str("operation", "create_server_group").Msg("database error")
		common.SendError(c, common.NewInternalServerError("failed to create server group"))
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"server_group": serverGroupResponse(serverGroupRow{ID: groupID, Name: req.ServerGroup.Name, Policies: []string{policy}, Members: []string{}, ProjectID: projectID, Rules: req.ServerGroup.Rules}),
	})
}

// GetServerGroup handles GET /v2.1/os-server-groups/:id: the caller's own group, or any project's
// for an administrator, a deleted project's included (SPEC-035 FR-027), so a client can look up the
// group it is about to delete.
func (svc *Service) GetServerGroup(c *gin.Context) {
	groupID := c.Param("id")
	projectID := c.GetString("project_id")
	// An unscoped token owns no server group (see ListServerGroups).
	if projectID == "" {
		common.SendError(c, common.NewNotFoundError("server group"))
		return
	}

	var name, projectIDFromDB string
	var policies []string
	var members []string
	var rules map[string]int
	var createdAt, updatedAt time.Time

	err := svc.pool.QueryRow(c.Request.Context(),
		`SELECT name, policies, members, project_id, rules, created_at, updated_at
		 FROM server_groups WHERE id = $1 AND `+common.OwnerOrAdmin("project_id", "$2", "$3"),
		groupID, projectID, common.HasRole(c, common.RoleAdmin),
	).Scan(&name, &policies, &members, &projectIDFromDB, &rules, &createdAt, &updatedAt)

	if err != nil {
		common.SendError(c, common.NewNotFoundError("server group"))
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"server_group": serverGroupResponse(serverGroupRow{ID: groupID, Name: name, Policies: policies, Members: members, ProjectID: projectIDFromDB, Rules: rules}),
	})
}

// DeleteServerGroup handles DELETE /v2.1/os-server-groups/:id: the caller's own group, or any
// project's for an administrator, a deleted project's included (SPEC-035 FR-027).
func (svc *Service) DeleteServerGroup(c *gin.Context) {
	groupID := c.Param("id")
	projectID := c.GetString("project_id")
	// An unscoped token owns no server group (see ListServerGroups).
	if projectID == "" {
		common.SendError(c, common.NewNotFoundError("server group"))
		return
	}

	result, err := svc.pool.Exec(c.Request.Context(),
		"DELETE FROM server_groups WHERE id = $1 AND "+common.OwnerOrAdmin("project_id", "$2", "$3"),
		groupID, projectID, common.HasRole(c, common.RoleAdmin),
	)
	if err != nil {
		log.Error().Err(err).Str("operation", "delete_server_group").Msg("database error")
		common.SendError(c, common.NewInternalServerError("failed to delete server group"))
		return
	}

	if result.RowsAffected() == 0 {
		common.SendError(c, common.NewNotFoundError("server group"))
		return
	}

	c.Status(http.StatusNoContent)
}
