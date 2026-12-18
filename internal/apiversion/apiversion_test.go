package apiversion_test

import (
	"reflect"
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion"
	"github.com/cobaltcore-dev/lightstack/internal/apiversion/apiversiontest"
)

// today is what every service advertised before the table existed (SPEC-036 T001), with Block
// Storage's root maximum raised to the 3.71 its /v3 document already showed (FR-011). Both entries
// start here; each service ticket of epic #672 changes its own values. identity carries the
// per-release Identity behaviour (SPEC-037), image the per-release Image list and behaviour
// (SPEC-038).
func today(name string, identity apiversion.Identity, image apiversion.Image) apiversion.Release {
	return apiversion.Release{
		Name:     name,
		Identity: identity,
		Compute: apiversion.Version{ID: "v2.1", Status: "CURRENT",
			Min: apiversion.Microversion{Major: 2, Minor: 1}, Max: apiversion.Microversion{Major: 2, Minor: 90}},
		Network: apiversion.Network{
			Version: apiversion.Version{ID: "v2.0", Status: "CURRENT"},
			Extensions: []string{"security-group", "stateful-security-group", "router", "port-security",
				"binding", "provider", "quotas", "dhcp_agent_scheduler", "quota_details"},
		},
		BlockStorage: apiversion.Version{ID: "v3.0", Status: "CURRENT",
			Min: apiversion.Microversion{Major: 3, Minor: 0}, Max: apiversion.Microversion{Major: 3, Minor: 71},
			Updated: "2021-04-07T00:00:00Z"},
		Image: image,
		Placement: apiversion.Version{ID: "v1.0", Status: "CURRENT",
			Min: apiversion.Microversion{Major: 1, Minor: 0}, Max: apiversion.Microversion{Major: 1, Minor: 40}},
	}
}

// wantIdentity is Identity per entry: both advertise v3.14; Hibiscus adds the cascade on
// DELETE /v3/auth/tokens and DELETE /v3/users/{id}/tokens, Gazpacho has neither (SPEC-037 R5).
var wantIdentity = map[string]apiversion.Identity{
	apiversion.Actual: {Version: apiversion.Version{ID: "v3.14", Status: "stable"},
		CascadeRevocation: true, UserTokens: true},
	apiversion.Previous: {Version: apiversion.Version{ID: "v3.14", Status: "stable"}},
}

// supported lists Image versions, all SUPPORTED.
func supported(ids ...string) []apiversion.Version {
	vs := make([]apiversion.Version, 0, len(ids))
	for _, id := range ids {
		vs = append(vs, apiversion.Version{ID: id, Status: "SUPPORTED"})
	}
	return vs
}

