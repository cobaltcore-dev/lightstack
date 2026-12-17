package glance

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/cobaltcore-dev/lightstack/internal/common"
	"github.com/cobaltcore-dev/lightstack/internal/database"
	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"
)

// The image cache is a record per image, images.cached_at, shared by every node through the
// database; it holds no data of its own, and nothing waits in a queue (SPEC-038 research R4). The
// calls below are upstream's cache API (glance/api/v2/cached_images.py), at its paths, with its
// bodies and the order of its checks; all are administrator-only, as upstream's cache policies.

// cacheLockKey serializes the calls that change many cache records — clear, clean and prune — as
// upstream's lockutils.synchronized does, so a second one sees the first one's result.
const cacheLockKey = "glance-cache"

// cachedImage is one entry of GET /v2/cache: upstream's fields, the times in epoch seconds as
// upstream's drivers store them (`openstack cached image list` reads them as numbers).
type cachedImage struct {
	ImageID      string  `json:"image_id"`
	Hits         int     `json:"hits"` // always 0: the record serves no data, so nothing is a cache hit
	LastAccessed float64 `json:"last_accessed"`
	LastModified float64 `json:"last_modified"`
	Size         int64   `json:"size"`
}

// ListCache handles GET /v2/cache: the cached images, and an always empty queue.
func (svc *Service) ListCache(c *gin.Context) {
	if !common.RequireAdmin(c, "glance:cache_list") {
		return
	}
	cached, err := listCached(c.Request.Context(), svc.pool)
	if err != nil {
		log.Error().Err(err).Str("operation", "list_cache").Msg("failed to read cached images")
		common.SendError(c, common.NewInternalServerError("operation failed"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"cached_images": cached, "queued_images": []string{}})
}

// listCached reads the cache record, the image cached longest ago first.
func listCached(ctx context.Context, q database.Querier) ([]cachedImage, error) {
	rows, err := q.Query(ctx,
		`SELECT id, COALESCE(size_bytes, 0), cached_at FROM images WHERE cached_at IS NOT NULL ORDER BY cached_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cached := []cachedImage{}
	for rows.Next() {
		e, err := scanCachedImage(rows)
		if err != nil {
			return nil, err
		}
		cached = append(cached, e)
	}
	return cached, rows.Err()
}

// scanCachedImage reads one row of listCached, its cache time as epoch seconds.
func scanCachedImage(rows database.Rows) (cachedImage, error) {
	var e cachedImage
	var cachedAt time.Time
	if err := rows.Scan(&e.ImageID, &e.Size, &cachedAt); err != nil {
		return cachedImage{}, err
	}
	e.LastAccessed = float64(cachedAt.UnixNano()) / 1e9
	e.LastModified = e.LastAccessed
	return e, nil
}

// ClearCache handles DELETE /v2/cache: x-image-cache-clear-target picks the cache, the queue (always
// empty), or both.
func (svc *Service) ClearCache(c *gin.Context) {
	if !common.RequireAdmin(c, "glance:cache_delete") {
		return
	}
	target := strings.ToLower(c.GetHeader("x-image-cache-clear-target"))
	if target != "" && target != "cache" && target != "queue" {
		common.SendError(c, common.NewBadRequestError("If provided 'x-image-cache-clear-target' must be 'cache', 'queue' or empty string."))
		return
	}
	if target != "queue" {
		err := svc.withCacheLock(c.Request.Context(), func(ctx context.Context, tx database.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE images SET cached_at = NULL WHERE cached_at IS NOT NULL`)
			return err
		})
		if err != nil {
			log.Error().Err(err).Str("operation", "clear_cache").Msg("failed to clear the image cache")
			common.SendError(c, common.NewInternalServerError("operation failed"))
			return
		}
	}
	c.Status(http.StatusNoContent)
}

// cacheTarget is what the per-image cache calls read about their image; a missing image is the
// zero value, neither visible nor cached.
type cacheTarget struct {
	status          string
	visible, cached bool
}

// cacheTargetOf reads imageID's status, whether the caller may see it, and whether it is cached.
func (svc *Service) cacheTargetOf(c *gin.Context, imageID string) (cacheTarget, error) {
	var t cacheTarget
	err := svc.pool.QueryRow(c.Request.Context(),
		"SELECT i.status, "+common.ImageVisibleSQL("i", 2, 3)+", i.cached_at IS NOT NULL FROM images i WHERE i.id::text = $1",
		imageID, common.CallerProjectID(c.GetString("project_id")), common.HasRole(c, common.RoleAdmin),
	).Scan(&t.status, &t.visible, &t.cached)
	if errors.Is(err, database.ErrNoRows) {
		return cacheTarget{}, nil
	}
	return t, err
}

// cacheImageNotFound is upstream's 404 for the per-image cache calls.
func cacheImageNotFound(imageID string) *common.OpenStackError {
	return common.NewItemNotFoundError(fmt.Sprintf("Image %s not found.", imageID))
}

// CacheImage handles PUT /v2/cache/{image_id}: the image must exist for the caller, the caller
// must be an administrator, and the image active. Lightstack caches at once; an image already cached
// stays as it is.
func (svc *Service) CacheImage(c *gin.Context) {
	imageID := c.Param("id")
	target, err := svc.cacheTargetOf(c, imageID)
	switch {
	case err != nil:
		log.Error().Err(err).Str("operation", "cache_image").Str("image_id", imageID).Msg("failed to look up image")
		common.SendError(c, common.NewInternalServerError("operation failed"))
		return
	case !target.visible:
		common.SendError(c, cacheImageNotFound(imageID))
		return
	case !common.RequireAdmin(c, "glance:cache_image"):
		return
	case target.status != "active":
		common.SendError(c, common.NewBadRequestError("Only images with status active can be targeted for queueing"))
		return
	}
	// UTC: cached_at is a timestamp without time zone, and the list reports it in epoch seconds,
	// which only a UTC wall clock gives on every backend and host.
	if _, err := svc.pool.Exec(c.Request.Context(),
		`UPDATE images SET cached_at = COALESCE(cached_at, $1) WHERE id = $2`, time.Now().UTC(), imageID); err != nil {
		log.Error().Err(err).Str("operation", "cache_image").Str("image_id", imageID).Msg("failed to cache image")
		common.SendError(c, common.NewInternalServerError("operation failed"))
		return
	}
	c.Status(http.StatusAccepted)
}

