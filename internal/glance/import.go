package glance

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/cobaltcore-dev/lightstack/internal/common"
	"github.com/cobaltcore-dev/lightstack/internal/database"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"
)

// StageImageData stages image data before import
func (svc *Service) StageImageData(c *gin.Context) {
	imageID := c.Param("id")
	projectID := c.GetString("project_id")

	// Verify image exists and is owned by project
	var status string
	err := svc.pool.QueryRow(c.Request.Context(),
		"SELECT status FROM images WHERE id = $1 AND project_id = $2",
		imageID, projectID,
	).Scan(&status)

	if errors.Is(err, database.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"message": "Image not found"})
		return
	}

	if err != nil {
		log.Error().Err(err).Str("image_id", imageID).Msg("image staging database error")
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Failed to stage image data"})
		return
	}

	// Can only stage to queued images
	if status != "queued" {
		c.JSON(http.StatusConflict, gin.H{"message": "Image is not in queued state"})
		return
	}

	// Consume staging data with bounded memory. The staging backend is currently
	// a stub, so only its byte count is retained; the upload cap can be 10 GiB.
	body := &recordingReader{r: http.MaxBytesReader(c.Writer, c.Request.Body, svc.uploadCap)}
	stagedSize, err := io.Copy(io.Discard, body)
	if err != nil {
		// Over the cap is 413, upstream's answer to image_size_cap (round 2
		// of this review — it used to read as a 400 read failure).
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"message": "Image data exceeds the maximum upload size"})
			return
		}
		message := "Failed to read image data"
		if body.err != nil && svc.release.Image.DisconnectIsClientError {
			message = clientDisconnected
		}
		c.JSON(http.StatusBadRequest, gin.H{"message": message})
		return
	}

	// Update image status to uploading
	result, err := svc.pool.Exec(c.Request.Context(), `
		UPDATE images
		SET status = $1, size_bytes = $2, updated_at = $3
		WHERE id = $4 AND status = 'queued'
	`, "uploading", stagedSize, time.Now(), imageID)

	if err != nil {
		log.Error().Err(err).Str("image_id", imageID).Msg("image staging database error")
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Failed to stage image data"})
		return
	}
	if result.RowsAffected() == 0 {
		c.JSON(http.StatusConflict, gin.H{"message": "Image is not in queued state"})
		return
	}
	svc.evictImage(c.Request.Context(), imageID)

	c.Status(http.StatusNoContent)
}

// An import method Lightstack enables: the status an image needs for it, and upstream's refusal of
// an image in any other (glance/api/v2/images.py, import_image).
type importMethod struct{ name, needs, refusal string }

var (
	glanceDirect = importMethod{"glance-direct", "uploading", "Image needs to be staged before 'glance-direct' method can be used"}
	webDownload  = importMethod{"web-download", "queued", "Image needs to be in 'queued' state to use 'web-download' method"}
	// importMethods are the enabled methods, in the order GET /v2/info/import lists them.
	importMethods = []importMethod{glanceDirect, webDownload}
)

// importRequest is the body of POST /v2/images/{id}/import. The pointers tell a missing field from
// an empty one, as upstream's checks do.
type importRequest struct {
	Method *struct {
		Name *string `json:"name"`
		URI  string  `json:"uri"`
	} `json:"method"`
}

// method checks the body as upstream's deserializer does, before the image is looked up: a method,
// its name, one of the enabled methods; and a uri for web-download.
func (r importRequest) method() (importMethod, *common.OpenStackError) {
	switch {
	case r.Method == nil:
		return importMethod{}, common.NewBadRequestError("Import request requires a 'method' field.")
	case r.Method.Name == nil:
		return importMethod{}, common.NewBadRequestError("Import request requires a 'name' field.")
	}
	i := slices.IndexFunc(importMethods, func(m importMethod) bool { return m.name == *r.Method.Name })
	switch {
	case i < 0:
		return importMethod{}, common.NewBadRequestError(fmt.Sprintf("Unknown import method name '%s'.", *r.Method.Name))
	case importMethods[i] == webDownload && r.Method.URI == "":
		return importMethod{}, common.NewBadRequestError("'uri' is a required property of the web-download method")
	}
	return importMethods[i], nil
}