// concat joins runs of Image versions in order.
func concat(parts ...[]apiversion.Version) []apiversion.Version {
	var out []apiversion.Version
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// current lists one Image version, CURRENT.
func current(id string) []apiversion.Version {
	return []apiversion.Version{{ID: id, Status: "CURRENT"}}
}

// wantImage is Image per entry: upstream's version list for cache on and multiple stores on, in
// upstream's order (glance/api/versions.py on stable/2026.1 and stable/2026.2), and the Hibiscus
// behaviours, which Gazpacho has none of (SPEC-038 FR-001, R1). Written out here, not read from the
// table, so a wrong table entry fails.
var wantImage = map[string]apiversion.Image{
	apiversion.Actual: {
		Versions: concat(current("v2.18"), supported("v2.17", "v2.16", "v2.15", "v2.14",
			"v2.13", "v2.12", "v2.11", "v2.10", "v2.9", "v2.8",
			"v2.7", "v2.6", "v2.5", "v2.4", "v2.3", "v2.2", "v2.1", "v2.0")),
		CacheMaintenance: true, StorePreference: true, DisconnectIsClientError: true,
	},
	apiversion.Previous: {
		Versions: concat(supported("v2.16", "v2.15", "v2.14",
			"v2.13", "v2.12", "v2.11", "v2.10", "v2.9", "v2.8"), current("v2.17"),
			supported("v2.7", "v2.6", "v2.5", "v2.4", "v2.3", "v2.2", "v2.1", "v2.0")),
	},
}

// TestImageEntries pins SPEC-038 FR-001 and FR-002: 19 versions with v2.18 CURRENT first under
// actual, 18 with v2.17 CURRENT tenth under previous, and Current() naming the CURRENT one
// wherever it sits.
func TestImageEntries(t *testing.T) {
	for name, want := range map[string]struct {
		count, currentAt int
		current          string
	}{apiversion.Actual: {19, 0, "v2.18"}, apiversion.Previous: {18, 9, "v2.17"}} {
		t.Run(name, func(t *testing.T) {
			r, err := apiversion.Select(name)
			if err != nil {
				t.Fatal(err)
			}
			if got := r.Image.Versions; len(got) != want.count || got[want.currentAt].ID != want.current {
				t.Errorf("Image.Versions = %v; want %d entries with %s at index %d", got, want.count, want.current, want.currentAt)
			}
			if got := r.Image.Current(); got.ID != want.current || got.Status != "CURRENT" {
				t.Errorf("Image.Current() = %+v; want %s CURRENT", got, want.current)
			}
		})
	}
}

func TestSelect(t *testing.T) {
	for _, tc := range []struct {
		name, entry, release string
	}{
		{"", apiversion.Actual, "2026.2 Hibiscus"}, // absent or empty means actual (FR-002)
		{"actual", apiversion.Actual, "2026.2 Hibiscus"},
		{"previous", apiversion.Previous, "2026.1 Gazpacho"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := apiversion.Select(tc.name)
			if err != nil {
				t.Fatalf("Select(%q): %v", tc.name, err)
			}
			if want := today(tc.release, wantIdentity[tc.entry], wantImage[tc.entry]); !reflect.DeepEqual(got, want) {
				t.Errorf("Select(%q) =\n%+v\nwant today's values:\n%+v", tc.name, got, want)
			}
		})
	}
}

func TestSelectRefusesUnknown(t *testing.T) {
	// Exact and lower case only (spec Edge Cases). The text is the contract
	// (contracts/configuration.md), in the wording of the other startup refusals.
	for _, name := range []string{"Actual", "bogus", "current", " actual"} {
		t.Run(name, func(t *testing.T) {
			_, err := apiversion.Select(name)
			if err == nil {
				t.Fatalf("Select(%q) succeeded; want a refusal", name)
			}
			want := `api_version "` + name + `" is not valid; accepted values: actual, previous`
			if err.Error() != want {
				t.Errorf("Select(%q) error = %q; want %q", name, err, want)
			}
		})
	}
}

func TestNames(t *testing.T) {
	if got, want := apiversion.Names(), []string{"actual", "previous"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Names() = %v; want %v", got, want)
	}
}

func TestEntryInvariants(t *testing.T) {
	for label, r := range apiversiontest.Entries(t) {
		t.Run(label, func(t *testing.T) {
			if r.Name == "" {
				t.Error("entry has no release name")
			}
			versions := map[string]apiversion.Version{
				"Identity": r.Identity.Version, "Compute": r.Compute, "Network": r.Network.Version,
				"BlockStorage": r.BlockStorage, "Placement": r.Placement,
			}
			currents := 0
			for _, v := range r.Image.Versions {
				if _, dup := versions["Image["+v.ID+"]"]; dup {
					t.Errorf("Image lists %s twice", v.ID)
				}
				versions["Image["+v.ID+"]"] = v
				if v.Status == "CURRENT" {
					currents++
				}
			}
			if currents != 1 {
				t.Errorf("Image lists %d CURRENT versions; want exactly one", currents)
			}
			for svc, v := range versions {
				if v.ID == "" || v.Status == "" {
					t.Errorf("%s: id %q status %q; both are required", svc, v.ID, v.Status)
				}
				if v.Max != (apiversion.Microversion{}) && !v.Max.AtLeast(v.Min) {
					t.Errorf("%s: range %s–%s is empty", svc, v.Min, v.Max)
				}
			}
			// Every alias an entry lists must have its text, or GET /v2.0/extensions cannot render it.
			exts := apiversion.ExtensionsOf(r.Network.Extensions)
			if len(exts) != len(r.Network.Extensions) {
				t.Fatalf("ExtensionsOf returned %d entries for %d aliases", len(exts), len(r.Network.Extensions))
			}
			for i, e := range exts {
				if e.Alias != r.Network.Extensions[i] || e.Name == "" || e.Description == "" || e.Updated == "" {
					t.Errorf("extension %d (%q): %+v; want its alias in order and all of its text", i, r.Network.Extensions[i], e)
				}
			}
		})
	}
}

