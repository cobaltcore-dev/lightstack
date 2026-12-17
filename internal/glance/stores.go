package glance

import (
	"net/http"

	"github.com/cobaltcore-dev/lightstack/internal/common"
	"github.com/cobaltcore-dev/lightstack/pkg/storage"
	"github.com/gin-gonic/gin"
)

// Store discovery, upstream's GET /v2/info/stores and /v2/info/stores/detail
// (glance/api/v2/discovery.py). The stores are the entries of glance.storage_mode, in order; the
// first is the default. Lightstack presents multiple stores as on in every mode (its version list
// carries v2.8–v2.13), so upstream's 404 for a single-store site never applies (SPEC-038 R6).

// storeKind is what Lightstack knows about one kind of store: upstream's type name, the description
// it lists, and the properties the detail reports.
type storeKind struct {
	typ, description string
	properties       func(svc *Service) gin.H
}

var storeKinds = map[string]storeKind{
	"local": {"file", "Local filesystem store", func(*Service) gin.H {
		return gin.H{"data_dir": storage.LocalImageDir(), "chunk_size": 65536, "thin_provisioning": false}
	}},
	"s3": {"s3", "S3-compatible object store", func(*Service) gin.H {
		large, chunk, threads := storage.S3MultipartSettings()
		return gin.H{
			"s3_store_large_object_size":       large,
			"s3_store_large_object_chunk_size": chunk,
			"s3_store_thread_pools":            threads,
		}
	}},
	"rbd": {"rbd", "Ceph RBD store", func(svc *Service) gin.H {
		return gin.H{"chunk_size": 8, "pool": svc.cephPool, "thin_provisioning": false, "fsid": nil}
	}},
}

// stores lists the configured stores, as GET /v2/info/stores renders them.
func (svc *Service) stores() []gin.H {
	ids := svc.imageStore.Stores()
	out := make([]gin.H, 0, len(ids))
	for i, id := range ids {
		store := gin.H{"id": id, "description": storeKinds[id].description}
		if i == 0 {
			store["default"] = "true"
		}
		out = append(out, store)
	}
	return out
}

// ListStores handles GET /v2/info/stores, for any authenticated caller.
func (svc *Service) ListStores(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"stores": svc.stores()})
}

// GetStoresDetail handles GET /v2/info/stores/detail: each store with its type, properties and
// weight, for administrators and the service role (upstream's stores_info_detail policy).
func (svc *Service) GetStoresDetail(c *gin.Context) {
	if !common.HasRole(c, common.RoleAdmin) && !common.HasRole(c, common.RoleService) {
		common.SendError(c, common.NewForbiddenError("not authorized to view store details"))
		return
	}
	stores := svc.stores()
	for _, store := range stores {
		kind := storeKinds[store["id"].(string)]
		store["type"] = kind.typ
		store["properties"] = kind.properties(svc)
		store["weight"] = 0
	}
	c.JSON(http.StatusOK, gin.H{"stores": stores})
}