// ImportImage handles POST /v2/images/{id}/import: the body, then the image, in upstream's order,
// the same in both releases; then the method runs (SPEC-038 FR-023).
func (svc *Service) ImportImage(c *gin.Context) {
	imageID := c.Param("id")
	var req importRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "Invalid request body"})
		return
	}
	method, refusal := req.method()
	if refusal == nil {
		refusal = svc.importRefusal(c.Request.Context(), imageID, c.GetString("project_id"), method, req.Method.URI)
	}
	if refusal != nil {
		common.SendError(c, refusal)
		return
	}
	if method == webDownload {
		svc.importFromWeb(c, imageID, req.Method.URI)
		return
	}
	svc.importStaged(c, imageID)
}

// importRefusal checks an import before anything changes: the image (importImageRefusal), then, for
// web-download, the URI against the import filter.
func (svc *Service) importRefusal(ctx context.Context, imageID, projectID string, method importMethod, uri string) *common.OpenStackError {
	if refusal := svc.importImageRefusal(ctx, imageID, projectID, method); refusal != nil || method != webDownload {
		return refusal
	}
	if err := svc.importFilter.check(ctx, uri); err != nil {
		log.Info().Err(redactedError(err)).Str("source", redactedSource(uri)).Msg("web-download refused by the import filter")
		return common.NewBadRequestError("URI for web-download does not pass filtering: " + uri)
	}
	return nil
}

// importImageRefusal checks the image in upstream's order: the caller's, not active, in the status
// the method needs, then both formats set.
func (svc *Service) importImageRefusal(ctx context.Context, imageID, projectID string, method importMethod) *common.OpenStackError {
	var status string
	var diskFormat, containerFormat *string
	err := svc.pool.QueryRow(ctx,
		`SELECT status, disk_format, container_format FROM images WHERE id = $1 AND project_id = $2`,
		imageID, projectID).Scan(&status, &diskFormat, &containerFormat)
	switch {
	case errors.Is(err, database.ErrNoRows):
		return common.NewNotFoundError("image")
	case err != nil:
		log.Error().Err(err).Str("image_id", imageID).Msg("import: failed to look up the image")
		return common.NewInternalServerError("failed to start the import")
	case status == "active":
		return common.NewConflictError("Image with status active cannot be target for import")
	case status != method.needs:
		return common.NewConflictError(method.refusal)
	case containerFormat == nil || *containerFormat == "":
		return common.NewConflictError("'container_format' needs to be set before import")
	case diskFormat == nil || *diskFormat == "":
		return common.NewConflictError("'disk_format' needs to be set before import")
	}
	return nil
}

// importStaged finishes a glance-direct import: the staged image becomes active, compare-and-set on
// its staged status, so an image another request moved meanwhile is refused as the checks refuse
// it. Staging is a stub that keeps no data, so there is nothing to move.
func (svc *Service) importStaged(c *gin.Context, imageID string) {
	tag, err := svc.pool.Exec(c.Request.Context(),
		`UPDATE images SET status = 'active', updated_at = $1 WHERE id = $2 AND status = $3`,
		time.Now(), imageID, glanceDirect.needs)
	if err != nil {
		log.Error().Err(err).Str("image_id", imageID).Msg("glance-direct: failed to activate the image")
		common.SendError(c, common.NewInternalServerError("failed to import the image"))
		return
	}
	if tag.RowsAffected() == 0 {
		common.SendError(c, common.NewConflictError(glanceDirect.refusal))
		return
	}
	svc.evictImage(c.Request.Context(), imageID)
	c.Status(http.StatusAccepted)
}

// GetImageImportInfo handles GET /v2/info/import: the import methods Lightstack accepts, in
// upstream's shape (glance/api/v2/discovery.py), for any authenticated caller.
func (svc *Service) GetImageImportInfo(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"import-methods": gin.H{
			"description": "Import methods available.",
			"type":        "array",
			"value":       importMethodNames(),
		},
	})
}

// importMethodNames names the enabled import methods, in order.
func importMethodNames() []string {
	names := make([]string, 0, len(importMethods))
	for _, m := range importMethods {
		names = append(names, m.name)
	}
	return names
}
