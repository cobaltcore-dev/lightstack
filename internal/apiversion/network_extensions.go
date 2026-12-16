package apiversion

// extensionText is the fixed text of every Network extension any entry lists, keyed by alias, which
// ExtensionsOf copies into Alias. It is written once, here; each entry lists the aliases it advertises
// (Network.Extensions), and GET /v2.0/extensions renders them in that order (internal/neutron,
// ListExtensions). Horizon and openstacksdk read the list to decide what to offer.
var extensionText = map[string]Extension{
	"security-group": {
		Name:        "security-group",
		Description: "The security groups extension",
		Updated:     "2012-10-05T10:00:00-00:00",
	},
	// SPEC-033 FR-050, FR-051: groups may be stateless. openstacksdk and the CLI check for this alias
	// before they send "stateful".
	"stateful-security-group": {
		Name:        "Stateful security group",
		Description: "Indicates if the security group is stateful or not",
		Updated:     "2019-11-26T09:00:00-00:00",
	},
	"router": {
		Name:        "Neutron L3 Router",
		Description: "Router abstraction for basic L3 forwarding",
		Updated:     "2012-07-20T10:00:00-00:00",
	},
	"port-security": {
		Name:        "Port Security",
		Description: "Port security extension",
		Updated:     "2012-07-23T10:00:00-00:00",
	},
	"binding": {
		Name:        "Port Binding",
		Description: "Expose port bindings of a virtual port to external application",
		Updated:     "2014-02-03T10:00:00-00:00",
	},
	"provider": {
		Name:        "Provider Network",
		Description: "Provider network extension",
		Updated:     "2012-09-07T10:00:00-00:00",
	},
	"quotas": {
		Name:        "Quota management support",
		Description: "Expose resource quotas",
		Updated:     "2012-07-29T10:00:00-00:00",
	},
	// Horizon's admin Network list assigns its Project column inside a block guarded by this alias —
	// an unrelated capability, but the same loop — so without it the ownership column rendered "-"
	// for every network while the API returned the right owner (SPEC-024 host pass, finding 2). The
	// guard also fetches each network's agents, so the alias is only honest alongside
	// GET /networks/{id}/dhcp-agents; Lightstack hosts none and reports an empty list.
	"dhcp_agent_scheduler": {
		Name:        "DHCP Agent Scheduler",
		Description: "Schedule networks among dhcp agents",
		Updated:     "2013-02-07T10:00:00-00:00",
	},
	// Advertised because /quotas/{project}/details is served. Horizon 2025.2 calls that endpoint
	// without checking for this alias, so the alias is for API fidelity, not what makes the Overview
	// widget work (SPEC-020 FR-013).
	"quota_details": {
		Name:        "Quota details management support",
		Description: "Expose functions for quotas usage statistics per project",
		Updated:     "2017-02-10T10:00:00-00:00",
	},
}