// DeleteCacheEntry handles DELETE /v2/cache/{image_id}: 404 only when the image neither exists for
// the caller nor is cached, then the administrator check, as upstream's delete_cache_entry.
func (svc *Service) DeleteCacheEntry(c *gin.Context) {
	imageID := c.Param("id")
	target, err := svc.cacheTargetOf(c, imageID)
	switch {
	case err != nil:
		log.Error().Err(err).Str("operation", "delete_cache_entry").Str("image_id", imageID).Msg("failed to look up image")
		common.SendError(c, common.NewInternalServerError("operation failed"))
		return
	case !target.visible && !target.cached:
		common.SendError(c, cacheImageNotFound(imageID))
		return
	case !common.RequireAdmin(c, "glance:cache_delete"):
		return
	}
	if _, err := svc.pool.Exec(c.Request.Context(), `UPDATE images SET cached_at = NULL WHERE id = $1`, imageID); err != nil {
		log.Error().Err(err).Str("operation", "delete_cache_entry").Str("image_id", imageID).Msg("failed to uncache image")
		common.SendError(c, common.NewInternalServerError("operation failed"))
		return
	}
	c.Status(http.StatusNoContent)
}

// cacheMaxBytes is the cache's maximum size, upstream's default image_cache_max_size (10 GiB).
const cacheMaxBytes int64 = 10 << 30

// CleanCache handles POST /v2/cache/clean (Hibiscus): uncache every cached image that is no longer
// active. The record holds no partial entries, so upstream's "stalled" never occurs. 200, no body.
func (svc *Service) CleanCache(c *gin.Context) {
	if !common.RequireAdmin(c, "glance:cache_clean") {
		return
	}
	err := svc.withCacheLock(c.Request.Context(), func(ctx context.Context, tx database.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE images SET cached_at = NULL WHERE cached_at IS NOT NULL AND status <> 'active'`)
		return err
	})
	if err != nil {
		log.Error().Err(err).Str("operation", "clean_cache").Msg("failed to clean the image cache")
		common.SendError(c, common.NewInternalServerError("operation failed"))
		return
	}
	c.Status(http.StatusOK)
}

// PruneCache handles POST /v2/cache/prune (Hibiscus): while the cached images exceed cacheMaxBytes,
// uncache the one cached longest ago, and report what went.
func (svc *Service) PruneCache(c *gin.Context) {
	if !common.RequireAdmin(c, "glance:cache_prune") {
		return
	}
	var files, bytes int64
	err := svc.withCacheLock(c.Request.Context(), func(ctx context.Context, tx database.Tx) error {
		var err error
		files, bytes, err = pruneCache(ctx, tx)
		return err
	})
	if err != nil {
		log.Error().Err(err).Str("operation", "prune_cache").Msg("failed to prune the image cache")
		common.SendError(c, common.NewInternalServerError("operation failed"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"total_files_pruned": files, "total_bytes_pruned": bytes})
}

// pruneCache uncaches the oldest cached images until the rest fit cacheMaxBytes, in tx.
func pruneCache(ctx context.Context, tx database.Tx) (files, bytes int64, err error) {
	cached, err := listCached(ctx, tx)
	if err != nil {
		return 0, 0, err
	}
	drop, bytes := oldestOverCap(cached, cacheMaxBytes)
	if len(drop) == 0 {
		return 0, 0, nil
	}
	if _, err := tx.Exec(ctx, `UPDATE images SET cached_at = NULL WHERE id = ANY($1)`, drop); err != nil {
		return 0, 0, err
	}
	return int64(len(drop)), bytes, nil
}

// oldestOverCap picks the images to uncache, oldest first (cached is ordered so), until the rest fit
// maxBytes, and their total size.
func oldestOverCap(cached []cachedImage, maxBytes int64) (drop []string, bytes int64) {
	var total int64
	for _, e := range cached {
		total += e.Size
	}
	for _, e := range cached {
		if total <= maxBytes {
			break
		}
		drop, total, bytes = append(drop, e.ImageID), total-e.Size, bytes+e.Size
	}
	return drop, bytes
}

// CachedNodes handles GET /v2/cache/nodes/{image_id} (Hibiscus). Upstream answers it only with its
// centralized_db cache driver; Lightstack's cache is a shared record with no nodes behind it, so an
// administrator gets upstream's answer without that driver, whether the image exists or not.
func (svc *Service) CachedNodes(c *gin.Context) {
	if !common.RequireAdmin(c, "glance:list_cached_nodes") {
		return
	}
	common.SendError(c, common.NewConflictError("Centralized caching is not enabled"))
}

// withCacheLock runs fn in a transaction holding the cache lock.
func (svc *Service) withCacheLock(ctx context.Context, fn func(context.Context, database.Tx) error) error {
	return database.WithTx(ctx, svc.pool, func(tx database.Tx) error {
		if err := database.AdvisoryLock(ctx, tx, cacheLockKey); err != nil {
			return err
		}
		return fn(ctx, tx)
	})
}
