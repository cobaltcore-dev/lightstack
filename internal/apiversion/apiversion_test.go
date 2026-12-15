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
// per-release Identity behaviour (SPEC-037).
func today(name string, identity apiversion.Identity) apiversion.Release {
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
		Image: []apiversion.Version{{ID: "v2.9", Status: "CURRENT"}},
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

func TestSelect(t *testing.T) {
	hibiscus, gazpacho := wantIdentity[apiversion.Actual], wantIdentity[apiversion.Previous]
	for _, tc := range []struct {
		name, release string
		identity      apiversion.Identity
	}{
		{"", "2026.2 Hibiscus", hibiscus}, // absent or empty means actual (FR-002)
		{"actual", "2026.2 Hibiscus", hibiscus},
		{"previous", "2026.1 Gazpacho", gazpacho},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := apiversion.Select(tc.name)
			if err != nil {
				t.Fatalf("Select(%q): %v", tc.name, err)
			}
			if want := today(tc.release, tc.identity); !reflect.DeepEqual(got, want) {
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
			if len(r.Image) == 0 {
				t.Error("Image lists no version")
			}
			for i, v := range r.Image {
				versions["Image["+v.ID+"]"] = r.Image[i]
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
			"Image.Len":         {len(s.Image), len(r.Image)},
			"Image[0].ID":       {s.Image[0].ID, r.Image[0].ID},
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
	r.Image[0].ID = "changed"
	r.Compute.Max = apiversion.Microversion{Major: 9, Minor: 9}
	for _, name := range apiversion.Names() {
		got, _ := apiversion.Select(name)
		want := today(got.Name, wantIdentity[name])
		if !reflect.DeepEqual(got, want) {
			t.Errorf("after changing a selected entry, Select(%q) =\n%+v\nwant today's values:\n%+v", name, got, want)
		}
	}
}
