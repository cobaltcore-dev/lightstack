package cinder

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

// ListGroups lists all volume groups. Serves both `groups` and `groups/detail` —
// Lightstack's group objects already carry every field it models, so the detailed view has
// nothing extra to add. See the route registration in volumes.go for why
// `groups/detail` needs its own entry.
func (svc *Service) ListGroups(c *gin.Context) {
	f := &common.SQLFilter{}
	listScope(c, f, "project_id")
	rows, err := svc.pool.Query(c.Request.Context(), `
		SELECT id, project_id, name, description, status, group_type, created_at, updated_at
		FROM volume_groups`+f.Where()+`
		ORDER BY created_at DESC
	`, f.Args()...)
	if err != nil {
		log.Error().Err(err).Str("operation", "list_groups").Msg("failed to query volume groups")
		common.SendError(c, common.NewInternalServerError("failed to list groups"))
		return
	}
	defer rows.Close()

	groups := []map[string]any{}
	for rows.Next() {
		var (
			id          string
			projectID   string
			name        *string
			description *string
			status      string
			groupType   string
			createdAt   time.Time
			updatedAt   time.Time
		)

		err := rows.Scan(&id, &projectID, &name, &description, &status, &groupType, &createdAt, &updatedAt)
		if err != nil {
			log.Error().Err(err).Str("operation", "scan_group").Msg("failed to scan group row")
			common.SendError(c, common.NewInternalServerError("failed to read group data"))
			return
		}

		group := map[string]any{
			"id":          id,
			"name":        name,
			"description": description,
			"status":      status,
			"group_type":  groupType,
			"created_at":  createdAt.Format(time.RFC3339),
			"updated_at":  updatedAt.Format(time.RFC3339),
		}
		groups = append(groups, group)
	}
	if err := rows.Err(); err != nil {
		log.Error().Err(err).Msg("rows iteration error")
		common.SendError(c, common.NewInternalServerError("failed to read results"))
		return
	}

	c.JSON(http.StatusOK, gin.H{"groups": groups})
}

// CreateGroup creates a new volume group
func (svc *Service) CreateGroup(c *gin.Context) {
	projectID := c.GetString("project_id")

	var req struct {
		Group struct {
			Name        *string `json:"name"`
			Description *string `json:"description"`
			GroupType   string  `json:"group_type" binding:"required"`
		} `json:"group" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		common.SendError(c, common.NewBadRequestError("invalid request body"))
		return
	}

	groupID := uuid.New().String()
	now := time.Now()

	_, err := svc.pool.Exec(c.Request.Context(), `
		INSERT INTO volume_groups (id, project_id, name, description, status, group_type, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, groupID, projectID, req.Group.Name, req.Group.Description, "available", req.Group.GroupType, now, now)

	if err != nil {
		log.Error().Err(err).Str("operation", "create_group").Msg("failed to insert volume group")
		common.SendError(c, common.NewInternalServerError("failed to create group"))
		return
	}

	c.JSON(http.StatusAccepted, gin.H{
		"group": map[string]any{
			"id":          groupID,
			"name":        req.Group.Name,
			"description": req.Group.Description,
			"status":      "available",
			"group_type":  req.Group.GroupType,
			"created_at":  now.Format(time.RFC3339),
			"updated_at":  now.Format(time.RFC3339),
		},
	})
}

// GetGroup retrieves a group: the caller's own, or any project's for an administrator, a deleted
// project's included (SPEC-035 FR-027), so a client can look up the group it is about to delete.
func (svc *Service) GetGroup(c *gin.Context) {
	groupID := c.Param("id")
	projectID := c.GetString("project_id")

	var (
		name        *string
		description *string
		status      string
		groupType   string
		createdAt   time.Time
		updatedAt   time.Time
	)

	err := svc.pool.QueryRow(c.Request.Context(), `
		SELECT name, description, status, group_type, created_at, updated_at
		FROM volume_groups
		WHERE id = $1 AND `+common.OwnerOrAdmin("project_id", "$2", "$3"),
		groupID, projectID, common.HasRole(c, common.RoleAdmin),
	).Scan(&name, &description, &status, &groupType, &createdAt, &updatedAt)

	if errors.Is(err, database.ErrNoRows) {
		common.SendError(c, common.NewNotFoundError("group"))
		return
	}
	if err != nil {
		log.Error().Err(err).Str("operation", "get_group").Msg("failed to query volume group")
		common.SendError(c, common.NewInternalServerError("failed to get group"))
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"group": map[string]any{
			"id":          groupID,
			"name":        name,
			"description": description,
			"status":      status,
			"group_type":  groupType,
			"created_at":  createdAt.Format(time.RFC3339),
			"updated_at":  updatedAt.Format(time.RFC3339),
		},
	})
}

