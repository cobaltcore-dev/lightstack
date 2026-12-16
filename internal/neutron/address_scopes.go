package neutron

import (
	"errors"
	"net/http"
	"time"

	"github.com/cobaltcore-dev/lightstack/internal/database"

	"github.com/cobaltcore-dev/lightstack/internal/common"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
)

// ListAddressScopes lists all address scopes
func (svc *Service) ListAddressScopes(c *gin.Context) {
	f := &common.SQLFilter{}
	projectScope(c, f, "project_id", ownedBy("project_id")) // every project's for an administrator (SPEC-033 FR-057)

	rows, err := svc.pool.Query(c.Request.Context(), `
		SELECT id, project_id, name, ip_version, shared, created_at, updated_at
		FROM address_scopes
		`+f.Where()+`
		ORDER BY created_at DESC
	`, f.Args()...)
	if err != nil {
		log.Error().Err(err).Str("operation", "list_address_scopes").Msg("failed to query address scopes")
		common.SendError(c, common.NewInternalServerError("failed to list address scopes"))
		return
	}
	defer rows.Close()

	scopes := []map[string]any{}
	for rows.Next() {
		var (
			id        string
			projectID string
			name      string
			ipVersion int
			shared    bool
			createdAt time.Time
			updatedAt time.Time
		)

		err := rows.Scan(&id, &projectID, &name, &ipVersion, &shared, &createdAt, &updatedAt)
		if err != nil {
			log.Error().Err(err).Str("operation", "list_address_scopes_scan").Msg("failed to scan address scope row")
			common.SendError(c, common.NewInternalServerError("failed to read address scope data"))
			return
		}

		scope := map[string]any{
			"id":         id,
			"tenant_id":  projectID,
			"project_id": projectID,
			"name":       name,
			"ip_version": ipVersion,
			"shared":     shared,
			"created_at": createdAt.Format(time.RFC3339),
			"updated_at": updatedAt.Format(time.RFC3339),
		}
		scopes = append(scopes, scope)
	}
	if err := rows.Err(); err != nil {
		log.Error().Err(err).Msg("rows iteration error")
		common.SendError(c, common.NewInternalServerError("failed to read results"))
		return
	}

	c.JSON(http.StatusOK, gin.H{"address_scopes": scopes})
}

// CreateAddressScope creates a new address scope, of the project an administrator names or else of
// the caller's (SPEC-033 FR-058).
func (svc *Service) CreateAddressScope(c *gin.Context) {
	var req struct {
		AddressScope struct {
			Name      string  `json:"name" binding:"required"`
			IPVersion int     `json:"ip_version" binding:"required"`
			Shared    *bool   `json:"shared"`
			ProjectID *string `json:"project_id"`
			TenantID  *string `json:"tenant_id"`
		} `json:"address_scope" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		common.SendError(c, common.NewBadRequestError("invalid request body"))
		return
	}
	projectID, ok := svc.ownerOf(c, req.AddressScope.ProjectID, req.AddressScope.TenantID)
	if !ok {
		return
	}

	shared := false
	if req.AddressScope.Shared != nil {
		shared = *req.AddressScope.Shared
	}

	scopeID := uuid.New().String()
	now := time.Now()

	_, err := svc.pool.Exec(c.Request.Context(), `
		INSERT INTO address_scopes (id, project_id, name, ip_version, shared, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, scopeID, projectID, req.AddressScope.Name, req.AddressScope.IPVersion, shared, now, now)

	if err != nil {
		log.Error().Err(err).Str("operation", "create_address_scope").Msg("failed to create address scope")
		common.SendError(c, common.NewInternalServerError("failed to create address scope"))
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"address_scope": map[string]any{
			"id":         scopeID,
			"tenant_id":  projectID,
			"project_id": projectID,
			"name":       req.AddressScope.Name,
			"ip_version": req.AddressScope.IPVersion,
			"shared":     shared,
			"created_at": now.Format(time.RFC3339),
			"updated_at": now.Format(time.RFC3339),
		},
	})
}

