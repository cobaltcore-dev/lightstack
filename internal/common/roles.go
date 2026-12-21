package common

import (
	"slices"

	"github.com/gin-gonic/gin"
)

// RoleManager is a project's manager, upstream's persona between member and administrator. Where
// upstream's policy gives an attribute to an administrator or the project's manager, Lightstack's
// does too: a floating IP's chosen address (SPEC-033 T183). The baseline, `001`, does not seed it;
// an operator who wants project managers creates the role and assigns it on the project.
const RoleManager = "manager"

// RoleAdmin is the administrative role. It and RoleManager are the roles Lightstack gates behavior
// on, so they get constants while `member` and `reader` (seeded beside admin by the baseline, `001`)
// do not — nothing checks them. Roles are not a closed set: the roles table is
// unconstrained and operators may define their own, so each is a name for a
// role the code depends on, not an enumeration of what may exist.
const RoleAdmin = "admin"

// RoleService is the role upstream gives other services' users (its `service` persona). Where
// upstream's policy grants a call to an administrator or a service, Lightstack's does too: the
// stores' details (`stores_info_detail`, SPEC-038).
const RoleService = "service"

// NodeTokenAudience is the audience of the tokens Lightstack's nodes sign for each other's calls
// (SPEC-033 research R27). They are signed with the same secret as a user's token, so a user token
// carrying it is refused, and a node token without it.
const NodeTokenAudience = "lightstack-node"

// HasRole reports whether the authenticated request carries the given role in the
// JWT-derived "roles" slice that the auth middleware sets on the gin context. It is
// the single shared role-check helper for all services (Keystone, Glance, …), so the
// admin/role check is not re-implemented per package.
func HasRole(c *gin.Context, role string) bool {
	return slices.Contains(c.GetStringSlice("roles"), role)
}
