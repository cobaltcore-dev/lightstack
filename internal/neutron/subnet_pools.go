package neutron

import (
	"database/sql"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/cobaltcore-dev/lightstack/internal/database"

	"github.com/cobaltcore-dev/lightstack/internal/common"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
)

// ListSubnetPools lists the subnet pools the caller sees — their project's and the shared ones, every
// project's for an administrator — narrowed by project_id/tenant_id (SPEC-033 FR-057).
func (svc *Service) ListSubnetPools(c *gin.Context) {
	f := &common.SQLFilter{}
	projectScope(c, f, "project_id", ownedOrShared)
	rows, err := svc.pool.Query(c.Request.Context(), `
		SELECT id, name, prefixes, min_prefixlen, max_prefixlen, default_prefixlen,
		       shared, is_default, ip_version, COALESCE(description, ''), created_at, updated_at, COALESCE(project_id::text, '')
		FROM subnet_pools`+f.Where()+`
		ORDER BY created_at DESC
	`, f.Args()...)

	if err != nil {
		log.Error().Err(err).Str("operation", "list_subnet_pools").Msg("failed to query subnet pools")
		common.SendError(c, common.NewInternalServerError("failed to list subnet pools"))
		return
	}
	defer rows.Close()

	pools := []gin.H{}
	for rows.Next() {
		var id, name, owner, description string
		var prefixes []string
		var minPrefixlen, maxPrefixlen, ipVersion int
		var defaultPrefixlen *int
		var shared, isDefault bool
		var createdAt, updatedAt time.Time

		err := rows.Scan(&id, &name, &prefixes, &minPrefixlen, &maxPrefixlen, &defaultPrefixlen,
			&shared, &isDefault, &ipVersion, &description, &createdAt, &updatedAt, &owner)
		if err != nil {
			continue
		}

		pool := gin.H{
			"id":            id,
			"name":          name,
			"prefixes":      prefixes,
			"min_prefixlen": minPrefixlen,
			"max_prefixlen": maxPrefixlen,
			"shared":        shared,
			"is_default":    isDefault,
			"ip_version":    ipVersion,
			// The row's OWN project, not the caller's: the shared visibility
			// clause above returns other projects' pools, and `tenant_id` must
			// name the owner, as the other resource lists do.
			"tenant_id":   owner,
			"project_id":  owner,
			"description": description,
			"created_at":  createdAt.Format(time.RFC3339),
			"updated_at":  updatedAt.Format(time.RFC3339),
		}

		if defaultPrefixlen != nil {
			pool["default_prefixlen"] = *defaultPrefixlen
		}

		pools = append(pools, pool)
	}
	if err := rows.Err(); err != nil {
		log.Error().Err(err).Msg("rows iteration error")
		common.SendError(c, common.NewInternalServerError("failed to read results"))
		return
	}

	c.JSON(http.StatusOK, gin.H{"subnetpools": pools})
}

