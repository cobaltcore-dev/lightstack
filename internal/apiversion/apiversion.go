// Package apiversion is the table of the OpenStack releases Lightstack serves, and the only place
// an advertised API version is written (SPEC-036).
//
// Each entry is one OpenStack release. It holds, per service, every field of that service's version
// documents that can differ between releases: the microversion range where the service negotiates
// one, the version identifiers its documents list with their status, the `updated` dates, and
// Network's extension aliases. Fields that are the same in every release (links, media types) stay
// with the handlers that build the documents.
//
// The configuration setting `api_version` (`actual` or `previous`) selects an entry at startup, and
// every service receives the selected entry from its constructor. No handler holds a version value
// of its own.
//
// Changing a value for one release: a value both releases share is a package variable that both
// entries reference. To give one release its own value, replace that reference in its entry with
// the new value; the other entry keeps the shared one. Adopting a newer OpenStack release swaps the
// two entries' names and writes the new release into actual (table.go).
package apiversion

import (
	"fmt"
	"slices"
	"strings"
)

// Version is one version a service's documents list.
type Version struct {
	ID     string // "v2.1", "v3.14"
	Status string // upstream's word for that service: "CURRENT", "SUPPORTED", "stable"
	// Min and Max bound the microversions a service negotiates; both zero where it has none.
	Min, Max Microversion
	Updated  string // the timestamp the document shows; empty where it shows none
}

// Network is Network's version and the extension aliases GET /v2.0/extensions lists, in order.
type Network struct {
	Version
	Extensions []string
}

// Extension is a Network extension's fixed text. It is written once (network_extensions.go) and
// shared by every entry that lists its alias.
type Extension struct {
	Alias, Name, Description, Updated string
}

// Identity is Identity's version and the behaviour that differs between releases (SPEC-037).
type Identity struct {
	Version
	// CascadeRevocation: DELETE /v3/auth/tokens also revokes every token rooted at the revoked one,
	// unless ?cascade reads false (Hibiscus).
	CascadeRevocation bool
	// UserTokens: DELETE /v3/users/{user_id}/tokens exists (Hibiscus).
	UserTokens bool
}

// Image is Image's version list and the behaviour that differs between releases (SPEC-038).
type Image struct {
	// Versions is upstream's version list for the image cache on and multiple stores on, in
	// upstream's order, with exactly one CURRENT entry, wherever upstream puts it.
	Versions []Version
	// CacheMaintenance: POST /v2/cache/clean, POST /v2/cache/prune and GET /v2/cache/nodes/{id}
	// exist (Hibiscus).
	CacheMaintenance bool
	// StorePreference: GET /v2/images/{id}/file honours ?prefer= (Hibiscus).
	StorePreference bool
	// DisconnectIsClientError: an upload its client cuts short answers 400 (Hibiscus).
	DisconnectIsClientError bool
}

// Current returns the CURRENT version of the list. Every entry has exactly one, which a test holds
// the table to; an entry without one is a programming error and panics.
func (i Image) Current() Version {
	for _, v := range i.Versions {
		if v.Status == "CURRENT" {
			return v
		}
	}
	panic("apiversion: Image lists no CURRENT version")
}

// Release is one entry of the table: one OpenStack release and what each service advertises in it.
type Release struct {
	Name         string // "2026.2 Hibiscus"
	Identity     Identity
	Compute      Version
	Network      Network
	BlockStorage Version
	Image        Image
	Placement    Version
}

// The values of the api_version setting. An empty setting means Actual.
const (
	Actual   = "actual"
	Previous = "previous"
)

// Names returns the accepted values of the api_version setting.
func Names() []string {
	return []string{Actual, Previous}
}

// Select returns a copy of the entry an api_version value selects. "" selects Actual. Any other
// value is refused with an error naming the accepted ones, in the wording of Lightstack's other
// startup refusals.
//
// A copy, slices included: the releases share their values' backing arrays (each value is written
// once), so a caller that changed the table's own slices would change both releases for every later
// reader.
func Select(name string) (Release, error) {
	switch name {
	case "", Actual:
		return actual.clone(), nil
	case Previous:
		return previous.clone(), nil
	}
	return Release{}, fmt.Errorf("api_version %q is not valid; accepted values: %s", name, strings.Join(Names(), ", "))
}

func (r Release) clone() Release {
	r.Network.Extensions = slices.Clone(r.Network.Extensions)
	r.Image.Versions = slices.Clone(r.Image.Versions)
	return r
}

// ExtensionsOf returns the text of the given Network extension aliases, in the given order. Every
// alias an entry lists has text (a test holds the table to it), so an unknown alias is a
// programming error and panics.
func ExtensionsOf(aliases []string) []Extension {
	out := make([]Extension, 0, len(aliases))
	for _, alias := range aliases {
		e, ok := extensionText[alias]
		if !ok {
			panic(fmt.Sprintf("apiversion: no text for Network extension %q", alias))
		}
		e.Alias = alias
		out = append(out, e)
	}
	return out
}
