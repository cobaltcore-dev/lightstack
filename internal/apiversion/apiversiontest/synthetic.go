// Package apiversiontest holds test helpers for the version table.
package apiversiontest

import "github.com/cobaltcore-dev/lightstack/internal/apiversion"

// Synthetic returns an entry in which every value a service reads differs from both real entries.
// A service built with it must advertise exactly these values; one that still holds a literal of
// its own fails (SPEC-036 FR-012). A test in internal/apiversion keeps it different.
func Synthetic() apiversion.Release {
	return apiversion.Release{
		Name:     "synthetic",
		Identity: apiversion.Identity{Version: apiversion.Version{ID: "v9.1", Status: "SUPPORTED"}},
		Compute: apiversion.Version{
			ID:     "v2.1",
			Status: "SUPPORTED",
			Min:    apiversion.Microversion{Major: 2, Minor: 3},
			Max:    apiversion.Microversion{Major: 2, Minor: 50},
		},
		Network: apiversion.Network{
			Version:    apiversion.Version{ID: "v2.0", Status: "SUPPORTED"},
			Extensions: []string{"router", "quotas"},
		},
		BlockStorage: apiversion.Version{
			ID:      "v3.0",
			Status:  "SUPPORTED",
			Min:     apiversion.Microversion{Major: 3, Minor: 5},
			Max:     apiversion.Microversion{Major: 3, Minor: 60},
			Updated: "2030-01-01T00:00:00Z",
		},
		// CURRENT not first, and neither id one a real entry lists first or as CURRENT: a handler
		// that reads the first entry, or a hard-coded id, fails the synthetic run.
		Image: apiversion.Image{Versions: []apiversion.Version{
			{ID: "v2.30", Status: "SUPPORTED"},
			{ID: "v2.31", Status: "CURRENT"},
		}},
		Placement: apiversion.Version{
			ID:     "v1.0",
			Status: "SUPPORTED",
			Min:    apiversion.Microversion{Major: 1, Minor: 2},
			Max:    apiversion.Microversion{Major: 1, Minor: 30},
		},
	}
}

// Actual returns the entry api_version "actual" selects: the one tests build services with unless
// they test the table itself.
func Actual() apiversion.Release {
	r, err := apiversion.Select(apiversion.Actual)
	if err != nil {
		panic(err)
	}
	return r
}