// CreateSubnetPool creates a new subnet pool
func (svc *Service) CreateSubnetPool(c *gin.Context) {
	var req struct {
		SubnetPool struct {
			Name             string   `json:"name" binding:"required"`
			Prefixes         []string `json:"prefixes" binding:"required"`
			MinPrefixlen     *int     `json:"min_prefixlen"`
			MaxPrefixlen     *int     `json:"max_prefixlen"`
			DefaultPrefixlen *int     `json:"default_prefixlen"`
			Shared           *bool    `json:"shared"`
			IsDefault        *bool    `json:"is_default"`
			IPVersion        *int     `json:"ip_version"`
			Description      *string  `json:"description"`
			// The project the pool belongs to: an administrator's to name (SPEC-033 FR-058).
			ProjectID *string `json:"project_id"`
			TenantID  *string `json:"tenant_id"`
		} `json:"subnetpool"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		common.SendError(c, common.NewBadRequestError("invalid request body"))
		return
	}

	// A pool's prefixes are CIDRs; a malformed one must be the caller's 400,
	// not a 201 that stores garbage every subnet allocation then chokes on
	// (subnets are validated this way already; SPEC-031).
	for _, p := range req.SubnetPool.Prefixes {
		if _, _, err := net.ParseCIDR(p); err != nil {
			common.SendError(c, common.NewBadRequestError("invalid prefixes: '"+p+"' is not a valid CIDR"))
			return
		}
	}

	projectID, ok := svc.ownerOf(c, req.SubnetPool.ProjectID, req.SubnetPool.TenantID)
	if !ok {
		return
	}
	poolID := uuid.New().String()

	minPrefixlen := 8
	if req.SubnetPool.MinPrefixlen != nil {
		minPrefixlen = *req.SubnetPool.MinPrefixlen
	}

	maxPrefixlen := 32
	if req.SubnetPool.MaxPrefixlen != nil {
		maxPrefixlen = *req.SubnetPool.MaxPrefixlen
	}

	shared := false
	if req.SubnetPool.Shared != nil {
		shared = *req.SubnetPool.Shared
	}

	isDefault := false
	if req.SubnetPool.IsDefault != nil {
		isDefault = *req.SubnetPool.IsDefault
	}

	ipVersion := 4
	if req.SubnetPool.IPVersion != nil {
		ipVersion = *req.SubnetPool.IPVersion
	}

	now := time.Now()

	_, err := svc.pool.Exec(c.Request.Context(), `
		INSERT INTO subnet_pools (id, project_id, name, prefixes, min_prefixlen, max_prefixlen,
		                          default_prefixlen, shared, is_default, ip_version, description, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
	`, poolID, projectID, req.SubnetPool.Name, req.SubnetPool.Prefixes, minPrefixlen, maxPrefixlen,
		req.SubnetPool.DefaultPrefixlen, shared, isDefault, ipVersion, req.SubnetPool.Description, now, now)

	if err != nil {
		log.Error().Err(err).Str("operation", "create_subnet_pool").Msg("failed to create subnet pool")
		common.SendError(c, common.NewInternalServerError("failed to create subnet pool"))
		return
	}

	pool := gin.H{
		"id":            poolID,
		"name":          req.SubnetPool.Name,
		"prefixes":      req.SubnetPool.Prefixes,
		"min_prefixlen": minPrefixlen,
		"max_prefixlen": maxPrefixlen,
		"shared":        shared,
		"is_default":    isDefault,
		"ip_version":    ipVersion,
		"tenant_id":     projectID,
		"project_id":    projectID,
		"description":   derefOr(req.SubnetPool.Description, ""),
		"created_at":    now.Format(time.RFC3339),
		"updated_at":    now.Format(time.RFC3339),
	}

	if req.SubnetPool.DefaultPrefixlen != nil {
		pool["default_prefixlen"] = *req.SubnetPool.DefaultPrefixlen
	}

	c.JSON(http.StatusCreated, gin.H{"subnetpool": pool})
}

// GetSubnetPool retrieves a subnet pool by ID
func (svc *Service) GetSubnetPool(c *gin.Context) {
	poolID := c.Param("id")
	projectID := c.GetString("project_id")

	// A non-UUID reference (a pool name — the CLI resolves names with a list
	// fallback only after a 404) can only name nothing here; the uuid-typed
	// lookup used to surface the cast error as 500 instead (SPEC-031).
	if _, err := uuid.Parse(poolID); err != nil {
		common.SendError(c, common.NewNotFoundError("subnet pool"))
		return
	}

	var id, name, owner string
	var prefixes []string
	var minPrefixlen, maxPrefixlen, ipVersion int
	var defaultPrefixlen *int
	var shared, isDefault bool
	var description sql.NullString
	var createdAt, updatedAt time.Time

	err := svc.pool.QueryRow(c.Request.Context(), `
		SELECT id, name, prefixes, min_prefixlen, max_prefixlen, default_prefixlen,
		       shared, is_default, ip_version, description, created_at, updated_at, COALESCE(project_id::text, '')
		FROM subnet_pools
		WHERE id = $1 AND `+scopeOrAdmin(ownedOrShared("$2"), "$3")+`
	`, poolID, projectID, isAdmin(c)).Scan(&id, &name, &prefixes, &minPrefixlen, &maxPrefixlen, &defaultPrefixlen,
		&shared, &isDefault, &ipVersion, &description, &createdAt, &updatedAt, &owner)

	if errors.Is(err, database.ErrNoRows) {
		common.SendError(c, common.NewNotFoundError("subnet pool"))
		return
	}
	if err != nil {
		log.Error().Err(err).Str("operation", "get_subnet_pool").Msg("failed to get subnet pool")
		common.SendError(c, common.NewInternalServerError("failed to get subnet pool"))
		return
	}

	pool := gin.H{
		"id":            id,
		"name":          name,
		"prefixes":      prefixes,
		"min_prefixlen": minPrefixlen,
		"max_prefixlen": maxPrefixlen,
		"shared":        shared,
		"is_default":    isDefault,
		"ip_version":    ipVersion,
		// See ListSubnetPools: shared rows belong to another project, so
		// rendering the caller's id here is false attribution.
		"tenant_id":   owner,
		"project_id":  owner,
		"description": description.String,
		"created_at":  createdAt.Format(time.RFC3339),
		"updated_at":  updatedAt.Format(time.RFC3339),
	}

	if defaultPrefixlen != nil {
		pool["default_prefixlen"] = *defaultPrefixlen
	}

	c.JSON(http.StatusOK, gin.H{"subnetpool": pool})
}

// UpdateSubnetPool updates a subnet pool
func (svc *Service) UpdateSubnetPool(c *gin.Context) {
	poolID := c.Param("id")
	projectID := c.GetString("project_id")

	var req struct {
		SubnetPool struct {
			Name             *string  `json:"name"`
			Prefixes         []string `json:"prefixes"`
			MinPrefixlen     *int     `json:"min_prefixlen"`
			MaxPrefixlen     *int     `json:"max_prefixlen"`
			DefaultPrefixlen *int     `json:"default_prefixlen"`
			Description      *string  `json:"description"`
		} `json:"subnetpool"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		common.SendError(c, common.NewBadRequestError("invalid request body"))
		return
	}

	// See CreateSubnetPool: prefixes are CIDRs, and a malformed one is the
	// caller's 400 (SPEC-031).
	for _, p := range req.SubnetPool.Prefixes {
		if _, _, err := net.ParseCIDR(p); err != nil {
			common.SendError(c, common.NewBadRequestError("invalid prefixes: '"+p+"' is not a valid CIDR"))
			return
		}
	}

	// See GetSubnetPool: a non-UUID reference must 404, not 500 (SPEC-031).
	if _, err := uuid.Parse(poolID); err != nil {
		common.SendError(c, common.NewNotFoundError("subnet pool"))
		return
	}

	u := &common.SQLUpdate{}

	if req.SubnetPool.Name != nil {
		u.Set("name", *req.SubnetPool.Name)
	}

	if len(req.SubnetPool.Prefixes) > 0 {
		u.Set("prefixes", req.SubnetPool.Prefixes)
	}

	if req.SubnetPool.MinPrefixlen != nil {
		u.Set("min_prefixlen", *req.SubnetPool.MinPrefixlen)
	}

	if req.SubnetPool.MaxPrefixlen != nil {
		u.Set("max_prefixlen", *req.SubnetPool.MaxPrefixlen)
	}

	if req.SubnetPool.DefaultPrefixlen != nil {
		u.Set("default_prefixlen", *req.SubnetPool.DefaultPrefixlen)
	}

	if req.SubnetPool.Description != nil {
		u.Set("description", *req.SubnetPool.Description)
	}

	if u.Empty() {
		common.SendError(c, common.NewBadRequestError("no updates provided"))
		return
	}

	u.Set("updated_at", time.Now())

	query := "UPDATE subnet_pools SET " + u.Assignments() +
		" WHERE id = " + u.Arg(poolID) + " AND " + common.OwnerOrAdmin("project_id", u.Arg(projectID), u.Arg(isAdmin(c)))

	result, err := svc.pool.Exec(c.Request.Context(), query, u.Args()...)
	if err != nil {
		log.Error().Err(err).Str("operation", "update_subnet_pool").Msg("failed to update subnet pool")
		common.SendError(c, common.NewInternalServerError("failed to update subnet pool"))
		return
	}

	if result.RowsAffected() == 0 {
		common.SendError(c, common.NewNotFoundError("subnet pool"))
		return
	}

	// Return updated pool
	svc.GetSubnetPool(c)
}

// DeleteSubnetPool deletes a subnet pool
func (svc *Service) DeleteSubnetPool(c *gin.Context) {
	poolID := c.Param("id")
	projectID := c.GetString("project_id")

	result, err := svc.pool.Exec(c.Request.Context(), `
		DELETE FROM subnet_pools
		WHERE id = $1 AND `+common.OwnerOrAdmin("project_id", "$2", "$3")+`
	`, poolID, projectID, isAdmin(c))

	if err != nil {
		log.Error().Err(err).Str("operation", "delete_subnet_pool").Msg("failed to delete subnet pool")
		common.SendError(c, common.NewInternalServerError("failed to delete subnet pool"))
		return
	}

	if result.RowsAffected() == 0 {
		common.SendError(c, common.NewNotFoundError("subnet pool"))
		return
	}

	c.Status(http.StatusNoContent)
}