// GetAddressScope retrieves a specific address scope
func (svc *Service) GetAddressScope(c *gin.Context) {
	scopeID := c.Param("id")
	projectID := c.GetString("project_id")

	var (
		name      string
		ipVersion int
		shared    bool
		createdAt time.Time
		updatedAt time.Time
	)

	err := svc.pool.QueryRow(c.Request.Context(), `
		SELECT project_id, name, ip_version, shared, created_at, updated_at
		FROM address_scopes
		WHERE id = $1 AND `+common.OwnerOrAdmin("project_id", "$2", "$3")+`
	`, scopeID, projectID, isAdmin(c)).Scan(&projectID, &name, &ipVersion, &shared, &createdAt, &updatedAt)

	if errors.Is(err, database.ErrNoRows) {
		common.SendError(c, common.NewNotFoundError("address scope"))
		return
	}
	if err != nil {
		log.Error().Err(err).Str("operation", "get_address_scope").Msg("failed to get address scope")
		common.SendError(c, common.NewInternalServerError("failed to get address scope"))
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"address_scope": map[string]any{
			"id":         scopeID,
			"tenant_id":  projectID,
			"project_id": projectID,
			"name":       name,
			"ip_version": ipVersion,
			"shared":     shared,
			"created_at": createdAt.Format(time.RFC3339),
			"updated_at": updatedAt.Format(time.RFC3339),
		},
	})
}

// UpdateAddressScope updates an address scope
func (svc *Service) UpdateAddressScope(c *gin.Context) {
	scopeID := c.Param("id")
	projectID := c.GetString("project_id")

	var req struct {
		AddressScope struct {
			Name   *string `json:"name"`
			Shared *bool   `json:"shared"`
		} `json:"address_scope" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		common.SendError(c, common.NewBadRequestError("invalid request body"))
		return
	}

	// Check if scope exists
	var exists bool
	err := svc.pool.QueryRow(c.Request.Context(),
		"SELECT EXISTS(SELECT 1 FROM address_scopes WHERE id = $1 AND "+common.OwnerOrAdmin("project_id", "$2", "$3")+")",
		scopeID, projectID, isAdmin(c),
	).Scan(&exists)

	if err != nil || !exists {
		common.SendError(c, common.NewNotFoundError("address scope"))
		return
	}

	// Update scope
	_, err = svc.pool.Exec(c.Request.Context(), `
		UPDATE address_scopes
		SET name = COALESCE($1, name),
		    shared = COALESCE($2, shared),
		    updated_at = $3
		WHERE id = $4 AND `+common.OwnerOrAdmin("project_id", "$5", "$6")+`
	`, req.AddressScope.Name, req.AddressScope.Shared, time.Now(), scopeID, projectID, isAdmin(c))

	if err != nil {
		log.Error().Err(err).Str("operation", "update_address_scope").Msg("failed to update address scope")
		common.SendError(c, common.NewInternalServerError("failed to update address scope"))
		return
	}

	// Fetch updated scope
	var (
		name      string
		ipVersion int
		shared    bool
		createdAt time.Time
		updatedAt time.Time
	)

	err = svc.pool.QueryRow(c.Request.Context(), `
		SELECT project_id, name, ip_version, shared, created_at, updated_at
		FROM address_scopes
		WHERE id = $1 AND `+common.OwnerOrAdmin("project_id", "$2", "$3")+`
	`, scopeID, projectID, isAdmin(c)).Scan(&projectID, &name, &ipVersion, &shared, &createdAt, &updatedAt)

	if err != nil {
		log.Error().Err(err).Str("operation", "update_address_scope_fetch").Msg("failed to fetch updated address scope")
		common.SendError(c, common.NewInternalServerError("failed to fetch updated address scope"))
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"address_scope": map[string]any{
			"id":         scopeID,
			"tenant_id":  projectID,
			"project_id": projectID,
			"name":       name,
			"ip_version": ipVersion,
			"shared":     shared,
			"created_at": createdAt.Format(time.RFC3339),
			"updated_at": updatedAt.Format(time.RFC3339),
		},
	})
}

// DeleteAddressScope deletes an address scope
func (svc *Service) DeleteAddressScope(c *gin.Context) {
	scopeID := c.Param("id")
	projectID := c.GetString("project_id")

	result, err := svc.pool.Exec(c.Request.Context(),
		"DELETE FROM address_scopes WHERE id = $1 AND "+common.OwnerOrAdmin("project_id", "$2", "$3"),
		scopeID, projectID, isAdmin(c),
	)

	if err != nil {
		log.Error().Err(err).Str("operation", "delete_address_scope").Msg("failed to delete address scope")
		common.SendError(c, common.NewInternalServerError("failed to delete address scope"))
		return
	}

	if result.RowsAffected() == 0 {
		common.SendError(c, common.NewNotFoundError("address scope"))
		return
	}

	c.Status(http.StatusNoContent)
}
