package apiversion

import "slices"

// The table. Every value below is what Lightstack advertised before the table existed (SPEC-036),
// with Block Storage's root maximum raised to the 3.71 its /v3 document already showed: one maximum
// for both documents, as upstream reports it.
//
// A value both releases share is written once, as one of the variables below, and both entries
// reference it (FR-007). A service ticket of epic #672 that changes a value for one release replaces
// the reference in that release's entry with its own value: Identity's flags (SPEC-037) and Image's
// list and flags (SPEC-038) differ so far.
//
// The entries are named after what api_version selects: actual, the newest stable OpenStack release,
// and previous, the one before it. Adopting a newer release: rename actual to previous and previous to
// actual, then give the new actual the new release's name and values. Per-release behaviour (Identity's
// flags) moves with the entry it belongs to.

var identity = Version{ID: "v3.14", Status: "stable"}

var compute = Version{
	ID:     "v2.1",
	Status: "CURRENT",
	Min:    Microversion{Major: 2, Minor: 1},
	Max:    Microversion{Major: 2, Minor: 90},
}

var network = Network{
	Version: Version{ID: "v2.0", Status: "CURRENT"},
	Extensions: []string{
		"security-group",
		"stateful-security-group",
		"router",
		"port-security",
		"binding",
		"provider",
		"quotas",
		"dhcp_agent_scheduler",
		"quota_details",
	},
}

var blockStorage = Version{
	ID:      "v3.0",
	Status:  "CURRENT",
	Min:     Microversion{Major: 3, Minor: 0},
	Max:     Microversion{Major: 3, Minor: 71},
	Updated: "2021-04-07T00:00:00Z",
}

// Image's version list is upstream's for the image cache on and multiple stores on
// (glance/api/versions.py). The runs both releases list are written once; where the CURRENT entry
// sits, and which it is, differs.
var (
	imageCache      = imageSupported("v2.16", "v2.15", "v2.14")
	imageMultiStore = imageSupported("v2.13", "v2.12", "v2.11", "v2.10", "v2.9", "v2.8")
	imageBase       = imageSupported("v2.7", "v2.6", "v2.5", "v2.4", "v2.3", "v2.2", "v2.1", "v2.0")
)

func imageSupported(ids ...string) []Version {
	vs := make([]Version, 0, len(ids))
	for _, id := range ids {
		vs = append(vs, Version{ID: id, Status: "SUPPORTED"})
	}
	return vs
}

var placement = Version{
	ID:     "v1.0",
	Status: "CURRENT",
	Min:    Microversion{Major: 1, Minor: 0},
	Max:    Microversion{Major: 1, Minor: 40},
}

// actual is the newest stable OpenStack release.
var actual = Release{
	Name:         "2026.2 Hibiscus",
	Identity:     Identity{Version: identity, CascadeRevocation: true, UserTokens: true},
	Compute:      compute,
	Network:      network,
	BlockStorage: blockStorage,
	Image: Image{
		// Hibiscus adds v2.18 at the top of the cache block.
		Versions: slices.Concat([]Version{{ID: "v2.18", Status: "CURRENT"}, {ID: "v2.17", Status: "SUPPORTED"}},
			imageCache, imageMultiStore, imageBase),
		CacheMaintenance:        true,
		StorePreference:         true,
		DisconnectIsClientError: true,
	},
	Placement: placement,
}

// previous is the stable OpenStack release before actual.
var previous = Release{
	Name:         "2026.1 Gazpacho",
	Identity:     Identity{Version: identity},
	Compute:      compute,
	Network:      network,
	BlockStorage: blockStorage,
	Image: Image{
		// Gazpacho appends v2.17 after the multi-store block, for either cache setting.
		Versions: slices.Concat(imageCache, imageMultiStore, []Version{{ID: "v2.17", Status: "CURRENT"}}, imageBase),
	},
	Placement: placement,
}
