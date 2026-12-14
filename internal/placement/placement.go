package placement

import (
	"net/http"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion"
	"github.com/cobaltcore-dev/lightstack/internal/common"
	"github.com/gin-gonic/gin"
)

// Service handles Placement API endpoints (stub implementation)
type Service struct {
	release apiversion.Release // the OpenStack release the API presents (SPEC-036)
}

// NewService creates a new Placement service presenting release.
func NewService(release apiversion.Release) *Service {
	return &Service{release: release}
}

// RegisterRoutes registers Placement routes
func (svc *Service) RegisterRoutes(r *gin.RouterGroup) {
	// Version discovery (no auth required)
	r.GET("/", svc.GetVersions)

	// Root versions endpoint
	r.GET("/v1", svc.GetVersion)

	// Placement API v1.0 endpoints (minimal stub for Horizon compatibility)
	// These endpoints return empty results - full implementation not required for basic Horizon functionality
	r.GET("/resource_providers", svc.ListResourceProviders)
	r.GET("/resource_classes", svc.ListResourceClasses)
	r.GET("/traits", svc.ListTraits)
}

// GetVersions returns the root version discovery response
func (svc *Service) GetVersions(c *gin.Context) {
	// Shared rule: a hardcoded scheme ignores LIGHTSTACK_ENDPOINT_SCHEME and TLS
	// terminated ahead of the service (SPEC-025 FR-005/FR-007a).
	baseURL := common.BaseURL(c, 8778) + "/"
	v := svc.release.Placement
	c.JSON(http.StatusOK, gin.H{
		"versions": []gin.H{
			{
				"id":          v.ID,
				"status":      v.Status,
				"min_version": v.Min.String(),
				"max_version": v.Max.String(),
				"links": []gin.H{
					{
						"rel":  "self",
						"href": baseURL,
					},
				},
			},
		},
	})
}

// GetVersion returns v1 version information
func (svc *Service) GetVersion(c *gin.Context) {
	// Shared rule: a hardcoded scheme ignores LIGHTSTACK_ENDPOINT_SCHEME and TLS
	// terminated ahead of the service (SPEC-025 FR-005/FR-007a).
	baseURL := common.BaseURL(c, 8778) + "/"
	v := svc.release.Placement
	c.JSON(http.StatusOK, gin.H{
		"version": gin.H{
			"id":          v.ID,
			"status":      v.Status,
			"min_version": v.Min.String(),
			"max_version": v.Max.String(),
			"links": []gin.H{
				{
					"rel":  "self",
					"href": baseURL,
				},
			},
		},
	})
}

// ListResourceProviders returns empty list (stub)
func (svc *Service) ListResourceProviders(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"resource_providers": []gin.H{},
	})
}

// ListResourceClasses returns empty list (stub)
func (svc *Service) ListResourceClasses(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"resource_classes": []gin.H{},
	})
}

// ListTraits returns empty list (stub)
func (svc *Service) ListTraits(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"traits": []gin.H{},
	})
}