// UpdateGroup updates a group
func (svc *Service) UpdateGroup(c *gin.Context) {
	groupID := c.Param("id")
	projectID := c.GetString("project_id")

	var req struct {
		Group struct {
			Name        *string `json:"name"`
			Description *string `json:"description"`
		} `json:"group" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		common.SendError(c, common.NewBadRequestError("invalid request body"))
		return
	}

	// Check if group exists
	var exists bool
	err := svc.pool.QueryRow(c.Request.Context(),
		"SELECT EXISTS(SELECT 1 FROM volume_groups WHERE id = $1 AND project_id = $2)",
		groupID, projectID,
	).Scan(&exists)

	if err != nil || !exists {
		common.SendError(c, common.NewNotFoundError("group"))
		return
	}

	// Update group
	_, err = svc.pool.Exec(c.Request.Context(), `
		UPDATE volume_groups
		SET name = COALESCE($1, name),
		    description = COALESCE($2, description),
		    updated_at = $3
		WHERE id = $4 AND project_id = $5
	`, req.Group.Name, req.Group.Description, time.Now(), groupID, projectID)

	if err != nil {
		log.Error().Err(err).Str("operation", "update_group").Msg("failed to update volume group")
		common.SendError(c, common.NewInternalServerError("failed to update group"))
		return
	}

	// Fetch updated group
	var (
		name        *string
		description *string
		status      string
		groupType   string
		createdAt   time.Time
		updatedAt   time.Time
	)

	err = svc.pool.QueryRow(c.Request.Context(), `
		SELECT name, description, status, group_type, created_at, updated_at
		FROM volume_groups
		WHERE id = $1 AND project_id = $2
	`, groupID, projectID).Scan(&name, &description, &status, &groupType, &createdAt, &updatedAt)

	if err != nil {
		log.Error().Err(err).Str("operation", "fetch_updated_group").Msg("failed to fetch updated group")
		common.SendError(c, common.NewInternalServerError("failed to fetch updated group"))
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"group": map[string]any{
			"id":          groupID,
			"name":        name,
			"description": description,
			"status":      status,
			"group_type":  groupType,
			"created_at":  createdAt.Format(time.RFC3339),
			"updated_at":  updatedAt.Format(time.RFC3339),
		},
	})
}

// DeleteGroup deletes a group: the caller's own, or any project's for an administrator, a deleted
// project's included (SPEC-035 FR-027).
func (svc *Service) DeleteGroup(c *gin.Context) {
	groupID := c.Param("id")
	projectID := c.GetString("project_id")

	result, err := svc.pool.Exec(c.Request.Context(),
		"DELETE FROM volume_groups WHERE id = $1 AND "+common.OwnerOrAdmin("project_id", "$2", "$3"),
		groupID, projectID, common.HasRole(c, common.RoleAdmin),
	)

	if err != nil {
		log.Error().Err(err).Str("operation", "delete_group").Msg("failed to delete volume group")
		common.SendError(c, common.NewInternalServerError("failed to delete group"))
		return
	}

	if result.RowsAffected() == 0 {
		common.SendError(c, common.NewNotFoundError("group"))
		return
	}

	c.Status(http.StatusAccepted)
}