func TestExtensionsOf(t *testing.T) {
	// The text is what GET /v2.0/extensions served before it moved here (SPEC-036 T001).
	got := apiversion.ExtensionsOf([]string{"router", "security-group"})
	want := []apiversion.Extension{
		{Alias: "router", Name: "Neutron L3 Router", Description: "Router abstraction for basic L3 forwarding",
			Updated: "2012-07-20T10:00:00-00:00"},
		{Alias: "security-group", Name: "security-group", Description: "The security groups extension",
			Updated: "2012-10-05T10:00:00-00:00"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ExtensionsOf = %+v; want %+v", got, want)
	}
}

// TestExtensionsOfRefusesAnAliasWithoutText: an alias added to an entry without its text is a
// programming error, refused loudly rather than served as an empty extension.
func TestExtensionsOfRefusesAnAliasWithoutText(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("ExtensionsOf accepted an alias with no text")
		}
	}()
	apiversion.ExtensionsOf([]string{"no-such-alias"})
}

// TestSyntheticDiffersEverywhere keeps the synthetic entry useful: the services' tests rely on it
// to catch a value left in a handler, which only works where it differs from both real entries.
func TestSyntheticDiffersEverywhere(t *testing.T) {
	s := apiversiontest.Synthetic()
	for _, name := range apiversion.Names() {
		r, _ := apiversion.Select(name)
		pairs := map[string][2]any{
			"Identity.ID":       {s.Identity.ID, r.Identity.ID},
			"Identity.Status":   {s.Identity.Status, r.Identity.Status},
			"Compute.Status":    {s.Compute.Status, r.Compute.Status},
			"Compute.Min":       {s.Compute.Min, r.Compute.Min},
			"Compute.Max":       {s.Compute.Max, r.Compute.Max},
			"Network.Status":    {s.Network.Status, r.Network.Status},
			"Network.Ext":       {len(s.Network.Extensions), len(r.Network.Extensions)},
			"Block.Status":      {s.BlockStorage.Status, r.BlockStorage.Status},
			"Block.Min":         {s.BlockStorage.Min, r.BlockStorage.Min},
			"Block.Max":         {s.BlockStorage.Max, r.BlockStorage.Max},
			"Block.Updated":     {s.BlockStorage.Updated, r.BlockStorage.Updated},
			"Image.Len":         {len(s.Image.Versions), len(r.Image.Versions)},
			"Image[0].ID":       {s.Image.Versions[0].ID, r.Image.Versions[0].ID},
			"Image.Current":     {s.Image.Current().ID, r.Image.Current().ID},
			"Placement.Status":  {s.Placement.Status, r.Placement.Status},
			"Placement.Min":     {s.Placement.Min, r.Placement.Min},
			"Placement.Max":     {s.Placement.Max, r.Placement.Max},
			"Release name":      {s.Name, r.Name},
			"Network.Ext[0]":    {s.Network.Extensions[0], r.Network.Extensions[0]},
			"Identity (whole)":  {s.Identity.Version, r.Identity.Version},
			"Placement (whole)": {s.Placement, r.Placement},
		}
		for field, p := range pairs {
			if reflect.DeepEqual(p[0], p[1]) {
				t.Errorf("synthetic %s equals %s's (%v); it must differ", field, name, p[0])
			}
		}
	}
}

// TestSelectReturnsACopy pins SPEC-036 US3: a service that changes the entry it was handed changes
// nothing else. The releases share their slices' backing arrays (one value, written once), so
// without a copy one service's change would reach every later reader of both releases.
func TestSelectReturnsACopy(t *testing.T) {
	r, err := apiversion.Select(apiversion.Actual)
	if err != nil {
		t.Fatal(err)
	}
	r.Network.Extensions[0] = "changed"
	r.Image.Versions[0].ID = "changed"
	r.Compute.Max = apiversion.Microversion{Major: 9, Minor: 9}
	for _, name := range apiversion.Names() {
		got, _ := apiversion.Select(name)
		want := today(got.Name, wantIdentity[name], wantImage[name])
		if !reflect.DeepEqual(got, want) {
			t.Errorf("after changing a selected entry, Select(%q) =\n%+v\nwant today's values:\n%+v", name, got, want)
		}
	}
}
