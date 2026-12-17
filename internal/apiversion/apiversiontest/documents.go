package apiversiontest

import "github.com/cobaltcore-dev/lightstack/internal/apiversion"

// The expected version documents, built from an entry. Each is the shape the service served before
// the table existed (SPEC-036 T001) with the entry's fields in place of its literals; links are left
// out because AssertDocument ignores them. internal/apiversion's TestSelect holds both releases'
// entries to today's values, so for those these are today's documents. The services' tests and the
// contract test (test/contract) compare against them.

// ComputeVersion is one element of Compute's documents: GET / lists it, GET /v2.1 is it.
func ComputeVersion(v apiversion.Version) map[string]any {
	return map[string]any{"id": v.ID, "status": v.Status, "version": v.Max.String(), "min_version": v.Min.String()}
}

// BlockStorageVersion is one element of Block Storage's documents: GET / lists it, GET /v3 is it.
// Both read the one maximum (FR-011).
func BlockStorageVersion(v apiversion.Version) map[string]any {
	return map[string]any{
		"id": v.ID, "status": v.Status, "version": v.Max.String(), "min_version": v.Min.String(),
		"updated": v.Updated,
		"media-types": []any{map[string]any{
			"base": "application/json", "type": "application/vnd.openstack.volume+json;version=3",
		}},
	}
}

// PlacementVersion is one element of Placement's documents: GET / lists it, GET /v1 is it.
func PlacementVersion(v apiversion.Version) map[string]any {
	return map[string]any{"id": v.ID, "status": v.Status, "min_version": v.Min.String(), "max_version": v.Max.String()}
}

// NetworkVersion is one element of Network's documents: GET / lists it, GET /v2.0 is it.
func NetworkVersion(v apiversion.Version) map[string]any {
	return map[string]any{"id": v.ID, "status": v.Status}
}

// NetworkExtensions is GET /v2.0/extensions: the entry's aliases, in order, with their text.
func NetworkExtensions(n apiversion.Network) map[string]any {
	exts := []any{}
	for _, e := range apiversion.ExtensionsOf(n.Extensions) {
		exts = append(exts, map[string]any{
			"alias": e.Alias, "name": e.Name, "description": e.Description, "updated": e.Updated,
		})
	}
	return map[string]any{"extensions": exts}
}

// ImageVersions is Image's GET /: every version of the entry, in order.
func ImageVersions(img apiversion.Image) map[string]any {
	list := []any{}
	for _, v := range img.Versions {
		list = append(list, map[string]any{"id": v.ID, "status": v.Status})
	}
	return map[string]any{"versions": list}
}

// ImageV2 is Image's GET /v2: the entry's CURRENT version, wherever the list puts it.
func ImageV2(img apiversion.Image) map[string]any {
	v := img.Current()
	return map[string]any{"version": map[string]any{"id": v.ID, "status": v.Status}}
}

// IdentityRoot is Identity's GET /.
func IdentityRoot(v apiversion.Version) map[string]any {
	return map[string]any{"versions": map[string]any{
		"values": []any{map[string]any{"id": v.ID, "status": v.Status}},
	}}
}

// IdentityV3 is Identity's GET /v3.
func IdentityV3(v apiversion.Version) map[string]any {
	return map[string]any{"version": map[string]any{
		"id": v.ID, "status": v.Status,
		"media-types": []any{map[string]any{
			"base": "application/json", "type": "application/vnd.openstack.identity-v3+json",
		}},
	}}
}
