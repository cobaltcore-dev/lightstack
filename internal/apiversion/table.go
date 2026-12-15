package apiversion

// The table. Every value below is what Lightstack advertised before the table existed (SPEC-036),
// with Block Storage's root maximum raised to the 3.71 its /v3 document already showed: one maximum
// for both documents, as upstream reports it.
//
// A value both releases share is written once, as one of the variables below, and both entries
// reference it (FR-007). Today they share every value. A service ticket of epic #672 that changes a
// value for one release replaces the reference in that release's entry with its own value.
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

var image = []Version{{ID: "v2.9", Status: "CURRENT"}}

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
	Image:        image,
	Placement:    placement,
}

// previous is the stable OpenStack release before actual.
var previous = Release{
	Name:         "2026.1 Gazpacho",
	Identity:     Identity{Version: identity},
	Compute:      compute,
	Network:      network,
	BlockStorage: blockStorage,
	Image:        image,
	Placement:    placement,
}
